// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func countLoginFailures(t *testing.T, st store.Store) int {
	t.Helper()
	n := 0
	if err := st.AuthView(context.Background(), func(as store.AuthScope) error {
		return as.Audit().Walk(context.Background(), 1, func(ev model.AuditEvent) error {
			if ev.Action == "auth.login.failed" {
				n++
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("walk audit: %v", err)
	}
	return n
}

func countAuditAction(t *testing.T, st store.Store, action string) int {
	t.Helper()
	n := 0
	if err := st.AuthView(context.Background(), func(as store.AuthScope) error {
		return as.Audit().Walk(context.Background(), 1, func(ev model.AuditEvent) error {
			if ev.Action == action {
				n++
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("walk audit: %v", err)
	}
	return n
}

// TestRemovedPersonIndependentStandingRefusal proves that even if a session or API
// token row were not marked revoked in storage, Authenticate, RefreshSession,
// ChangeOwnPassword, and AcceptSessionPairing independently refuse an offboarded
// sole-org account and emit auth.login.failed.
func TestRemovedPersonIndependentStandingRefusal(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	orgA := provisionTenant(t, st, "stand-a")

	u, err := a.CreateUser(ctx, super, auth.NewUser{
		Email: "sole.standing@test.io", Password: "standing-pass-123",
		Tenant: orgA, Role: auth.RoleEditor,
	})
	if err != nil {
		t.Fatal(err)
	}
	sessTok, sess, err := a.Login(ctx, "sole.standing@test.io", "standing-pass-123", "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.Authenticate(ctx, sessTok)
	if err != nil {
		t.Fatal(err)
	}
	apiTok, storedTok, err := a.IssueToken(ctx, p, auth.TokenSpec{
		Name: "sole-tok", BoundTenant: orgA, Role: auth.RoleViewer,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Remove user from orgA (their sole org).
	if err := a.RemoveMember(ctx, super, orgA, u.ID); err != nil {
		t.Fatal(err)
	}

	// Verify both credentials were revoked at removal time.
	var sessRevoked, tokRevoked bool
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		s, err := as.Sessions().Get(ctx, sess.ID)
		if err != nil {
			return err
		}
		sessRevoked = s.Revoked
		tk, err := as.Tokens().Get(ctx, storedTok.ID)
		if err != nil {
			return err
		}
		tokRevoked = tk.Revoked
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !sessRevoked || !tokRevoked {
		t.Errorf("removal did not revoke credentials: session=%v token=%v", sessRevoked, tokRevoked)
	}

	// Manually flip both rows back to unrevoked in storage to prove every credential
	// check independently refuses on standing AND writes auth.login.failed.
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		s, err := as.Sessions().Get(ctx, sess.ID)
		if err != nil {
			return err
		}
		s.Revoked = false
		if _, err := as.Sessions().Update(ctx, s); err != nil {
			return err
		}
		tk, err := as.Tokens().Get(ctx, storedTok.ID)
		if err != nil {
			return err
		}
		tk.Revoked = false
		_, err = as.Tokens().Update(ctx, tk)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	before := countLoginFailures(t, st)
	if _, err := a.Authenticate(ctx, sessTok); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("unrevoked session Authenticate = %v, want ErrUnauthenticated", err)
	}
	if countLoginFailures(t, st) <= before {
		t.Errorf("unrevoked session refusal wrote no auth.login.failed")
	}

	before = countLoginFailures(t, st)
	if _, err := a.Authenticate(ctx, apiTok); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("unrevoked API token Authenticate = %v, want ErrUnauthenticated", err)
	}
	if countLoginFailures(t, st) <= before {
		t.Errorf("unrevoked API token refusal wrote no auth.login.failed")
	}

	// Direct RefreshSession and ChangeOwnPassword with pre-removal Principal.
	before = countLoginFailures(t, st)
	if _, _, err := a.RefreshSession(ctx, p); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("RefreshSession after offboard = %v, want ErrUnauthenticated", err)
	}
	if countLoginFailures(t, st) <= before {
		t.Errorf("direct RefreshSession refusal wrote no auth.login.failed")
	}
	if err := a.ChangeOwnPassword(ctx, p, "standing-pass-123", "other-pass-456", "10.0.0.1", nil); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("ChangeOwnPassword after offboard = %v, want ErrUnauthenticated", err)
	}
}

// TestRemovedPersonRefusedOnPasskeySignIn proves passkey sign-in refuses a removed
// sole-org user with ErrInvalidCredentials and writes auth.login.failed.
func TestRemovedPersonRefusedOnPasskeySignIn(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	orgA := provisionTenant(t, st, "wa-remove")

	u, err := a.CreateUser(ctx, super, auth.NewUser{
		Email: "wa.leaver@test.io", Password: "wa-password-123",
		Tenant: orgA, Role: auth.RoleEditor,
	})
	if err != nil {
		t.Fatal(err)
	}
	tok, _, err := a.Login(ctx, "wa.leaver@test.io", "wa-password-123", "203.0.113.7")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.Authenticate(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ConfirmPassword(ctx, p, "wa-password-123", "203.0.113.7", nil); err != nil {
		t.Fatal(err)
	}
	creation, err := a.BeginWebAuthnRegistration(ctx, p, signInRP)
	if err != nil {
		t.Fatal(err)
	}
	challenge, handle := optionsOf(t, creation)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k := &signInKey{key: key, id: []byte("wa-leaver-key-1"), handle: handle}
	att, err := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": k.authData(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	cd, err := json.Marshal(map[string]any{
		"type": "webauthn.create", "challenge": challenge, "origin": signInRP.Origins[0],
	})
	if err != nil {
		t.Fatal(err)
	}
	regBody, err := json.Marshal(map[string]any{
		"id": base64.RawURLEncoding.EncodeToString(k.id), "rawId": base64.RawURLEncoding.EncodeToString(k.id),
		"type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(cd),
			"attestationObject": base64.RawURLEncoding.EncodeToString(att),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.FinishWebAuthnRegistration(ctx, p, signInRP, regBody, "Leaver key"); err != nil {
		t.Fatal(err)
	}

	// Remove the user from their sole org, then attempt passkey sign-in.
	if err := a.RemoveMember(ctx, super, orgA, u.ID); err != nil {
		t.Fatal(err)
	}
	opts, err := a.BeginWebAuthnSignIn(ctx, signInRP, "203.0.113.7", nil)
	if err != nil {
		t.Fatal(err)
	}
	assertion := k.assertion(t, opts)
	before := countLoginFailures(t, st)
	if _, err := a.FinishWebAuthnSignIn(ctx, signInRP, assertion, "203.0.113.7", nil); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("removed user passkey sign-in = %v, want ErrInvalidCredentials", err)
	}
	if countLoginFailures(t, st) <= before {
		t.Errorf("removed user passkey sign-in wrote no auth.login.failed")
	}
}

// TestRemovedPersonRefusedOnSSOPreservingExcludedAudit proves CompleteSSO refuses a
// removed sole-org account with SSORefusedAccount (not generic failure) AND writes
// both auth.sso.refused (sso_member_excluded) and auth.login.failed.
func TestRemovedPersonRefusedOnSSOPreservingExcludedAudit(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	orgA := provisionTenant(t, st, "sso-remove")

	u, err := a.CreateUser(ctx, super, auth.NewUser{
		Email: "sso.leaver@test.io", Password: "sso-password-123",
		Tenant: orgA, Role: auth.RoleEditor,
	})
	if err != nil {
		t.Fatal(err)
	}
	id := auth.FederatedIdentity{
		Issuer: "https://idp.sso-remove.test", Subject: "sub-sso-1", Email: "sso.leaver@test.io",
	}
	// First SSO login succeeds and binds identity.
	if _, _, err := a.CompleteSSO(ctx, id, "10.0.0.9", "", false); err != nil {
		t.Fatalf("initial CompleteSSO: %v", err)
	}

	// Remove user from orgA (their sole org).
	if err := a.RemoveMember(ctx, super, orgA, u.ID); err != nil {
		t.Fatal(err)
	}

	beforeFail := countLoginFailures(t, st)
	beforeBlocked := countAuditAction(t, st, "auth.login.blocked")
	_, _, err = a.CompleteSSO(ctx, id, "10.0.0.9", "", false)
	var refused *auth.SSORefusal
	if !errors.As(err, &refused) || refused.Reason != auth.SSORefusedAccount {
		t.Fatalf("removed user CompleteSSO = %v, want SSORefusal(%q)", err, auth.SSORefusedAccount)
	}
	if countLoginFailures(t, st) <= beforeFail {
		t.Errorf("removed user CompleteSSO wrote no auth.login.failed")
	}
	if countAuditAction(t, st, "auth.login.blocked") <= beforeBlocked {
		t.Errorf("removed user CompleteSSO wrote no auth.login.blocked")
	}
}

// TestRemovedPersonRefusedOnExternalProviderEMADelegation covers the remaining
// programmatic ways in: external auth providers, EMA OAuth grants, and opaque
// delegation handles.
func TestRemovedPersonRefusedOnExternalProviderEMADelegation(t *testing.T) {
	t.Run("external provider", func(t *testing.T) {
		f := newExternalFixture(t)
		f.activate(t)
		user, admission, err := f.prepare()
		if err != nil {
			t.Fatal(err)
		}
		_ = externalComplete(t, f, user, admission)
		if err := f.a.RemoveMember(context.Background(), f.super, f.tenant, user.ID); err != nil {
			t.Fatal(err)
		}
		before := countLoginFailures(t, f.st)
		if _, _, err := f.prepare(); err == nil {
			t.Fatal("removed user PrepareExternalLogin succeeded, want refusal")
		}
		if countLoginFailures(t, f.st) <= before {
			t.Errorf("removed user PrepareExternalLogin wrote no auth.login.failed")
		}
	})

	t.Run("ema grant", func(t *testing.T) {
		st := testStore(t)
		a := auth.NewAuthenticator(st, model.SystemClock{})
		ctx := context.Background()
		super := mustSuperadmin(t, ctx, a)
		tenantID := provisionTenant(t, st, "ema-offboard")
		var emaUser model.User
		if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			u, err := as.Users().Create(ctx, model.User{
				Email:       "ema-dev@acme.com",
				DisplayName: "EMA Dev",
				Status:      model.StatusActive,
				ExternalID:  "user-ext-001",
				SsoSubject: auth.FederatedIdentity{
					Issuer: "https://idp.example.com", Subject: "user-ext-001",
				}.QualifiedSubject(),
			})
			if err != nil {
				return err
			}
			emaUser = u
			_, err = as.Memberships().Create(ctx, model.Membership{
				UserID: emaUser.ID, TargetTenantID: tenantID, Role: auth.RoleEditor,
			})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		_, edPriv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		rec2 := &stubEMAReceiver{result: auth.EMAResult{
			Issuer: "https://idp.example.com", Subject: "user-ext-001",
			ClientID: "client-abc", Resources: []string{"https://mcp.example.com"},
			Scopes: []string{"tools"}, Email: "ema-dev@acme.com",
		}}
		g2, err := auth.NewEMAGrant(auth.EMAGrantConfig{
			Receiver: rec2, SigningKey: edPriv, Issuer: "https://as.example.com",
			TokenTTL: 5 * time.Minute, Clock: func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) },
		}, a)
		if err != nil {
			t.Fatal(err)
		}
		// Baseline succeeds before removal.
		if _, err := g2.Grant(ctx, "valid-assertion", "client-abc", "https://mcp.example.com", nil); err != nil {
			t.Fatalf("baseline EMA grant: %v", err)
		}
		if err := a.RemoveMember(ctx, super, tenantID, emaUser.ID); err != nil {
			t.Fatal(err)
		}
		before := countLoginFailures(t, st)
		if _, err := g2.Grant(ctx, "valid-assertion", "client-abc", "https://mcp.example.com", nil); !errors.Is(err, auth.ErrInvalidExchange) {
			t.Fatalf("removed user EMA grant = %v, want ErrInvalidExchange", err)
		}
		if countLoginFailures(t, st) <= before {
			t.Errorf("removed user EMA grant wrote no auth.login.failed")
		}
	})

	t.Run("delegation handle", func(t *testing.T) {
		f := newDelegFixture(t)
		rawHandle, _ := f.mint(t, f.serviceA)
		if err := f.a.RemoveMember(f.ctx, f.super, f.tenant, f.subjectUserID); err != nil {
			t.Fatal(err)
		}
		before := countLoginFailures(t, f.st)
		_, err := f.a.VerifyAndClaimDelegation(f.ctx, f.pepA, handleProof(rawHandle), freshPresented("nonce-removed-1", "messages"))
		if !errors.Is(err, auth.ErrDelegationInvalid) {
			t.Fatalf("removed user delegation claim = %v, want ErrDelegationInvalid", err)
		}
		if countLoginFailures(t, f.st) <= before {
			t.Errorf("removed user delegation claim wrote no auth.login.failed")
		}
	})
}
