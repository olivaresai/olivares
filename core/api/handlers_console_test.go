// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// --- test doubles for the managed SSO config --------------------------

// fakeSealer is a reversible, scope-bound sealer for tests (NOT secure — it only
// exercises the seal/open round trip and the scope binding).
type fakeSealer struct{}

func (fakeSealer) Seal(_ context.Context, scope model.TenantID, pt []byte) (string, error) {
	return "sealed:" + scope.String() + ":" + base64.StdEncoding.EncodeToString(pt), nil
}

func (fakeSealer) Open(_ context.Context, scope model.TenantID, sealed string) ([]byte, error) {
	rest, ok := strings.CutPrefix(sealed, "sealed:"+scope.String()+":")
	if !ok {
		return nil, errors.New("fakeSealer: wrong scope")
	}
	return base64.StdEncoding.DecodeString(rest)
}

// fakeBuilder asserts the opened secret flows through to the build (an oidc build
// with no client secret is an error), then returns a stub provider (the *fakeFed
// from handlers_federation_test.go).
func fakeBuilder(_ context.Context, p auth.FederationParams) (auth.Federation, error) {
	if p.Protocol == auth.ProtocolOIDC && p.OIDCClientSecret == "" {
		return nil, errors.New("fakeBuilder: oidc build without client secret")
	}
	return &fakeFed{proto: p.Protocol}, nil
}

// newConsoleHarnessFallback wires a server WITH the managed SSO config service
// (sealer + builder) and a chosen no-config fallback provider (the env-configured
// provider in production).
func newConsoleHarnessFallback(t *testing.T, fallback auth.Federation) *harness {
	return newHarnessOpts(t, func(o *api.Options) {
		// nil MultiIDP = the open (single-IdP) build: the single-IdP cap is enforced.
		o.FederationService = auth.NewFederationService(o.Store, fakeSealer{}, fakeBuilder, fallback, nil)
	})
}

// newConsoleHarness wires a server WITH the managed SSO config service over a
// NoFederation fallback (no env SSO).
func newConsoleHarness(t *testing.T) *harness {
	return newConsoleHarnessFallback(t, auth.NoFederation{})
}

// --- Workspaces --------------------------------------------------------------

func TestWorkspaceCRUD(t *testing.T) {
	h := newHarness(t)
	h.requirePasskeyStepUp()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// Create requires AAL3 step-up: at AAL1 the privileged action is refused.
	r := h.do("POST", "/v1/workspaces", admin, map[string]any{"name": "Payments", "slug": "payments"}, tenantHdr(tenant))
	if r.code != http.StatusForbidden || r.body["error"].(map[string]any)["code"] != "step_up_required" {
		t.Fatalf("create at AAL1 = %d %s, want 403 step_up_required", r.code, r.raw)
	}

	h.elevate(admin)
	r = h.do("POST", "/v1/workspaces", admin, map[string]any{"name": "Payments", "slug": "payments"}, tenantHdr(tenant))
	if r.code != http.StatusCreated {
		t.Fatalf("create workspace = %d %s", r.code, r.raw)
	}
	wsID := r.body["id"].(string)
	if r.body["is_default"] != false || r.body["status"] != "active" {
		t.Fatalf("new workspace shape = %v", r.body)
	}

	// A reserved slug is rejected.
	if r := h.do("POST", "/v1/workspaces", admin, map[string]any{"name": "x", "slug": "default"}, tenantHdr(tenant)); r.code != http.StatusBadRequest {
		t.Fatalf("reserved slug = %d, want 400", r.code)
	}

	// List shows the default + the new one.
	r = h.do("GET", "/v1/workspaces", admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("list = %d %s", r.code, r.raw)
	}
	items := r.body["items"].([]any)
	var defaultID string
	for _, it := range items {
		m := it.(map[string]any)
		if m["is_default"] == true {
			defaultID = m["id"].(string)
		}
	}
	if defaultID == "" || len(items) != 2 {
		t.Fatalf("list = %d items, want 2 incl. default; %v", len(items), items)
	}

	// Rename + archive the non-default workspace.
	if r := h.do("PATCH", "/v1/workspaces/"+wsID, admin, map[string]any{"name": "Payments EU", "status": "inactive"}, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("patch = %d %s", r.code, r.raw)
	}
	// The default workspace cannot be archived.
	if r := h.do("PATCH", "/v1/workspaces/"+defaultID, admin, map[string]any{"status": "inactive"}, tenantHdr(tenant)); r.code != http.StatusBadRequest {
		t.Fatalf("archive default = %d, want 400", r.code)
	}
}

