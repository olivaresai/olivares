// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// endLocalWaysIn ends the ways into the account that were there before a group, and not the
// person's own role, put them above an administrator, by the role mapped on it or, with granted,
// by an admin-capable scoped grant that names it (raisedByGrant). Whoever gave one was held to the
// role the person had then (checkPersonCeiling), and a group raises it later with nobody looking. What
// ends is the password, the passkeys, the authenticator app and its codes, a pending
// invitation, and every session that did not begin at the identity provider. With given, a
// password that the person was given and never replaced ends them too, whatever their role: a
// person whom the provider signs in needs none.
//
// The password is what says that something is left from before. An account gets a passkey or an
// authenticator app only from a session, and an account with no password has none but the
// provider's. So what the person registers afterwards stays, until they get a password again.
//
// An owner by their own role got it from an owner, who gives them their ways in too
// (endGivenWaysIn ended what they were given before), and an account whose credentials tenant
// does not hold (heldBy) is left alone. The caller holds the account's authority lock
// (prepareUserAuthorityWrite).
func endLocalWaysIn(ctx context.Context, as store.AuthScope, user model.ID, tenant model.TenantID, granted, given bool) error {
	u, err := as.Users().Get(ctx, user)
	if err != nil {
		return err
	}
	if !hasLocalWaysIn(u, tenant) {
		return nil
	}
	m, member, err := membershipOf(ctx, as, user, tenant)
	if err != nil || !member {
		return err
	}
	grants, _, _, err := loadGrants(ctx, as, user, u.IsSuperadmin)
	if err != nil {
		return err
	}
	raised := RoleCovers(RoleAdmin, m.Role) && (granted || !RoleCovers(RoleAdmin, grants[tenant]))
	if !raised && (!given || !u.PasswordChangeRequired) {
		return nil
	}
	// With no password, an invitation opens an account that is not linked to the provider
	// (CompleteStoredSSO links none).
	if err := deleteTenantInvites(ctx, as, u.Email, tenant, false); err != nil {
		return err
	}
	if u.PasswordHash == "" {
		return nil
	}
	ended, err := endPassword(ctx, as, u)
	if err != nil {
		return err
	}
	ended["tenant"] = tenant.String()
	_, err = as.Audit().Append(ctx, model.AuditDraft{
		Actor: model.ActorSystem, ActorKind: model.ActorSystem,
		Action: "user.local_sign_in_ended", TargetKind: "core.user", TargetID: user, Meta: ended,
	})
	return err
}

// hasLocalWaysIn reports whether tenant holds u's account (heldBy) and it may open without the identity
// provider: with a password, or with an invitation while no identity is linked to it.
func hasLocalWaysIn(u model.User, tenant model.TenantID) bool {
	return heldBy(u, tenant) && (u.PasswordHash != "" || u.SsoSubject == "")
}

// endPassword removes u's password and whatever else opens the account but the identity provider, and
// returns what it removed, for the audit (retireWaysIn, whose lock it needs).
func endPassword(ctx context.Context, as store.AuthScope, u model.User) (map[string]any, error) {
	ended, err := retireWaysIn(ctx, as, u.ID, federatedLogin)
	if err != nil {
		return nil, err
	}
	u.PasswordHash, u.PasswordChangeRequired = "", false
	if _, err := as.Users().Update(ctx, u); err != nil {
		return nil, err
	}
	ended["retired_password"] = true
	return ended, nil
}
