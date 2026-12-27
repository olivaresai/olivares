// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

var _ store.Summer = (*genericRepo)(nil)

// SumRows answers store.Summer with one statement.
//
// Each column is added up in two halves, its high and its low 32 bits. A total that does not fit
// in an int64 is a different failure on each engine (SQLite ends the statement, PostgreSQL answers
// a numeric); the halves always fit, and joining them says which total does not.
func (r *genericRepo) SumRows(ctx context.Context, q store.SumQuery) ([]store.RowSum, error) {
	if len(q.Columns) == 0 {
		return nil, errors.New("sum: no column to add up")
	}
	group := "''"
	if q.GroupBy != "" {
		if kind, ok := r.desc.KindOfColumn(q.GroupBy); !ok || kind != model.KindText {
			return nil, fmt.Errorf("%w: %q is not a text column to group by", store.ErrUnknownEntity, q.GroupBy)
		}
		group = "COALESCE(" + q.GroupBy + ", '')"
	}
	exprs := []string{group, "COUNT(*)"}
	for _, c := range q.Columns {
		if kind, ok := r.desc.KindOfColumn(c); !ok || kind != model.KindInt {
			return nil, fmt.Errorf("%w: %q is not an integer column to add up", store.ErrUnknownEntity, c)
		}
		exprs = append(exprs,
			"CAST(COALESCE(SUM("+c+" >> 32), 0) AS BIGINT)",
			"CAST(COALESCE(SUM("+c+" & 4294967295), 0) AS BIGINT)")
	}
	where, args, err := r.whereClause(q.Filters, false)
	if err != nil {
		return nil, err
	}
	sqlText := fmt.Sprintf("SELECT %s FROM %s WHERE %s", strings.Join(exprs, ", "), r.relation(), strings.Join(where, " AND "))
	if q.GroupBy != "" {
		sqlText += " GROUP BY " + group
	}
	r.guard(sqlText)

	rows, err := r.tx.QueryContext(ctx, r.dia.Rebind(sqlText), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.RowSum
	for rows.Next() {
		var sum store.RowSum
		halves := make([]int64, 2*len(q.Columns))
		dests := []any{&sum.Group, &sum.Rows}
		for i := range halves {
			dests = append(dests, &halves[i])
		}
		if err := rows.Scan(dests...); err != nil {
			return nil, err
		}
		for i := 0; i < len(halves); i += 2 {
			total, ok := joinHalves(halves[i], halves[i+1])
			if !ok {
				sum.Sums, sum.Overflow = nil, true
				break
			}
			sum.Sums = append(sum.Sums, total)
		}
		out = append(out, sum)
	}
	return out, rows.Err()
}

// joinHalves is high*2^32 + low, and whether it fits in an int64. low is a sum of 32-bit values,
// so it carries into high.
func joinHalves(high, low int64) (int64, bool) {
	high += low >> 32
	if high < math.MinInt32 || high > math.MaxInt32 {
		return 0, false
	}
	return high<<32 | low&math.MaxUint32, true
}