func TestWorkspaceCreateOwnerOnly(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// A tenant ADMIN (not owner) is denied workspace creation even with admin RBAC
	// and AAL3 — minting a workspace is owner-only.
	adminTok := h.mkMember(admin, "wsadmin@acme.io", "wsadminpass1", auth.RoleAdmin, tenant)
	h.elevate(adminTok)
	if r := h.do("POST", "/v1/workspaces", adminTok, map[string]any{"name": "x", "slug": "ws-x"}, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("admin (non-owner) create workspace = %d %s, want 403", r.code, r.raw)
	}

	// An OWNER can create one.
	ownerTok := h.mkMember(admin, "wsowner@acme.io", "wsownerpass1", auth.RoleOwner, tenant)
	h.elevate(ownerTok)
	if r := h.do("POST", "/v1/workspaces", ownerTok, map[string]any{"name": "ok", "slug": "ws-ok"}, tenantHdr(tenant)); r.code != http.StatusCreated {
		t.Fatalf("owner create workspace = %d %s, want 201", r.code, r.raw)
	}
}

// --- Agent-groups ------------------------------------------------------------

// --- Onboarding + invites ----------------------------------------------------

func TestOnboardPasswordMode(t *testing.T) {
	h := newHarness(t)
	h.requirePasskeyStepUp()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// At AAL1 the privileged onboarding action is refused.
	body := map[string]any{"email": "new@acme.io", "display_name": "New", "role": auth.RoleEditor, "mode": "password", "password": "newuserpass1"}
	if r := h.do("POST", "/v1/onboard", admin, body, tenantHdr(tenant)); r.code != http.StatusForbidden ||
		r.body["error"].(map[string]any)["code"] != "step_up_required" {
		t.Fatalf("onboard at AAL1 = %d %s, want 403 step_up_required", r.code, r.raw)
	}

	h.elevate(admin)
	r := h.do("POST", "/v1/onboard", admin, body, tenantHdr(tenant))
	if r.code != http.StatusCreated {
		t.Fatalf("onboard = %d %s", r.code, r.raw)
	}
	if r.body["created"] != true {
		t.Fatalf("expected created=true; %v", r.body)
	}
	if u := r.body["user"].(map[string]any); u["is_superadmin"] != false {
		t.Fatalf("onboarded user must never be superadmin; %v", u)
	}
	// The onboarded user can log in and is a member of the tenant.
	lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "new@acme.io", "password": "newuserpass1"}, nil)
	if lr.code != http.StatusOK {
		t.Fatalf("onboarded login = %d %s", lr.code, lr.raw)
	}
	person := lr.body["token"].(string)
	// The administrator typed the password: the person chooses their own first.
	if c := h.do("POST", "/v1/account/password", person, map[string]any{"current_password": "newuserpass1", "new_password": "newuserpass2"}, nil); c.code != http.StatusNoContent {
		t.Fatalf("change the typed password = %d %s", c.code, c.raw)
	}
	if g := h.do("GET", "/v1/agents", person, nil, tenantHdr(tenant)); g.code != http.StatusOK {
		t.Fatalf("onboarded user acting in tenant = %d, want 200 (editor member)", g.code)
	}
}

