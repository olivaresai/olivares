// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package governance_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The grants read answers what the caller's own scope covers (the Community source
// row 3: a department administrator sees and acts only inside their department, one
// person never reaches what is not theirs). Ada administers the organization and reads every
// grant; Dana, an organization viewer (a role that does not read grants) who administers Sales
// through a scoped admin grant,
// reads the grants inside Sales and the ones naming her, and nothing of Support or Finance,
// by the list or by an id. (Sub-departments are Business: the licensed build's twin proves
// a grant inside one is read too.)
func TestTheGrantsReadAnswersTheCallersOwnScope(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)
	h.createWorkspace(tenant, "sales")
	h.createWorkspace(tenant, "support")
	h.createWorkspace(tenant, "finance")
	_, ada := h.roleUser(admin, tenant, "ada@acme.io", auth.RoleAdmin)
	danaID, dana := h.roleUser(admin, tenant, "dana@acme.io", auth.RoleViewer)
	samID, _ := h.roleUser(admin, tenant, "sam@acme.io", auth.RoleViewer)
	sueID, _ := h.roleUser(admin, tenant, "sue@acme.io", auth.RoleViewer)
	finID, _ := h.roleUser(admin, tenant, "fin@acme.io", auth.RoleViewer)
	grant := func(user, role, slug string) {
		createGrant(t, h, admin, tenant, map[string]any{"subject_kind": "user", "subject_ref": user, "role": role, "scope_tree": "workspace", "scope_ref": slug})
	}
	grant(danaID, auth.RoleAdmin, "sales")
	grant(samID, auth.RoleEditor, "sales")
	grant(sueID, auth.RoleEditor, "support")
	grant(finID, auth.RoleEditor, "finance")

	// subjects lists who the grants a caller reads are for, and each grant's id by subject.
	subjects := func(who, token, path string) map[string]string {
		t.Helper()
		r := h.do("GET", path, token, nil, hdr)
		if r.code != http.StatusOK {
			t.Fatalf("%s GET %s = %d %s", who, path, r.code, r.raw)
		}
		out := map[string]string{}
		items, _ := r.body["items"].([]any)
		for _, it := range items {
			g := it.(map[string]any)
			out[g["subject_ref"].(string)], _ = g["id"].(string)
		}
		return out
	}
	all := subjects("ada", ada, "/v1/m/governance/rbac/grants")
	for _, id := range []string{danaID, samID, sueID, finID} {
		if _, ok := all[id]; !ok {
			t.Errorf("the organization's administrator does not read the grant of %s", id)
		}
	}
	got := subjects("dana", dana, "/v1/m/governance/rbac/grants")
	for who, id := range map[string]string{"her own": danaID, "Sam's in Sales": samID} {
		if _, ok := got[id]; !ok {
			t.Errorf("Dana does not read %s grant, which her scope covers: %v", who, got)
		}
	}
	for who, id := range map[string]string{"Support's": sueID, "Finance's": finID} {
		if _, ok := got[id]; ok {
			t.Errorf("Dana reads %s grant, which is not hers: %v", who, got)
		}
	}
	// By its id, a grant outside her scope is no different from one that does not exist.
	for _, id := range []string{all[sueID], all[finID], model.NewID().String()} {
		if r := h.do("GET", "/v1/m/governance/rbac/grants/"+id, dana, nil, hdr); r.code != http.StatusNotFound {
			t.Errorf("Dana GET /rbac/grants/%s = %d %s, want 404", id, r.code, r.raw)
		}
	}
	if r := h.do("GET", "/v1/m/governance/rbac/grants/"+all[samID], dana, nil, hdr); r.code != http.StatusOK {
		t.Errorf("Dana GET Sam's Sales grant = %d %s, want 200", r.code, r.raw)
	}
}
