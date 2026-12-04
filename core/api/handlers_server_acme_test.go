// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// fakeACME is the engine's control as a test double: it keeps what it was given.
type fakeACME struct {
	settings *secure.ACMESettings
	token    string
	disabled bool
}

func (f *fakeACME) control() *api.ServerACMEControl {
	return &api.ServerACMEControl{
		Status: func(context.Context) (api.ServerACME, error) {
			if f.settings == nil {
				return api.ServerACME{}, nil
			}
			return api.ServerACME{Enabled: true, Directory: f.settings.Directory, Email: f.settings.Email, Provider: f.settings.Provider, TokenStored: f.token != ""}, nil
		},
		Save: func(_ context.Context, _ auth.Principal, s secure.ACMESettings, token string) error {
			if token == "" && f.token == "" {
				return api.ErrACMETokenRequired
			}
			if token != "" {
				f.token = token
			}
			f.settings = &s
			return nil
		},
		Disable: func(context.Context, auth.Principal) error {
			f.settings, f.token, f.disabled = nil, "", true
			return nil
		},
	}
}

// Settings › Server address › Certificate › ACME over REST: an administrator past the configured
// step-up saves the settings and the DNS provider's token, which never comes back; a settings
// error is answered with what to fix; anyone else is refused; both changes are audited.
func TestServerACMESettingsNeedAnAdministratorPastTheStepUpAndKeepTheTokenSealed(t *testing.T) {
	h, _, _ := certHarness(t, certHost, false)
	acme := &fakeACME{}
	h.srv.SetServerACME(acme.control())
	root := h.adminLogin()
	const token = "dns-provider-token-0123456789"
	body := map[string]any{"email": "it@corp.example", "provider": "cloudflare", "token": token}

	if r := h.do("GET", "/v1/server/acme", root, nil, nil); r.code != http.StatusOK || r.body["enabled"] != false ||
		r.body["directory"] != secure.LetsEncryptDirectory || !strings.Contains(r.raw, `"cloudflare"`) || r.body["address"] != certHost {
		t.Fatalf("GET before = %d %s", r.code, r.raw)
	}
	if r := h.do("PUT", "/v1/server/acme", root, body, nil); r.code != http.StatusConflict || errorCodeOf(r) != "exposure_requires_step_up" {
		t.Errorf("PUT with no step-up policy = %d %s, want 409 exposure_requires_step_up", r.code, r.raw)
	}
	tenant := h.createOrg(root, "corp")
	owner := h.mkMember(root, "owner@corp.invalid", "owner-password", auth.RoleOwner, tenant)
	h.requireStepUp(auth.StepUpTOTP)
	for _, method := range []string{"PUT", "DELETE"} {
		if r := h.do(method, "/v1/server/acme", root, body, nil); r.code != http.StatusForbidden || errorCodeOf(r) != "step_up_required" {
			t.Errorf("%s at AAL1 = %d %s, want 403 step_up_required", method, r.code, r.raw)
		}
	}
	h.elevate(owner)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		if r := h.do(method, "/v1/server/acme", owner, body, tenantHdr(tenant)); r.code != http.StatusForbidden {
			t.Errorf("%s by an organization owner = %d %s, want 403", method, r.code, r.raw)
		}
	}
	if acme.settings != nil || acme.token != "" {
		t.Fatal("a refused caller saved ACME settings")
	}

	h.elevate(root)
	for _, bad := range []map[string]any{
		{"email": "it@corp.example", "provider": "nowhere-dns", "token": token},
		{"email": "not an address", "provider": "cloudflare", "token": token},
		{"email": "it@corp.example", "provider": "cloudflare", "token": token, "directory": "http://acme.corp.example/dir"},
	} {
		if r := h.do("PUT", "/v1/server/acme", root, bad, nil); r.code != http.StatusBadRequest {
			t.Errorf("PUT %v = %d %s, want 400", bad, r.code, r.raw)
		}
	}
	if r := h.do("PUT", "/v1/server/acme", root, map[string]any{"email": "it@corp.example", "provider": "cloudflare"}, nil); r.code != http.StatusBadRequest {
		t.Errorf("PUT with no token and none stored = %d %s, want 400", r.code, r.raw)
	}
	r := h.do("PUT", "/v1/server/acme", root, body, nil)
	if r.code != http.StatusAccepted || r.body["enabled"] != true || r.body["token_stored"] != true || r.body["provider"] != "cloudflare" {
		t.Fatalf("PUT = %d %s, want 202 with the settings saved", r.code, r.raw)
	}
	if acme.token != token || acme.settings.Email != "it@corp.example" {
		t.Fatalf("the control was given %+v and a token of %d bytes", acme.settings, len(acme.token))
	}
	// An empty token keeps the stored one.
	if r := h.do("PUT", "/v1/server/acme", root, map[string]any{"email": "ops@corp.example", "provider": "cloudflare"}, nil); r.code != http.StatusAccepted || acme.token != token {
		t.Errorf("PUT keeping the token = %d %s", r.code, r.raw)
	}
	audit := h.do("GET", "/v1/audit/system?limit=200", root, nil, nil)
	for _, path := range []string{"/v1/server/acme", "/v1/server/certificate"} {
		if got := h.do("GET", path, root, nil, nil); strings.Contains(got.raw, token) {
			t.Errorf("GET %s carries the DNS provider's token", path)
		}
	}
	if strings.Contains(audit.raw, token) {
		t.Error("the system ledger carries the DNS provider's token")
	}
	back := h.do("DELETE", "/v1/server/acme", root, nil, nil)
	if back.code != http.StatusOK || back.body["enabled"] != false || !acme.disabled {
		t.Fatalf("DELETE = %d %s, want ACME off", back.code, back.raw)
	}
	audit = h.do("GET", "/v1/audit/system?limit=200", root, nil, nil)
	for _, action := range []string{"server.acme.save.requested", "server.acme.saved", "server.acme.removed"} {
		if !strings.Contains(audit.raw, action) {
			t.Errorf("the system ledger has no %s", action)
		}
	}
}

