// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// endGivenWaysIn runs before a change made by hand gives a member role in tenant. If that puts them above
// an administrator, what they were given to sign in with and have not made their own ends: the links of a
// pending invitation, and a password they still have to replace, with everything else that opens the
// account but the identity provider (endPassword). Whoever gave it was held to the role the person had
// then (checkPersonCeiling), and who raises them does not see that it is still out there. The invitation
// itself stays: a new link of it, or a new password, takes the role the person has by then
// (checkInvitedCeiling, ResetMemberPassword).
//
// A person who replaced the password keeps it and everything else, because it is theirs. So does one whose
// account tenant does not hold (heldBy): no administrator of tenant can have given it a password.
// endLocalWaysIn is the counterpart for a role that a sign-in or a connector gives.
//
// For a group that an admin-capable scoped grant names, role is the owner's (groupJoin.raises): whoever
// holds such a grant can pass its authority on.
//
// The caller writes the role in the same transaction and holds the account's authority lock
// (prepareUserAuthorityWrite).
func endGivenWaysIn(ctx context.Context, as store.AuthScope, actor Principal, user model.ID, tenant model.TenantID, role string) error {
	if RoleCovers(RoleAdmin, role) {
		return nil
	}
	u, err := as.Users().Get(ctx, user)
	if err != nil {
		return err
	}
	grants, _, _, err := loadGrants(ctx, as, user, u.IsSuperadmin)
	if err != nil {
		return err
	}
	if now, member := grants[tenant]; !member || !RoleCovers(RoleAdmin, now) {
		return nil
	}
	invites, err := tenantInvites(ctx, as, u.Email, tenant)
	if err != nil {
		return err
	}
	links := 0
	for _, inv := range invites {
		if inv.AcceptedAt != nil {
			continue
		}
		unknown, err := NewCredential(PrefixInvite)
		if err != nil {
			return err
		}
		inv.Selector, inv.SecretHash = unknown.Selector, unknown.SecretHash
		if _, err := as.Invites().Update(ctx, inv); err != nil {
			return err
		}
		links++
	}
	ended := map[string]any{}
	if u.PasswordChangeRequired && heldBy(u, tenant) {
		if ended, err = endPassword(ctx, as, u); err != nil {
			return err
		}
	} else if links == 0 {
		return nil
	}
	ended["tenant"], ended["retired_invitation_links"] = tenant.String(), links
	return metaAudit(ctx, as, actor, "user.local_sign_in_ended", "core.user", user, ended)
}
