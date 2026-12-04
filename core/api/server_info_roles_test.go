// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// server-info names the built-in roles this server gives a person, in rank order, so the
// console's People offers exactly those (step 4 of the member-role work): the member role only where the
// edition's gate gives it, the others everywhere. It is the gate's own answer, the one a
// membership, an invitation or a token is refused with, never a second rule.
func TestServerInfoNamesTheRolesThisServerGives(t *testing.T) {
	roles := func(h *harness) []string {
		t.Helper()
		r := h.do("GET", "/v1/server-info", "", nil, nil)
		if r.code != http.StatusOK {
			t.Fatalf("server-info = %d %s", r.code, r.raw)
		}
		listed, _ := r.body["roles"].([]any)
		out := make([]string, 0, len(listed))
		for _, role := range listed {
			name, _ := role.(string)
			out = append(out, name)
		}
		return out
	}

	community := newHarness(t)
	if got, want := roles(community), []string{auth.RoleViewer, auth.RoleEditor, auth.RoleAdmin, auth.RoleOwner}; !slices.Equal(got, want) {
		t.Fatalf("roles without the member gate = %v, want %v", got, want)
	}
	// What it names is what the server gives: the member role is refused here.
	super := community.adminLogin()
	member := map[string]any{"email": "ana@acme.io", "password": "memberpass1", "tenant": community.createOrg(super, "acme").String(), "role": auth.RoleMember}
	if r := community.do("POST", "/v1/users", super, member, nil); r.code != http.StatusNotImplemented {
		t.Fatalf("member without the gate = %d %s, want 501", r.code, r.raw)
	}

	gated := newHarnessOpts(t, func(o *api.Options) { o.Authenticator.SetMemberRoleGate(func() error { return nil }) })
	if got, want := roles(gated), auth.BuiltinRoles; !slices.Equal(got, want) {
		t.Fatalf("roles with the member gate = %v, want %v", got, want)
	}
}