// A pair the deployment names (--tls-cert, --tls-key) is theirs: ACME is refused as an upload is.
func TestADeploymentPairIsNotRenewedByACME(t *testing.T) {
	h, _, _ := certHarness(t, certHost, true)
	h.srv.SetServerACME((&fakeACME{}).control())
	root := h.adminLogin()
	h.requireStepUp(auth.StepUpTOTP)
	h.elevate(root)
	if r := h.do("PUT", "/v1/server/acme", root, map[string]any{"email": "it@corp.example", "provider": "cloudflare", "token": "t"}, nil); r.code != http.StatusConflict || errorCodeOf(r) != "certificate_set_by_deployment" {
		t.Errorf("PUT on a deployment pair = %d %s, want 409 certificate_set_by_deployment", r.code, r.raw)
	}
}

func TestServerACMEAcceptsOnlyCompleteProviderFieldsAndNeverReturnsTheirValues(t *testing.T) {
	h, _, _ := certHarness(t, certHost, false)
	control := (&fakeACME{}).control()
	const canary = "example-private-provider-field"
	want := map[string]string{"GODADDY_API_KEY": "example-provider-id", "GODADDY_API_SECRET": canary}
	saves := 0
	control.SaveFields = func(_ context.Context, _ auth.Principal, s secure.ACMESettings, fields map[string]string) error {
		if s.Provider != "godaddy" || !maps.Equal(fields, want) {
			t.Fatal("the provider or its submitted fields changed")
		}
		saves++
		return nil
	}
	h.srv.SetServerACME(control)
	root := h.adminLogin()
	h.requireStepUp(auth.StepUpTOTP)
	h.elevate(root)
	const path = "/v1/server/acme"
	body := map[string]any{"email": "dns@example.test", "provider": "godaddy", "fields": map[string]string{"GODADDY_API_KEY": canary}}
	if r := h.do("PUT", path, root, body, nil); r.code != http.StatusBadRequest || !strings.Contains(r.raw, "GODADDY_API_SECRET") || strings.Contains(r.raw, canary) {
		t.Fatal("incomplete provider fields did not produce a safe, field-specific refusal")
	}
	body["fields"] = want
	if r := h.do("PUT", path, root, body, nil); r.code != http.StatusAccepted || strings.Contains(r.raw, canary) {
		t.Fatal("the complete provider fields were refused or exposed in the response")
	}
	if saves != 1 {
		t.Fatalf("got %d saves, want 1", saves)
	}
	for _, route := range []string{path, "/v1/audit/system?limit=200"} {
		r := h.do("GET", route, root, nil, nil)
		if r.code != http.StatusOK || strings.Contains(r.raw, canary) || strings.Contains(r.raw, want["GODADDY_API_KEY"]) {
			t.Errorf("unsafe or unsuccessful response from %s", route)
		}
	}
}

