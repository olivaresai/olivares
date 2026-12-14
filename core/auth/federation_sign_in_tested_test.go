// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Require-SSO is enforced only through an identity provider somebody has signed in
// through at its current settings: until then a broken provider would leave every account
// but the superadmin's without a way in. The record is per provider, and a change to what
// decides a sign-in (protocol, issuer, client, secret, SAML endpoints and keys, claims,
// domains) resets it; the posture it backs, its label and its on/off state do not.
func TestRequireSSOWaitsForASignInThroughTheProvider(t *testing.T) {
	ctx := context.Background()
	svc := auth.NewFederationService(testStore(t), fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)
	user := model.NewID()

	backs := func(want bool, when string) {
		t.Helper()
		p, err := svc.Posture(ctx)
		if err != nil {
			t.Fatalf("%s: posture: %v", when, err)
		}
		if !p.RequireSSO {
			t.Fatalf("%s: the stored require-SSO was lost: %+v", when, p)
		}
		if p.HasActiveIdP != want {
			t.Fatalf("%s: the provider backs require-SSO = %v, want %v", when, p.HasActiveIdP, want)
		}
		v, err := svc.GetConfig(ctx, auth.GlobalFederationScope)
		if err != nil {
			t.Fatalf("%s: read: %v", when, err)
		}
		if v.SignInTested != want {
			t.Fatalf("%s: the console reads sign-in tested = %v, want %v", when, v.SignInTested, want)
		}
	}
	signIn := func() auth.ResolvedIdP {
		t.Helper()
		fed, idp := svc.ResolveByAlias(ctx, auth.GlobalFederationScope, model.DefaultFederationAlias)
		if fed.Protocol() == "" || idp.SignInDigest == "" {
			t.Fatalf("the active provider resolved %q with digest %q", fed.Protocol(), idp.SignInDigest)
		}
		return idp
	}

	in := oidcInput("https://idp.example", true)
	in.RequireSSO = true
	mustPut(t, svc, auth.GlobalFederationScope, in)
	backs(false, "saved, nobody signed in yet")

	if err := svc.RecordSignIn(ctx, signIn(), user); err != nil {
		t.Fatal(err)
	}
	backs(true, "after a sign-in through it")

	// The posture it backs, its label and its on/off state are not its settings.
	keep := in
	keep.OIDCClientSecret = "" // a blank secret keeps the sealed one
	keep.NetworkAllowCIDRs = []string{"10.0.0.0/8"}
	label := "Corporate sign-in"
	keep.DisplayName = &label
	mustPut(t, svc, auth.GlobalFederationScope, keep)
	keep.Enabled = false
	mustPut(t, svc, auth.GlobalFederationScope, keep)
	keep.Enabled = true
	mustPut(t, svc, auth.GlobalFederationScope, keep)
	backs(true, "after changing only the posture, the label and the on/off state")

	// A sign-in that began before a change of settings does not test the new ones.
	stale := signIn()
	changed := keep
	changed.OIDCClientID = "another-client"
	mustPut(t, svc, auth.GlobalFederationScope, changed)
	backs(false, "after changing the client")
	if err := svc.RecordSignIn(ctx, stale, user); err != nil {
		t.Fatal(err)
	}
	backs(false, "after a sign-in through the settings before the change")

	if err := svc.RecordSignIn(ctx, signIn(), user); err != nil {
		t.Fatal(err)
	}
	backs(true, "after a sign-in through the new settings")
}

