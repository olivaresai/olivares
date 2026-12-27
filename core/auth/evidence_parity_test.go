// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A decision made from the evidence of a credential is a decision about the principal of its
// request, so both are the same person: the same role, groups, departments and confinement,
// however the organization placed them. Two loaders read them (loadGrants for the request,
// loadPrincipalEvidenceGrants for the evidence), and what only one of them reads is a grant
// or a prohibition that holds on half of the routes.
func TestTheEvidenceOfACredentialIsThePrincipalOfItsRequest(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { testEvidenceParity(t, testStore(t)) })
	t.Run("postgres", func(t *testing.T) {
		st, _ := openLoginCapabilityPostgres(t)
		testEvidenceParity(t, st)
	})
}

func testEvidenceParity(t *testing.T, st store.Store) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	a := auth.NewAuthenticator(st, nil)
	root := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")
	organization := defaultWorkspace(t, st, tenant)
	operations := newDepartment(t, st, tenant, "operations", organization)
	finance := newDepartment(t, st, tenant, "finance", operations)
	payroll := newDepartment(t, st, tenant, "payroll", finance)
	sales := newDepartment(t, st, tenant, "sales", operations)

	group := func(name string, place, parent model.ID, mapped string) model.ID {
		t.Helper()
		id := authtest.Group(t, st, tenant, name, name).Group.ID
		authtest.Edit(t, st, id, func(g *model.UserGroup) { g.WorkspaceID, g.ParentGroupID, g.MappedRole = place, parent, mapped })
		return id
	}
	everyone := group("everyone", "", "", "")
	contractors := group("contractors", "", everyone, "")
	leads := group("leads", "", "", auth.RoleAdmin)
	executives := group("executives", organization, "", "") // placed at the organization, no department
	financeTeam := group("finance-team", finance, everyone, "")
	salesTeam := group("sales-team", sales, "", "")

	for _, who := range []struct {
		name        string
		place       model.ID // the department they are placed in, or none
		in          model.ID // the group they are put in, or none
		superadmin  bool
		nonmember   bool // a superadmin who is no member of the organization
		role        string
		departments []model.ID
		groups      []model.ID
	}{
		{name: "of the whole organization", role: auth.RoleEditor},
		{name: "placed in a department", place: finance, role: auth.RoleEditor,
			departments: []model.ID{finance, operations}, groups: []model.ID{financeTeam, everyone}},
		{name: "placed in a department below another", place: payroll, role: auth.RoleEditor,
			departments: []model.ID{payroll, finance, operations}, groups: []model.ID{financeTeam, everyone}},
		{name: "in a group filed in a department", in: salesTeam, role: auth.RoleEditor,
			departments: []model.ID{sales, operations}, groups: []model.ID{salesTeam}},
		{name: "in a group nested under another", in: contractors, role: auth.RoleEditor, groups: []model.ID{contractors, everyone}},
		{name: "in a group that raises their role", in: leads, role: auth.RoleAdmin, groups: []model.ID{leads}},
		{name: "in a group of the organization", in: executives, role: auth.RoleEditor, groups: []model.ID{executives}},
		{name: "placed in a department and in a group of another", place: finance, in: salesTeam, role: auth.RoleEditor,
			departments: []model.ID{finance, operations, sales}, groups: []model.ID{financeTeam, everyone, salesTeam}},
		{name: "a superadmin who is no member", in: salesTeam, superadmin: true, nonmember: true, role: auth.RoleOwner,
			departments: []model.ID{sales, operations}, groups: []model.ID{salesTeam}},
		{name: "a superadmin placed in a department", place: finance, superadmin: true, role: auth.RoleOwner,
			departments: []model.ID{finance, operations}, groups: []model.ID{financeTeam, everyone}},
	} {
		t.Run(who.name, func(t *testing.T) {
			email := model.NewID().String() + "@acme.test"
			spec := auth.NewUser{Email: email, Password: "password-123", Superadmin: who.superadmin}
			if !who.nonmember {
				spec.Tenant, spec.Role, spec.WorkspaceID = tenant, auth.RoleEditor, who.place
			}
			person, err := a.CreateUser(ctx, root, spec)
			if err != nil {
				t.Fatal(err)
			}
			if !who.in.IsZero() {
				if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
					_, err := as.GroupMembers().Create(ctx, model.UserGroupMember{GroupID: who.in, UserID: person.ID})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			subjects := append(append([]model.ID{}, who.departments...), who.groups...)
			check := func(what string, p auth.Principal, role string, in []model.ID) {
				t.Helper()
				boundBy(t, what, p, tenant, in, subjects)
				got, _ := p.RoleIn(tenant)
				if p.Superadmin { // account-wide: they enter the organization as its owner
					got = auth.RoleOwner
				}
				if got != role {
					t.Errorf("%s has role %q, want %q", what, got, role)
				}
				if place, confined := p.ConfinedWorkspaceIn(tenant); place != who.place || confined == who.place.IsZero() {
					t.Errorf("%s is confined to %q (%v), want %q", what, place, confined, who.place)
				}
			}
			evidence := func(p auth.Principal) auth.Principal {
				t.Helper()
				ref, ok := p.Ref()
				if !ok {
					t.Fatal("the credential has no reference")
				}
				resolved, err := a.ResolvePrincipalScope(ctx, ref, tenant)
				if err != nil {
					t.Fatalf("resolve: %v", err)
				}
				return resolved
			}

			session := loginPrincipal(t, ctx, a, email)
			check("the request", session, who.role, subjects)
			check("its evidence", evidence(session), who.role, subjects)

			token := authenticated(t, a, storedToken(t, st, model.APIToken{UserID: person.ID, BoundTenantID: tenant, Role: auth.RoleEditor}))
			check("a request with their token", token, auth.RoleEditor, nil)
			check("its evidence", evidence(token), auth.RoleEditor, nil)
		})
	}
}

