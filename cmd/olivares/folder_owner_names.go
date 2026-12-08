// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// folderOwnerNames reads, with the engine's authority, the names of the people who own
// folders, for the folder listing to name them (sessions.OwnerNames). Only the user ids
// the listing found as owners of the tenant's own folders are asked, so it names a
// person who left too, whose «My files» an administrator still has to find.
func folderOwnerNames(st store.Store) sessions.OwnerNames {
	return func(ctx context.Context, _ model.TenantID, users []model.ID) (map[model.ID]sessions.PersonName, error) {
		out := make(map[model.ID]sessions.PersonName, len(users))
		err := st.AuthView(ctx, func(as store.AuthScope) error {
			for _, id := range users {
				user, err := as.Users().Get(ctx, id)
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				out[id] = sessions.PersonName{DisplayName: user.DisplayName, Email: user.Email}
			}
			return nil
		})
		return out, err
	}
}

// folderActorRoles reads the role label of each user id in tenant ("superadmin",
// "owner", "admin", "editor", "viewer") for owned-folder upgrade notices.
func folderActorRoles(st store.Store) sessions.ActorRoles {
	return func(ctx context.Context, tenant model.TenantID, users []model.ID) (map[model.ID]string, error) {
		out := make(map[model.ID]string, len(users))
		err := st.AuthView(ctx, func(as store.AuthScope) error {
			for _, id := range users {
				user, err := as.Users().Get(ctx, id)
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				if user.IsSuperadmin {
					out[id] = "superadmin"
					continue
				}
				memberships, _, err := as.Memberships().List(ctx, model.Query{
					Filters: []model.Filter{
						{Column: "user_id", Op: model.OpEq, Value: id.String()},
						{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()},
					},
					Limit: 100,
				})
				if err != nil {
					return err
				}
				best := ""
				for _, mem := range memberships {
					if mem.Role != "" && (best == "" || auth.RoleRank(mem.Role) > auth.RoleRank(best)) {
						best = mem.Role
					}
				}
				if best != "" {
					out[id] = best
				}
			}
			return nil
		})
		return out, err
	}
}
