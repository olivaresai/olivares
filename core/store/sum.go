// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
)

// SumQuery adds up columns over the rows List returns for the same Filters: the same tenant,
// without the soft-deleted ones.
type SumQuery struct {
	// Columns are the integer columns to add up.
	Columns []string
	Filters []model.Filter
	// GroupBy, when set, is a text column whose values are added up apart. A row without a
	// value counts under "".
	GroupBy string
}

// RowSum is one total of a SumQuery.
type RowSum struct {
	// Group is the value of GroupBy these rows have.
	Group string
	// Rows is how many rows were added up.
	Rows int64
	// Sums are the totals, in the order of Columns.
	Sums []int64
	// Overflow says that a total does not fit in an int64. Sums is then nil: there is no
	// figure to use, and a caller that decides on one refuses.
	Overflow bool
}

// Summer is an OPTIONAL GenericRepo capability: the database adds the rows up, in one statement
// and however many they are, and none of them travels. Without GroupBy the answer is exactly one
// RowSum, of zero rows when nothing matches; with it, one for each value that has rows, in no
// particular order.
//
// A repository confined to a workspace or to an owner does not offer it, so that the only reads
// there are the ones that force the confinement. A caller without it lists the rows.
type Summer interface {
	SumRows(ctx context.Context, q SumQuery) ([]RowSum, error)
}