// TestOnboardInviteModeMailsTheTokenOnly: an invitation's redemption token
// reaches only the invitation mailer, which builds the link itself; the
// onboarding response carries the invitation's id, expiry and delivery state,
// never the token or a link, whatever host the request names.
func TestOnboardInviteModeMailsTheTokenOnly(t *testing.T) {
	mail := &capturingInviteSender{}
	h := newHarnessOpts(t, func(o *api.Options) { o.InviteSender = mail })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	h.elevate(admin)

	r := h.do("POST", "/v1/onboard", admin,
		map[string]any{"email": "invitee@acme.io", "role": auth.RoleViewer, "mode": "invite"}, tenantHdr(tenant))
	if r.code != http.StatusCreated {
		t.Fatalf("invite onboard = %d %s", r.code, r.raw)
	}
	inv := r.body["invite"].(map[string]any)
	if _, ok := inv["token"]; ok {
		t.Fatalf("the invite response must not carry the token; %v", inv)
	}
	if _, ok := inv["accept_url"]; ok {
		t.Fatalf("the invite response must not carry the accept link; %v", inv)
	}
	if inv["delivery"] != "sent" {
		t.Fatalf("invite delivery = %v, want sent; %v", inv["delivery"], inv)
	}
	sent := mail.all()
	if len(sent) != 1 || sent[0].email != "invitee@acme.io" {
		t.Fatalf("mailed invitations = %+v, want one to the invitee", sent)
	}
	token := sent[0].token()
	if token == "" {
		t.Fatalf("the mailed invitation must carry the token; %+v", sent[0])
	}
	if strings.Contains(r.raw, token) {
		t.Fatalf("the invite response carries the token: %s", r.raw)
	}

	// It appears in the pending list (no token material).
	lr := h.do("GET", "/v1/invites", admin, nil, tenantHdr(tenant))
	if lr.code != http.StatusOK || len(lr.body["items"].([]any)) != 1 {
		t.Fatalf("pending invites = %d %s", lr.code, lr.raw)
	}
	if first := lr.body["items"].([]any)[0].(map[string]any); first["token"] != nil {
		t.Fatalf("pending invite must not expose token material; %v", first)
	}

	// Accept is unauthenticated and mints a session.
	ar := h.do("POST", "/v1/invites/accept", "", map[string]any{"token": token, "password": "inviteepass1"}, nil)
	if ar.code != http.StatusOK || ar.body["token"] == "" {
		t.Fatalf("accept = %d %s", ar.code, ar.raw)
	}
	// The invitee can now log in with the password they set.
	if lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "invitee@acme.io", "password": "inviteepass1"}, nil); lr.code != http.StatusOK {
		t.Fatalf("invitee login = %d %s", lr.code, lr.raw)
	}
	// The invite is single-use: a second accept fails.
	if ar := h.do("POST", "/v1/invites/accept", "", map[string]any{"token": token, "password": "inviteepass1"}, nil); ar.code != http.StatusBadRequest {
		t.Fatalf("second accept = %d, want 400 invite_invalid", ar.code)
	}
	// A garbage token is invalid (no oracle).
	if ar := h.do("POST", "/v1/invites/accept", "", map[string]any{"token": "olvi_bad_token", "password": "whatever12"}, nil); ar.code != http.StatusBadRequest {
		t.Fatalf("bad token accept = %d, want 400", ar.code)
	}
}

