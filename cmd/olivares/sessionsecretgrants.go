// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"slices"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
)

// sessionSecretGrants answers the sessions module's question, which secrets that agents use
// a grant gives a launcher, with the governance module's grants and the server's authorizer.
// It names them and opens no value. The two modules do not know each other:
// governance owns the grant, sessions what a run keeps of it, and this is where they meet.
type sessionSecretGrants struct {
	gov   *governance.Module
	authz *auth.Authorizer
	// person rebuilds the account a principal stands for as the server knows it now: its
	// roles, its groups and its standing, read from the store as a sign-in reads them. It
	// answers false for an account that is absent, disabled or suspended. nil asks the
	// principal as it was made, and nothing else.
	person func(ctx context.Context, user model.ID) (auth.Principal, bool, error)
	// authr reads who is in which group now: the principal a run was launched with keeps the
	// groups of its launch, and the question about it is asked again with the groups of
	// today (Authenticator.LauncherNow). nil leaves that question out.
	authr *auth.Authenticator
}

var _ sessions.SessionSecretGrants = sessionSecretGrants{}

// GrantedTo answers what a grant gives launcher now. The question is asked up to three
// times, and a secret is given only where every answer names it: of the principal as it
// was made, so that nothing the launch's own credential did not reach is given; of that
// principal with the groups the person is in now (Authenticator.LauncherNow), so a person
// who left the group a grant was made to is given nothing through it; and of
// the person as the server knows them now. A session keeps the principal its launch
// carried, with the groups of that sign-in, and asks this at every use of a secret: a
// person who left a group, or whose account was disabled or removed since, is given
// nothing at the next use, and a group they joined after the launch gives that session
// nothing.
func (g sessionSecretGrants) GrantedTo(ctx context.Context, tenant model.TenantID, launcher auth.Principal) ([]sessions.GrantedSecret, error) {
	// Secret grants and group/account standing are organization policy; evaluate them
	// with engine authority so a workspace-confined launcher (e.g., a member or editor
	// placed in a department) does not lose department-granted secrets during POST /runs
	// or resume.
	ctx = api.EngineAuthority(ctx)
	granted, err := g.grantedTo(ctx, tenant, launcher)
	if err != nil || len(granted) == 0 {
		return granted, err
	}
	if g.authr != nil {
		withGroupsNow, err := g.authr.LauncherNow(ctx, tenant, launcher)
		if err != nil {
			return nil, err
		}
		if granted, err = g.alsoGrantedTo(ctx, tenant, withGroupsNow, granted); err != nil || len(granted) == 0 {
			return granted, err
		}
	}
	if g.person == nil {
		return granted, nil
	}
	now, found, err := g.person(ctx, launcher.UserID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	return g.alsoGrantedTo(ctx, tenant, now, granted)
}

// alsoGrantedTo keeps of granted the secrets a grant also gives p.
func (g sessionSecretGrants) alsoGrantedTo(ctx context.Context, tenant model.TenantID, p auth.Principal, granted []sessions.GrantedSecret) ([]sessions.GrantedSecret, error) {
	also, err := g.grantedTo(ctx, tenant, p)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(granted, func(s sessions.GrantedSecret) bool {
		return !slices.ContainsFunc(also, func(c sessions.GrantedSecret) bool { return c.ID == s.ID })
	}), nil
}

var _ sessions.SessionSecretGrantsOfAccount = sessionSecretGrants{}

// GrantedToAccount answers what a grant gives the account user now, as the server knows it:
// a resume by another person asks it of the session's launcher, whose sign-in it does not
// hold. An account that is absent, disabled or suspended is given nothing. Without the
// server's authenticator there is no account to rebuild, and the question is refused.
func (g sessionSecretGrants) GrantedToAccount(ctx context.Context, tenant model.TenantID, user model.ID) ([]sessions.GrantedSecret, error) {
	ctx = api.EngineAuthority(ctx)
	if g.person == nil {
		return nil, errNoAccountToAsk
	}
	now, found, err := g.person(ctx, user)
	if err != nil || !found {
		return nil, err
	}
	return g.grantedTo(ctx, tenant, now)
}

var _ sessions.SessionSecretGrantsBelowEdition = sessionSecretGrants{}

// GrantedBelowEdition answers which secrets a stored grant names the account user for and
// the running edition does not give, of the account as the server knows it now.
func (g sessionSecretGrants) GrantedBelowEdition(ctx context.Context, tenant model.TenantID, user model.ID) ([]sessions.SecretBelowEdition, error) {
	if g.person == nil {
		return nil, nil
	}
	ctx = api.EngineAuthority(ctx)
	now, found, err := g.person(ctx, user)
	if err != nil || !found {
		return nil, err
	}
	below, err := g.gov.SessionSecretsBelowTheirEdition(ctx, tenant, now)
	if err != nil {
		return nil, err
	}
	out := make([]sessions.SecretBelowEdition, len(below))
	for i, s := range below {
		out[i] = sessions.SecretBelowEdition{GrantedSecret: sessions.GrantedSecret{ID: s.ID, Secret: s.Secret, Env: s.Env, Host: s.Host}, Edition: s.Edition}
	}
	return out, nil
}

// errNoAccountToAsk refuses the grant question of a launcher's account on a server that
// cannot rebuild one.
var errNoAccountToAsk = errors.New("session secret grants: no authenticator is wired to rebuild the launcher's account")

// grantedTo asks each candidate grant of the one door every request passes: the composed
// authorizer, with the deny overlay and the scoped forbids, and its provenance.
func (g sessionSecretGrants) grantedTo(ctx context.Context, tenant model.TenantID, launcher auth.Principal) ([]sessions.GrantedSecret, error) {
	ctx = api.EngineAuthority(ctx)
	granted, err := g.gov.SessionSecretsGrantedTo(ctx, tenant, launcher, func(ctx context.Context, question auth.Request) (bool, auth.DecisionExplanation) {
		decision, why := g.authz.AuthorizeExplanation(api.EngineAuthority(ctx), question)
		return decision.Allow, why
	})
	if err != nil {
		return nil, err
	}
	out := make([]sessions.GrantedSecret, len(granted))
	for i, s := range granted {
		out[i] = sessions.GrantedSecret{ID: s.ID, Secret: s.Secret, Env: s.Env, Host: s.Host}
	}
	return out, nil
}

// wireSessionSecretGrants connects the grant on a secret to the sessions of the people it
// covers: a launch asks what its launcher was granted, and so does every use of the secret
// through the session proxy, of the person as the server knows them now; a
// registration refuses a variable no secret may set and an address the server would not
// add a secret at; and a removed grant stops the sessions that were started under it.
//
// secretStore is read when a registration asks, since the store is opened after this wiring;
// a build with no store wired does not ask.
func wireSessionSecretGrants(gov *governance.Module, sess *sessions.Module, deps *sessions.Dependencies, authr *auth.Authenticator, authz *auth.Authorizer, secretStore func() *auth.SecretStore) {
	if gov == nil || sess == nil || deps == nil || authz == nil {
		return
	}
	grants := sessionSecretGrants{gov: gov, authz: authz, authr: authr}
	if authr != nil {
		// The person's standing entitlement: the principal as it was made is asked too,
		// so this never gives more than the launch's own credential was given.
		grants.person = func(ctx context.Context, user model.ID) (auth.Principal, bool, error) {
			return authr.PrincipalForUser(ctx, user.String(), auth.AAL3)
		}
		// A grant names a group or a department of the organization, never another's.
		gov.UseSessionSecretGroupCheck(authr.GroupInTenant)
	}
	deps.SecretGrants = grants
	gov.UseSessionSecretVariableCheck(sessions.SecretVariableProblem)
	gov.UseSessionSecretAddressCheck(sess.SecretAddressProblem)
	gov.UseSessionSecretStored(func(ctx context.Context, tenant model.TenantID, secret string) (bool, error) {
		st := secretStore()
		if st == nil {
			return true, nil
		}
		_, stored, err := st.Get(ctx, tenant, secret)
		return stored, err
	})
	gov.UseSessionSecretRevoked(func(ctx context.Context, tenant model.TenantID, secret string) {
		sess.StopForRevokedSecret(ctx, tenant, secret)
	})
}