// Retiring the deployment-wide DNS token needs an administrator past the step-up. The nodes the
// store knows to read it are on the system ledger before the token is erased and in the answer;
// a second retirement finds nothing to retire.
func TestServerACMELegacyTokenRetirementListsItsNodesAndIsAudited(t *testing.T) {
	h, _, _ := certHarness(t, certHost, false)
	control := (&fakeACME{}).control()
	const node = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	legacy := &api.ACMELegacyToken{Name: secure.ACMETokenSecret, StoredAt: "2026-11-01T00:00:00Z",
		Nodes: []api.ACMELegacyNode{{Directory: node, Address: "b.corp.example", Since: "2026-11-02T00:00:00Z"}}, RetireCommand: api.ACMELegacyRetireCommand}
	status := control.Status
	control.Status = func(ctx context.Context) (api.ServerACME, error) {
		state, err := status(ctx)
		state.LegacyToken = legacy
		return state, err
	}
	// The system ledger's event for action names node in its stored details.
	ledgerNames := func(action, node string) bool {
		found := false
		if err := h.st.View(context.Background(), model.SystemTenantID, func(sc store.Scope) error {
			return sc.Audit().(store.CanonicalWalker).WalkCanonical(context.Background(), 1, func(e model.AuditEvent, meta string, _ []byte) error {
				if e.Action == action && strings.Contains(meta, node) {
					found = true
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		return found
	}
	root := h.adminLogin()
	retirements := 0
	control.RetireLegacy = func(context.Context, auth.Principal) (api.ACMELegacyToken, error) {
		if legacy == nil {
			return api.ACMELegacyToken{}, api.ErrACMELegacyTokenAbsent
		}
		if !ledgerNames("server.acme.legacy_token.retire.requested", node) {
			t.Error("the token was erased before its nodes were on the system ledger")
		}
		retirements++
		out := *legacy
		legacy = nil
		return out, nil
	}
	h.srv.SetServerACME(control)
	const path = "/v1/server/acme/legacy-token"
	if r := h.do("GET", "/v1/server/acme", root, nil, nil); r.code != http.StatusOK || !strings.Contains(r.raw, `"legacy_token"`) || !strings.Contains(r.raw, api.ACMELegacyRetireCommand) {
		t.Fatalf("GET does not name the deployment-wide token: %d %s", r.code, r.raw)
	}
	if r := h.do("DELETE", path, root, nil, nil); r.code != http.StatusConflict || errorCodeOf(r) != "exposure_requires_step_up" {
		t.Errorf("DELETE with no step-up policy = %d %s, want 409 exposure_requires_step_up", r.code, r.raw)
	}
	tenant := h.createOrg(root, "corp")
	owner := h.mkMember(root, "owner@corp.invalid", "owner-password", auth.RoleOwner, tenant)
	h.requireStepUp(auth.StepUpTOTP)
	if r := h.do("DELETE", path, root, nil, nil); r.code != http.StatusForbidden || errorCodeOf(r) != "step_up_required" {
		t.Errorf("DELETE at AAL1 = %d %s, want 403 step_up_required", r.code, r.raw)
	}
	h.elevate(owner)
	if r := h.do("DELETE", path, owner, nil, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Errorf("DELETE by an organization owner = %d %s, want 403", r.code, r.raw)
	}
	if retirements != 0 {
		t.Fatal("a refused caller retired the token")
	}
	h.elevate(root)
	r := h.do("DELETE", path, root, nil, nil)
	if r.code != http.StatusOK || retirements != 1 || !strings.Contains(r.raw, node) || !strings.Contains(r.raw, "b.corp.example") {
		t.Fatalf("DELETE = %d %s, want 200 listing the node", r.code, r.raw)
	}
	if !ledgerNames("server.acme.legacy_token.retired", node) {
		t.Error("the system ledger has no server.acme.legacy_token.retired naming the node")
	}
	if r := h.do("DELETE", path, root, nil, nil); r.code != http.StatusNotFound || errorCodeOf(r) != "acme_legacy_token_absent" || retirements != 1 {
		t.Errorf("a second DELETE = %d %s, want 404 acme_legacy_token_absent", r.code, r.raw)
	}
}
