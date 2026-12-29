// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ErrOwnPassword refuses an administrator's reset of their own password: a person
// changes their own from the Account menu (Change password), with the current one. Nothing is written.
// Mapped to 409 cannot_reset_own_password.
var ErrOwnPassword = errors.New("auth: your own password is changed from the Account menu (Change password), not reset")

// PasswordResettable reports whether actor, an administrator of tenant, may reset u's
// password (ResetMemberPassword): the organization created the account and holds its
// credentials, the person does not sign in through the organization's single sign-on, or
// by a link that an owner's reset ends (sso_link.go), and for a person of the directory
// actor is an owner. The member roster says it, so the console offers the reset only
// where the engine accepts it.
func PasswordResettable(actor Principal, u model.User, tenant model.TenantID) bool {
	return resettableLink(u, actsAsOwner(actor, tenant)) && heldBy(u, tenant) && checkDirectoryPerson(actor, tenant, u, actResetPassword) == nil
}

// resettableLink reports whether u's link to the identity provider leaves room for a new password: there is
// none, or an administrator set the address it was made by and an owner's reset ends it (confirmSignIn). Any
// other link is the person's own sign-in and stays.
func resettableLink(u model.User, owner bool) bool {
	return u.SsoSubject == "" || owner && u.SsoLinkUnconfirmed
}

// ResetMemberPassword is an administrator's reset of a member's forgotten password: the
// member's account gets the temporary password, which the person replaces with their own
// at the next sign-in; every session of the account ends; and the reset is audited as
// user.set_password with the actor and the member, never the password.
//
// Its passkeys, its authenticator app and the app's recovery codes end too (retireWaysIn),
// and the audit says how many. Whoever knew the forgotten password, or an earlier temporary
// one, could have registered them, and they would open the account after the person chose a
// password of their own and at every role the person gets later. The person registers theirs
// again after the next sign-in.
//
// It is refused, before anything is written, for a caller that is not a person's
// session (ErrUnauthenticated: an API token resets no password), a caller confined to
// a workspace (ErrWorkspaceConfined), an id that is no member of tenant
// (store.ErrNotFound), the caller's own account (ErrOwnPassword), a member above the
// caller's role, or whom a grant or the policy raises (ErrRoleCeiling, raised_person.go),
// a person who signs in through the organization's
// single sign-on (ErrSSOAccount), an account this organization did not create or
// does not hold the credentials of (ErrAccountHasOwnCredentials) and, for a caller who
// is no owner, a person whose role the directory gives (ErrRoleCeiling). The
// administrative step-up is the route's, as for onboarding and the removal of a member.
//
// An owner's reset also confirms the account's address, and ends a link to the provider
// that an administrator's change of address left behind (confirmSignIn).
func (a *Authenticator) ResetMemberPassword(ctx context.Context, actor Principal, tenant model.TenantID, id model.ID, password string) error {
	if actor.Kind != KindUser || actor.CredID.IsZero() {
		return ErrUnauthenticated
	}
	if tenant.IsZero() || tenant.IsSystem() {
		return ErrInvalidToken
	}
	// Answered before the membership read, so a confined caller learns nothing of who
	// is a member.
	if _, confined := actor.ConfinedWorkspaceIn(tenant); confined {
		return ErrWorkspaceConfined
	}
	if len(password) < MinPasswordLen {
		return ErrWeakPassword
	}
	if _, err := a.SCIMGetMember(ctx, tenant, id); err != nil {
		return err
	}
	hash, err := hashPassword(ctx, password)
	if err != nil {
		return err
	}
	raised, err := a.askRaised(ctx, actor, tenant, roleOf(actor, tenant), "", thisPerson(id))
	if err != nil {
		return err
	}
	defer a.forgetPasskeys(id)
	return a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := prepareUserAuthorityWrite(ctx, as, id); err != nil {
			return err
		}
		if _, member, err := membershipOf(ctx, as, id, tenant); err != nil {
			return err
		} else if !member {
			return store.ErrNotFound
		}
		if actor.UserID == id {
			return ErrOwnPassword
		}
		u, err := as.Users().Get(ctx, id)
		if err != nil {
			return err
		}
		grants, subjects, _, err := loadGrants(ctx, as, id, u.IsSuperadmin)
		if err != nil {
			return err
		}
		ceiling := grants[tenant]
		if u.IsSuperadmin {
			ceiling = RoleOwner
		}
		if err := checkPersonCeiling(actor, tenant, ceiling, actResetPassword); err != nil {
			return err
		}
		if err := raised.refuse(id, grants[tenant], subjects[tenant], actResetPassword); err != nil {
			return err
		}
		// An owner's reset is how an address or a link that an administrator set is confirmed
		// (sso_link.go).
		owner := actsAsOwner(actor, tenant)
		if !resettableLink(u, owner) {
			return ErrSSOAccount
		}
		if !heldBy(u, tenant) {
			return ErrAccountHasOwnCredentials
		}
		if err := checkDirectoryPerson(actor, tenant, u, actResetPassword); err != nil {
			return err
		}
		var ended map[string]any
		if owner {
			if u, ended, err = confirmSignIn(ctx, as, actor, u, tenant, u.SsoLinkUnconfirmed); err != nil {
				return err
			}
		}
		if ended == nil { // the end of a link has ended them already
			if ended, err = retireWaysIn(ctx, as, id); err != nil {
				return err
			}
		}
		return setPasswordTx(ctx, as, actor, u, hash, ended)
	})
}