// Where a person is placed cannot be left out of their evidence: when the department tree
// cannot be read, a request is refused and so is its evidence, for the person and for a token
// of theirs alike.
func TestNobodyIsJudgedWhileTheirDepartmentCannotBeRead(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	raw := testStore(t)
	treeless := false
	st := authViewStore{Store: raw, wrap: func(as store.AuthScope) store.AuthScope {
		if treeless {
			return noDepartmentTree{AuthScope: as, AuthPrincipalEvidenceScope: as.(store.AuthPrincipalEvidenceScope), AuthUserAuthorityEvidenceScope: as.(store.AuthUserAuthorityEvidenceScope)}
		}
		return as
	}}
	a := auth.NewAuthenticator(st, nil)
	root := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, raw, "acme")
	finance := newDepartment(t, raw, tenant, "finance", defaultWorkspace(t, raw, tenant))
	filed := authtest.Group(t, raw, tenant, "finance-team", "finance-team").Group.ID
	authtest.Edit(t, raw, filed, func(g *model.UserGroup) { g.WorkspaceID = finance })

	for _, who := range []struct {
		name  string
		place model.ID
		group bool
	}{{"placed", finance, false}, {"grouped", "", true}} {
		email := who.name + "@acme.test"
		person, err := a.CreateUser(ctx, root, auth.NewUser{Email: email, Password: "password-123", Tenant: tenant, Role: auth.RoleEditor, WorkspaceID: who.place})
		if err != nil {
			t.Fatal(err)
		}
		if who.group {
			authtest.SetMembers(t, raw, filed, person.ID)
		}
		login, _, err := a.Login(ctx, email, "password-123", "10.1.1.1")
		if err != nil {
			t.Fatal(err)
		}
		for name, credential := range map[string]string{
			"session": login,
			"token":   storedToken(t, raw, model.APIToken{UserID: person.ID, BoundTenantID: tenant, Role: auth.RoleEditor}),
		} {
			ref, ok := authenticated(t, a, credential).Ref()
			if !ok {
				t.Fatal("the credential has no reference")
			}
			treeless = true
			if _, err := a.Authenticate(ctx, credential); err == nil {
				t.Errorf("%s, %s: a request was served without the department that binds it", who.name, name)
			}
			if _, err := a.ResolvePrincipalScope(ctx, ref, tenant); !errors.Is(err, auth.ErrPrincipalEvidenceUnavailable) {
				t.Errorf("%s, %s: evidence without the department = %v, want unavailable", who.name, name, err)
			}
			treeless = false
			if _, err := a.ResolvePrincipalScope(ctx, ref, tenant); err != nil {
				t.Errorf("%s, %s: evidence once it can be read again = %v", who.name, name, err)
			}
		}
	}
}

