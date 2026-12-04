// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/model"
)

// MaxDepartmentDepth bounds a department lineage: a deeper chain, or a cycle, is a fault and
// the read fails rather than admit an unbounded walk inside an authentication.
const MaxDepartmentDepth = 64

// ErrDepartmentLineage reports a department tree the lineage read cannot walk: a cycle or a
// chain deeper than MaxDepartmentDepth.
var ErrDepartmentLineage = errors.New("store: department lineage is not a bounded chain")

// AuthDepartmentLineageScope is an OPTIONAL capability of the AuthScope value passed to
// Store.AuthView: the department tree a confined membership is resolved against.
//
// A membership confined to a department makes its person a subject of the grants made to
// that department and to the departments above it: the user groups filed in the department
// or in one of its ancestors become the person's group subjects (core/auth loadGrants). The
// memberships and groups live in the auth partition and the department tree in the business
// tenant, so ReadDepartmentLineage reads the tree through the same read transaction, binding
// the tenant only for that read and restoring the auth partition before it returns.
//
// Callers fail closed when the capability is absent or the read fails: a principal confined
// to a department is not built without its department's grants, nor without the forbids
// authored on them. Keeping it apart from AuthScope keeps store decorators and test fakes
// that have no department tree compiling.
type AuthDepartmentLineageScope interface {
	// ReadDepartmentLineage returns department and the ids of the departments above it, self
	// first, then its parent, up to the root, following each row's parent. The tenant's
	// default workspace is the organization, not a department: the chain stops below it, and
	// a confinement to it returns nil. A department with no row returns nil: nothing above it
	// is known, so nothing is inherited.
	ReadDepartmentLineage(ctx context.Context, tenant model.TenantID, department model.ID) ([]model.ID, error)
}
