// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The relying party these tests pin, so "a passkey usable at this address" has
// one meaning: proven at console.example.test.
const scopeRPID = "console.example.test"

func pinScopeRP(o *api.Options) {
	o.WebAuthn = auth.WebAuthnRP{ID: scopeRPID, DisplayName: "Olivares AI", Origins: []string{"https://" + scopeRPID}}
}

// givePasskey stores a passkey for user and returns its row id. rpID is the
// address it last completed a ceremony at ("" for a passkey from before the
// engine recorded one, such as a 0.9 passkey).
func (h *harness) givePasskey(user model.ID, credentialID, rpID string) model.ID {
	h.t.Helper()
	ctx := context.Background()
	var id model.ID
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		row, err := as.WebAuthnCredentials().Create(ctx, model.WebAuthnCredential{
			UserID: user, CredentialID: credentialID, Credential: []byte(`{}`), RPID: rpID,
		})
		id = row.ID
		return err
	}); err != nil {
		h.t.Fatalf("store a passkey: %v", err)
	}
	return id
}

// TestDefaultStepUpNeverLocksOutAnAdministratorWithAnOffAddressPasskey: the
// unsaved default asks only for a passkey usable at this address. An
// administrator whose passkeys were proven elsewhere (an earlier console name)
// or never proven (a passkey kept from 0.9) acts at sign-in strength and can
// repair their passkeys: register one here, delete the bad one. Measured at
// 170269dfc: every row below answered 403 step_up_required (review of).
func TestDefaultStepUpNeverLocksOutAnAdministratorWithAnOffAddressPasskey(t *testing.T) {
	// Every request reads the store, so each answer below is the passkeys' and
	// not a cached one from before they were stored.
	defer auth.SetStepUpCacheTTLForTest(0)()
	onEachEngine(t, pinScopeRP, func(t *testing.T, h *harness) {
		marta := h.adminLogin()
		tenant := h.createOrg(marta, "lockout")
		hdr := tenantHdr(tenant)
		ivan := h.onboardPassword(marta, tenant, "ivan@lockout.example", auth.RoleEditor, consentPassword)
		martaID := h.principalOf(marta).UserID
		elsewhere := h.givePasskey(martaID, "b2xkLWFkZHJlc3M", "old.example.net")
		unproven := h.givePasskey(martaID, "ZnJvbS0wLTk", "")

		if r := h.do("POST", "/v1/memberships", marta, map[string]any{
			"user_id": ivan.String(), "tenant": tenant.String(), "role": auth.RoleAdmin,
		}, nil); r.code != http.StatusCreated {
			t.Errorf("role change with only off-address passkeys = %d %s, want 201", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/onboard", marta, map[string]any{
			"email": "luis@lockout.example", "role": auth.RoleViewer, "mode": "password", "password": consentPassword,
		}, hdr); r.code != http.StatusCreated {
			t.Errorf("onboard with only off-address passkeys = %d %s, want 201", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/auth/webauthn/register/options", marta, nil, nil); r.code != http.StatusOK {
			t.Errorf("begin registering a passkey for this address = %d %s, want 200", r.code, r.raw)
		}
		for name, id := range map[string]model.ID{"proven elsewhere": elsewhere, "never proven": unproven} {
			if r := h.do("DELETE", "/v1/auth/webauthn/credentials/"+id.String(), marta, nil, nil); r.code != http.StatusNoContent {
				t.Errorf("delete the passkey %s = %d %s, want 204", name, r.code, r.raw)
			}
		}
	})
}

// TestDefaultStepUpScopeIsTheGateActions: the unsaved default is confined to
// the administrative actions release gate J2 names (role change, member
// removal, invitations, the step-up setting). Every other gate keeps the
// deployment's answer, none while nothing is saved: whoami says so, and so does
// the request context the module gates (terminal, SFTP, pairing, approvals)
// read. Measured at 170269dfc: whoami answered passkey and step_up_satisfied
// false for a passkey holder (review of).
func TestDefaultStepUpScopeIsTheGateActions(t *testing.T) {
	onEachEngine(t, pinScopeRP, func(t *testing.T, h *harness) {
		marta := h.adminLogin()
		h.givePasskey(h.principalOf(marta).UserID, "bWFydGEtaGVyZQ", scopeRPID)

		if r := h.do("GET", "/v1/auth/whoami", marta, nil, nil); r.code != http.StatusOK ||
			r.body["admin_step_up"] != auth.StepUpNone || r.body["step_up_satisfied"] != true {
			t.Errorf("whoami of a passkey holder on a default server = %d %s, want admin_step_up none and step_up_satisfied true", r.code, r.raw)
		}
		// Session pairing is a gate of ordinary work: not asked by the default.
		if r := h.do("POST", "/v1/auth/sessions/pairing", marta, map[string]any{"name": "laptop"}, nil); r.code == http.StatusForbidden {
			t.Errorf("session pairing by a passkey holder on a default server = %d %s, want no step-up refusal", r.code, r.raw)
		}
	})
}

// authViewCounter counts the store's read views, so a test can say how many
// reads a request costs.
type authViewCounter struct {
	store.Store
	views atomic.Int64
}

func (c *authViewCounter) AuthView(ctx context.Context, fn func(store.AuthScope) error) error {
	c.views.Add(1)
	return c.Store.AuthView(ctx, fn)
}

// TestDefaultStepUpAddsNoStoreReadToOrdinaryRequests: while no policy is saved,
// an administrator who holds a passkey usable here makes no more store reads on
// twenty whoami requests than once a policy is saved, the path with no default
// at all. Measured at 170269dfc: 41 reads against 21, one per request from the
// passkey lookup (review of).
func TestDefaultStepUpAddsNoStoreReadToOrdinaryRequests(t *testing.T) {
	var counter *authViewCounter
	var authr *auth.Authenticator
	h := newHarnessOpts(t, func(o *api.Options) {
		pinScopeRP(o)
		counter = &authViewCounter{Store: o.Store}
		o.Store = counter
		authr = auth.NewAuthenticator(counter, nil)
		o.Authenticator = authr
	})
	marta := h.adminLogin()
	h.givePasskey(h.principalOf(marta).UserID, "bWFydGEtY291bnQ", scopeRPID)

	reads := func() int64 {
		t.Helper()
		before := counter.views.Load()
		for range 20 {
			if r := h.do("GET", "/v1/auth/whoami", marta, nil, nil); r.code != http.StatusOK {
				t.Fatalf("whoami = %d %s", r.code, r.raw)
			}
		}
		return counter.views.Load() - before
	}
	reads() // warm the policy cache the same way for both measurements
	byDefault := reads()

	h.requireStepUp(auth.StepUpNone)
	authr.ReloadStepUp()
	reads()
	saved := reads()

	t.Logf("store reads for 20 whoami: %d with no policy saved, %d with a saved policy", byDefault, saved)
	if byDefault > saved {
		t.Fatalf("20 whoami with no policy saved made %d store reads, more than the %d with a saved policy", byDefault, saved)
	}
}

// TestDefaultStepUpForgetsADeletedPasskey: the per-account answer is cached
// (stepUpCacheTTL), and deleting a passkey drops it at once: the next role change
// no longer asks for the deleted passkey, with no wait for the cache to expire.
func TestDefaultStepUpForgetsADeletedPasskey(t *testing.T) {
	onEachEngine(t, pinScopeRP, func(t *testing.T, h *harness) {
		marta := h.adminLogin()
		tenant := h.createOrg(marta, "cache-delete")
		ivan, _ := h.guardMember(marta, tenant, "ivan@cache-delete.example", auth.RoleEditor)
		// Stored before any request reads Marta's passkeys, so nothing stale is cached.
		here := h.givePasskey(h.principalOf(marta).UserID, "bWFydGEtY2FjaGU", scopeRPID)
		setRole := func(role string) resp {
			return h.do("POST", "/v1/memberships", marta, map[string]any{
				"user_id": ivan.String(), "tenant": tenant.String(), "role": role,
			}, nil)
		}
		if r := setRole(auth.RoleAdmin); r.code != http.StatusForbidden || errorCode(r) != "step_up_required" {
			t.Fatalf("role change with a passkey that works here = %d %s, want 403 step_up_required", r.code, r.raw)
		}
		// Deleting a passkey usable here asks for it, so Marta steps up
		// first, and a fresh sign-in shows what the next session is asked.
		h.elevate(marta)
		if r := h.do("DELETE", "/v1/auth/webauthn/credentials/"+here.String(), marta, nil, nil); r.code != http.StatusNoContent {
			t.Fatalf("delete the passkey = %d %s, want 204", r.code, r.raw)
		}
		marta = h.login("root@x.io", "supersecret1")
		if r := setRole(auth.RoleAdmin); r.code != http.StatusCreated {
			t.Fatalf("role change right after deleting the passkey = %d %s, want 201", r.code, r.raw)
		}
	})
}

// TestDefaultStepUpIgnoresAForwardedHostFromAnUntrustedClient: the address the
// unsaved default reasons about is the request's own unless a configured trusted
// proxy (--login-trusted-proxies, none by default) forwarded it. Measured on main
// at f183dd022: with X-Forwarded-Host naming another address, the role change of
// an administrator holding a passkey usable here answered 201.
func TestDefaultStepUpIgnoresAForwardedHostFromAnUntrustedClient(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		marta := h.adminLogin()
		tenant := h.createOrg(marta, "forwarded")
		ivan, _ := h.guardMember(marta, tenant, "ivan@forwarded.example", auth.RoleEditor)
		h.givePasskey(h.principalOf(marta).UserID, "bWFydGEtZm9yd2FyZA", testRPID)
		setRole := func(hdr map[string]string) resp {
			return h.do("POST", "/v1/memberships", marta, map[string]any{
				"user_id": ivan.String(), "tenant": tenant.String(), "role": auth.RoleAdmin,
			}, hdr)
		}
		for _, host := range []string{"other.example.org", "10.0.0.5:8443"} {
			hdr := map[string]string{"X-Forwarded-Host": host, "X-Forwarded-Proto": "https", "Forwarded": "host=" + host}
			if r := setRole(hdr); r.code != http.StatusForbidden || errorCode(r) != "step_up_required" {
				t.Errorf("role change with X-Forwarded-Host %s from a client that is not a proxy = %d %s, want 403 step_up_required", host, r.code, r.raw)
			}
			if r := h.do("GET", "/v1/auth/step-up-policy", marta, nil, hdr); r.body["default_asks"] != auth.StepUpPasskey {
				t.Errorf("step-up policy with X-Forwarded-Host %s from a client that is not a proxy = %d %s, want default_asks passkey", host, r.code, r.raw)
			}
		}

		// From a configured proxy the forwarded address is the one reasoned about:
		// Marta holds no passkey proven at other.example.org.
		h.trustProxies("10.0.0.0/8")
		if r := setRole(map[string]string{"X-Forwarded-Host": "other.example.org", "X-Forwarded-Proto": "https"}); r.code != http.StatusCreated {
			t.Errorf("role change with X-Forwarded-Host from a trusted proxy = %d %s, want 201", r.code, r.raw)
		}
	})
}

