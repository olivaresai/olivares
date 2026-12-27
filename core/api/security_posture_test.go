// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/core/store"
)

// headSeq is the ledger head as GET /v1/audit/recent reads it (that read is not recorded).
func headSeq(t *testing.T, h *harness, token string, hdr map[string]string) float64 {
	t.Helper()
	r := h.do("GET", "/v1/audit/recent", token, nil, hdr)
	if r.code != http.StatusOK {
		t.Fatalf("audit/recent = %d %s", r.code, r.raw)
	}
	head, _ := r.body["head_seq"].(float64)
	return head
}

// posture reads GET /v1/security/posture and wants a 200.
func posture(t *testing.T, h *harness, token string, hdr map[string]string) map[string]any {
	t.Helper()
	r := h.do("GET", "/v1/security/posture", token, nil, hdr)
	if r.code != http.StatusOK {
		t.Fatalf("posture = %d %s", r.code, r.raw)
	}
	return r.body
}

// roleToken creates a person with this role in the tenant and signs them in.
func roleToken(t *testing.T, h *harness, admin, email, role string, tenant model.TenantID) string {
	t.Helper()
	r := h.do("POST", "/v1/users", admin, map[string]any{"email": email, "password": "rolepass12", "tenant": tenant.String(), "role": role}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("create %s = %d %s", email, r.code, r.raw)
	}
	lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "rolepass12"}, nil)
	if lr.code != http.StatusOK {
		t.Fatalf("login %s = %d %s", email, lr.code, lr.raw)
	}
	return lr.body["token"].(string)
}

// TestSecurityPostureOnAFreshInstall is the Security area's row 1: a fresh install shows
// its real posture, confinement, sign-in and audit state, from one read that changes
// nothing and is permission-checked.
func TestSecurityPostureOnAFreshInstall(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)

	// Confinement the composition root did not wire is said to be unknown, never guessed.
	if body := posture(t, h, admin, hdr); body["confinement"] != nil {
		t.Errorf("confinement without a wired runner = %v, want null", body["confinement"])
	}

	h.srv.SetConfinement(func() api.Confinement {
		return api.Confinement{Isolations: []string{"native", "container"}, FolderRequired: true}
	})
	h.srv.SetConfinementProbe(func() confine.State { return confine.State{Mode: confine.ModeLandlock, ABI: 4} })
	before := headSeq(t, h, admin, hdr)
	body := posture(t, h, admin, hdr)
	if after := headSeq(t, h, admin, hdr); after != before {
		t.Errorf("reading the posture moved the ledger head from %v to %v: a read must change nothing", before, after)
	}

	conf, _ := body["confinement"].(map[string]any)
	if conf["default"] != "native" {
		t.Errorf("confinement.default = %v, want native", conf["default"])
	}
	avail, _ := conf["available"].([]any)
	if len(avail) != 2 || avail[0] != "native" || avail[1] != "container" {
		t.Errorf("confinement.available = %v, want [native container]", conf["available"])
	}
	folder, _ := conf["folder"].(map[string]any)
	if folder["mode"] != "landlock" || folder["abi"] != float64(4) {
		t.Errorf("confinement.folder on a Landlock node = %v, want landlock ABI 4", conf["folder"])
	}
	if conf["launches_refused"] != false {
		t.Errorf("launches_refused on a Landlock node = %v, want false", conf["launches_refused"])
	}
	// The ceilings the engine has not checked yet are said to be unknown, never applied.
	if ceilings, _ := conf["ceilings"].(map[string]any); ceilings["state"] != "unknown" || ceilings["reason"] != "" {
		t.Errorf("confinement.ceilings before any check = %v, want unknown", conf["ceilings"])
	}

	signIn, ok := body["sign_in"].(map[string]any)
	if !ok {
		t.Fatalf("no sign_in object: %v", body)
	}
	if signIn["sso_configured"] != false || signIn["sso_required"] != false || signIn["sso_required_saved"] != false {
		t.Errorf("fresh install sign_in SSO = %v, want not configured, not required, nothing saved", signIn)
	}
	if _, present := signIn["sso_available"]; present {
		t.Errorf("sign_in.sso_available is published; it was a constant true and must not enter the contract")
	}
	if signIn["admin_step_up"] != "none" || signIn["admin_step_up_default"] != true || signIn["admin_step_up_asks"] != "none" {
		t.Errorf("fresh install step-up = %v, want none by default, asking nothing of an administrator without a passkey", signIn)
	}

	ledger, ok := body["audit"].(map[string]any)
	if !ok {
		t.Fatalf("no audit object: %v", body)
	}
	// Creating the organization wrote the first links; nothing is attested yet, which is
	// pending, not failed.
	if ledger["chain_ok"] != true || ledger["checked"].(float64) < 1 {
		t.Errorf("fresh ledger chain = %v, want an intact chain of at least one link", ledger)
	}
	if ledger["checkpoint_status"] != "pending" || ledger["ok"] != true {
		t.Errorf("fresh ledger = %v, want ok with checkpoints pending (pending is not a failure)", ledger)
	}

	// No principal, no posture.
	if r := h.do("GET", "/v1/security/posture", "", nil, hdr); r.code != http.StatusUnauthorized {
		t.Errorf("unauthenticated posture = %d, want 401", r.code)
	}
}

