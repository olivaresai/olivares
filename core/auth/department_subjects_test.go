// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A PERSON PLACED IN A DEPARTMENT IS A SUBJECT OF THE DEPARTMENT'S GRANTS.
//
// A department is its workspace and the user groups filed in it. A person placed in Finance
// by their membership (confined to it) carries, as group subjects, the groups filed in Finance
// and in the departments above it, with the groups those nest under; never a group filed in a
// sub-department or a sibling, and never a filed group's mapped role. The organization (the
// tenant's default workspace, which a Business department tree hangs from) is no department:
// a group placed there is a subject of nobody through a placement. The tree is read on every
// authentication: a group taken out of the department, or the person moved out of it, ends
// those subjects on the next request.
func TestAConfinedMembershipCarriesItsDepartmentsGroups(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	admin := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")

	department := func(slug string, parent model.ID) model.ID {
		t.Helper()
		var id model.ID
		if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive, ParentID: parent})
			id = ws.ID
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// The tree as Business makes it: every top-level department hangs from the organization.
	var organization model.ID
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(ctx)
		organization = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	operations := department("operations", organization)
	finance := department("finance", operations)
	payroll := department("payroll", finance)  // below Finance
	sales := department("sales", operations)   // beside Finance
	legal := department("legal", organization) // another tree

	group := func(name string, place, parent model.ID, mapped string) model.ID {
		t.Helper()
		var id model.ID
		if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			g, err := as.Groups().Create(ctx, model.UserGroup{TargetTenantID: tenant, DisplayName: name, WorkspaceID: place, ParentGroupID: parent, MappedRole: mapped})
			id = g.ID
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	everyone := group("everyone", "", "", "")                             // filed nowhere
	opsTeam := group("operations-team", operations, "", "")               // above Finance
	financeTeam := group("finance-team", finance, everyone, "")           // in Finance, nested under everyone
	financeAdmins := group("finance-admins", finance, "", auth.RoleAdmin) // a mapped role
	payrollTeam := group("payroll-team", payroll, "", "")
	salesTeam := group("sales-team", sales, "", "")
	legalTeam := group("legal-team", legal, "", "")
	executives := group("executives", organization, "", "") // placed at the organization, no department

	u, err := a.CreateUser(ctx, admin, auth.NewUser{
		Email: "olivia@acme.com", DisplayName: "Olivia", Password: "dev-password-1",
		Tenant: tenant, Role: auth.RoleEditor, WorkspaceID: finance,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateUser(ctx, admin, auth.NewUser{
		Email: "noah@acme.com", DisplayName: "Noah", Password: "dev-password-1", Tenant: tenant, Role: auth.RoleEditor,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateUser(ctx, admin, auth.NewUser{
		Email: "ada@acme.com", DisplayName: "Ada", Password: "dev-password-1",
		Tenant: tenant, Role: auth.RoleEditor, WorkspaceID: organization,
	}); err != nil {
		t.Fatal(err)
	}
	token := func(email string) string {
		t.Helper()
		tok, _, err := a.Login(ctx, email, "dev-password-1", "10.0.0.1")
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	olivia, noah, ada := token("olivia@acme.com"), token("noah@acme.com"), token("ada@acme.com")
	groupsOf := func(tok string) []string {
		t.Helper()
		p, err := a.Authenticate(ctx, tok)
		if err != nil {
			t.Fatalf("authenticate: %v", err)
		}
		if role, _ := p.RoleIn(tenant); role != auth.RoleEditor {
			t.Errorf("role = %q, want editor: a group filed in the department never raises the person's role", role)
		}
		return p.GroupsIn(tenant)
	}
	expect := func(what string, got []string, in, out []model.ID) {
		t.Helper()
		for _, id := range in {
			if !slices.Contains(got, id.String()) {
				t.Errorf("%s: group %s is not a subject (%v)", what, id, got)
			}
		}
		for _, id := range out {
			if slices.Contains(got, id.String()) {
				t.Errorf("%s: group %s is a subject (%v)", what, id, got)
			}
		}
	}

	expect("placed in Finance", groupsOf(olivia),
		[]model.ID{financeTeam, financeAdmins, everyone, opsTeam},
		[]model.ID{payrollTeam, salesTeam, legalTeam, executives})
	sim, found, err := a.PrincipalForUser(ctx, u.ID.String(), auth.AAL1)
	if err != nil || !found {
		t.Fatalf("PrincipalForUser = %v %v", found, err)
	}
	expect("the same person, simulated", sim.GroupsIn(tenant), []model.ID{financeTeam, opsTeam}, []model.ID{payrollTeam, salesTeam, executives})
	expect("a person placed in no department", groupsOf(noah), nil,
		[]model.ID{financeTeam, financeAdmins, everyone, opsTeam, payrollTeam, salesTeam, legalTeam, executives})
	expect("a person placed at the organization, which is no department", groupsOf(ada), nil,
		[]model.ID{executives, opsTeam, financeTeam, legalTeam})

	// Finance's team is taken out of the department: on the next request it is not hers.
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		g, err := as.Groups().Get(ctx, financeTeam)
		if err != nil {
			return err
		}
		g.WorkspaceID = ""
		_, err = as.Groups().Update(ctx, g)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	expect("Finance's team taken out of Finance", groupsOf(olivia), []model.ID{financeAdmins, opsTeam}, []model.ID{financeTeam, everyone})

	// She moves to Legal: Finance's and Operations' groups end on the next request.
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		ms, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: u.ID.String()}}, Limit: 10})
		if err != nil || len(ms) != 1 {
			t.Fatalf("membership = %v %v", ms, err)
		}
		ms[0].WorkspaceID = legal
		_, err = as.Memberships().Update(ctx, ms[0])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A move through the API also ends her sessions (J2); a fresh sign-in reads the new place.
	expect("moved to Legal", groupsOf(token("olivia@acme.com")), []model.ID{legalTeam}, []model.ID{financeAdmins, opsTeam, salesTeam, payrollTeam, executives})
}

// A DEPARTMENT IS A SUBJECT BY ITS OWN ID, WITH OR WITHOUT A GROUP FILED IN IT.
//
// A department made in the console has no group: its people are placed by their membership.
// A grant may name the department itself, so the departments a person is in are carried among
// their subjects by id: the one their membership is confined to and every one above it, and
// for a group they are in that is filed in a department, that department and every one above
// it. Never a department below or beside theirs, and never the organization.
func TestADepartmentIsASubjectOfItsPeople(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	admin := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")
	var organization model.ID
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(ctx)
		organization = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	department := func(slug string, parent model.ID) model.ID {
		t.Helper()
		var id model.ID
		if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive, ParentID: parent})
			id = ws.ID
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	operations := department("operations", organization)
	finance := department("finance", operations) // no group is filed in it
	payroll := department("payroll", finance)
	sales := department("sales", operations)
	legal := department("legal", organization)
	var salesTeam model.ID
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		g, err := as.Groups().Create(ctx, model.UserGroup{TargetTenantID: tenant, DisplayName: "sales-team", WorkspaceID: sales})
		salesTeam = g.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	person := func(email string, place model.ID) model.ID {
		t.Helper()
		u, err := a.CreateUser(ctx, admin, auth.NewUser{Email: email, DisplayName: email, Password: "dev-password-1", Tenant: tenant, Role: auth.RoleEditor, WorkspaceID: place})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	person("olivia@acme.com", finance)
	mia := person("mia@acme.com", "")
	person("noah@acme.com", "")
	person("ada@acme.com", organization)
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.GroupMembers().Create(ctx, model.UserGroupMember{GroupID: salesTeam, UserID: mia})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	subjectsOf := func(email string) []string {
		t.Helper()
		tok, _, err := a.Login(ctx, email, "dev-password-1", "10.0.0.1")
		if err != nil {
			t.Fatal(err)
		}
		p, err := a.Authenticate(ctx, tok)
		if err != nil {
			t.Fatalf("authenticate: %v", err)
		}
		return p.GroupsIn(tenant)
	}
	expect := func(what string, got []string, in, out []model.ID) {
		t.Helper()
		for _, id := range in {
			if !slices.Contains(got, id.String()) {
				t.Errorf("%s: department %s is not a subject (%v)", what, id, got)
			}
		}
		for _, id := range out {
			if slices.Contains(got, id.String()) {
				t.Errorf("%s: %s is a subject (%v)", what, id, got)
			}
		}
	}
	all := []model.ID{organization, operations, finance, payroll, sales, legal}
	expect("placed in Finance, which has no group", subjectsOf("olivia@acme.com"),
		[]model.ID{finance, operations}, []model.ID{organization, payroll, sales, legal})
	expect("in a group filed in Sales", subjectsOf("mia@acme.com"),
		[]model.ID{sales, operations, salesTeam}, []model.ID{organization, finance, payroll, legal})
	expect("in no department", subjectsOf("noah@acme.com"), nil, all)
	expect("placed at the organization, which is no department", subjectsOf("ada@acme.com"), nil, all)
}
