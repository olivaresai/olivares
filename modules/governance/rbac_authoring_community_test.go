//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

func TestCommunityAuthorizationManagementUnavailable(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "community")
	// The same answer to a person who has not stepped up: no step-up makes this edition author.
	owner := h.loginNoStepUp(admin, tenant, "owner@community.io", auth.RoleOwner)
	h.requirePasskeyStepUp()
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/rbac/roles", map[string]any{"name": "custom", "permissions": []string{"agent:read"}}},
		{"PUT", "/rbac/roles/custom", map[string]any{"permissions": []string{"agent:write"}}},
		{"POST", "/rbac/permission-groups", map[string]any{"name": "bundle", "permissions": []string{"agent:read"}}},
		{"PUT", "/rbac/permission-groups/bundle", map[string]any{"permissions": []string{"agent:write"}}},
		{"POST", "/pdp/publish", map[string]any{"engine": "cedar", "source": `permit(principal, action, resource);`}},
		{"POST", "/pdp/rollback", map[string]any{"engine": "cedar", "revision": 1}},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			for who, credential := range map[string]string{"stepped up": admin, "at sign-in strength": owner} {
				r := h.do(tc.method, "/v1/m/governance"+tc.path, credential, tc.body, tenantHdr(tenant))
				if r.code != http.StatusNotImplemented {
					t.Fatalf("Community authoring, %s = %d %s; want 501", who, r.code, r.raw)
				}
			}
		})
	}
	// A scoped grant answers the edition refusal: folder grants open at Engineer.
	if r := h.do("POST", "/v1/m/governance/rbac/grants", admin, map[string]any{"subject_kind": "role", "subject_ref": "viewer", "role": "editor", "scope_tree": "tenant"}, tenantHdr(tenant)); r.code != http.StatusForbidden || !strings.Contains(string(r.raw), `"edition_required"`) {
		t.Fatalf("Community grant authoring = %d %s; want 403 edition_required", r.code, r.raw)
	}
	for _, path := range []string{"roles", "permission-groups", "grants"} {
		r := h.do("GET", "/v1/m/governance/rbac/"+path, admin, nil, tenantHdr(tenant))
		if r.code != http.StatusOK || len(items(r)) != 0 {
			t.Fatalf("refused management wrote data: %s = %d %s", path, r.code, r.raw)
		}
	}
}

func TestCommunityStoredCedarUpgrade(t *testing.T) {
	for _, effect := range []string{"permit", "forbid"} {
		t.Run(effect, func(t *testing.T) {
			h := newHarness(t)
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "upgrade")
			_, viewer := h.roleUser(admin, tenant, "viewer@upgrade.io", auth.RoleViewer)
			agent := h.createAgent(tenant, "agent", "")
			source := effect + `(principal in Role::"viewer", action == Action::"agent:write", resource);`
			if effect == "forbid" {
				source = `forbid(principal, action == Action::"agent:write", resource);`
			}
			seedStoredCedar(t, h, tenant, "cedar", source)
			if err := h.gov.ReloadActivePDP(context.Background(), tenant); err != nil {
				t.Fatal(err)
			}
			actor, want := viewer, http.StatusNoContent
			if effect == "forbid" {
				// A forbid of a built-in grant must survive the upgrade too.
				actor, want = admin, http.StatusForbidden
			}
			r := h.do("DELETE", "/v1/agents/"+agent.ID.String(), actor, nil, tenantHdr(tenant))
			if r.code != want {
				t.Fatalf("stored %s enforcement = %d %s; want %d", effect, r.code, r.raw, want)
			}
			r = h.do("GET", "/v1/m/governance/pdp/active?engine=cedar", admin, nil, tenantHdr(tenant))
			if r.code != http.StatusOK {
				t.Fatalf("read retained policy: %d %s", r.code, r.raw)
			}
			// Disabling it is custom policy authoring (Business), whose code this
			// build does not carry: it is refused naming Olivares AI Business, and the stored
			// policy, its history and its enforcement stay as they were.
			r = h.do("DELETE", "/v1/m/governance/pdp/active?engine=cedar", admin, nil, tenantHdr(tenant))
			if r.code != http.StatusForbidden || !strings.Contains(string(r.raw), `"edition_required"`) || !strings.Contains(string(r.raw), `"business"`) {
				t.Fatalf("Community disable of a stored policy = %d %s; want 403 edition_required naming business", r.code, r.raw)
			}
			r = h.do("GET", "/v1/m/governance/pdp/versions", admin, nil, tenantHdr(tenant))
			if r.code != http.StatusOK || len(items(r)) != 1 {
				t.Fatalf("history after a refused disable: %d %s; want the one stored revision", r.code, r.raw)
			}
			other := h.createAgent(tenant, "after-refused-disable", "")
			r = h.do("DELETE", "/v1/agents/"+other.ID.String(), actor, nil, tenantHdr(tenant))
			if r.code != want {
				t.Fatalf("stored policy enforcement after a refused disable = %d %s; want %d", r.code, r.raw, want)
			}
		})
	}
}

