// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func unsaltedSHA256Hint(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])[:12]
}

func assertValidNonLeakingHint(t *testing.T, label, hint, secret string) {
	t.Helper()
	if len(hint) != 12 {
		t.Fatalf("%s hint = %q (len %d), want 12 lowercase hex characters", label, hint, len(hint))
	}
	for i := 0; i < len(hint); i++ {
		c := hint[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			t.Fatalf("%s hint = %q, want lowercase hex only", label, hint)
		}
	}
	if hint == unsaltedSHA256Hint(secret) {
		t.Fatalf("%s hint = %q equals unsalted SHA-256 prefix of the secret (offline guessable)", label, hint)
	}
	for _, form := range []string{
		secret,
		strings.ToLower(secret),
		base64.StdEncoding.EncodeToString([]byte(secret)),
		url.QueryEscape(secret),
	} {
		if form != "" && (strings.Contains(hint, form) || strings.Contains(form, hint)) {
			t.Fatalf("%s hint %q overlaps secret representation %q", label, hint, form)
		}
	}
}

func TestSecretStoreFingerprintIsKeyedAndBoundToSecretIdentity(t *testing.T) {
	ctx := context.Background()
	const (
		secretVal  = "alpha-sample-one"
		rotatedVal = "beta-sample-two"
	)

	st1 := testStore(t)
	tenantA := provisionTenant(t, st1, "contabilidad")
	svc1 := auth.NewSecretStore(st1, secretTestSealer{})

	// Put and Create must never emit an unsalted SHA-256 prefix, and two secrets
	// holding the identical value under different names or scopes must not share a
	// display fingerprint.
	vGlobal, err := svc1.Put(ctx, adminActor(), auth.GlobalSecretScope, "env/FACTURAS_API_KEY", secretVal, "Facturas token")
	if err != nil {
		t.Fatalf("Put global: %v", err)
	}
	assertValidNonLeakingHint(t, "Put global", vGlobal.Hint, secretVal)

	vOtherName, err := svc1.Create(ctx, adminActor(), auth.GlobalSecretScope, "env/BACKUP_API_KEY", secretVal, "Second secret with same value")
	if err != nil {
		t.Fatalf("Create second name: %v", err)
	}
	assertValidNonLeakingHint(t, "Create second name", vOtherName.Hint, secretVal)
	if vOtherName.Hint == vGlobal.Hint {
		t.Fatalf("two secrets with different names and the same value share fingerprint %q", vGlobal.Hint)
	}

	vTenant, err := svc1.Put(ctx, adminActor(), tenantA, "env/FACTURAS_API_KEY", secretVal, "Tenant-scoped token")
	if err != nil {
		t.Fatalf("Put tenant: %v", err)
	}
	assertValidNonLeakingHint(t, "Put tenant", vTenant.Hint, secretVal)
	if vTenant.Hint == vGlobal.Hint {
		t.Fatalf("two secrets in different scopes with the same name and value share fingerprint %q", vGlobal.Hint)
	}

	// Two unkeyed store instances have independent per-store fallback MAC keys, so
	// they do not produce identical fingerprints for the same secret value.
	st2 := testStore(t)
	svc2 := auth.NewSecretStore(st2, secretTestSealer{})
	vSecondStore, err := svc2.Put(ctx, adminActor(), auth.GlobalSecretScope, "env/FACTURAS_API_KEY", secretVal, "Other server")
	if err != nil {
		t.Fatalf("Put second store: %v", err)
	}
	assertValidNonLeakingHint(t, "Put second store", vSecondStore.Hint, secretVal)
	if vSecondStore.Hint == vGlobal.Hint {
		t.Fatalf("two independent stores produced identical fingerprint %q for the same value", vGlobal.Hint)
	}

	// Rotating the value changes the fingerprint; editing only description preserves it;
	// setting the original value back on the same store reproduces the original fingerprint.
	vRotated, err := svc1.Put(ctx, adminActor(), auth.GlobalSecretScope, "env/FACTURAS_API_KEY", rotatedVal, "Facturas token")
	if err != nil {
		t.Fatalf("Put rotate: %v", err)
	}
	assertValidNonLeakingHint(t, "Put rotate", vRotated.Hint, rotatedVal)
	if vRotated.Hint == vGlobal.Hint {
		t.Fatalf("rotating secret value kept fingerprint %q", vRotated.Hint)
	}

	vDescOnly, err := svc1.Put(ctx, adminActor(), auth.GlobalSecretScope, "env/FACTURAS_API_KEY", "", "Updated description only")
	if err != nil {
		t.Fatalf("Put description-only: %v", err)
	}
	if vDescOnly.Hint != vRotated.Hint {
		t.Fatalf("description-only edit changed fingerprint from %q to %q", vRotated.Hint, vDescOnly.Hint)
	}

	vRestoredVal, err := svc1.Put(ctx, adminActor(), auth.GlobalSecretScope, "env/FACTURAS_API_KEY", secretVal, "Restored value")
	if err != nil {
		t.Fatalf("Put original value: %v", err)
	}
	if vRestoredVal.Hint != vGlobal.Hint {
		t.Fatalf("same store and secret identity changed fingerprint from %q to %q", vGlobal.Hint, vRestoredVal.Hint)
	}
}

