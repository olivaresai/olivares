// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// groupAuthority is a department service with the engine's local groups and a role mapping, as
// an edition that offers both wires it. The mapping writes the group's stored role; its ceiling
// and its audit are the licensed service's, tested with it.
type groupAuthority struct{ engineLocalGroups }

func (d groupAuthority) ConfigureGroupRole(ctx context.Context, _ auth.Principal, tenant model.TenantID, id model.ID, role string) (model.UserGroup, error) {
	return d.editGroup(ctx, tenant, id, func(g *model.UserGroup) { g.MappedRole = role })
}

func groupAuthorityDepartments(o *api.Options) {
	o.Departments = groupAuthority{engineLocalGroups{storeDepartments{o.Store}, o.Authenticator}}
}

// groupRequest is one way authority reaches a person through a group.
type groupRequest struct {
	name, path string
	body       any
	done       int
}

// groupRequests makes the groups the requests change. Each request can be repeated.
func (a *administrators) groupRequests() (requests []groupRequest, groups []model.ID) {
	a.h.t.Helper()
	var department model.Workspace
	if err := a.h.st.Mutate(context.Background(), a.tenant, func(sc store.Scope) (err error) {
		department, err = sc.Workspaces().Create(context.Background(), model.Workspace{Name: "Finance", Slug: "finance", Status: model.StatusActive})
		return err
	}); err != nil {
		a.h.t.Fatalf("create the department: %v", err)
	}
	made := map[string]model.ID{}
	for _, g := range []struct{ name, role string }{{"Platform", ""}, {"Support", auth.RoleAdmin}, {"Archive", auth.RoleViewer}, {"Crew", ""}} {
		created, err := a.h.authr.CreateLocalGroup(context.Background(), a.h.principalOf(a.super), a.tenant, g.name)
		if err != nil {
			a.h.t.Fatalf("create the group %s: %v", g.name, err)
		}
		authtest.Edit(a.h.t, a.h.st, created.ID, func(row *model.UserGroup) { row.MappedRole = g.role })
		made[g.name], groups = created.ID, append(groups, created.ID)
	}
	of := func(group, what string) string { return "/v1/groups/" + made[group].String() + "/" + what }
	member := func(group string) string { return of(group, "members/"+a.person.String()) }
	return []groupRequest{
		{"giving a group the administrator role", of("Platform", "role"), map[string]any{"role": auth.RoleAdmin}, http.StatusOK},
		{"taking a group's role away", of("Archive", "role"), map[string]any{"role": ""}, http.StatusOK},
		{"adding a person to a group with the administrator role", member("Support"), nil, http.StatusNoContent},
		// A grant made to a group reaches the people of the groups nested under it, and one made
		// to a department reaches the people of the groups filed in it.
		{"nesting a group under another", of("Archive", "parent"), map[string]any{"parent_id": made["Support"].String()}, http.StatusOK},
		{"filing a group in a department", of("Archive", "workspace"), map[string]any{"workspace_id": department.ID.String()}, http.StatusOK},
		// A group with no role of its own may hold a grant, or sit under a group that does.
		{"adding a person to a group with no role", member("Crew"), nil, http.StatusNoContent},
	}, groups
}

func (a *administrators) ask(credential string, r groupRequest) resp {
	a.h.t.Helper()
	return a.h.do(http.MethodPut, r.path, credential, r.body, tenantHdr(a.tenant))
}

// rosters is each group's stored role, parent, department and members.
func (a *administrators) rosters(groups []model.ID) string {
	a.h.t.Helper()
	out := make([]string, 0, len(groups))
	for _, id := range groups {
		g := authtest.Read(a.h.t, a.h.authr, a.tenant, id)
		members := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			members = append(members, m.ID.String())
		}
		slices.Sort(members)
		out = append(out, fmt.Sprintf("%s role=%q parent=%q department=%q members=%v", g.Group.DisplayName, g.Group.MappedRole, g.Group.ParentGroupID, g.Group.WorkspaceID, members))
	}
	return strings.Join(out, "; ")
}

// A group gives its members the role mapped on it and every grant made to it, so changing a
// group's role, its place among the groups and departments, or the people in it changes what
// people may do, as changing a person's own role does: a signed-in administrator meets the
// administrative step-up first. A refused request changes nothing. After the step-up each one
// succeeds, and the person added to a group with the administrator role administers from the
// next sign-in.
func TestAuthorityThroughAGroupAsksTheAdministrativeStepUp(t *testing.T) {
	onEachEngine(t, groupAuthorityDepartments, func(t *testing.T, h *harness) {
		a := newAdministrators(h, "group-step-up")
		owner := a.session[auth.RoleOwner]
		requests, groups := a.groupRequests()
		before := a.rosters(groups)

		for _, policy := range []string{auth.StepUpTOTP, auth.StepUpPasskey} {
			h.requireStepUp(policy)
			for _, c := range requests {
				if r := a.ask(owner, c); r.code != http.StatusForbidden || errorCode(r) != "step_up_required" {
					t.Errorf("%s: %s at sign-in strength = %d %s, want 403 step_up_required", policy, c.name, r.code, r.raw)
				}
			}
		}
		if after := a.rosters(groups); after != before {
			t.Errorf("the refused requests changed the groups from\n%s\nto\n%s", before, after)
		}

		h.elevate(owner)
		for _, c := range requests {
			if r := a.ask(owner, c); r.code != c.done {
				t.Errorf("after the step-up, %s = %d %s, want %d", c.name, r.code, r.raw, c.done)
			}
		}
		if role, _ := h.principalOf(h.login(a.email("person"), guardPassword)).RoleIn(a.tenant); role != auth.RoleAdmin {
			t.Errorf("the person's role from the next sign-in = %q, want %q: the group gives it", role, auth.RoleAdmin)
		}
	})
}

