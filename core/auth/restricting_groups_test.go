// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// boundBy checks the two lists of p: what it is in, which a grant reaches it through, and
// what binds it.
func boundBy(t *testing.T, what string, p auth.Principal, tenant model.TenantID, in, by []model.ID) {
	t.Helper()
	for _, list := range []struct {
		name string
		got  []string
		want []model.ID
	}{{"is in", p.GroupsIn(tenant), in}, {"is bound by", p.RestrictingGroupsIn(tenant), by}} {
		want := make([]string, len(list.want))
		for i, id := range list.want {
			want[i] = id.String()
		}
		slices.Sort(list.got)
		slices.Sort(want)
		if !slices.Equal(list.got, want) {
			t.Errorf("%s %s %v, want %v", what, list.name, list.got, want)
		}
	}
}

// storedToken stores an ordinary token as the server would, for the shapes its issue door
// refuses to mint (a person placed in a department, a token nobody holds).
func storedToken(t *testing.T, st store.Store, row model.APIToken) string {
	t.Helper()
	cred, err := auth.NewCredential(auth.PrefixToken)
	if err != nil {
		t.Fatal(err)
	}
	row.Name, row.Selector, row.SecretHash = "stored", cred.Selector, cred.SecretHash
	if err := st.AuthMutate(t.Context(), func(as store.AuthScope) error {
		_, err := as.Tokens().Create(t.Context(), row)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return cred.Token
}

func authenticated(t *testing.T, a *auth.Authenticator, credential string) auth.Principal {
	t.Helper()
	p, err := a.Authenticate(t.Context(), credential)
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	return p
}

func defaultWorkspace(t *testing.T, st store.Store, tenant model.TenantID) model.ID {
	t.Helper()
	var id model.ID
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(t.Context())
		id = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func newDepartment(t *testing.T, st store.Store, tenant model.TenantID, slug string, parent model.ID) model.ID {
	t.Helper()
	var id model.ID
	if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(t.Context(), model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive, ParentID: parent})
		id = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

// A token is in no group and is bound by those its person is in now: every one they reach by
// nesting, only in the organization the token is for, and as they change.
func TestATokenIsBoundByTheGroupsOfItsPerson(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	acme, other := provisionTenant(t, st, "acme"), provisionTenant(t, st, "other")
	ana, session := mustMember(t, ctx, a, super, acme, "ana@acme.test", auth.RoleEditor)
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Memberships().Create(ctx, model.Membership{UserID: ana, TargetTenantID: other, Role: auth.RoleEditor})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	contractors := authtest.Group(t, st, acme, "Contractors", "contractors", ana).Group.ID
	external := authtest.Group(t, st, acme, "External", "external").Group.ID
	authtest.Nest(t, st, contractors, external)
	authtest.Group(t, st, other, "Elsewhere", "elsewhere", ana)

	token, row, err := a.IssueToken(ctx, session, auth.TokenSpec{Name: "script", BoundTenant: acme, Role: auth.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	both := []model.ID{contractors, external}
	boundBy(t, "Ana signed in", loginPrincipal(t, ctx, a, "ana@acme.test"), acme, both, both)
	p := authenticated(t, a, token)
	boundBy(t, "Ana's token", p, acme, nil, both)
	boundBy(t, "Ana's token in another organization", p, other, nil, nil)
	looked, found, err := a.PrincipalForToken(ctx, row.ID)
	if err != nil || !found {
		t.Fatalf("PrincipalForToken = %v, %v", found, err)
	}
	boundBy(t, "Ana's token as the server simulates it", looked, acme, nil, both)
	if got := p.RestrictingGroupsIn(acme); len(got) > 0 {
		got[0] = "tampered"
		boundBy(t, "Ana's token after its list was written to", p, acme, nil, both)
	}

	// The list is read at every request, not kept from the issue.
	authtest.SetMembers(t, st, contractors)
	interns := authtest.Group(t, st, acme, "Interns", "interns", ana).Group.ID
	boundBy(t, "Ana's token after she moved to Interns", authenticated(t, a, token), acme, nil, []model.ID{interns})

	// A membership row that is gone does not lift what the group forbids while the token lives.
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, _, err := as.Memberships().List(ctx, model.Query{})
		if err != nil {
			return err
		}
		for _, m := range rows {
			if m.UserID == ana && m.TargetTenantID == acme {
				return as.Memberships().Delete(ctx, m.ID)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if p, err := a.Authenticate(ctx, token); err == nil {
		boundBy(t, "Ana's token without her membership", p, acme, nil, []model.ID{interns})
	}
}

// A person placed in a department is bound by its groups and by the department itself; so is
// a token of theirs.
func TestATokenIsBoundByTheDepartmentOfItsPerson(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	acme := provisionTenant(t, st, "acme")
	var finance model.ID
	if err := st.Mutate(ctx, acme, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Finance", Slug: "finance", Status: model.StatusActive})
		finance = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	team := authtest.Group(t, st, acme, "Finance team", "finance-team").Group.ID
	authtest.Edit(t, st, team, func(g *model.UserGroup) { g.WorkspaceID = finance })
	olivia, err := a.CreateUser(ctx, super, auth.NewUser{
		Email: "olivia@acme.test", Password: "password-123", Tenant: acme, Role: auth.RoleEditor, WorkspaceID: finance,
	})
	if err != nil {
		t.Fatal(err)
	}
	both := []model.ID{finance, team}
	boundBy(t, "Olivia signed in", loginPrincipal(t, ctx, a, "olivia@acme.test"), acme, both, both)
	token := storedToken(t, st, model.APIToken{UserID: olivia.ID, BoundTenantID: acme, Role: auth.RoleEditor})
	boundBy(t, "Olivia's token", authenticated(t, a, token), acme, nil, both)
}

// Who a token speaks for decides what binds it: the person it acts for too, everywhere for a
// superadmin's, and nobody when no person holds it.
func TestATokenIsBoundByEverybodyItSpeaksFor(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	acme, other := provisionTenant(t, st, "acme"), provisionTenant(t, st, "other")
	ana, anaSession := mustMember(t, ctx, a, super, acme, "ana@acme.test", auth.RoleEditor)
	bruno, brunoSession := mustMember(t, ctx, a, super, acme, "bruno@acme.test", auth.RoleEditor)
	contractors := authtest.Group(t, st, acme, "Contractors", "contractors", ana).Group.ID
	interns := authtest.Group(t, st, acme, "Interns", "interns", bruno).Group.ID
	issue := func(p auth.Principal) string {
		t.Helper()
		token, _, err := a.IssueToken(ctx, p, auth.TokenSpec{Name: "script", BoundTenant: acme, Role: auth.RoleEditor})
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	delegated, err := a.ExchangeToken(ctx, anaSession, auth.ExchangeRequest{
		SubjectToken: issue(brunoSession), SubjectTokenType: auth.TokenTypeAccessToken,
		ActorToken: issue(anaSession), ActorTokenType: auth.TokenTypeAccessToken,
	})
	if err != nil {
		t.Fatal(err)
	}
	boundBy(t, "Ana's token acting for Bruno", authenticated(t, a, delegated.AccessToken), acme, nil, []model.ID{contractors, interns})

	// A superadmin is in the groups they were put in without being a member anywhere, and
	// their token acts in every organization.
	here := authtest.Group(t, st, acme, "Operators", "operators").Group.ID
	there := authtest.Group(t, st, other, "Operators", "operators").Group.ID
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		for _, id := range []model.ID{here, there} {
			if _, err := as.GroupMembers().Create(ctx, model.UserGroupMember{GroupID: id, UserID: super.UserID}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	system, _, err := a.IssueToken(ctx, super, auth.TokenSpec{Name: "system", Superadmin: true})
	if err != nil {
		t.Fatal(err)
	}
	p := authenticated(t, a, system)
	boundBy(t, "a superadmin's token here", p, acme, nil, []model.ID{here})
	boundBy(t, "a superadmin's token there", p, other, nil, []model.ID{there})

	boundBy(t, "a token nobody holds", authenticated(t, a, storedToken(t, st, model.APIToken{BoundTenantID: acme, Role: auth.RoleEditor})), acme, nil, nil)
}

// A superadmin's token acts in every organization, and in each of them only where its holder
// may act now.
func TestASuperadminsTokenIsConfinedWhereItsHolderIs(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	acme, other := provisionTenant(t, st, "acme"), provisionTenant(t, st, "other")
	token, _, err := a.IssueToken(ctx, super, auth.TokenSpec{Name: "system", Superadmin: true})
	if err != nil {
		t.Fatal(err)
	}
	finance := newDepartment(t, st, acme, "finance", defaultWorkspace(t, st, acme))
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Memberships().Create(ctx, model.Membership{UserID: super.UserID, TargetTenantID: acme, Role: auth.RoleAdmin, WorkspaceID: finance})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	person, found, err := a.PrincipalForUser(ctx, super.UserID.String(), auth.AAL3)
	if err != nil || !found {
		t.Fatalf("PrincipalForUser = %v, %v", found, err)
	}
	for name, p := range map[string]auth.Principal{"the superadmin": person, "their token": authenticated(t, a, token)} {
		if place, _ := p.ConfinedWorkspaceIn(acme); place != finance {
			t.Errorf("%s is confined to %q where they were placed in a department, want %q", name, place, finance)
		}
		if place, confined := p.ConfinedWorkspaceIn(other); confined {
			t.Errorf("%s is confined to %q where nobody placed them", name, place)
		}
	}
}

// A delegation grants through the groups its handle was minted with and is bound by those of
// now, whichever credential it was made from.
func TestADelegatedRequestIsBoundByTheGroupsOfNow(t *testing.T) {
	f := newDelegFixture(t)
	token, _, err := f.a.IssueToken(f.ctx, authenticated(t, f.a, f.subjectSession), auth.TokenSpec{Name: "script", BoundTenant: f.tenant, Role: auth.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []struct {
		name, credential string
		in               []model.ID
	}{
		{"a sign-in", f.subjectSession, []model.ID{f.groupID}},
		{"a token", token, nil},
	} {
		handle, _, err := f.a.MintDelegationHandle(f.ctx, f.admin, auth.MintDelegationRequest{
			SubjectToken: source.credential, PEPServiceID: f.serviceA.ID, Operations: []string{"messages"},
		})
		if err != nil {
			t.Fatalf("%s: mint: %v", source.name, err)
		}
		joined := createGroupWithMember(t, f.ctx, f.st, f.tenant, f.subjectUserID)
		verified, err := f.a.VerifyAndClaimDelegation(f.ctx, f.pepA, handleProof(handle), freshPresented("n-"+strings.ReplaceAll(source.name, " ", "-"), "messages"))
		if err != nil {
			t.Fatalf("%s: verify: %v", source.name, err)
		}
		boundBy(t, "a request delegated from "+source.name, auth.PrincipalForDelegation(verified), f.tenant, source.in, []model.ID{f.groupID, joined})
		authtest.SetMembers(t, f.st, joined)
	}
}

// A session a token starts is bound as the token is, through every change of its person's
// groups and without ending for one; and a grant asked for it after the launch finds it in
// no group.
func TestASessionStartedWithATokenIsBoundByTheGroupsOfNow(t *testing.T) {
	f := newOwnerAccessFixture(t, nil)
	ctx, acme := t.Context(), f.tenants[0]
	contractors := authtest.Group(t, f.st, acme, "Contractors", "contractors", f.user.ID).Group.ID
	token, _, err := f.a.IssueToken(ctx, f.launcher, auth.TokenSpec{Name: "script", BoundTenant: acme, Role: auth.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	launcher := authenticated(t, f.a, token)
	scope := f.scopes[0]
	scope.RunRef = "started-with-a-token"
	bearer, err := f.issuer.Mint(ctx, launcher, scope)
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string, by ...model.ID) {
		t.Helper()
		p, _, err := f.issuer.Resolve(ctx, bearer)
		if err != nil {
			t.Fatalf("%s: the session ended: %v", when, err)
		}
		boundBy(t, when+": the session", p, acme, nil, by)
		now, err := f.a.LauncherNow(ctx, acme, launcher)
		if err != nil {
			t.Fatal(err)
		}
		boundBy(t, when+": its launcher", now, acme, nil, by)
	}
	check("at the launch", contractors)
	interns := authtest.Group(t, f.st, acme, "Interns", "interns", f.user.ID).Group.ID
	check("after joining Interns", contractors, interns)
	authtest.SetMembers(t, f.st, contractors)
	check("after leaving Contractors", interns)
}
