// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A person can do more than their role says, by a scoped grant or by the organization's policy. Whoever
// gives a way into their account, a password, a link, another address, or the end of the second factor,
// could then sign in as somebody who can do more than they can. So that takes an owner, as it does when
// the role itself is above the actor's (checkPersonCeiling, which sees roles only).

// SetRaisedPersonProbe installs the answer to whether the policy raises a person of tenant above their role,
// or a grant that reaches them (to them, their role, a group or a department) gives what role does not. core/auth
// can read neither. person is what EndWaysInRaisedByPolicy tells of them. Call it once, before serving. nil,
// as in a build that writes no grants and no such policy, asks nothing.
func (a *Authenticator) SetRaisedPersonProbe(probe func(ctx context.Context, tenant model.TenantID, role string, person []Principal) (bool, error)) {
	a.raisedPerson = probe
}

// raisedAnswer is what was answered about a person before somebody gives a way into their account.
type raisedAnswer struct {
	asked    bool // false when an owner acts, or when nothing here raises anybody
	raised   bool
	user     model.ID
	role     string
	subjects []string
}

// askRaised asks whether a grant or the policy lets the person whom who names do more in tenant than their
// role and ceiling, a role. joining is the role that the act gives a person who is no member ("" when it
// gives none). The grants live in the organization's own partition and the accounts in the server's, so it
// is asked right before the write, which holds the answer to the person it finds (refuse). Not to be called
// inside a transaction.
func (a *Authenticator) askRaised(ctx context.Context, actor Principal, tenant model.TenantID, ceiling, joining string, who func(context.Context, store.AuthScope) (model.ID, error)) (raisedAnswer, error) {
	var answer raisedAnswer
	if a.raisedPerson == nil || !isTenantScope(tenant) || actsAsOwner(actor, tenant) {
		return answer, nil
	}
	var person []Principal
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		answer, person = raisedAnswer{asked: true}, nil
		user, err := who(ctx, as)
		if err != nil || user.IsZero() {
			return err
		}
		u, err := as.Users().Get(ctx, user)
		if err != nil {
			return err
		}
		roles, subjects, confined, err := loadGrants(ctx, as, user, u.IsSuperadmin)
		if err != nil {
			return err
		}
		if _, member := roles[tenant]; !member && joining != "" {
			roles[tenant] = joining
		}
		answer.user, answer.role, answer.subjects = user, roles[tenant], subjects[tenant]
		if actor.Kind != KindUser || actor.UserID != user { // nobody is above themselves
			person = requestPrincipals(user, tenant, roles, subjects, confined)
		}
		return nil
	}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return raisedAnswer{asked: true}, nil // the write says who is not there
		}
		return raisedAnswer{}, err
	}
	if len(person) == 0 {
		return answer, nil
	}
	var err error
	if answer.raised, err = a.raisedPerson(ctx, tenant, ceiling, person); err != nil {
		return raisedAnswer{}, err
	}
	return answer, nil
}

// refuse refuses act on user, who has role and subjects in tenant now, when a grant or the policy raises
// them, or when they are not who was asked about: another person, another role, or a group since.
func (r raisedAnswer) refuse(user model.ID, role string, subjects []string, act string) error {
	if !r.asked || !r.raised && r.user == user && r.role == role &&
		!slices.ContainsFunc(subjects, func(s string) bool { return !slices.Contains(r.subjects, s) }) {
		return nil
	}
	return &RoleCeilingRefusal{
		Case:    RoleCeilingDirectory,
		message: "auth: cannot " + act + " a person who holds more than their role by a grant or by the organization's policy",
	}
}

// roleOf is actor's role in tenant, "" when they have none.
func roleOf(actor Principal, tenant model.TenantID) string {
	role, _ := actor.RoleIn(tenant)
	return role
}

// thisPerson names user to askRaised.
func thisPerson(user model.ID) func(context.Context, store.AuthScope) (model.ID, error) {
	return func(context.Context, store.AuthScope) (model.ID, error) { return user, nil }
}

// requestPrincipals are the principals that the requests of user can carry in tenant: first the person
// signed in, and then an API token of each role they can give one.
func requestPrincipals(user model.ID, tenant model.TenantID, roles map[model.TenantID]string, subjects map[model.TenantID][]string, confined map[model.TenantID]model.ID) []Principal {
	person := []Principal{newPrincipal(KindUser, user, "", false, "", roles, subjects).withConfinements(confined)}
	for _, r := range BuiltinRoles {
		if RoleCovers(roles[tenant], r) {
			person = append(person, newPrincipal(KindToken, user, "", false, "", map[model.TenantID]string{tenant: r}, nil).withConfinements(confined))
		}
	}
	return person
}
