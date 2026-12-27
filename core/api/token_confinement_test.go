// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// Over HTTP: a token issued before its owner was confined to a department answers as the
// owner does now. It sees the department's members only and issues no token.
func TestATokenIssuedBeforeItsOwnerWasConfinedIsConfined(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		root := h.adminLogin()
		tenant := h.createOrg(root, "acme")
		hdr := tenantHdr(tenant)
		must := func(what string, want int, r resp) resp {
			t.Helper()
			if r.code != want {
				t.Fatalf("%s = %d %s, want %d", what, r.code, r.raw, want)
			}
			return r
		}
		department := must("department", http.StatusCreated,
			h.do("POST", "/v1/workspaces", root, map[string]any{"name": "Finance", "slug": "finance"}, hdr)).body["id"].(string)
		var owner string
		for _, email := range []string{"owner@acme.example", "colleague@acme.example"} {
			id, _ := must("create "+email, http.StatusCreated, h.do("POST", "/v1/users", root, map[string]any{
				"email": email, "password": "memberpass1", "tenant": tenant.String(), "role": auth.RoleAdmin}, nil)).body["id"].(string)
			if owner == "" {
				owner = id
			}
		}
		session := must("sign in", http.StatusOK, h.do("POST", "/v1/auth/login", "",
			map[string]any{"email": "owner@acme.example", "password": "memberpass1"}, nil)).body["token"].(string)
		issue := map[string]any{"name": "automation", "tenant": tenant.String(), "role": auth.RoleAdmin}
		token := must("issue a token", http.StatusCreated, h.do("POST", "/v1/tokens", session, issue, hdr)).body["token"].(string)

		// members is how many members of the organization a credential sees.
		members := func(name, credential string) int {
			t.Helper()
			items, _ := must("members by "+name, http.StatusOK, h.do("GET", "/v1/members", credential, nil, hdr)).body["items"].([]any)
			return len(items)
		}
		sees := func(when string, want int) {
			t.Helper()
			if bySession, byToken := members("session", session), members("token", token); bySession != want || byToken != want {
				t.Errorf("%s: the session sees %d members and the token %d, want %d", when, bySession, byToken, want)
			}
		}
		all := members("session", session)
		if all < 2 {
			t.Fatalf("precondition: an unconfined administrator sees %d members, want the colleague too", all)
		}
		place := func(workspace string) {
			t.Helper()
			must("place the owner", http.StatusCreated, h.do("POST", "/v1/memberships", root, map[string]any{
				"user_id": owner, "tenant": tenant.String(), "role": auth.RoleAdmin, "workspace_id": workspace}, hdr))
		}
		sees("before", all)
		place(department)
		sees("confined", 1)
		if r := h.do("POST", "/v1/tokens", token, issue, hdr); r.code != http.StatusForbidden {
			t.Errorf("a confined owner's token issued another = %d %s, want 403", r.code, r.raw)
		}
		place("")
		sees("lifted", all)
	})
}