// TestServerInfoSaysWhenInvitationsCannotBeMailed: without an invitation mailer
// invite mode answers 409 invite_delivery_unavailable, and server-info says so
// up front, so the console offers only what the engine serves. With a
// mailer the field is absent.
func TestServerInfoSaysWhenInvitationsCannotBeMailed(t *testing.T) {
	h := newHarness(t)
	if r := h.do("GET", "/v1/server-info", "", nil, nil); r.code != http.StatusOK || r.body["invite_delivery_unavailable"] != true {
		t.Fatalf("server-info without a mailer = %d %v, want invite_delivery_unavailable true", r.code, r.body)
	}
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	h.elevate(admin)
	r := h.do("POST", "/v1/onboard", admin,
		map[string]any{"email": "invitee@acme.io", "role": auth.RoleViewer, "mode": "invite"}, tenantHdr(tenant))
	if r.code != http.StatusConflict || errorCode(r) != "invite_delivery_unavailable" {
		t.Fatalf("invite onboard without a mailer = %d %s, want 409 invite_delivery_unavailable", r.code, r.raw)
	}

	withMail := newHarnessOpts(t, func(o *api.Options) { o.InviteSender = &capturingInviteSender{} })
	if r := withMail.do("GET", "/v1/server-info", "", nil, nil); r.code != http.StatusOK {
		t.Fatalf("server-info with a mailer = %d %s", r.code, r.raw)
	} else if _, ok := r.body["invite_delivery_unavailable"]; ok {
		t.Fatalf("server-info with a mailer carries invite_delivery_unavailable: %v", r.body)
	}
}

func TestOnboardCeilingAndAuthority(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// A tenant ADMIN (rank 3) onboards within their ceiling but not above it.
	adminTok := h.mkMember(admin, "ta@acme.io", "tadminpass1", auth.RoleAdmin, tenant)
	h.elevate(adminTok)

	// Onboarding an OWNER (rank 4) exceeds the admin's ceiling -> 403 role_ceiling
	// (NOT step_up_required: AAL3 already satisfied; and NOT the generic
	// "forbidden", which would tell an admin they lack a permission they in fact
	// hold — the ceiling is about RANK, and the fix is a more senior human, not
	// a different grant).
	r := h.do("POST", "/v1/onboard", adminTok,
		map[string]any{"email": "wantowner@acme.io", "role": auth.RoleOwner, "mode": "password", "password": "ownerpass12"}, tenantHdr(tenant))
	if r.code != http.StatusForbidden || r.body["error"].(map[string]any)["code"] != "role_ceiling" {
		t.Fatalf("onboard above ceiling = %d %s, want 403 role_ceiling", r.code, r.raw)
	}

	// Onboarding an editor (rank 2) is within the ceiling.
	if r := h.do("POST", "/v1/onboard", adminTok,
		map[string]any{"email": "ed2@acme.io", "role": auth.RoleEditor, "mode": "password", "password": "editor2pass1"}, tenantHdr(tenant)); r.code != http.StatusCreated {
		t.Fatalf("onboard within ceiling = %d %s, want 201", r.code, r.raw)
	}

	// A plain EDITOR has no membership:write -> the onboard route is RBAC-denied.
	editorTok := h.mkMember(admin, "plain@acme.io", "plainpass123", auth.RoleEditor, tenant)
	h.elevate(editorTok)
	if r := h.do("POST", "/v1/onboard", editorTok,
		map[string]any{"email": "z@acme.io", "role": auth.RoleViewer, "mode": "password", "password": "zpassword12"}, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("editor onboard = %d, want 403 (no membership:write)", r.code)
	}
}

// Invitation links must obey the same ceiling as immediate account creation.
func TestInviteLinkCeilingAndAuthority(t *testing.T) {
	h := newHarness(t)
	root := h.adminLogin()
	tenant := h.createOrg(root, "invite-ceiling")
	admin := h.mkMember(root, "inviter@example.com", "inviter-password-42", auth.RoleAdmin, tenant)
	h.elevate(admin)
	for _, tc := range []struct {
		role   string
		status int
	}{
		{auth.RoleOwner, http.StatusForbidden},
		{auth.RoleEditor, http.StatusCreated},
	} {
		t.Run(tc.role, func(t *testing.T) {
			r := h.do("POST", "/v1/onboard", admin, map[string]any{
				"email": tc.role + "@example.com", "role": tc.role, "mode": "invite", "delivery": "link",
			}, tenantHdr(tenant))
			if r.code != tc.status {
				t.Fatalf("invite %s: status %d, want %d", tc.role, r.code, tc.status)
			}
			if tc.status == http.StatusForbidden && errorCode(r) != "role_ceiling" {
				t.Fatalf("invite above ceiling: code %s", errorCode(r))
			}
		})
	}
}

