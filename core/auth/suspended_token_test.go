// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// boundToken stores an ordinary API token bound to tenant, owned by owner and acting for actAs
// (zero for none), as an exchange mints it, and returns its wire string and id.
func boundToken(t *testing.T, ctx context.Context, st store.Store, owner, actAs model.ID, tenant model.TenantID) (string, model.ID) {
	t.Helper()
	cred, err := auth.NewCredential(auth.PrefixToken)
	if err != nil {
		t.Fatal(err)
	}
	var id model.ID
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		tok, err := as.Tokens().Create(ctx, model.APIToken{
			Name: "exchanged", UserID: owner, ActAsUserID: actAs, Selector: cred.Selector, SecretHash: cred.SecretHash,
			BoundTenantID: tenant, Role: auth.RoleEditor,
		})
		id = tok.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return cred.Token, id
}

// unsuspend deletes the suspension of user in tenant, as the Business build's reactivate does.
func unsuspend(t *testing.T, ctx context.Context, st store.Store, user model.ID, tenant model.TenantID) {
	t.Helper()
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, _, err := as.TenantExclusions().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "user_id", Op: model.OpEq, Value: user.String()},
		}})
		if err != nil {
			return err
		}
		for _, x := range rows {
			if x.Kind == model.ExclusionSuspend && x.TargetTenantID == tenant {
				if err := as.TenantExclusions().Delete(ctx, x.ID); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestASuspendedPersonsTokenAuthenticatesNothing (dev, the owner's rule): a token bound to
// a tenant that has suspended its owner, or the person it acts for, does not authenticate at all.
// Taking only its grant away is not enough: the self-only routes (whoami, the caller's own
// profile, vault list and sessions) ask for no grant and would still answer it. The token is
// kept, not revoked: lifting the suspension gives the same token back, as reactivation promises.
// A suspension in another tenant, and another person's token, are untouched.
func TestASuspendedPersonsTokenAuthenticatesNothing(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	acme := provisionTenant(t, st, "acme")
	other := provisionTenant(t, st, "other")
	ivan, err := a.CreateUser(ctx, super, auth.NewUser{Email: "ivan@acme.com", Password: "pw-" + model.NewID().String(), Tenant: acme, Role: auth.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := a.CreateUser(ctx, super, auth.NewUser{Email: "ana@acme.com", Password: "pw-" + model.NewID().String(), Tenant: acme, Role: auth.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	ivanTok, ivanTokID := boundToken(t, ctx, st, ivan.ID, "", acme)
	forIvan, _ := boundToken(t, ctx, st, ana.ID, ivan.ID, acme) // Ana's token, delegated to act for Ivan
	anaTok, _ := boundToken(t, ctx, st, ana.ID, "", acme)
	tokens := map[string]string{"Ivan's token": ivanTok, "Ana's token acting for Ivan": forIvan, "Ana's token": anaTok}

	authenticates := func(when string, names ...string) {
		t.Helper()
		for _, name := range names {
			p, err := a.Authenticate(ctx, tokens[name])
			if err != nil {
				t.Errorf("%s: %s = %v, want it authenticated", when, name, err)
				continue
			}
			if role, ok := p.RoleIn(acme); !ok || role != auth.RoleEditor {
				t.Errorf("%s: %s carries %q (%v) in the tenant, want editor", when, name, role, ok)
			}
		}
	}
	authenticates("before any suspension", "Ivan's token", "Ana's token acting for Ivan", "Ana's token")

	// A suspension in another tenant leaves the tokens bound to this one as they are.
	suspend(t, ctx, st, ivan.ID, other)
	authenticates("Ivan suspended in another tenant", "Ivan's token", "Ana's token acting for Ivan")

	suspend(t, ctx, st, ivan.ID, acme)
	for _, name := range []string{"Ivan's token", "Ana's token acting for Ivan"} {
		if p, err := a.Authenticate(ctx, tokens[name]); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("Ivan suspended: %s = %v (principal %s), want ErrUnauthenticated", name, err, p.UserID)
		}
	}
	// The principal a simulation builds for the token is the one authentication would: none.
	if _, found, err := a.PrincipalForToken(ctx, ivanTokID); err != nil || found {
		t.Errorf("Ivan suspended: PrincipalForToken = found %v, %v; want not found and no error", found, err)
	}
	authenticates("Ivan suspended", "Ana's token")

	// Reactivation: the same tokens, nothing reissued, carry what they carried.
	unsuspend(t, ctx, st, ivan.ID, acme)
	authenticates("Ivan reactivated", "Ivan's token", "Ana's token acting for Ivan", "Ana's token")
	if _, found, err := a.PrincipalForToken(ctx, ivanTokID); err != nil || !found {
		t.Errorf("Ivan reactivated: PrincipalForToken = found %v, %v; want found", found, err)
	}
}

// TestPrincipalsResolvedByIdPIdentityCarryTheSuspension (dev review B2): the principals
// built for a person by their IdP external id (AuthZEN mcp_client) and by their issuer-qualified
// SSO subject apply the person's standing, as PrincipalForUser does: in the tenant that
// suspended them they carry no role.
func TestPrincipalsResolvedByIdPIdentityCarryTheSuspension(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	acme := provisionTenant(t, st, "acme")
	ivan, err := a.CreateUser(ctx, super, auth.NewUser{Email: "ivan@acme.com", Password: "pw-" + model.NewID().String(), Tenant: acme, Role: auth.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		u, err := as.Users().Get(ctx, ivan.ID)
		if err != nil {
			return err
		}
		u.ExternalID, u.SsoSubject = "idp-ivan", "https://idp.example\x1fivan"
		_, err = as.Users().Update(ctx, u)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	resolve := map[string]func() (auth.Principal, bool, error){
		"PrincipalForExternalID": func() (auth.Principal, bool, error) { return a.PrincipalForExternalID(ctx, "idp-ivan", 1) },
		"PrincipalForSSOSubject": func() (auth.Principal, bool, error) {
			return a.PrincipalForSSOSubject(ctx, "https://idp.example\x1fivan", 1)
		},
	}
	for name, get := range resolve {
		p, found, err := get()
		if err != nil || !found {
			t.Fatalf("before the suspension: %s = found %v, %v", name, found, err)
		}
		if _, ok := p.RoleIn(acme); !ok {
			t.Fatalf("before the suspension: %s carries no role in the tenant", name)
		}
	}
	suspend(t, ctx, st, ivan.ID, acme)
	for name, get := range resolve {
		p, found, err := get()
		if err != nil || !found {
			t.Fatalf("suspended: %s = found %v, %v; want the person found", name, found, err)
		}
		if role, ok := p.RoleIn(acme); ok || !p.ExcludedFrom(acme) || !p.SuspendedFrom(acme) {
			t.Errorf("suspended: %s carries %q (%v), excluded %v, suspended %v; want no role, excluded and suspended",
				name, role, ok, p.ExcludedFrom(acme), p.SuspendedFrom(acme))
		}
	}
}
