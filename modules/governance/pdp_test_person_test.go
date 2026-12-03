// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"net/http"
	"testing"
)

// pdpTestAs posts a Cedar dry-run (or explain) that names a person, as token in tenant.
func (h *harness) pdpTestAs(route, token, tenant, person string) resp {
	h.t.Helper()
	return h.do("POST", "/v1/m/governance/pdp/"+route, token, map[string]any{
		"engine": "cedar",
		"source": `forbid(principal in Role::"viewer", action, resource);`,
		"request": map[string]any{
			"principal": map[string]any{"person": person}, "permission": "agent:read", "resource": map[string]any{"kind": "agent"},
		},
	}, map[string]string{"X-Olivares-Tenant": tenant})
}

// TestPdpTestPersonHidesASuperadminOutsideTheTenant: a tenant's policy administrator who
// names a platform superadmin that is no member of the tenant gets the answer an unknown
// address gets, so the test cannot tell them that an e-mail belongs to a superadmin.
func TestPdpTestPersonHidesASuperadminOutsideTheTenant(t *testing.T) {
	h := newHarness(t)
	h.useApprovalAuthority()
	admin := h.adminLogin() // root@x.io, the platform superadmin, no member of acme
	tenant := h.createOrg(admin, "acme")
	_, boss := h.roleUser(admin, tenant, "boss@acme.io", "admin")
	for _, route := range []string{"dry-run", "explain"} {
		unknown := h.pdpTestAs(route, boss, tenant.String(), "nobody@acme.io")
		super := h.pdpTestAs(route, boss, tenant.String(), "root@x.io")
		if unknown.code != http.StatusNotFound {
			t.Fatalf("%s unknown person = %d %s, want 404", route, unknown.code, unknown.raw)
		}
		if super.code != unknown.code || super.raw != unknown.raw {
			t.Fatalf("%s superadmin outside the tenant = %d %s; want the unknown answer %d %s", route, super.code, super.raw, unknown.code, unknown.raw)
		}
	}
}

// TestPdpTestPersonRefusals holds the refusals of a policy test that names a person, on
// both routes: a person without policy administration, a workspace-confined administrator,
// and a person of another organization.
func TestPdpTestPersonRefusals(t *testing.T) {
	h := newHarness(t)
	h.useApprovalAuthority()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	other := h.createOrg(admin, "globex")
	_, boss := h.roleUser(admin, tenant, "boss@acme.io", "admin")
	viewerID, viewer := h.roleUser(admin, tenant, "ana@acme.io", "viewer")
	_, editor := h.roleUser(admin, tenant, "eve@acme.io", "editor")
	ws := h.createWorkspace(tenant, "team")
	_, confined := h.confinedUser(admin, tenant, "cara@acme.io", "admin", ws)
	outsiderID, _ := h.roleUser(admin, other, "olga@globex.io", "viewer")

	for _, route := range []string{"dry-run", "explain"} {
		for _, tc := range []struct {
			name, token string
		}{{"viewer", viewer}, {"editor", editor}, {"confined admin", confined}} {
			if r := h.pdpTestAs(route, tc.token, tenant.String(), viewerID); r.code != http.StatusForbidden {
				t.Fatalf("%s as %s naming a person = %d %s, want 403", route, tc.name, r.code, r.raw)
			}
		}
		if r := h.pdpTestAs(route, boss, tenant.String(), viewerID); r.code != http.StatusOK {
			t.Fatalf("%s as the tenant administrator = %d %s, want 200", route, r.code, r.raw)
		}
		unknown := h.pdpTestAs(route, boss, tenant.String(), "nobody@acme.io")
		for _, ref := range []string{outsiderID, "olga@globex.io"} {
			r := h.pdpTestAs(route, boss, tenant.String(), ref)
			if r.code != http.StatusNotFound || r.raw != unknown.raw {
				t.Fatalf("%s naming %s of another organization = %d %s; want the unknown answer %d %s", route, ref, r.code, r.raw, unknown.code, unknown.raw)
			}
		}
	}
}