// The record names one provider: a sign-in through another provider of the same scope, or
// a digest carried over to the wrong alias, marks nothing.
func TestASignInTestsOnlyTheProviderItWentThrough(t *testing.T) {
	ctx := context.Background()
	svc := auth.NewFederationService(testStore(t), fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)
	in := oidcInput("https://idp.example", true)
	in.RequireSSO = true
	mustPut(t, svc, auth.GlobalFederationScope, in)
	mustPutIDP(t, svc, auth.GlobalFederationScope, "okta", oidcInput("https://okta.example", false))

	_, idp := svc.ResolveByAlias(ctx, auth.GlobalFederationScope, model.DefaultFederationAlias)
	if idp.SignInDigest == "" {
		t.Fatal("the active provider resolved with no digest")
	}
	wrong := idp
	wrong.Alias = "okta"
	if err := svc.RecordSignIn(ctx, wrong, model.NewID()); err != nil {
		t.Fatal(err)
	}
	for alias, want := range map[string]bool{model.DefaultFederationAlias: false, "okta": false} {
		v, err := svc.GetConfigIdP(ctx, auth.GlobalFederationScope, alias)
		if err != nil {
			t.Fatal(err)
		}
		if v.SignInTested != want {
			t.Fatalf("%s: tested = %v after another provider's digest, want %v", alias, v.SignInTested, want)
		}
	}
	if p, err := svc.Posture(ctx); err != nil || p.HasActiveIdP {
		t.Fatalf("posture after another provider's record = %+v (%v), want no provider backing require-SSO", p, err)
	}
	// An empty digest (the env-configured provider, no managed row) records nothing.
	if err := svc.RecordSignIn(ctx, auth.ResolvedIdP{Scope: auth.GlobalFederationScope, Alias: model.DefaultFederationAlias}, model.NewID()); err != nil {
		t.Fatal(err)
	}
	if p, _ := svc.Posture(ctx); p.HasActiveIdP {
		t.Fatal("an empty digest marked the provider tested")
	}
}

// An unreadable record locks nobody out: the provider reads as untested, so require-SSO
// waits and password sign-in (the superadmin's too) stays open, and nothing errors on the
// way. Recording a sign-in over it fails, and leaves it untested.
func TestAnUnreadableSignInRecordWaitsInsteadOfLockingOut(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	svc := auth.NewFederationService(st, fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)
	in := oidcInput("https://idp.example", true)
	in.RequireSSO = true
	mustPut(t, svc, auth.GlobalFederationScope, in)
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.DeploymentSettings().Create(ctx, model.DeploymentSettings{
			Doc: `{"version":"olivares.deployment.settings.v1","sso_sign_ins":["not","a","map"]}`})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	untested := func(when string) {
		t.Helper()
		p, err := svc.Posture(ctx)
		if err != nil {
			t.Fatalf("%s: posture errors (every sign-in denied): %v", when, err)
		}
		if !p.RequireSSO || p.HasActiveIdP {
			t.Fatalf("%s: posture = %+v, want require-SSO stored and no provider backing it", when, p)
		}
		v, err := svc.GetConfig(ctx, auth.GlobalFederationScope)
		if err != nil || v.SignInTested {
			t.Fatalf("%s: the console reads tested = %v (%v), want false", when, v.SignInTested, err)
		}
	}
	untested("with an unreadable record")
	_, idp := svc.ResolveByAlias(ctx, auth.GlobalFederationScope, model.DefaultFederationAlias)
	if err := svc.RecordSignIn(ctx, idp, model.NewID()); err == nil {
		t.Fatal("a sign-in was recorded over an unreadable record")
	}
	untested("after a record that could not be written")
}

// signInThrough stands for a person signing in through the scope's primary provider, the
// test that lets it back require-SSO.
func signInThrough(t *testing.T, svc *auth.FederationService) {
	t.Helper()
	ctx := context.Background()
	_, idp := svc.ResolveByAlias(ctx, auth.GlobalFederationScope, model.DefaultFederationAlias)
	if err := svc.RecordSignIn(ctx, idp, model.NewID()); err != nil {
		t.Fatal(err)
	}
}