func TestFederationAndTOTPSecretHintsAreNeverUnsaltedSHA256(t *testing.T) {
	ctx := context.Background()

	// Federation OIDC client secret hint.
	st := testStore(t)
	fed1 := auth.NewFederationService(st, fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)
	const oidcSecret = "gamma-sample-three"
	in := oidcInput("https://idp.contabilidad.example", false)
	in.OIDCClientSecret = oidcSecret
	cfg1, err := fed1.PutConfig(ctx, fedTestActor(), auth.GlobalFederationScope, in)
	if err != nil {
		t.Fatalf("PutConfig fed1: %v", err)
	}
	assertValidNonLeakingHint(t, "OIDC client secret (fed1)", cfg1.OIDCClientSecretHint, oidcSecret)

	st2 := testStore(t)
	fed2 := auth.NewFederationService(st2, fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)
	cfg2, err := fed2.PutConfig(ctx, fedTestActor(), auth.GlobalFederationScope, in)
	if err != nil {
		t.Fatalf("PutConfig fed2: %v", err)
	}
	assertValidNonLeakingHint(t, "OIDC client secret (fed2)", cfg2.OIDCClientSecretHint, oidcSecret)
	if cfg1.OIDCClientSecretHint == cfg2.OIDCClientSecretHint {
		t.Fatalf("independent federation services produced identical OIDC client secret hint %q", cfg1.OIDCClientSecretHint)
	}

	// TOTP seed hint.
	tf := newTOTPFixture(t)
	res, err := tf.loginAs(tf.user.Email)
	if err != nil || res.RequiresMFA() {
		t.Fatalf("pre-enrolment login = %+v, %v", res, err)
	}
	tf.enrolFactor(res.Token)
	seedB32 := currentTOTPSecret(t, tf, tf.user.ID)
	status, err := tf.a.TOTPStatusOf(tf.ctx, tf.user.ID)
	if err != nil {
		t.Fatalf("TOTPStatusOf: %v", err)
	}
	assertValidNonLeakingHint(t, "TOTP seed", status.SeedHint, seedB32)
}

