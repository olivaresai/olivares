// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ClearGroupRole removes the role a group's members are elevated to in the group's
// tenant: the clear of PUT /v1/groups/{id}/role with role "". It is the one clear of
// every build: the licensed ConfigureGroupRole hands role "" here, and a build without
// the Business mapping reaches it directly, because removing a stored
// mapping gives nobody access (docs/editions.md). It can set no role.
//
// The group is read in its STORED tenant (groupInTenant: another tenant's group is
// ErrNotFound), the identity and roster the provisioner owns are untouched, and the
// write is audited as scim.group.role.map with role "". The route's membership:write is
// the caller's authority, up to their own role: a clear takes the role from the group's
// people, so one above the caller's is not theirs to clear (checkGroupCeiling).
func (a *Authenticator) ClearGroupRole(ctx context.Context, actor Principal, tenant model.TenantID, groupID model.ID) (model.UserGroup, error) {
	var out model.UserGroup
	err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		g, err := groupInTenant(ctx, as, tenant, groupID)
		if err != nil {
			return err
		}
		if err := checkGroupCeiling(actor, g, actChangeRole); err != nil {
			return err
		}
		g.MappedRole = ""
		if g, err = as.Groups().Update(ctx, g); err != nil {
			return err
		}
		out = g
		return metaAudit(ctx, as, actor, "scim.group.role.map", "core.user_group", g.ID,
			map[string]any{"role": ""})
	})
	if err != nil {
		return model.UserGroup{}, err
	}
	return out, nil
}