// TestSignInTestedDigestMatchesV100StoredRecord proves that a deployment_settings
// sso_sign_ins digest computed and stored by the 1.0.0 code path (where zero
// model.Timestamp fields marshaled as `{}`) still matches SignInTestedDigest after
// upgrade, keeping require_sso active instead of silently disarming it.
func TestSignInTestedDigestMatchesV100StoredRecord(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	svc := auth.NewFederationService(st, fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)

	in := oidcInput("https://idp.example", true)
	in.RequireSSO = true
	mustPut(t, svc, auth.GlobalFederationScope, in)

	var stored model.FederationConfig
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		rows, _, err := as.FederationConfigs().List(ctx, model.Query{Limit: 10})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			t.Fatalf("federation configs = %d, want 1", len(rows))
		}
		stored = rows[0]
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Build the exact 1.0.0 JSON preimage independently of SignInTestedDigest:
	// in 1.0.0, model.Timestamp had no MarshalText so embedded BaseFields zero
	// timestamps serialized as `"CreatedAt":{},"UpdatedAt":{}`.
	type v100BaseFields struct {
		ID        model.ID
		TenantID  model.TenantID
		CreatedAt struct{}
		UpdatedAt struct{}
		Version   int64
		DeletedAt *struct{}
	}
	type v100FederationConfig struct {
		v100BaseFields
		TargetTenantID              model.TenantID
		Alias                       string
		Protocol                    string
		Status                      model.LifecycleStatus
		OIDCIssuer                  string
		OIDCClientID                string
		OIDCClientSecretSealed      string
		OIDCClientSecretHint        string
		SAMLMetadataURL             string
		SAMLEntityID                string
		SAMLACSURL                  string
		SAMLIDPSSOURL               string
		SAMLEmailAttr               string
		SAMLSPCertPEM               string
		SAMLSPKeySealed             string
		SAMLSPKeyHint               string
		SAMLSPSignCertPEM           string
		SAMLSPSignKeySealed         string
		SAMLSPSignKeyHint           string
		RequireSSO                  bool
		NetworkAllowCIDRs           []string
		OIDCGroupsClaim             string
		SAMLGroupsAttr              string
		SCIMAuthoritative           bool
		ClaimedDomains              []string
		ExternalConnectorRef        string
		ExternalConnectorGeneration int64
		ExternalIssuer              string
		DisplayName                 string
		AssuranceMapping            *model.FederationAssuranceMapping
		DefaultRole                 string
	}
	preimage, err := json.Marshal(v100FederationConfig{
		v100BaseFields:              v100BaseFields{ID: stored.ID},
		TargetTenantID:              stored.TargetTenantID,
		Alias:                       stored.Alias,
		Protocol:                    stored.Protocol,
		OIDCIssuer:                  stored.OIDCIssuer,
		OIDCClientID:                stored.OIDCClientID,
		OIDCClientSecretSealed:      stored.OIDCClientSecretSealed,
		OIDCClientSecretHint:        stored.OIDCClientSecretHint,
		SAMLMetadataURL:             stored.SAMLMetadataURL,
		SAMLEntityID:                stored.SAMLEntityID,
		SAMLACSURL:                  stored.SAMLACSURL,
		SAMLIDPSSOURL:               stored.SAMLIDPSSOURL,
		SAMLEmailAttr:               stored.SAMLEmailAttr,
		SAMLSPCertPEM:               stored.SAMLSPCertPEM,
		SAMLSPKeySealed:             stored.SAMLSPKeySealed,
		SAMLSPKeyHint:               stored.SAMLSPKeyHint,
		SAMLSPSignCertPEM:           stored.SAMLSPSignCertPEM,
		SAMLSPSignKeySealed:         stored.SAMLSPSignKeySealed,
		SAMLSPSignKeyHint:           stored.SAMLSPSignKeyHint,
		OIDCGroupsClaim:             stored.OIDCGroupsClaim,
		SAMLGroupsAttr:              stored.SAMLGroupsAttr,
		SCIMAuthoritative:           stored.SCIMAuthoritative,
		ClaimedDomains:              stored.ClaimedDomains,
		ExternalConnectorRef:        stored.ExternalConnectorRef,
		ExternalConnectorGeneration: stored.ExternalConnectorGeneration,
		ExternalIssuer:              stored.ExternalIssuer,
		AssuranceMapping:            stored.AssuranceMapping,
		DefaultRole:                 stored.DefaultRole,
	})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(preimage)
	v100Digest := hex.EncodeToString(sum[:])

	if got := auth.SignInTestedDigest(stored); got != v100Digest {
		t.Fatalf("SignInTestedDigest = %s, want 1.0.0 digest %s", got, v100Digest)
	}

	doc, err := json.Marshal(map[string]any{
		"version":      "olivares.deployment.settings.v1",
		"sso_sign_ins": map[string]string{stored.ID.String(): v100Digest},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.DeploymentSettings().Create(ctx, model.DeploymentSettings{Doc: string(doc)})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	posture, err := svc.Posture(ctx)
	if err != nil {
		t.Fatalf("Posture: %v", err)
	}
	if !posture.RequireSSO || !posture.HasActiveIdP {
		t.Fatalf("Posture with stored 1.0.0 sso_sign_ins = %+v, want RequireSSO=true HasActiveIdP=true", posture)
	}
	view, err := svc.GetConfig(ctx, auth.GlobalFederationScope)
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if !view.SignInTested {
		t.Fatalf("GetConfig SignInTested = false with stored 1.0.0 sso_sign_ins, want true")
	}
}