// --- Managed SSO config ------------------------------------------------------

func TestSSOConfigSuperadminOnly(t *testing.T) {
	h := newConsoleHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// A tenant admin (not superadmin) cannot read or write the GLOBAL SSO config.
	adminTok := h.mkMember(admin, "ta@acme.io", "tadminpass1", auth.RoleAdmin, tenant)
	if r := h.do("GET", "/v1/console/sso", adminTok, nil, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("tenant-admin get sso = %d, want 403 (superadmin-only global config)", r.code)
	}
	h.elevate(adminTok)
	if r := h.do("PUT", "/v1/console/sso", adminTok, map[string]any{"protocol": "oidc", "enabled": true,
		"oidc_issuer": "https://idp.example", "oidc_client_id": "c", "oidc_client_secret": "s"}, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("tenant-admin put sso = %d, want 403", r.code)
	}
}

// TestSSOConfigPerTenantSuperadminOnly proves D8: the per-tenant IdP CONFIG is
// superadmin-gated (a tenant:admin manages only its group→role mapping, elsewhere).
func TestSSOConfigPerTenantSuperadminOnly(t *testing.T) {
	h := newConsoleHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	adminTok := h.mkMember(admin, "ta@acme.io", "tadminpass1", auth.RoleAdmin, tenant)

	if r := h.do("GET", "/v1/console/sso/tenants/"+tenant.String(), adminTok, nil, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("tenant-admin get per-tenant sso = %d, want 403", r.code)
	}
	h.elevate(adminTok)
	if r := h.do("PUT", "/v1/console/sso/tenants/"+tenant.String(), adminTok, map[string]any{"protocol": "oidc", "enabled": true,
		"oidc_issuer": "https://x", "oidc_client_id": "c", "oidc_client_secret": "s"}, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("tenant-admin put per-tenant sso = %d, want 403", r.code)
	}
}

// TestSSOConfigPerTenantScopeValidation: a malformed tenant id is a 400, and the
// global scope must be reached via the base route (not disguised as per-tenant).
func TestSSOConfigPerTenantScopeValidation(t *testing.T) {
	h := newConsoleHarness(t)
	admin := h.adminLogin()

	if r := h.do("GET", "/v1/console/sso/tenants/not-a-uuid", admin, nil, nil); r.code != http.StatusBadRequest {
		t.Fatalf("malformed tenant = %d, want 400", r.code)
	}
	if r := h.do("GET", "/v1/console/sso/tenants/ffffffff-ffff-ffff-ffff-ffffffffffff", admin, nil, nil); r.code != http.StatusBadRequest {
		t.Fatalf("system tenant via per-tenant route = %d, want 400 (use global route)", r.code)
	}
}

func TestSSOConfigUnavailableWithoutService(t *testing.T) {
	// The default harness wires no FederationService: the config endpoints answer
	// 501 (managed SSO not available), never 500.
	h := newHarness(t)
	admin := h.adminLogin()
	h.elevate(admin)
	if r := h.do("GET", "/v1/console/sso", admin, nil, nil); r.code != http.StatusNotImplemented {
		t.Fatalf("get sso without service = %d, want 501", r.code)
	}
}

// TestMembershipCeilingExistingRole covers the review's MEDIUM finding: a
// lower-ranked admin must not be able to modify a member who already outranks it
// (the ceiling must also consider the target's CURRENT role).
func TestMembershipCeilingExistingRole(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// Create a user and make them an OWNER (via superadmin).
	cr := h.do("POST", "/v1/users", admin, map[string]any{"email": "boss@acme.io", "password": "bosspass1234", "tenant": tenant.String(), "role": auth.RoleOwner}, nil)
	if cr.code != http.StatusCreated {
		t.Fatalf("create user = %d %s", cr.code, cr.raw)
	}
	uid := cr.body["id"].(string)

	// A tenant ADMIN tries to demote the OWNER to editor → 403 (ceiling on the
	// target's current owner role).
	adminTok := h.mkMember(admin, "ta@acme.io", "tadminpass1", auth.RoleAdmin, tenant)
	if r := h.do("POST", "/v1/memberships", adminTok, map[string]any{"user_id": uid, "tenant": tenant.String(), "role": auth.RoleEditor}, nil); r.code != http.StatusForbidden {
		t.Fatalf("admin demoting owner = %d, want 403", r.code)
	}
}

