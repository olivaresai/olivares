// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A token administers when it reaches every organization, or when its role is one that
// changes other people's: the two answers must never part.
func TestAnAdministrativeTokenIsOneWhoseRoleChangesOtherPeoples(t *testing.T) {
	administers := map[string]bool{
		auth.RoleViewer: false, auth.RoleMember: false, auth.RoleEditor: false,
		auth.RoleAdmin: true, auth.RoleOwner: true,
		"": false, "keeper": false,
	}
	for role, want := range administers {
		if got := auth.AdministrativeToken(role, false); got != want {
			t.Errorf("AdministrativeToken(%q, false) = %v, want %v", role, got, want)
		}
		if grants := auth.RoleGrants(role, "membership:write"); grants != want {
			t.Errorf("RoleGrants(%q, membership:write) = %v, want %v", role, grants, want)
		}
		if !auth.AdministrativeToken(role, true) {
			t.Errorf("a superadmin token with the role %q does not administer", role)
		}
	}
}

// ownerGrant is a scoped engine that grants one permission to one person's API tokens, or that
// cannot answer.
type ownerGrant struct {
	owner model.ID
	perm  auth.Permission
	err   error
}

func (g ownerGrant) Scoped(_ context.Context, req auth.Request) (auth.ScopedDecision, error) {
	if req.Principal.Kind == auth.KindToken && req.Principal.UserID == g.owner && req.Permission == g.perm {
		return auth.ScopedDecision{Effect: auth.EffectGrant}, g.err
	}
	return auth.ScopedDecision{}, g.err
}

// Whatever its role, a token keeps the grants made to its owner, so it administers when one of
// them lets its owner administer something or change people, their roles or the organization's
// tokens. An engine that cannot answer counts as one that does.
func TestATokenAdministersByWhatItsOwnerWasGranted(t *testing.T) {
	owner, tenant := model.NewID(), model.NewTenantID()
	for _, c := range []struct {
		name   string
		engine auth.ScopedAuthorizer
		want   bool
	}{
		{"no engine", nil, false},
		{"no grant", ownerGrant{owner: owner}, false},
		{"a resource to administer", ownerGrant{owner: owner, perm: "agent:admin"}, true},
		{"the members' roles", ownerGrant{owner: owner, perm: "membership:write"}, true},
		{"the members", ownerGrant{owner: owner, perm: "user:write"}, true},
		{"the organization's tokens", ownerGrant{owner: owner, perm: "token:write"}, true},
		{"a resource to work with", ownerGrant{owner: owner, perm: "agent:write"}, false},
		{"the ledger to read", ownerGrant{owner: owner, perm: "audit:read"}, false},
		{"another person's grant", ownerGrant{owner: model.NewID(), perm: "agent:admin"}, false},
		{"an engine that cannot answer", ownerGrant{err: errors.New("no policy snapshot")}, true},
	} {
		az := auth.NewAuthorizer(nil, auth.WithScopedGrants(c.engine))
		if got := az.GrantsAdminister(context.Background(), owner, tenant, auth.RoleViewer); got != c.want {
			t.Errorf("%s: GrantsAdminister = %v, want %v", c.name, got, c.want)
		}
	}
	if (*auth.Authorizer)(nil).GrantsAdminister(context.Background(), owner, tenant, auth.RoleViewer) {
		t.Error("without an authorizer a grant administers")
	}
}

// signedIn is a person of an organization with the step-up policy passkey, signed in with a
// password, and a program's API token with the same role.
type signedIn struct {
	a                *auth.Authenticator
	st               store.Store
	user             model.ID
	session, program string
}

