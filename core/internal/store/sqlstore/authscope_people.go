// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

var _ store.AuthPeopleScope = (*authScope)(nil)

// ReadDepartmentsUnder reads a business tenant's departments and those below the given ones,
// through the same transaction and binding as ReadDepartmentLineage and by the same rules: the
// tree is parent_id, and the organization is no department, so neither it nor what hangs from
// it is reached. It is one read of the tenant's tree, whatever its depth.
func (a *authScope) ReadDepartmentsUnder(ctx context.Context, tenant model.TenantID, departments []model.ID) ([]model.ID, error) {
	if _, err := canonicalDirectoryTenants([]model.TenantID{tenant}); err != nil {
		return nil, err
	}
	exists := map[model.ID]bool{}
	below := map[model.ID][]model.ID{}
	err := a.ts.withDirectoryTenantBinding(ctx, tenant, func() error {
		rows, err := a.ts.tx.QueryContext(ctx, a.ts.s.dia.Rebind(fmt.Sprintf(
			"SELECT id, parent_id FROM %s WHERE tenant_id = ? AND slug <> ?",
			directoryWriterRelation(a.ts.s.dia, workspaceDescriptor.Table),
		)), tenant.String(), model.DefaultWorkspaceSlug)
		if err != nil {
			return err
		}
		defer rows.Close() //nolint:errcheck // rows.Err below is authoritative
		for rows.Next() {
			var id string
			var parent sql.NullString
			if err := rows.Scan(&id, &parent); err != nil {
				return err
			}
			exists[model.ID(id)] = true
			below[model.ID(parent.String)] = append(below[model.ID(parent.String)], model.ID(id))
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("read the departments of tenant %s: %w", tenant, err)
	}
	var out []model.ID
	seen := map[model.ID]bool{}
	for queue := slices.Clone(departments); len(queue) > 0; queue = queue[1:] {
		id := queue[0]
		if seen[id] || !exists[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		queue = append(queue, below[id]...)
	}
	return out, nil
}

// ReadPeopleIn reads the directory's own rows, which live in the auth partition this scope is
// pinned to. The groups and the departments go in parts, so their number is not bounded by what
// one statement can bind.
//
// Each statement reads one table, and the members meet their memberships here. Joined in the
// database they were matched row by row while PostgreSQL had no statistics of the directory,
// which is so right after a large one was synchronized: minutes for a group of 20,000 people.
func (a *authScope) ReadPeopleIn(ctx context.Context, tenant model.TenantID, groups, departments []model.ID, roles []string) ([]model.ID, error) {
	if len(roles) == 0 {
		return nil, nil
	}
	const part = 500
	dia, partition := a.ts.s.dia, a.ts.tenant.String()
	memberships := directoryWriterRelation(dia, membershipDescriptor.Table)

	var members []model.ID
	for some := range slices.Chunk(groups, part) {
		if err := a.readIDs(ctx, &members, "SELECT user_id FROM "+directoryWriterRelation(dia, userGroupMemberDescriptor.Table)+
			" WHERE tenant_id = ? AND group_id IN ("+placeholders(len(some))+")",
			bindAll([]any{partition}, some)); err != nil {
			return nil, fmt.Errorf("read the members of a group: %w", err)
		}
	}
	slices.Sort(members)
	members = slices.Compact(members)

	var people []model.ID
	if len(members) > 0 {
		// Few members are asked for by name; for many, everybody is read once.
		named, only := members, func(column string) string { return " AND " + column + " IN (" + placeholders(len(members)) + ")" }
		if len(members) > part {
			named, only = nil, func(string) string { return "" }
		}
		var admitted []model.ID
		if err := a.readIDs(ctx, &admitted, "SELECT user_id FROM "+memberships+
			" WHERE tenant_id = ? AND target_tenant_id = ? AND role IN ("+placeholders(len(roles))+")"+only("user_id"),
			bindAll(bindAll([]any{partition, tenant.String()}, roles), named)); err != nil {
			return nil, fmt.Errorf("read the memberships of a group's members: %w", err)
		}
		if err := a.readIDs(ctx, &admitted, "SELECT id FROM "+directoryWriterRelation(dia, userDescriptor.Table)+
			" WHERE tenant_id = ? AND is_superadmin = ?"+only("id"),
			bindAll([]any{partition, true}, named)); err != nil {
			return nil, fmt.Errorf("read the superadmins of a group: %w", err)
		}
		for _, id := range admitted {
			if _, ok := slices.BinarySearch(members, id); ok {
				people = append(people, id)
			}
		}
	}
	for some := range slices.Chunk(departments, part) {
		args := bindAll([]any{partition, tenant.String()}, roles)
		if err := a.readIDs(ctx, &people, "SELECT user_id FROM "+memberships+
			" WHERE tenant_id = ? AND target_tenant_id = ? AND role IN ("+placeholders(len(roles))+") AND workspace_id IN ("+placeholders(len(some))+")",
			bindAll(args, some)); err != nil {
			return nil, fmt.Errorf("read the people of a department: %w", err)
		}
	}
	return people, nil
}

// readIDs appends to out the one column query answers with.
func (a *authScope) readIDs(ctx context.Context, out *[]model.ID, query string, args []any) error {
	rows, err := a.ts.tx.QueryContext(ctx, a.ts.s.dia.Rebind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close() //nolint:errcheck // rows.Err below is authoritative
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		*out = append(*out, model.ID(id))
	}
	return rows.Err()
}

func bindAll[T ~string](args []any, values []T) []any {
	for _, v := range values {
		args = append(args, string(v))
	}
	return args
}
