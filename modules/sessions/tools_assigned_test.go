// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/store"
)

// GET /v1/m/sessions/tools reaches a member through sessions:run:read (, the row of
// 2026-11-10T11:42Z: «Filter them by launcher, or keep them from members»). The tool
// table holds no run, so the filter is the one a launch obeys: a person who does not
// administer provider profiles, a member among them, is listed only the tools assigned to
// them. The administrator who adds and manages the providers is listed every tool, and a
// tool nobody was assigned stays listed to everyone, as it stays open to everyone.
func TestToolsListOnlyTheToolsAssignedToTheCaller(t *testing.T) {
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"},
		func(o *api.Options) { o.Authenticator.SetMemberRoleGate(func() error { return nil }) })
	WithWorkAuthorizer(f.authz)(f.m)
	access := &fakeProfileAccess{}
	f.m.rt.ProfileAccess = access
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "tools-assigned")
	marta := f.userToken(admin, tenant, "marta@tools.test", auth.RoleAdmin)
	ana := f.userToken(admin, tenant, "ana@tools.test", auth.RoleMember)
	luis := f.userToken(admin, tenant, "luis@tools.test", auth.RoleEditor)
	listed := func(who, token string) []string {
		t.Helper()
		r := f.do("GET", "/v1/m/sessions/tools", token, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("%s: GET /tools = %d %s", who, r.code, r.raw)
		}
		var keys []string
		items, _ := r.body["tools"].([]any)
		for _, item := range items {
			row, _ := item.(map[string]any)
			keys = append(keys, row["key"].(string))
		}
		return keys
	}
	var every []string
	for _, tool := range driverfacts.All() {
		every = append(every, tool.Key)
	}
	if len(every) < 2 {
		t.Fatalf("the driver table has %d tools; the test needs two", len(every))
	}
	kept, withheld := every[0], every[1:]

	for who, token := range map[string]string{"Ana (member)": ana, "Luis (editor)": luis, "Marta (administrator)": marta} {
		if got := listed(who, token); !slices.Equal(got, every) {
			t.Errorf("no assignment: %s lists %v; want every tool %v", who, got, every)
		}
	}

	var denied []string
	for _, key := range withheld {
		denied = append(denied, "tool:"+key)
	}
	access.deny(denied...)
	for who, token := range map[string]string{"Ana (member)": ana, "Luis (editor)": luis} {
		if got := listed(who, token); !slices.Equal(got, []string{kept}) {
			t.Errorf("%s, assigned %s alone, lists %v; want [%s]", who, kept, got, kept)
		}
	}
	if got := listed("Marta (administrator)", marta); !slices.Equal(got, every) {
		t.Errorf("Marta, who administers the providers, lists %v; want every tool %v", got, every)
	}
}