func newSignedIn(t *testing.T, ctx context.Context, role string) signedIn {
	t.Helper()
	st := testStore(t)
	p := signedIn{a: auth.NewAuthenticator(st, nil), st: st}
	super := mustSuperadmin(t, ctx, p.a)
	tenant := provisionTenant(t, st, "acme")
	person, err := p.a.CreateUser(ctx, super, auth.NewUser{Email: "person@acme.com", Password: "person-pass-1", Tenant: tenant, Role: role})
	if err != nil {
		t.Fatal(err)
	}
	p.user = person.ID
	if p.session, _, err = p.a.Login(ctx, "person@acme.com", "person-pass-1", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if p.program, _, err = p.a.IssueToken(ctx, super, auth.TokenSpec{Name: "automation", BoundTenant: tenant, Role: role}); err != nil {
		t.Fatal(err)
	}
	setStepUpPolicy(t, ctx, st, auth.StepUpPasskey)
	p.a.ReloadStepUp() // written past the engine, which has kept the setting since it issued the token
	return p
}

func (p signedIn) principal(t *testing.T, ctx context.Context) auth.Principal {
	t.Helper()
	person, err := p.a.Authenticate(ctx, p.session)
	if err != nil {
		t.Fatal(err)
	}
	return person
}

// exchange is one the person takes part in: the role of the token it gives, and whether the
// person is asked for the step-up first.
type exchange struct {
	name string
	req  auth.ExchangeRequest
	role string
	asks bool
}

func exchangeOf(subject, actor string, scope ...string) auth.ExchangeRequest {
	req := accessReq(subject)
	req.Scope = scope
	if actor != "" {
		req.ActorToken, req.ActorTokenType = actor, auth.TokenTypeAccessToken
	}
	return req
}

// check makes every exchange below the step-up, where a refused one stores no token, and again
// once the person has stepped up, where each one gives its token.
func (p signedIn) check(t *testing.T, ctx context.Context, az *auth.Authorizer, exchanges []exchange) {
	t.Helper()
	person := p.principal(t, ctx)
	for _, e := range exchanges {
		e.req.Authorizer = az
		before := storedTokens(t, ctx, p.st)
		res, err := p.a.ExchangeToken(ctx, person, e.req)
		switch {
		case e.asks:
			if !errors.Is(err, auth.ErrStepUpRequired) {
				t.Errorf("%s, below the step-up: err = %v, want ErrStepUpRequired", e.name, err)
			}
			if after := storedTokens(t, ctx, p.st); !slices.Equal(before, after) {
				t.Errorf("%s: a refused exchange left the tokens %v, want %v", e.name, after, before)
			}
		case err != nil || res.Stored.Role != e.role:
			t.Errorf("%s, below the step-up: role = %q, err = %v, want %q", e.name, res.Stored.Role, err, e.role)
		}
	}

	if _, err := p.a.ElevateSession(ctx, person, "webauthn", auth.AAL3); err != nil {
		t.Fatal(err)
	}
	person = p.principal(t, ctx)
	for _, e := range exchanges {
		e.req.Authorizer = az
		if res, err := p.a.ExchangeToken(ctx, person, e.req); err != nil || res.Stored.Role != e.role {
			t.Errorf("%s, after the step-up: role = %q, err = %v, want %q", e.name, res.Stored.Role, err, e.role)
		}
	}
}

// The step-up is asked of the person whose session is exchanged, also when another credential
// acts for them, and only for a token that administers. A refused exchange stores no token, and
// the same session gets every one of them once its person has stepped up.
func TestAnExchangedSessionMeetsTheStepUpOfTheTokenItAsksFor(t *testing.T) {
	ctx := context.Background()
	p := newSignedIn(t, ctx, auth.RoleAdmin)
	p.check(t, ctx, nil, []exchange{
		{"everything the session may do", exchangeOf(p.session, ""), auth.RoleAdmin, true},
		{"the administrator scope", exchangeOf(p.session, "", "admin"), auth.RoleAdmin, true},
		{"everything, for a program acting for the person", exchangeOf(p.session, p.program), auth.RoleAdmin, true},
		{"the write scope", exchangeOf(p.session, "", "write"), auth.RoleEditor, false},
		{"the read scope", exchangeOf(p.session, "", "read"), auth.RoleViewer, false},
		{"a program's own token", exchangeOf(p.program, ""), auth.RoleAdmin, false},
		{"a program's own token, for the person", exchangeOf(p.program, p.session), auth.RoleAdmin, false},
	})
}

// A person who administers by a grant is asked for the step-up whatever scope they ask for,
// because the token keeps the grant. The grant goes with the token's owner: the person acting for
// a program is asked, and a program acting for the person gets a token without it.
func TestAnExchangedSessionMeetsTheStepUpOfItsOwnersGrants(t *testing.T) {
	ctx := context.Background()
	p := newSignedIn(t, ctx, auth.RoleViewer)
	az := auth.NewAuthorizer(nil, auth.WithScopedGrants(ownerGrant{owner: p.user, perm: "agent:admin"}))
	p.check(t, ctx, az, []exchange{
		{"everything the session may do", exchangeOf(p.session, ""), auth.RoleViewer, true},
		{"the read scope", exchangeOf(p.session, "", "read"), auth.RoleViewer, true},
		{"a program's token, for the person", exchangeOf(p.program, p.session), auth.RoleViewer, true},
		{"the read scope, for a program acting for the person", exchangeOf(p.session, p.program, "read"), auth.RoleViewer, false},
		{"a program's own token", exchangeOf(p.program, ""), auth.RoleViewer, false},
	})
}

// storedTokens lists every stored API token, so a test can say that a refusal wrote none.
func storedTokens(t *testing.T, ctx context.Context, st store.Store) []model.ID {
	t.Helper()
	var ids []model.ID
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		rows, _, err := as.Tokens().List(ctx, model.Query{})
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return ids
}