// TestSecurityPostureConfinementWithoutLandlock: on a node without Landlock, a session
// that must be confined to its folder cannot start, and the posture says so with the
// engine's own reason.
func TestSecurityPostureConfinementWithoutLandlock(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	hdr := tenantHdr(h.createOrg(admin, "acme"))
	h.srv.SetConfinement(func() api.Confinement {
		return api.Confinement{Isolations: []string{"native"}, FolderRequired: true}
	})
	const reason = "this Linux kernel has no Landlock (needs 5.13 or later)"
	h.srv.SetConfinementProbe(func() confine.State { return confine.State{Mode: confine.ModeNone, Reason: reason} })
	conf, _ := posture(t, h, admin, hdr)["confinement"].(map[string]any)
	folder, _ := conf["folder"].(map[string]any)
	if folder["mode"] != "none" || folder["reason"] != reason {
		t.Errorf("confinement.folder without Landlock = %v, want none with the probe's reason", conf["folder"])
	}
	if conf["launches_refused"] != true {
		t.Errorf("launches_refused without Landlock = %v, want true: every native launch is refused there", conf["launches_refused"])
	}
}

// TestSecurityPostureSessionCeilings: a node whose sessions run without their memory and
// task ceilings says so, with the engine's reason.
func TestSecurityPostureSessionCeilings(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	hdr := tenantHdr(h.createOrg(admin, "acme"))
	const reason = "the engine's user has no user manager (no runtime directory)"
	h.srv.SetConfinement(func() api.Confinement {
		return api.Confinement{Isolations: []string{"native"}, CeilingsState: "missing", CeilingsReason: reason}
	})
	conf, _ := posture(t, h, admin, hdr)["confinement"].(map[string]any)
	if ceilings, _ := conf["ceilings"].(map[string]any); ceilings["state"] != "missing" || ceilings["reason"] != reason {
		t.Errorf("confinement.ceilings where sessions run without them = %v, want missing with the engine's reason", conf["ceilings"])
	}
}

// TestSecurityPostureHostChecks: what the engine found about the read-only mounts of a session and
// about its private view of processes, with the setting that allows each where the host refused it,
// and "unknown" where the engine has not checked.
func TestSecurityPostureHostChecks(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	hdr := tenantHdr(h.createOrg(admin, "acme"))
	const reason, remedy = "make the mount namespace private: permission denied", "load the profile and start the container with it"
	for _, c := range []struct{ state, reason, remedy, want string }{{"refused", reason, remedy, "refused"}, {"given", "", "", "given"}, {"", "", "", "unknown"}} {
		for field, found := range map[string]api.Confinement{
			"mounts":       {MountsState: c.state, MountsReason: c.reason, MountsRemedy: c.remedy},
			"process_view": {ProcessViewState: c.state, ProcessViewReason: c.reason, ProcessViewRemedy: c.remedy},
		} {
			h.srv.SetConfinement(func() api.Confinement { return found })
			conf, _ := posture(t, h, admin, hdr)["confinement"].(map[string]any)
			if got, _ := conf[field].(map[string]any); got["state"] != c.want || got["reason"] != c.reason || got["remedy"] != c.remedy {
				t.Errorf("confinement.%s after %q = %v, want %s with the engine's reason and remedy", field, c.state, conf[field], c.want)
			}
		}
	}
}