func (h *harness) publishGrant(_ string, tenant model.TenantID, src string) {
	h.storeGrant(tenant, src)
}

func createGrant(t *testing.T, h *harness, _ string, tenant model.TenantID, grant map[string]any) {
	t.Helper()
	record := model.Record{"subject_kind": grant["subject_kind"], "subject_ref": grant["subject_ref"], "grant_role": grant["role"], "role_custom": grant["role_custom"] == true, "scope_tree": grant["scope_tree"], "scope_ref": "", "scope_class": "", "created_by": "upgrade-fixture", "note": ""}
	for _, field := range []string{"scope_ref", "scope_class", "role_custom"} {
		if value, ok := grant[field]; ok {
			record[field] = value
		}
	}
	if err := governance.SeedStoredAuthorizationForTest(context.Background(), h.st, tenant, map[model.Kind][]model.Record{"governance.scoped_grant": {record}}); err != nil {
		t.Fatal(err)
	}
	if err := h.gov.ReloadActivePDP(context.Background(), tenant); err != nil {
		t.Fatal(err)
	}
}

func TestCommunityStoredCustomRoleAndGrantUpgrade(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "retained-roles")
	uid, viewer := h.roleUser(admin, tenant, "viewer@retained.io", auth.RoleViewer)
	ctx := context.Background()
	records := map[model.Kind][]model.Record{
		"governance.permission_group": {{"name": "writes", "permissions": `["agent:write"]`, "created_by": "upgrade-fixture"}},
		"governance.custom_role":      {{"name": "operator", "permissions": `["cost:read"]`, "groups": `["writes"]`, "created_by": "upgrade-fixture"}},
		"governance.scoped_grant":     {{"subject_kind": "user", "subject_ref": uid, "grant_role": "operator", "role_custom": true, "scope_tree": "tenant", "scope_ref": "", "scope_class": "", "created_by": "upgrade-fixture", "note": ""}},
	}
	if err := governance.SeedStoredAuthorizationForTest(ctx, h.st, tenant, records); err != nil {
		t.Fatal(err)
	}
	if err := h.gov.ReloadActivePDP(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	agent := h.createAgent(tenant, "before-revoke", "")
	if r := h.do("DELETE", "/v1/agents/"+agent.ID.String(), viewer, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
		t.Fatalf("stored custom role/group grant lost: %d %s", r.code, r.raw)
	}
	var grantID string
	for _, path := range []string{"roles", "permission-groups", "grants"} {
		r := h.do("GET", "/v1/m/governance/rbac/"+path, admin, nil, tenantHdr(tenant))
		if r.code != http.StatusOK || len(items(r)) != 1 {
			t.Fatalf("stored %s not preserved: %d %s", path, r.code, r.raw)
		}
		if path == "grants" {
			grantID = items(r)[0].(map[string]any)["id"].(string)
		}
	}
	// An attempted edit leaves the effective permissions unchanged.
	if r := h.do("PUT", "/v1/m/governance/rbac/roles/operator", admin, map[string]any{"permissions": []string{}}, tenantHdr(tenant)); r.code != http.StatusNotImplemented {
		t.Fatalf("stored role edit: %d %s", r.code, r.raw)
	}
	other := h.createAgent(tenant, "after-refused-edit", "")
	if r := h.do("DELETE", "/v1/agents/"+other.ID.String(), viewer, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
		t.Fatalf("refused edit changed enforcement: %d %s", r.code, r.raw)
	}
	if r := h.do("DELETE", "/v1/m/governance/rbac/grants/"+grantID, admin, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
		t.Fatalf("revoke stored grant: %d %s", r.code, r.raw)
	}
	other = h.createAgent(tenant, "after-revoke", "")
	if r := h.do("DELETE", "/v1/agents/"+other.ID.String(), viewer, nil, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("revoked grant still grants: %d %s", r.code, r.raw)
	}
	for _, path := range []string{"roles/operator", "permission-groups/writes"} {
		if r := h.do("DELETE", "/v1/m/governance/rbac/"+path, admin, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
			t.Fatalf("delete retained %s: %d %s", path, r.code, r.raw)
		}
	}
}