// The group requests ask what a role change asks: nothing on a server whose operator saved no
// policy or saved none, of a person with no passkey proven at this address, or of an API token,
// which keeps the authority it was issued with under any policy.
func TestAuthorityThroughAGroupAsksTheStepUpARoleChangeAsks(t *testing.T) {
	defer auth.SetStepUpCacheTTLForTest(0)()
	onEachEngine(t, func(o *api.Options) { pinScopeRP(o); groupAuthorityDepartments(o) }, func(t *testing.T, h *harness) {
		a := newAdministrators(h, "group-default")
		owner := a.session[auth.RoleOwner]
		_, program := a.stored(auth.TokenSpec{Role: auth.RoleOwner})
		requests, _ := a.groupRequests()
		check := func(when, credential string, given bool) {
			t.Helper()
			for _, c := range requests {
				r := a.ask(credential, c)
				if given && r.code != c.done {
					t.Errorf("%s: %s = %d %s, want %d", when, c.name, r.code, r.raw, c.done)
				}
				if !given && (r.code != http.StatusForbidden || errorCode(r) != "step_up_required") {
					t.Errorf("%s: %s = %d %s, want 403 step_up_required", when, c.name, r.code, r.raw)
				}
			}
		}
		check("no policy and no passkey", owner, true)
		h.givePasskey(h.principalOf(owner).UserID, "Z3JvdXBzLWVsc2V3aGVyZQ", "old.example.net")
		check("no policy and a passkey proven at another address", owner, true)
		h.givePasskey(h.principalOf(owner).UserID, "Z3JvdXBzLWhlcmU", scopeRPID)
		check("no policy and a passkey proven here", owner, false)
		check("no policy, a program's token of that owner", program, true)
		h.requireStepUp(auth.StepUpNone)
		check("the saved policy none", owner, true)
		h.requireStepUp(auth.StepUpPasskey)
		check("the saved policy passkey, a program's token", program, true)
	})
}

// The step-up is asked last: a person who may not change groups, and a server whose edition does
// not offer the change, answer that first. Taking a person out of a group, a group out of its
// place, and a group away ask nothing: they only take access away.
func TestAGroupRequestIsJudgedBeforeItsStepUp(t *testing.T) {
	t.Run("a person who may not", func(t *testing.T) {
		h := newHarnessOpts(t, groupAuthorityDepartments)
		a := newAdministrators(h, "group-order")
		requests, _ := a.groupRequests()
		h.requireStepUp(auth.StepUpPasskey)
		for _, c := range requests {
			if r := a.ask(a.session[auth.RoleEditor], c); r.code != http.StatusForbidden || errorCode(r) != "forbidden" {
				t.Errorf("an editor: %s = %d %s, want 403 forbidden", c.name, r.code, r.raw)
			}
		}
	})
	t.Run("an edition without it", func(t *testing.T) {
		h := newHarness(t)
		a := newAdministrators(h, "group-edition")
		requests, _ := a.groupRequests()
		h.requireStepUp(auth.StepUpPasskey)
		for _, c := range requests {
			want, code := http.StatusNotImplemented, "departments_unavailable"
			switch {
			case strings.HasSuffix(c.path, "/role") && c.body.(map[string]any)["role"] == "":
				// Clearing a role stored before stays open in every edition, and is asked for.
				want, code = http.StatusForbidden, "step_up_required"
			case strings.HasSuffix(c.path, "/role"):
				want, code = http.StatusForbidden, "edition_required"
			}
			if r := a.ask(a.session[auth.RoleOwner], c); r.code != want || errorCode(r) != code {
				t.Errorf("Community: %s = %d %s, want %d %s", c.name, r.code, r.raw, want, code)
			}
		}
	})
	t.Run("taking access away", func(t *testing.T) {
		h := newHarnessOpts(t, groupAuthorityDepartments)
		a := newAdministrators(h, "group-narrow")
		requests, groups := a.groupRequests()
		owner := a.session[auth.RoleOwner]
		added := requests[len(requests)-1]
		if r := a.ask(owner, added); r.code != added.done {
			t.Fatalf("%s before the policy = %d %s, want %d", added.name, r.code, r.raw, added.done)
		}
		h.requireStepUp(auth.StepUpPasskey)
		for _, c := range []struct{ what, field string }{{"parent", "parent_id"}, {"workspace", "workspace_id"}} {
			path := "/v1/groups/" + groups[len(groups)-1].String() + "/" + c.what
			if r := h.do(http.MethodPut, path, owner, map[string]any{c.field: ""}, tenantHdr(a.tenant)); r.code != http.StatusOK {
				t.Errorf("clearing the group's %s at sign-in strength = %d %s, want 200", c.what, r.code, r.raw)
			}
		}
		for _, path := range []string{added.path, "/v1/groups/" + groups[len(groups)-1].String()} {
			if r := h.do(http.MethodDelete, path, owner, nil, tenantHdr(a.tenant)); r.code != http.StatusNoContent {
				t.Errorf("DELETE %s at sign-in strength = %d %s, want 204", path, r.code, r.raw)
			}
		}
	})
}