// TestDefaultStepUpAsksAPasskeyHolderToAddOrDeleteAPasskey: while no policy is
// saved, an administrator who holds a passkey usable here is asked for it before
// adding or deleting a passkey, so a session at sign-in strength cannot remove
// the default for itself (, owner's decision (b)). Measured on main at
// f183dd022: register options answered 200 and the delete 204 at AAL1.
func TestDefaultStepUpAsksAPasskeyHolderToAddOrDeleteAPasskey(t *testing.T) {
	defer auth.SetStepUpCacheTTLForTest(0)()
	onEachEngine(t, pinScopeRP, func(t *testing.T, h *harness) {
		marta := h.adminLogin()
		here := h.givePasskey(h.principalOf(marta).UserID, "bWFydGEtYWRkLWRlbA", scopeRPID)

		if r := h.do("POST", "/v1/auth/webauthn/register/options", marta, nil, nil); r.code != http.StatusForbidden || errorCode(r) != "step_up_required" {
			t.Errorf("begin registering a second passkey at sign-in strength = %d %s, want 403 step_up_required", r.code, r.raw)
		}
		if r := h.do("DELETE", "/v1/auth/webauthn/credentials/"+here.String(), marta, nil, nil); r.code != http.StatusForbidden || errorCode(r) != "step_up_required" {
			t.Errorf("delete the passkey usable here at sign-in strength = %d %s, want 403 step_up_required", r.code, r.raw)
		}

		h.elevate(marta)
		if r := h.do("POST", "/v1/auth/webauthn/register/options", marta, nil, nil); r.code != http.StatusOK {
			t.Errorf("begin registering a second passkey after the step-up = %d %s, want 200", r.code, r.raw)
		}
		if r := h.do("DELETE", "/v1/auth/webauthn/credentials/"+here.String(), marta, nil, nil); r.code != http.StatusNoContent {
			t.Errorf("delete the passkey after the step-up = %d %s, want 204", r.code, r.raw)
		}
	})
}

