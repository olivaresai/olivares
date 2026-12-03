// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ReadScopes answers where the caller of mc holds perm, by scope and not by role names (a
// reader of other people's records reads only what their own scope covers): orgWide when the
// caller's scope is the whole organization (the superadmin, a built-in organization role that
// carries perm, a grant at the organization's scope that carries it); otherwise the slugs of
// the departments where a grant that applies to the caller carries perm, with every department
// nested under them. A caller with neither gets (false, empty): they read nobody else's.
func (m *Module) ReadScopes(ctx context.Context, mc api.ModuleContext, perm auth.Permission) (bool, map[string]bool, error) {
	actor, tenant := mc.Principal, mc.Tenant
	if actor.Superadmin {
		return true, nil, nil
	}
	if role, ok := actor.RoleIn(tenant); ok {
		for _, p := range auth.RoleResourcePerms(role) {
			if p == perm {
				return true, nil, nil
			}
		}
	}
	if m.data == nil {
		return false, map[string]bool{}, nil
	}
	orgWide, departments := false, map[string]bool{}
	err := m.data.View(ctx, tenant, func(sc store.Scope) error {
		grants, err := loadScopedGrants(ctx, sc)
		if err != nil {
			return err
		}
		roles, err := loadCustomRoles(ctx, sc)
		if err != nil {
			return err
		}
		groups, err := loadPermGroups(ctx, sc)
		if err != nil {
			return err
		}
		roots := map[string]bool{}
		for _, g := range grants {
			if !grantAppliesToActor(g, actor, tenant) || !effectivePermsOfGrant(g, roles, groups)[string(perm)] {
				continue
			}
			switch g.Scope.Tree {
			case scopeTenant:
				orgWide = true
				return nil
			case scopeWorkspace:
				roots[g.Scope.Ref] = true
			}
		}
		if len(roots) == 0 {
			return nil
		}
		byID := map[model.ID]model.Workspace{}
		q := model.Query{Limit: 500}
		for {
			page, next, err := sc.Workspaces().List(ctx, q)
			if err != nil {
				return err
			}
			for _, ws := range page {
				byID[ws.ID] = ws
			}
			if !next.HasMore || next.Cursor == "" || next.Cursor == q.Cursor {
				break
			}
			q.Cursor = next.Cursor
		}
		for _, ws := range byID {
			seen := map[model.ID]bool{}
			for at := ws; ; {
				if roots[at.Slug] {
					departments[ws.Slug] = true
					break
				}
				parent, ok := byID[at.ParentID]
				if at.ParentID.IsZero() || !ok || seen[at.ParentID] {
					break
				}
				seen[at.ParentID] = true
				at = parent
			}
		}
		return nil
	})
	if err != nil {
		return false, nil, err
	}
	if orgWide {
		return true, nil, nil
	}
	return false, departments, nil
}
