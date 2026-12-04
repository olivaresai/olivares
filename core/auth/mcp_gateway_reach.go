// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// MCPLauncher is what the targets that name people ask about the account that
// started a session, read when the session lists or calls and never copied at
// launch: whether the account is a member of the tenant now, and the tenant's
// groups it is in now (its own and every group they are nested under).
type MCPLauncher struct {
	Member bool
	Groups map[string]bool
}

// Matches reports whether target names this launcher: its account, or a group it
// is in. An account that is no longer a member of the tenant matches nothing, so a
// target that outlives a person's membership gives that person's sessions no server.
func (l MCPLauncher) Matches(user model.ID, target MCPGatewayTarget) bool {
	if !l.Member || user.IsZero() {
		return false
	}
	switch target.Kind {
	case MCPTargetUser:
		return target.ID == user.String()
	case MCPTargetGroup:
		return l.Groups[target.ID]
	}
	return false
}

// Launcher reads who user is in tenant now, by the rule a sign-in is resolved with
// (loadGrants): a group counts only for an account that is itself a member of the
// tenant, and an account the tenant excludes is no member. An unknown account is
// no member; a store that cannot answer is an error, never "no member".
func (s *MCPGatewayStore) Launcher(ctx context.Context, tenant model.TenantID, user model.ID) (MCPLauncher, error) {
	if err := mcpGatewayTenant(tenant); err != nil {
		return MCPLauncher{}, err
	}
	var out MCPLauncher
	if user.IsZero() {
		return out, nil
	}
	err := s.st.AuthView(ctx, func(as store.AuthScope) error {
		// A superadmin is not passed on: a group reaches a session through its
		// launcher's membership of this tenant, not through a deployment role.
		grants, groups, _, err := loadGrants(ctx, as, user, false)
		if err != nil {
			return err
		}
		if _, member := grants[tenant]; !member {
			return nil
		}
		excluded, err := subjectExcluded(ctx, as, tenant, user)
		if err != nil || excluded {
			return err
		}
		out.Member = true
		out.Groups = make(map[string]bool, len(groups[tenant]))
		for _, id := range groups[tenant] {
			out.Groups[id] = true
		}
		return nil
	})
	if err != nil {
		return MCPLauncher{}, err
	}
	return out, nil
}
