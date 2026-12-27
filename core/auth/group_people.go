// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// PeopleOfGroup returns everyone in tenant who holds group: it is Principal.GroupsIn asked from
// the group's side, so whoever is governed by a rule on the group is also counted for it. A
// person holds a group when loadGrants gives it to them:
//
//   - they are a member of it, or of a group nested under it at any depth, and have a role in
//     tenant (or are a superadmin);
//   - or their membership places them in the department one of those groups is filed in, or in a
//     department below it.
//
// It says who holds the group, not who can sign in now: a disabled or suspended person is
// still in it, as they are for loadGrants. TestAGroupsPeopleAreThoseWhoHoldIt holds the two
// reads together: a change of who holds a group belongs in both. The answer is sorted and names
// each person once. A group that is not one of tenant's is store.ErrNotFound.
func PeopleOfGroup(ctx context.Context, as store.AuthScope, tenant model.TenantID, group model.ID) ([]model.ID, error) {
	root, err := as.Groups().Get(ctx, group)
	if err != nil {
		return nil, err
	}
	if root.TargetTenantID != tenant {
		return nil, fmt.Errorf("auth: group %s is not one of tenant %s: %w", group, tenant, store.ErrNotFound)
	}
	reader, ok := as.(store.AuthPeopleScope)
	if !ok {
		return nil, errors.New("auth: this directory cannot read the people of a group")
	}

	// The group and those nested under it, level by level, with the departments they are filed in.
	groups := []model.ID{group}
	seen := map[model.ID]bool{group: true} // a cycle ends where it began
	var places []model.ID
	for level := []model.UserGroup{root}; len(level) > 0; {
		var parents []model.ID
		var children []model.UserGroup
		for _, g := range level {
			parents = append(parents, g.ID)
			if !g.WorkspaceID.IsZero() {
				places = append(places, g.WorkspaceID)
			}
		}
		for some := range slices.Chunk(parents, 500) { // what one statement can name is bounded
			rows, err := drainList(ctx, as.Groups().List, model.Query{Filters: []model.Filter{
				{Column: "parent_group_id", Op: model.OpIn, Value: some},
				{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()},
			}})
			if err != nil {
				return nil, err
			}
			children = append(children, rows...)
		}
		level = level[:0]
		for _, g := range children {
			if !seen[g.ID] {
				seen[g.ID] = true
				groups = append(groups, g.ID)
				level = append(level, g)
			}
		}
	}

	// Their members, where a row alone admits nobody, and the people placed in the departments
	// they are filed in, or below one.
	var departments []model.ID
	if len(places) > 0 {
		if departments, err = reader.ReadDepartmentsUnder(ctx, tenant, places); err != nil {
			return nil, err
		}
	}
	people, err := reader.ReadPeopleIn(ctx, tenant, groups, departments, BuiltinRoles)
	if err != nil {
		return nil, err
	}
	slices.Sort(people)
	return slices.Compact(people), nil
}
