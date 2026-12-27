// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
)

// AuthPeopleScope is an OPTIONAL capability of the AuthScope value passed to Store.AuthView: the
// reads core/auth PeopleOfGroup finds the people of a group with. They answer with ids alone and
// in the database, because a budget on a group asks them while somebody waits and a group can be
// everyone in the organization. Callers fail closed without it.
type AuthPeopleScope interface {
	// ReadDepartmentsUnder is the tree of AuthDepartmentLineageScope read downwards: the given
	// departments and every department below one of them, each once, in no particular order. A
	// department is in the answer when one of the given ones is in its lineage, so the
	// organization and a department with no row add nothing.
	ReadDepartmentsUnder(ctx context.Context, tenant model.TenantID, departments []model.ID) ([]model.ID, error)

	// ReadPeopleIn returns who is a member of one of groups, with a membership in tenant or as a
	// superadmin, and whose membership in tenant places them in one of departments. Only a
	// membership with one of roles counts. They come in no particular order, and somebody can
	// come more than once.
	ReadPeopleIn(ctx context.Context, tenant model.TenantID, groups, departments []model.ID, roles []string) ([]model.ID, error)
}