// --- helpers -----------------------------------------------------------------

// mkMember creates a user, grants it role in tenant, logs it in, and returns the
// session token.
func (h *harness) mkMember(admin, email, pass, role string, tenant model.TenantID) string {
	h.t.Helper()
	cr := h.do("POST", "/v1/users", admin, map[string]any{"email": email, "password": pass, "tenant": tenant.String(), "role": role}, nil)
	if cr.code != http.StatusCreated {
		h.t.Fatalf("create user %s = %d %s", email, cr.code, cr.raw)
	}
	lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": pass}, nil)
	if lr.code != http.StatusOK {
		h.t.Fatalf("login %s = %d %s", email, lr.code, lr.raw)
	}
	return lr.body["token"].(string)
}

// --- Workspace-aware filtering and summary ----------------------------

func TestAgentListWorkspaceFilter(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// Create a workspace.
	h.elevate(admin)
	r := h.do("POST", "/v1/workspaces", admin, map[string]any{"name": "Payments", "slug": "payments"}, tenantHdr(tenant))
	if r.code != http.StatusCreated {
		t.Fatalf("create workspace = %d %s", r.code, r.raw)
	}
	wsID := r.body["id"].(string)

	// Create two agents: one in the workspace, one without (default workspace).
	a1 := h.do("POST", "/v1/agents", admin, map[string]any{"name": "agent-in-ws", "kind": "claude-code", "workspace_id": wsID}, tenantHdr(tenant))
	if a1.code != http.StatusCreated {
		t.Fatalf("create agent-in-ws = %d %s", a1.code, a1.raw)
	}
	a2 := h.do("POST", "/v1/agents", admin, map[string]any{"name": "agent-default", "kind": "claude-code"}, tenantHdr(tenant))
	if a2.code != http.StatusCreated {
		t.Fatalf("create agent-default = %d %s", a2.code, a2.raw)
	}

	// Unfiltered list returns both.
	r = h.do("GET", "/v1/agents", admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("list all = %d %s", r.code, r.raw)
	}
	allItems := r.body["items"].([]any)
	if len(allItems) != 2 {
		t.Fatalf("list all = %d agents, want 2", len(allItems))
	}

	// Filtered list returns only the workspace agent.
	r = h.do("GET", "/v1/agents?workspace_id="+wsID, admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("list filtered = %d %s", r.code, r.raw)
	}
	filtered := r.body["items"].([]any)
	if len(filtered) != 1 {
		t.Fatalf("list filtered = %d agents, want 1", len(filtered))
	}
	if filtered[0].(map[string]any)["name"] != "agent-in-ws" {
		t.Fatalf("filtered agent = %v, want agent-in-ws", filtered[0])
	}
}

func TestAgentGroupListWorkspaceFilter(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// Create a workspace and two groups: one scoped, one unscoped.
	h.elevate(admin)
	r := h.do("POST", "/v1/workspaces", admin, map[string]any{"name": "Eng", "slug": "eng"}, tenantHdr(tenant))
	if r.code != http.StatusCreated {
		t.Fatalf("create workspace = %d %s", r.code, r.raw)
	}
	wsID := r.body["id"].(string)

	// Creating an agent group is Business: the groups are stored as they would be.
	seedAgentGroup(t, h, tenant, "eng-bots", "eng-bots", wsID)
	seedAgentGroup(t, h, tenant, "global-bots", "global-bots", "")

	// Unfiltered list returns both.
	r = h.do("GET", "/v1/agent-groups", admin, nil, tenantHdr(tenant))
	if len(r.body["items"].([]any)) != 2 {
		t.Fatalf("list all = %d groups, want 2", len(r.body["items"].([]any)))
	}

	// Filtered list returns only the workspace group.
	r = h.do("GET", "/v1/agent-groups?workspace_id="+wsID, admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("filtered list = %d %s", r.code, r.raw)
	}
	filtered := r.body["items"].([]any)
	if len(filtered) != 1 || filtered[0].(map[string]any)["name"] != "eng-bots" {
		t.Fatalf("filtered = %v, want 1 eng-bots", filtered)
	}
}

