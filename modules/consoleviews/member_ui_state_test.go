// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package consoleviews_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// A member keeps their own interface state and favorites, as a viewer does:
// the console reads both before it draws a page,
// and a member refused them met a blank console. Each row stays its own person's, and a
// member still saves no view (consoleviews:view:write is not theirs).
func TestAMemberKeepsTheirOwnInterfaceState(t *testing.T) {
	h := newMemberHarness(t)
	root := h.rootLogin()
	ten := h.createOrg(root, "arnela")
	ana := h.roleToken(root, ten, "ana@arnela.test", auth.RoleMember)
	luis := h.roleToken(root, ten, "luis@arnela.test", auth.RoleMember)

	if r := h.do("GET", "/v1/m/consoleviews/ui-state", ana, nil, ten); r.code != http.StatusOK || r.body["stored"] != false {
		t.Fatalf("Ana, a member, reads her interface state = %d, want 200 with nothing stored", r.code)
	}
	if r := h.do("PUT", "/v1/m/consoleviews/ui-state", ana, map[string]any{"sidebar": "rail"}, ten); r.code != http.StatusOK {
		t.Fatalf("Ana saves her interface state = %d, want 200", r.code)
	}
	if r := h.do("GET", "/v1/m/consoleviews/ui-state", ana, nil, ten); r.body["stored"] != true || r.body["sidebar"] != "rail" {
		t.Fatalf("Ana reads back %v, want her rail", r.body)
	}
	if r := h.do("GET", "/v1/m/consoleviews/ui-state", luis, nil, ten); r.code != http.StatusOK || r.body["stored"] != false {
		t.Fatalf("Luis reads %d %v, want his own, with nothing stored", r.code, r.body)
	}
	put := map[string]any{"favorites": []map[string]any{{"kind": "utility", "id": "settings"}}}
	if r := h.do("PUT", "/v1/m/consoleviews/favorites", ana, put, ten); r.code != http.StatusOK {
		t.Fatalf("Ana saves her favorites = %d, want 200", r.code)
	}
	if got := favoriteIDs(h.do("GET", "/v1/m/consoleviews/favorites", luis, nil, ten)); len(got) != 0 {
		t.Fatalf("Luis reads favorites %v, want none of Ana's", got)
	}
	if r := h.do("POST", "/v1/m/consoleviews/views", ana, view("sessions", "mine", false), ten); r.code != http.StatusForbidden {
		t.Fatalf("Ana saves a view = %d, want 403", r.code)
	}
}