// TestSecurityPostureWhoMayReadIt: the read asks the ledger's own permission, admin tier;
// a viewer and an editor are refused, and an administrator of another organization reads
// that organization's ledger, never this one's.
func TestSecurityPostureWhoMayReadIt(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.adminLogin()
		acme := h.createOrg(admin, "acme")
		globex := h.createOrg(admin, "globex")
		acmeAdmin := roleToken(t, h, admin, "admin@acme.io", auth.RoleAdmin, acme)
		globexAdmin := roleToken(t, h, admin, "admin@globex.io", auth.RoleAdmin, globex)
		viewer := roleToken(t, h, admin, "viewer@acme.io", auth.RoleViewer, acme)
		editor := roleToken(t, h, admin, "editor@acme.io", auth.RoleEditor, acme)
		for _, tc := range []struct {
			who    string
			token  string
			tenant model.TenantID
		}{
			{"viewer", viewer, acme}, {"editor", editor, acme},
			{"Acme admin reading Globex", acmeAdmin, globex},
			{"Globex admin reading Acme", globexAdmin, acme},
		} {
			if r := h.do("GET", "/v1/security/posture", tc.token, nil, tenantHdr(tc.tenant)); r.code != http.StatusForbidden {
				t.Fatalf("%s posture = %d %s, want 403", tc.who, r.code, r.raw)
			}
		}

		// Measure both starting chains independently of the posture handler.
		acmeHead := headSeq(t, h, acmeAdmin, tenantHdr(acme))
		globexHead := headSeq(t, h, globexAdmin, tenantHdr(globex))
		if acmeHead < 1 || globexHead < 1 {
			t.Fatalf("starting ledger heads: acme %v, globex %v", acmeHead, globexHead)
		}
		check := func(token string, tenant model.TenantID, want float64) {
			t.Helper()
			body := posture(t, h, token, tenantHdr(tenant))
			if got := body["audit"].(map[string]any)["checked"]; got != want {
				t.Fatalf("tenant %s posture checked %v records, want %v", tenant, got, want)
			}
		}
		appendAudit := func(tenant model.TenantID, count int) {
			t.Helper()
			ctx := t.Context()
			if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
				for range count {
					if _, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: "fixture", ActorKind: model.ActorSystem, Action: "posture.test"}); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		appendAudit(acme, 3)
		check(acmeAdmin, acme, acmeHead+3)
		check(globexAdmin, globex, globexHead)
		appendAudit(globex, 1)
		check(acmeAdmin, acme, acmeHead+3)
		check(globexAdmin, globex, globexHead+1)
	})
}

// A fresh Community installation refuses to configure required SSO. When a
// stored configuration exists, its saved intent and actual enforcement are distinct.
func TestSecurityPostureRequireSSOOnCommunity(t *testing.T) {
	// The engine is built with the route gate its build installs (cmd/olivares boot.go): none
	// in the Community build, the license's in the licensed one, here with no license.
	h := newHarnessOpts(t, func(o *api.Options) {
		o.FederationService = auth.NewFederationService(o.Store, fakeSealer{}, fakeBuilder, auth.NoFederation{}, nil)
		o.EditionRouteGate = unlicensedRouteGate()
	})
	admin := h.adminLogin()
	h.elevate(admin)
	hdr := tenantHdr(h.createOrg(admin, "acme"))
	if h.srv.RunningEdition() != license.EditionCommunity || h.authr.EnforcesLogin() {
		t.Fatal("expected Community with no login enforcement")
	}
	r := h.do("PUT", "/v1/console/sso", admin, map[string]any{
		"protocol": "oidc", "enabled": true,
		"oidc_issuer": "https://idp.example", "oidc_client_id": "cid", "oidc_client_secret": "test-client-secret",
		"require_sso": true,
	}, nil)
	refused, _ := r.body["error"].(map[string]any)
	if r.code != http.StatusForbidden || refused["code"] != "edition_required" || refused["edition"] != license.EditionBusiness || refused["capability"] != "sso" {
		t.Fatalf("Community SSO save = %d %s, want 403 edition_required naming Business and SSO", r.code, r.raw)
	}
	signIn := posture(t, h, admin, hdr)["sign_in"].(map[string]any)
	if signIn["sso_configured"] != false || signIn["sso_required_saved"] != false || signIn["sso_required"] != false {
		t.Fatalf("posture after refused save = %v, want no provider, saved requirement or enforcement", signIn)
	}

	for _, enabled := range []bool{false, true} {
		config := oidcSSOConfig()
		config.Enabled, config.RequireSSO = enabled, true
		storeSSOConfig(t, h, config)
		signIn = posture(t, h, admin, hdr)["sign_in"].(map[string]any)
		if signIn["sso_configured"] != true || signIn["sso_required_saved"] != true || signIn["sso_required"] != false {
			t.Fatalf("Community posture for a saved requirement (provider enabled %t) = %v, want configured and saved, without enforcement", enabled, signIn)
		}
	}
}

// TestSecurityPostureDefaultStepUpOfAPasskeyHolder: with no policy saved, an
// administrator who holds a passkey usable here is asked for it on administrative
// changes (the J2 default), and the posture says so.
func TestSecurityPostureDefaultStepUpOfAPasskeyHolder(t *testing.T) {
	defer auth.SetStepUpCacheTTLForTest(0)()
	onEachEngine(t, pinScopeRP, func(t *testing.T, h *harness) {
		marta := h.adminLogin()
		hdr := tenantHdr(h.createOrg(marta, "roles"))
		ctx := context.Background()
		martaID := h.principalOf(marta).UserID
		if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := as.WebAuthnCredentials().Create(ctx, model.WebAuthnCredential{
				UserID: martaID, CredentialID: "bWFydGEta2V5", Credential: []byte(`{}`), RPID: scopeRPID,
			})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		signIn := posture(t, h, marta, hdr)["sign_in"].(map[string]any)
		if signIn["admin_step_up"] != "none" || signIn["admin_step_up_default"] != true || signIn["admin_step_up_asks"] != "passkey" {
			t.Errorf("default step-up of a passkey holder = %v, want none saved, default, asking a passkey", signIn)
		}
	})
}