func TestWorkspaceSummary(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// Create a workspace and populate it with an agent.
	h.elevate(admin)
	r := h.do("POST", "/v1/workspaces", admin, map[string]any{"name": "Sales", "slug": "sales"}, tenantHdr(tenant))
	if r.code != http.StatusCreated {
		t.Fatalf("create workspace = %d %s", r.code, r.raw)
	}
	wsID := r.body["id"].(string)

	h.do("POST", "/v1/agents", admin, map[string]any{"name": "sales-bot", "kind": "claude-code", "workspace_id": wsID}, tenantHdr(tenant))
	seedAgentGroup(t, h, tenant, "sales-group", "sales-group", wsID) // creating one is Business

	// Summary returns counts.
	r = h.do("GET", "/v1/workspaces/"+wsID+"/summary", admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("summary = %d %s", r.code, r.raw)
	}
	if r.body["name"] != "Sales" || r.body["slug"] != "sales" {
		t.Fatalf("summary name/slug = %v %v", r.body["name"], r.body["slug"])
	}
	// agent_count should be 1 (the agent we created in this workspace).
	if int(r.body["agent_count"].(float64)) != 1 {
		t.Fatalf("agent_count = %v, want 1", r.body["agent_count"])
	}
	if int(r.body["group_count"].(float64)) != 1 {
		t.Fatalf("group_count = %v, want 1", r.body["group_count"])
	}
	if r.body["is_default"] != false {
		t.Fatalf("is_default = %v, want false", r.body["is_default"])
	}

	// Summary of a non-existent workspace returns 404.
	if r := h.do("GET", "/v1/workspaces/"+model.NewID().String()+"/summary", admin, nil, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("summary missing = %d, want 404", r.code)
	}
}

func TestWorkspaceSummaryDefaultWorkspace(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	// Find the default workspace id.
	r := h.do("GET", "/v1/workspaces", admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("list = %d %s", r.code, r.raw)
	}
	var defaultID string
	for _, it := range r.body["items"].([]any) {
		m := it.(map[string]any)
		if m["is_default"] == true {
			defaultID = m["id"].(string)
		}
	}
	if defaultID == "" {
		t.Fatal("no default workspace found")
	}

	// Summary of the default workspace.
	r = h.do("GET", "/v1/workspaces/"+defaultID+"/summary", admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("default summary = %d %s", r.code, r.raw)
	}
	if r.body["is_default"] != true {
		t.Fatalf("is_default = %v, want true", r.body["is_default"])
	}
}

func TestAgentDTOExposesWorkspaceID(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	h.elevate(admin)
	r := h.do("POST", "/v1/workspaces", admin, map[string]any{"name": "Test", "slug": "test-ws"}, tenantHdr(tenant))
	wsID := r.body["id"].(string)

	ar := h.do("POST", "/v1/agents", admin, map[string]any{"name": "bot", "kind": "claude-code", "workspace_id": wsID}, tenantHdr(tenant))
	if ar.code != http.StatusCreated {
		t.Fatalf("create agent = %d %s", ar.code, ar.raw)
	}
	agentID := ar.body["id"].(string)

	// GET returns workspace_id.
	r = h.do("GET", "/v1/agents/"+agentID, admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("get agent = %d %s", r.code, r.raw)
	}
	if r.body["workspace_id"] != wsID {
		t.Fatalf("workspace_id = %v, want %s", r.body["workspace_id"], wsID)
	}
}
