// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

// Multi-tenant isolation and RBAC verb tiers exercised over the REAL flow, not a
// unit test: tenant A holds the seeded estate, tenant B is empty, and a member
// scoped to A can read A but is forbidden B (data scoping + authz isolation).
// Viewing the access graph is an ADMINISTRATOR's read (adminReadPerms, ruling 33):
// a viewer and an editor are refused it, an administrator scoped to A may read A's graph.

import (
	"net/http"
	"testing"
)

// newUser creates a user and (optionally) its first tenant membership in the same
// transaction, then logs in and returns the session token.
func (h *harness) newUser(email, password, tenant, role string) string {
	h.t.Helper()
	var u struct {
		ID string `json:"id"`
	}
	body := map[string]any{
		"email": email, "display_name": email, "password": password, "superadmin": false,
	}
	if tenant != "" {
		body["tenant"], body["role"] = tenant, role
	}
	if code := h.reqInto("POST", "/v1/users", h.adminToken, "", body, &u); code != http.StatusCreated || u.ID == "" {
		h.t.Fatalf("create user %q = %d", email, code)
	}
	var login struct {
		Token string `json:"token"`
	}
	if code := h.reqInto("POST", "/v1/auth/login", "", "", map[string]any{
		"email": email, "password": password,
	}, &login); code != http.StatusOK || login.Token == "" {
		h.t.Fatalf("login %q = %d", email, code)
	}
	// suite operators act over step-up-verified (AAL3) sessions, like a
	// production human after the WebAuthn/PIV ceremony.
	h.stepUp(login.Token)
	return login.Token
}

func TestE2E_TenantIsolation(t *testing.T) {
	h := newHarness(t)
	viewer := h.newUser("viewer-a@e2e.test", "viewer-pass-1", h.tenantA, "viewer")
	editor := h.newUser("editor-a@e2e.test", "editor-pass-1", h.tenantA, "editor")
	admin := h.newUser("admin-a@e2e.test", "admin-pass-1", h.tenantA, "admin")

	// Tenant B is a different tenant these members have NO membership in → 403, never an
	// empty 200 (no information leak about B's existence/content), whatever their role.
	// The access graph's own checks are an Engineer test (e2e_accessmap_test.go).
	if code, _ := h.req("GET", "/v1/m/sessions/live", admin, h.tenantB, nil); code != http.StatusForbidden {
		t.Errorf("administrator GET sessions in tenant B = %d, want 403", code)
	}
	if code, _ := h.req("GET", "/v1/m/sessions/live", viewer, h.tenantB, nil); code != http.StatusForbidden {
		t.Errorf("viewer GET sessions in tenant B = %d, want 403", code)
	}
	if code, _ := h.req("GET", "/v1/m/sessions/live", editor, h.tenantB, nil); code != http.StatusForbidden {
		t.Errorf("editor GET sessions in tenant B = %d, want 403", code)
	}
	// FinOps and the inventory are the estate probes where the binary carries them; below
	// that, their routes answer 501 to everyone.
	if !carriesWithheldModules() {
		return
	}
	if code, _ := h.req("GET", "/v1/m/finops/spend/summary", viewer, h.tenantB, nil); code != http.StatusForbidden {
		t.Errorf("viewer GET finops in tenant B = %d, want 403", code)
	}
	if code, _ := h.req("GET", "/v1/m/inventory/summary", editor, h.tenantB, nil); code != http.StatusForbidden {
		t.Errorf("editor GET inventory in tenant B = %d, want 403", code)
	}
	inv := h.getJSON(editor, h.tenantA, "/v1/m/inventory/summary")
	if total, _ := inv["total"].(float64); total <= 0 {
		t.Fatal("editor sees no catalog in own tenant A")
	}

	// The superadmin CAN scope into B (it has every grant) but B holds none of A's
	// data — the estate did not leak across the tenant boundary.
	bSum := h.getJSON(h.adminToken, h.tenantB, "/v1/m/inventory/summary")
	if tot, _ := bSum["total"].(float64); tot != 0 {
		t.Errorf("tenant B inventory total = %v, want 0", bSum["total"])
	}
}

func TestE2E_RBACVerbTiers(t *testing.T) {
	h := newHarness(t)
	viewer := h.newUser("viewer-rbac@e2e.test", "viewer-pass-2", h.tenantA, "viewer")
	editor := h.newUser("editor-rbac@e2e.test", "editor-pass-2", h.tenantA, "editor")

	// A viewer reads module data (verb-tier read auto-granted) ...
	if carriesWithheldModules() {
		if code, _ := h.req("GET", "/v1/m/inventory/summary", viewer, h.tenantA, nil); code != http.StatusOK {
			t.Errorf("viewer GET inventory = %d, want 200", code)
		}
	}
	// ... but cannot write a core entity (lacks agent:write).
	if code, _ := h.req("POST", "/v1/agents", viewer, h.tenantA, map[string]any{
		"name": "x", "kind": "x", "external_id": "viewer-should-fail", "status": "active",
	}); code != http.StatusForbidden {
		t.Errorf("viewer POST agent = %d, want 403", code)
	}
	// An editor can.
	if code, _ := h.req("POST", "/v1/agents", editor, h.tenantA, map[string]any{
		"name": "y", "kind": "y", "external_id": "editor-ok", "status": "active",
	}); code != http.StatusCreated {
		t.Errorf("editor POST agent = %d, want 201", code)
	}

	// Superadmin-only surfaces stay closed to a tenant role and to non-superadmins.
	if code, _ := h.req("GET", "/v1/users", viewer, h.tenantA, nil); code != http.StatusForbidden {
		t.Errorf("viewer GET /v1/users = %d, want 403", code)
	}
	if code, _ := h.req("POST", "/v1/system/orgs", editor, "", map[string]any{
		"name": "z", "slug": "z-should-fail",
	}); code != http.StatusForbidden {
		t.Errorf("editor POST /v1/system/orgs = %d, want 403", code)
	}
}
