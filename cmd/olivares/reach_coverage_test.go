// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

func TestReachNamesThroughGroup(t *testing.T) {
	wsID := model.ID("ws-eng")
	dept := model.Workspace{BaseFields: model.BaseFields{ID: wsID}, Name: "Engineering", Slug: "engineering"}
	filedGroup := model.UserGroup{BaseFields: model.BaseFields{ID: model.ID("grp-filed")}, DisplayName: "Eng Team", WorkspaceID: wsID}
	plainGroup := model.UserGroup{BaseFields: model.BaseFields{ID: model.ID("grp-plain")}, DisplayName: "Contractors"}

	names := reachNames{
		groups: map[string]model.UserGroup{
			filedGroup.ID.String(): filedGroup,
			plainGroup.ID.String(): plainGroup,
		},
		departments: map[string]model.Workspace{
			wsID.String(): dept,
			dept.Slug:     dept,
		},
	}

	cases := []struct {
		name  string
		n     reachNames
		group string
		grant string
		want  api.ReachThrough
	}{
		{
			name:  "group filed in department resolves as department",
			n:     names,
			group: filedGroup.ID.String(),
			grant: "g-1",
			want:  api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: "g-1", Ref: wsID.String(), Name: "Engineering"},
		},
		{
			name:  "unfiled group resolves as group with display name",
			n:     names,
			group: plainGroup.ID.String(),
			grant: "g-2",
			want:  api.ReachThrough{Kind: api.ReachThroughGroup, GrantID: "g-2", Ref: plainGroup.ID.String(), Name: "Contractors"},
		},
		{
			name:  "department id passed as group resolves as department",
			n:     names,
			group: wsID.String(),
			grant: "g-3",
			want:  api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: "g-3", Ref: wsID.String(), Name: "Engineering"},
		},
		{
			name:  "unknown group returns bare group ref",
			n:     names,
			group: "grp-unknown",
			grant: "g-4",
			want:  api.ReachThrough{Kind: api.ReachThroughGroup, GrantID: "g-4", Ref: "grp-unknown"},
		},
		{
			name: "lookup callback overrides kind and name",
			n: reachNames{
				lookup: func(kind, ref string) api.ReachThrough {
					return api.ReachThrough{Kind: api.ReachThroughDepartment, Ref: ref, Name: "Resolved"}
				},
			},
			group: "grp-x",
			grant: "g-5",
			want:  api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: "g-5", Ref: "grp-x", Name: "Resolved"},
		},
		{
			name: "lookup callback with empty kind falls back to group",
			n: reachNames{
				lookup: func(kind, ref string) api.ReachThrough { return api.ReachThrough{} },
			},
			group: "grp-y",
			grant: "g-6",
			want:  api.ReachThrough{Kind: api.ReachThroughGroup, GrantID: "g-6", Ref: "grp-y"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.n.throughGroup(tc.group, tc.grant); got != tc.want {
				t.Errorf("throughGroup(%q, %q) = %+v, want %+v", tc.group, tc.grant, got, tc.want)
			}
		})
	}
}

func TestReachNamesThroughSubject(t *testing.T) {
	defaultWS := model.Workspace{BaseFields: model.BaseFields{ID: model.ID("ws-def")}, Name: "Default", Slug: model.DefaultWorkspaceSlug}
	secWS := model.Workspace{BaseFields: model.BaseFields{ID: model.ID("ws-sec")}, Name: "Security", Slug: "security"}
	names := reachNames{
		groups: map[string]model.UserGroup{
			"g1": {BaseFields: model.BaseFields{ID: model.ID("g1")}, DisplayName: "Ops"},
		},
		departments: map[string]model.Workspace{
			defaultWS.ID.String(): defaultWS,
			defaultWS.Slug:        defaultWS,
			secWS.ID.String():     secWS,
			secWS.Slug:            secWS,
		},
	}

	cases := []struct {
		name  string
		n     reachNames
		kind  string
		ref   string
		grant string
		want  api.ReachThrough
	}{
		{
			name:  "group delegates to throughGroup",
			n:     names,
			kind:  "group",
			ref:   "g1",
			grant: "gr-1",
			want:  api.ReachThrough{Kind: api.ReachThroughGroup, GrantID: "gr-1", Ref: "g1", Name: "Ops"},
		},
		{
			name:  "user_group delegates to throughGroup",
			n:     names,
			kind:  "user_group",
			ref:   "g1",
			grant: "gr-2",
			want:  api.ReachThrough{Kind: api.ReachThroughGroup, GrantID: "gr-2", Ref: "g1", Name: "Ops"},
		},
		{
			name:  "department without lookup",
			n:     names,
			kind:  "department",
			ref:   secWS.ID.String(),
			grant: "gr-3",
			want:  api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: "gr-3", Ref: secWS.ID.String(), Name: "Security"},
		},
		{
			name: "department with lookup",
			n: reachNames{lookup: func(kind, ref string) api.ReachThrough {
				return api.ReachThrough{Ref: ref, Name: "LookedUp"}
			}},
			kind:  "department",
			ref:   "ws-1",
			grant: "gr-4",
			want:  api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: "gr-4", Ref: "ws-1", Name: "LookedUp"},
		},
		{
			name:  "role subject",
			n:     names,
			kind:  "role",
			ref:   "admin",
			grant: "gr-5",
			want:  api.ReachThrough{Kind: api.ReachThroughRole, GrantID: "gr-5", Name: "admin"},
		},
		{
			name:  "workspace with empty ref resolves default workspace",
			n:     names,
			kind:  "workspace",
			ref:   "",
			grant: "gr-6",
			want:  api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: "gr-6", Ref: defaultWS.ID.String(), Name: "Default"},
		},
		{
			name:  "workspace by slug",
			n:     names,
			kind:  "workspace",
			ref:   "security",
			grant: "gr-7",
			want:  api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: "gr-7", Ref: secWS.ID.String(), Name: "Security"},
		},
		{
			name: "workspace with lookup",
			n: reachNames{lookup: func(kind, ref string) api.ReachThrough {
				return api.ReachThrough{Ref: "ws-9", Name: "Finance"}
			}},
			kind:  "workspace",
			ref:   "finance",
			grant: "gr-8",
			want:  api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: "gr-8", Ref: "ws-9", Name: "Finance"},
		},
		{
			name:  "user or unknown subject falls back to direct",
			n:     names,
			kind:  "user",
			ref:   "u-1",
			grant: "gr-9",
			want:  api.ReachThrough{Kind: api.ReachThroughDirect, GrantID: "gr-9"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.n.throughSubject(tc.kind, tc.ref, tc.grant); got != tc.want {
				t.Errorf("throughSubject(%q, %q, %q) = %+v, want %+v", tc.kind, tc.ref, tc.grant, got, tc.want)
			}
		})
	}
}

