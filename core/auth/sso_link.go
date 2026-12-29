// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"maps"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// An administrator can change the address of a person up to their own role, over SCIM. A sign-in
// at the identity provider finds an account by its address once and is linked to it from then on,
// so whoever has that address at the provider gets the account. That is within the role the
// administrator has over the person, until the person is given a role above it: the link would then
// open an owner's account to somebody whom no owner let in.
//
// So the account says when its address, or its link, comes from a credential below an owner's
// (User.AddressUnconfirmed, User.SsoLinkUnconfirmed), and while the person's role is above an
// administrator's in any organization, or a grant or the policy lets them do more than one
// (raisedAwaitsOwner), neither opens it: not at a sign-in, and not with a session
// or a passkey from before. The person's password does. An owner confirms the address, which ends a
// link of this kind too, and the right identity can then be linked (confirmSignIn).

// signInUnconfirmed reports whether method opens u's account by an address or a link that no owner
// confirmed.
func signInUnconfirmed(u model.User, method sessionLoginMethod) bool {
	if u.SsoSubject == "" {
		return u.AddressUnconfirmed && method == federatedLogin
	}
	return u.SsoLinkUnconfirmed && method != passwordLogin
}

// signInAwaitsOwner reports whether method does not open u's account, with these grants, until an
// owner confirms the account's address.
func signInAwaitsOwner(u model.User, grants map[model.TenantID]string, method sessionLoginMethod) bool {
	if !signInUnconfirmed(u, method) {
		return false
	}
	above := u.IsSuperadmin
	for _, role := range grants {
		above = above || !RoleCovers(RoleAdmin, role)
	}
	return above
}

// raisedAwaitsOwner is signInAwaitsOwner for a person whom a scoped grant or the policy of an
// organization, and no role, lets do more than an administrator (raised_person.go). It asks only about an
// account that method opens by what no owner confirmed. Not to be called inside a transaction.
func (a *Authenticator) raisedAwaitsOwner(ctx context.Context, user model.ID, method sessionLoginMethod) (bool, error) {
	if a.raisedPerson == nil || method == passwordLogin {
		return false, nil
	}
	people := map[model.TenantID][]Principal{}
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		clear(people)
		u, err := as.Users().Get(ctx, user)
		if err != nil || !signInUnconfirmed(u, method) {
			return err
		}
		roles, subjects, confined, err := loadGrants(ctx, as, user, u.IsSuperadmin)
		if err != nil {
			return err
		}
		for tenant := range roles {
			if isTenantScope(tenant) {
				people[tenant] = requestPrincipals(user, tenant, roles, subjects, confined)
			}
		}
		return nil
	}); err != nil {
		return false, err
	}
	for tenant, person := range people {
		if raised, err := a.raisedPerson(ctx, tenant, RoleAdmin, person); err != nil || raised {
			return raised, err
		}
	}
	return false, nil
}

// sessionBeganWith is the method s was signed in with: the first of its methods, which every
// session writer puts there (mintSession).
func sessionBeganWith(s model.AuthSession) sessionLoginMethod {
	if len(s.AMR) == 0 {
		return ""
	}
	return sessionLoginMethod(s.AMR[0])
}

// signInAwaitsOwnerError refuses a sign-in that signInAwaitsOwner names. It unwraps to
// ErrInvalidCredentials, so a passkey is refused like a wrong one, while the journal and the ledger
// of a sign-in through the provider say what is missing.
type signInAwaitsOwnerError struct{}

func (signInAwaitsOwnerError) Error() string { return ErrInvalidCredentials.Error() }
func (signInAwaitsOwnerError) Unwrap() error { return ErrInvalidCredentials }

// userAwaitsOwner is signInAwaitsOwner for the stored account.
func userAwaitsOwner(ctx context.Context, as store.AuthScope, user model.ID, method sessionLoginMethod) (bool, error) {
	if method == passwordLogin {
		return false, nil
	}
	u, err := as.Users().Get(ctx, user)
	if err != nil || !u.AddressUnconfirmed && !u.SsoLinkUnconfirmed {
		return false, err
	}
	grants, _, _, err := loadGrants(ctx, as, user, u.IsSuperadmin)
	return err == nil && signInAwaitsOwner(u, grants, method), err
}

// actsAsOwner reports whether actor has an owner's authority in tenant, or the server's.
func actsAsOwner(actor Principal, tenant model.TenantID) bool {
	return checkRoleCeiling(actor, tenant, RoleOwner) == nil
}

// confirmSignIn records that an owner of tenant, or the server's administrator with none, stands behind
// u's address, and with endLink ends the account's link to the identity provider with everything that
// could have been registered through it (retireWaysIn). The next sign-in at the provider with that
// address is then linked again. It returns the account as written, and what it ended with the link (nil
// when it ended none). The caller has checked actsAsOwner and holds the account's authority lock.
func confirmSignIn(ctx context.Context, as store.AuthScope, actor Principal, u model.User, tenant model.TenantID, endLink bool) (written model.User, ended map[string]any, err error) {
	endLink = endLink && u.SsoSubject != ""
	if !u.AddressUnconfirmed && !endLink {
		return u, nil, nil
	}
	if endLink {
		if ended, err = retireWaysIn(ctx, as, u.ID); err != nil {
			return model.User{}, nil, err
		}
		u.SsoSubject, u.SsoLinkUnconfirmed = "", false
	}
	u.AddressUnconfirmed = false
	if written, err = as.Users().Update(ctx, u); err != nil {
		return model.User{}, nil, err
	}
	meta := map[string]any{"ended_sso_link": endLink}
	maps.Copy(meta, ended)
	if !tenant.IsZero() {
		meta["tenant"] = tenant.String()
	}
	return written, ended, metaAudit(ctx, as, actor, "sso.user.address_confirmed", "core.user", u.ID, meta)
}