// authViewStore gives every auth view of a store through wrap.
type authViewStore struct {
	store.Store
	wrap func(store.AuthScope) store.AuthScope
}

func (s authViewStore) AuthView(ctx context.Context, fn func(store.AuthScope) error) error {
	return s.Store.AuthView(ctx, func(as store.AuthScope) error { return fn(s.wrap(as)) })
}

// noDepartmentTree is an auth view that cannot read the department tree.
type noDepartmentTree struct {
	store.AuthScope
	store.AuthPrincipalEvidenceScope
	store.AuthUserAuthorityEvidenceScope
}

// A session belongs to its person for as long as the organization leaves them where they
// were. Its launcher read again, as when its agent assigns a skill, is the person it was
// started by, in the same department: the session is not ended for a change nobody made.
func TestASessionKeepsItsPersonInTheirDepartment(t *testing.T) {
	for _, who := range []struct {
		name  string
		place bool
	}{{"placed in the department", true}, {"in a group filed in it", false}} {
		t.Run(who.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			st := testStore(t)
			a := auth.NewAuthenticator(st, nil)
			root := mustSuperadmin(t, ctx, a)
			tenant := provisionTenant(t, st, "acme")
			finance := newDepartment(t, st, tenant, "finance", defaultWorkspace(t, st, tenant))
			spec := auth.NewUser{Email: "olivia@acme.test", Password: "password-123", Tenant: tenant, Role: auth.RoleEditor}
			if who.place {
				spec.WorkspaceID = finance
			}
			olivia, err := a.CreateUser(ctx, root, spec)
			if err != nil {
				t.Fatal(err)
			}
			if !who.place {
				team := authtest.Group(t, st, tenant, "finance-team", "finance-team", olivia.ID).Group.ID
				authtest.Edit(t, st, team, func(g *model.UserGroup) { g.WorkspaceID = finance })
			}
			var ended []string
			issuer := auth.NewSessionCredentials(a, func(context.Context, auth.SessionScope) error { return nil },
				func(_ context.Context, _ auth.SessionScope, person string) error {
					ended = append(ended, person)
					return nil
				})
			bearer, err := issuer.Mint(ctx, loginPrincipal(t, ctx, a, "olivia@acme.test"), auth.SessionScope{
				TenantID: tenant, WorkspaceID: finance, FolderRef: "folder", SessionRef: "session", RunRef: "run", Holder: olivia.ID.String(), Fence: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			launcher, err := issuer.AuthenticateLauncher(ctx, bearer)
			if err != nil {
				t.Fatal(err)
			}
			again, _, _, err := a.ResolveSessionLauncherScope(ctx, launcher, tenant)
			if err != nil {
				t.Fatalf("the launcher read again = %v, want the same person", err)
			}
			in := launcher.GroupsIn(tenant)
			subjects := make([]model.ID, len(in))
			for i, id := range in {
				subjects[i] = model.ID(id)
			}
			if len(subjects) == 0 {
				t.Fatal("precondition: the launcher is in no department")
			}
			boundBy(t, "the launcher read again", again, tenant, subjects, subjects)
			if _, _, err := issuer.Resolve(ctx, bearer); err != nil {
				t.Errorf("the session after that = %v, want it still running", err)
			}
			if len(ended) != 0 {
				t.Errorf("the session was ended for %q", ended)
			}
		})
	}
}