func TestReconcileHintsUpgradesUnsaltedAndPreservesKeyedUnderFallbackSealers(t *testing.T) {
	ctx := context.Background()
	const (
		secretVal  = "alpha-sample-one"
		oidcSecret = "gamma-sample-three"
	)

	// 1. SecretStore with non-fingerprinting test sealer replaces unsalted sha256[:12]
	// and preserves the new hint across subsequent restarts/reconciles.
	st := testStore(t)
	svc1 := auth.NewSecretStore(st, secretTestSealer{})
	v, err := svc1.Put(ctx, adminActor(), auth.GlobalSecretScope, "env/FACTURAS_API_KEY", secretVal, "Token")
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, _, lerr := as.Secrets().List(ctx, model.Query{Limit: 10})
		if lerr != nil {
			return lerr
		}
		for _, r := range rows {
			if r.Name == "env/FACTURAS_API_KEY" {
				r.Hint = unsaltedSHA256Hint(secretVal)
				_, uerr := as.Secrets().Update(ctx, r)
				return uerr
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed legacy secret hint: %v", err)
	}
	if err := svc1.ReconcileSecretHints(ctx); err != nil {
		t.Fatalf("ReconcileSecretHints: %v", err)
	}
	after1, ok, err := svc1.Get(ctx, auth.GlobalSecretScope, "env/FACTURAS_API_KEY")
	if err != nil || !ok {
		t.Fatalf("Get after reconcile = (%+v, %v, %v)", after1, ok, err)
	}
	assertValidNonLeakingHint(t, "reconciled secret", after1.Hint, secretVal)
	if after1.Hint != v.Hint {
		t.Fatalf("reconciled hint = %q, want %q", after1.Hint, v.Hint)
	}
	// A fresh SecretStore instance with a fallback sealer must NOT churn already-keyed hints.
	svcRestart := auth.NewSecretStore(st, secretTestSealer{})
	if err := svcRestart.ReconcileSecretHints(ctx); err != nil {
		t.Fatalf("ReconcileSecretHints on restart: %v", err)
	}
	after2, ok, err := svcRestart.Get(ctx, auth.GlobalSecretScope, "env/FACTURAS_API_KEY")
	if err != nil || !ok || after2.Hint != after1.Hint {
		t.Fatalf("restart fallback sealer churned hint from %q to %q", after1.Hint, after2.Hint)
	}

	// 2. FederationService ReconcileSecretHints upgrades unsalted OIDC hint and stays stable.
	fed1 := auth.NewFederationService(st, fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)
	in := oidcInput("https://idp.contabilidad.example", false)
	in.OIDCClientSecret = oidcSecret
	cfg, err := fed1.PutConfig(ctx, fedTestActor(), auth.GlobalFederationScope, in)
	if err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, _, lerr := as.FederationConfigs().List(ctx, model.Query{Limit: 10})
		if lerr != nil {
			return lerr
		}
		rows[0].OIDCClientSecretHint = unsaltedSHA256Hint(oidcSecret)
		_, uerr := as.FederationConfigs().Update(ctx, rows[0])
		return uerr
	}); err != nil {
		t.Fatalf("seed legacy OIDC hint: %v", err)
	}
	if err := fed1.ReconcileSecretHints(ctx); err != nil {
		t.Fatalf("fed ReconcileSecretHints: %v", err)
	}
	gotCfg, err := fed1.GetConfig(ctx, auth.GlobalFederationScope)
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	assertValidNonLeakingHint(t, "reconciled OIDC secret", gotCfg.OIDCClientSecretHint, oidcSecret)
	if gotCfg.OIDCClientSecretHint != cfg.OIDCClientSecretHint {
		t.Fatalf("reconciled OIDC hint = %q, want %q", gotCfg.OIDCClientSecretHint, cfg.OIDCClientSecretHint)
	}

	// 3. Authenticator ReconcileTOTPSeedHints upgrades unsalted TOTP seed hint.
	tf := newTOTPFixture(t)
	res, err := tf.loginAs(tf.user.Email)
	if err != nil || res.RequiresMFA() {
		t.Fatalf("loginAs: %+v, %v", res, err)
	}
	tf.enrolFactor(res.Token)
	seedB32 := currentTOTPSecret(t, tf, tf.user.ID)
	if err := tf.st.AuthMutate(tf.ctx, func(as store.AuthScope) error {
		rows, _, lerr := as.TOTPCredentials().List(tf.ctx, model.Query{Limit: 10})
		if lerr != nil {
			return lerr
		}
		rows[0].SeedHint = unsaltedSHA256Hint(seedB32)
		_, uerr := as.TOTPCredentials().Update(tf.ctx, rows[0])
		return uerr
	}); err != nil {
		t.Fatalf("seed legacy TOTP hint: %v", err)
	}
	if err := tf.a.ReconcileTOTPSeedHints(tf.ctx); err != nil {
		t.Fatalf("ReconcileTOTPSeedHints: %v", err)
	}
	totpAfter, err := tf.a.TOTPStatusOf(tf.ctx, tf.user.ID)
	if err != nil {
		t.Fatalf("TOTPStatusOf: %v", err)
	}
	assertValidNonLeakingHint(t, "reconciled TOTP seed", totpAfter.SeedHint, seedB32)
}