// TestDefaultStepUpForgetsRecoveredPasskeys: the host's recovery of an account's
// passkeys (olivares admin recover) drops the cached answer at once in the
// engine that ran it.
func TestDefaultStepUpForgetsRecoveredPasskeys(t *testing.T) {
	onEachEngine(t, pinScopeRP, func(t *testing.T, h *harness) {
		ctx := context.Background()
		marta := h.adminLogin()
		tenant := h.createOrg(marta, "cache-recover")
		ivan, _ := h.guardMember(marta, tenant, "ivan@cache-recover.example", auth.RoleEditor)
		martaID := h.principalOf(marta).UserID
		h.givePasskey(martaID, "bWFydGEtcmVjb3Zlcg", scopeRPID)
		setRole := func(tok, role string) resp {
			return h.do("POST", "/v1/memberships", tok, map[string]any{
				"user_id": ivan.String(), "tenant": tenant.String(), "role": role,
			}, nil)
		}
		if r := setRole(marta, auth.RoleAdmin); r.code != http.StatusForbidden || errorCode(r) != "step_up_required" {
			t.Fatalf("role change with a passkey that works here = %d %s, want 403 step_up_required", r.code, r.raw)
		}
		op, err := auth.NewLocalOperator(auth.LocalOperator{Subject: "ops-oncall", Via: "cli:admin-recover", Reason: "lost passkey"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.authr.RecoverPasskeys(ctx, op, martaID); err != nil {
			t.Fatalf("recover: %v", err)
		}
		again := h.login("root@x.io", "supersecret1")
		if r := setRole(again, auth.RoleAdmin); r.code != http.StatusCreated {
			t.Fatalf("role change right after the host recovered the passkeys = %d %s, want 201", r.code, r.raw)
		}
	})
}
