// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"maps"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// LauncherNow returns p, the principal a session was launched with, holding in tenant the
// groups its account is in now, read by the rule a target that names people is matched with
// (MCPGatewayStore.Launcher): a group counts only for a member of tenant, and an excluded
// account is no member. A grant asked with it after the launch reaches the person through a
// group only while they are still in it. A token is in no group, so a session started with
// one is given nothing through its person's: they bind it instead (RestrictingGroupsIn).
// Everything else of p is kept. A superadmin, or a principal with no account, is returned
// as it is.
func (a *Authenticator) LauncherNow(ctx context.Context, tenant model.TenantID, p Principal) (Principal, error) {
	if p.UserID.IsZero() || p.Superadmin {
		return p, nil
	}
	if p.Kind == KindToken {
		var groups map[model.TenantID][]string
		if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
			var err error
			_, groups, _, err = membershipsOf(ctx, as, tenant, p.UserID, p.actAs)
			return err
		}); err != nil {
			return Principal{}, err
		}
		return p.withRestrictingGroups(groups), nil
	}
	now, err := NewMCPGatewayStore(a.st).Launcher(ctx, tenant, p.UserID)
	if err != nil {
		return Principal{}, err
	}
	groups := maps.Clone(p.groups)
	if groups == nil {
		groups = map[model.TenantID][]string{}
	}
	groups[tenant] = slices.Sorted(maps.Keys(now.Groups))
	p.groups = groups
	return p, nil
}
