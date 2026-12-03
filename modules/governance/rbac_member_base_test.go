//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

// wantRoleUnavailable fails unless r is the member role's refusal on a server that does not
// give it: 501 role_unavailable, the answer the built-in grant paths give.
func wantRoleUnavailable(t *testing.T, what string, r resp) {
	t.Helper()
	if e, _ := r.body["error"].(map[string]any); r.code != http.StatusNotImplemented || e["code"] != "role_unavailable" {
		t.Fatalf("%s = %d %s; want 501 role_unavailable", what, r.code, r.raw)
	}
}

// wantPastTheMemberGate fails when r is the member role's refusal: the request reached the
// role authoring handler (in this build the Business seam's 501, which names no code).
func wantPastTheMemberGate(t *testing.T, what string, r resp) {
	t.Helper()
	if e, _ := r.body["error"].(map[string]any); e["code"] == "role_unavailable" || e["code"] == "edition_required" {
		t.Fatalf("%s = %d %s; want past the member role gate", what, r.code, r.raw)
	}
}

// A custom role based on the member role holds the member role's permissions, live, and
// whoever is granted it holds them: basing a role on member gives the member role, so it is
// gated like giving it to a person. A server that does not give the member role refuses it
// on create and on an update that sets it; an update that keeps a stored member base is not
// giving it, and a base other than member is not this gate's.
func TestACustomRoleIsBasedOnTheMemberRoleOnlyWhereTheServerGivesIt(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "member-base")
	if err := governance.SeedStoredAuthorizationForTest(context.Background(), h.st, tenant, map[model.Kind][]model.Record{
		"governance.custom_role": {
			{"name": "kept", "base_role": auth.RoleMember, "permissions": `[]`, "created_by": "upgrade-fixture"},
			{"name": "other", "base_role": auth.RoleViewer, "permissions": `[]`, "created_by": "upgrade-fixture"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	roles := "/v1/m/governance/rbac/roles"
	wantRoleUnavailable(t, "create a role based on member", h.do("POST", roles, admin,
		map[string]any{"name": "helper", "base_role": auth.RoleMember, "permissions": []string{}}, tenantHdr(tenant)))
	wantRoleUnavailable(t, "update a viewer-based role to member", h.do("PUT", roles+"/other", admin,
		map[string]any{"base_role": auth.RoleMember, "permissions": []string{}}, tenantHdr(tenant)))
	wantPastTheMemberGate(t, "update a member-based role keeping its base", h.do("PUT", roles+"/kept", admin,
		map[string]any{"base_role": auth.RoleMember, "permissions": []string{}}, tenantHdr(tenant)))
	wantPastTheMemberGate(t, "create a role based on viewer", h.do("POST", roles, admin,
		map[string]any{"name": "reader", "base_role": auth.RoleViewer, "permissions": []string{}}, tenantHdr(tenant)))
	list := h.do("GET", roles, admin, nil, tenantHdr(tenant))
	if list.code != http.StatusOK || len(items(list)) != 2 {
		t.Fatalf("roles after the refusals = %d %s; want the two stored ones only", list.code, list.raw)
	}
	for _, item := range items(list) {
		if row, _ := item.(map[string]any); row["name"] == "other" && row["base_role"] != auth.RoleViewer {
			t.Fatalf("a refused update changed the stored base: %s", list.raw)
		}
	}
}

// Where the server gives the member role, a role based on it passes the gate to the role
// authoring handler; where the gate refuses with an edition (a Business build below its
// license), the role answers that refusal, as giving the role to a person does.
func TestACustomRolesMemberBaseAnswersTheServersGate(t *testing.T) {
	for _, tc := range []struct {
		name string
		gate func() error
		want func(*testing.T, string, resp)
	}{
		{"given", func() error { return nil }, wantPastTheMemberGate},
		{"edition", func() error {
			return api.NewEditionRequired(license.EditionBusiness, "member-role", "The member role")
		}, wantEditionRequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessWith(t, harnessOpts{memberRole: tc.gate})
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "member-base-"+tc.name)
			tc.want(t, "create a role based on member", h.do("POST", "/v1/m/governance/rbac/roles", admin,
				map[string]any{"name": "helper", "base_role": auth.RoleMember, "permissions": []string{}}, tenantHdr(tenant)))
		})
	}
}