func TestOrderedThrough(t *testing.T) {
	in := []api.ReachThrough{
		{Kind: api.ReachThroughEveryone},
		{Kind: api.ReachThroughRole, Name: "editor"},
		{Kind: api.ReachThroughDirect, GrantID: "g1"},
		{Kind: api.ReachThroughDepartment, Ref: "d1"},
		{Kind: api.ReachThroughDirect, GrantID: "g1"},
		{Kind: api.ReachThroughGroup, Ref: "gr1"},
		{Kind: api.ReachThroughDepartmentSessions, Ref: "ds1"},
		{Kind: api.ReachThroughEveryone},
	}
	want := []api.ReachThrough{
		{Kind: api.ReachThroughDirect, GrantID: "g1"},
		{Kind: api.ReachThroughGroup, Ref: "gr1"},
		{Kind: api.ReachThroughDepartment, Ref: "d1"},
		{Kind: api.ReachThroughDepartmentSessions, Ref: "ds1"},
		{Kind: api.ReachThroughRole, Name: "editor"},
		{Kind: api.ReachThroughEveryone},
	}
	if got := orderedThrough(in); !reflect.DeepEqual(got, want) {
		t.Errorf("orderedThrough() = %+v\nwant %+v", got, want)
	}
	if got := orderedThrough(nil); len(got) != 0 {
		t.Errorf("orderedThrough(nil) = %+v, want empty", got)
	}
}

func TestRoleOf(t *testing.T) {
	tenant := model.TenantID("t-1")
	if got := roleOf(auth.Principal{Superadmin: true}, tenant); got != (api.ReachThrough{Kind: api.ReachThroughRole, Name: "superadmin"}) {
		t.Errorf("roleOf(superadmin) = %+v, want superadmin role", got)
	}
	if got := roleOf(auth.Principal{}, tenant); got != (api.ReachThrough{Kind: api.ReachThroughRole, Name: ""}) {
		t.Errorf("roleOf(zero) = %+v, want empty role name", got)
	}
}

func TestDepartmentsOf(t *testing.T) {
	tenant := model.TenantID("t-1")
	userID := model.ID("u-42")
	wsID := model.ID("ws-eng")
	dept := model.Workspace{BaseFields: model.BaseFields{ID: wsID}, Name: "Engineering", Slug: "engineering"}
	g1 := model.UserGroup{BaseFields: model.BaseFields{ID: model.ID("g-1")}, DisplayName: "Backend", WorkspaceID: wsID}
	g2 := model.UserGroup{BaseFields: model.BaseFields{ID: model.ID("g-2")}, DisplayName: "Frontend", WorkspaceID: wsID}
	unfiled := model.UserGroup{BaseFields: model.BaseFields{ID: model.ID("g-3")}, DisplayName: "Guild"}

	names := reachNames{
		departments: map[string]model.Workspace{wsID.String(): dept},
		memberOf: map[string][]model.UserGroup{
			userID.String(): {g1, g2, unfiled},
		},
	}

	rows := departmentsOf(tenant, auth.Principal{UserID: userID}, names)
	want := []api.ReachRow{
		{
			ID:       wsID.String(),
			Name:     "Engineering",
			InEffect: true,
			Through: []api.ReachThrough{
				{Kind: api.ReachThroughGroup, Ref: "g-1", Name: "Backend"},
				{Kind: api.ReachThroughGroup, Ref: "g-2", Name: "Frontend"},
			},
		},
		{
			ID:       "g-3",
			Name:     "Guild",
			InEffect: true,
			Through: []api.ReachThrough{
				{Kind: api.ReachThroughGroup, Ref: "g-3", Name: "Guild"},
			},
		},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("departmentsOf() = %+v\nwant %+v", rows, want)
	}

	if empty := departmentsOf(tenant, auth.Principal{UserID: model.ID("u-none")}, names); len(empty) != 0 {
		t.Fatalf("departmentsOf(no groups) = %+v, want empty", empty)
	}
}

func TestReachReaderListsBaseline(t *testing.T) {
	lists := (reachReader{}).Lists()
	foundMCP := false
	for _, l := range lists {
		if l.Name == api.ReachMCPServers {
			foundMCP = true
			if l.Permission != "tenant:admin" || !l.Organization {
				t.Errorf("MCP list = %+v, want tenant:admin + Organization:true", l)
			}
		}
	}
	if !foundMCP {
		t.Fatalf("Lists() = %+v, missing %q", lists, api.ReachMCPServers)
	}
}
