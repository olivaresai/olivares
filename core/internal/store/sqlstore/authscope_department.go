// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

var _ store.AuthDepartmentLineageScope = (*authScope)(nil)

// ReadDepartmentLineage reads a business tenant's department and the departments above it
// through the exact transaction backing this auth view, self first. Memberships and groups
// live under SYSTEM, so the tenant pin is changed only for the walk and restored before
// returning, as ReadDirectoryEpochFact does. The walk follows parent_id, the column the
// department tree is written through (the materialized path is derived from it), and stops at
// the tenant's default workspace: that is the organization, which a Business department tree
// hangs from, not a department, so it and anything above it are never in a lineage.
func (a *authScope) ReadDepartmentLineage(ctx context.Context, tenant model.TenantID, department model.ID) ([]model.ID, error) {
	if _, err := canonicalDirectoryTenants([]model.TenantID{tenant}); err != nil {
		return nil, err
	}
	if _, err := model.ParseID(department.String()); err != nil || department.IsZero() {
		// Not a workspace id at all: no department row can match it, so nothing is above it.
		// Asking the database would fail on an engine that types the column.
		return nil, nil
	}
	var out []model.ID
	err := a.ts.withDirectoryTenantBinding(ctx, tenant, func() error {
		query := a.ts.s.dia.Rebind(fmt.Sprintf(
			"SELECT parent_id, slug FROM %s WHERE tenant_id = ? AND id = ?",
			directoryWriterRelation(a.ts.s.dia, workspaceDescriptor.Table),
		))
		seen := map[model.ID]bool{}
		for id := department; !id.IsZero(); {
			if seen[id] || len(out) == store.MaxDepartmentDepth {
				return fmt.Errorf("%w: at department %s of tenant %s", store.ErrDepartmentLineage, id, tenant)
			}
			seen[id] = true
			var parent, slug sql.NullString
			err := a.ts.tx.QueryRowContext(ctx, query, tenant.String(), id.String()).Scan(&parent, &slug)
			if errors.Is(err, sql.ErrNoRows) {
				// A department with no row ends the chain where it is: a confinement to a
				// removed department inherits nothing, and a parent that is gone adds nothing.
				return nil
			}
			if err != nil {
				return fmt.Errorf("read the department lineage of tenant %s: %w", tenant, err)
			}
			if slug.String == model.DefaultWorkspaceSlug {
				// The organization ends the chain: a group placed there is no department's.
				return nil
			}
			out = append(out, id)
			id = model.ID(parent.String)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
