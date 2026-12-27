// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"cmp"
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

var sumEntity = model.EntityDescriptor{
	Kind: "sum.sample", Table: "sum_sample", SoftDelete: true,
	WorkspaceLineage: model.WorkspaceLineageSpec{
		Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetHidden,
	},
	Fields: []model.FieldSpec{
		{Name: "workspace_id", Kind: model.KindUUID},
		{Name: "who", Kind: model.KindText, Nullable: true, Indexed: true},
		{Name: "cost", Kind: model.KindInt},
		{Name: "tokens", Kind: model.KindInt, Nullable: true},
	},
}

// The database's total is the one a reader of every row reaches: this tenant's rows, matching the
// filters, not deleted. It says when a total has no int64, on both engines alike.
func TestSumRowsIsTheTotalOfTheRowsListed(t *testing.T) {
	register := func(reg store.ExtensionRegistry) error { return reg.Register(sumEntity) }
	t.Run("sqlite", func(t *testing.T) { testSumRows(t, openSQLiteTest(t, register)) })
	t.Run("postgres", func(t *testing.T) {
		st, err := Open(context.Background(), store.Config{Engine: store.EnginePostgres, DSN: isolatedPG(t).App, Debug: true}, register)
		if err != nil {
			t.Fatalf("open postgres: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		testSumRows(t, st)
	})
}

func testSumRows(t *testing.T, st store.Store) {
	ctx := context.Background()
	tenant, other := provisionTenant(t, st, "sum-one"), provisionTenant(t, st, "sum-two")
	workspace := model.NewID()
	seed := func(tenant model.TenantID, rows ...model.Record) {
		t.Helper()
		if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(sumEntity.Kind)
			if err != nil {
				return err
			}
			for _, row := range rows {
				row["workspace_id"] = workspace.String()
				created, err := repo.Create(ctx, row)
				if err != nil {
					return err
				}
				if row["who"] == "deleted" {
					if err := repo.Delete(ctx, model.ID(created.String(model.ColID))); err != nil {
						return err
					}
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	const large = int64(5) << 32 // its low half alone is zero
	seed(tenant,
		model.Record{"who": "ada", "cost": int64(3), "tokens": int64(7)},
		model.Record{"who": "ada", "cost": large + math.MaxUint32, "tokens": int64(0)},
		model.Record{"who": "ada", "cost": int64(1), "tokens": nil},
		model.Record{"who": "ben", "cost": int64(-40), "tokens": int64(5)},
		model.Record{"who": nil, "cost": int64(100), "tokens": int64(1)},
		model.Record{"who": "deleted", "cost": int64(1000), "tokens": int64(1000)},
		model.Record{"who": "rich", "cost": int64(math.MaxInt64), "tokens": int64(2)},
		model.Record{"who": "poor", "cost": int64(math.MinInt64), "tokens": int64(2)},
	)
	seed(other, model.Record{"who": "ada", "cost": int64(900), "tokens": int64(900)})

	sum := func(q store.SumQuery) ([]store.RowSum, error) {
		t.Helper()
		var out []store.RowSum
		err := st.View(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(sumEntity.Kind)
			if err != nil {
				return err
			}
			out, err = repo.(store.Summer).SumRows(ctx, q)
			return err
		})
		slices.SortFunc(out, func(a, b store.RowSum) int { return cmp.Compare(a.Group, b.Group) })
		return out, err
	}
	who := func(names ...string) []model.Filter {
		return []model.Filter{{Column: "who", Op: model.OpIn, Value: names}}
	}
	both := []string{"cost", "tokens"}
	ada := large + math.MaxUint32 + 4
	for name, tc := range map[string]struct {
		q    store.SumQuery
		want []store.RowSum
	}{
		"filtered":              {store.SumQuery{Columns: both, Filters: who("ada")}, []store.RowSum{{Rows: 3, Sums: []int64{ada, 7}}}},
		"below zero":            {store.SumQuery{Columns: both, Filters: who("ben")}, []store.RowSum{{Rows: 1, Sums: []int64{-40, 5}}}},
		"in the columns' order": {store.SumQuery{Columns: []string{"tokens", "cost"}, Filters: who("ada", "ben")}, []store.RowSum{{Rows: 4, Sums: []int64{12, ada - 40}}}},
		"nothing matches":       {store.SumQuery{Columns: both, Filters: who("nobody")}, []store.RowSum{{Sums: []int64{0, 0}}}},
		"deleted":               {store.SumQuery{Columns: both, Filters: who("deleted")}, []store.RowSum{{Sums: []int64{0, 0}}}},
		"the largest int64":     {store.SumQuery{Columns: both, Filters: who("rich")}, []store.RowSum{{Rows: 1, Sums: []int64{math.MaxInt64, 2}}}},
		"the smallest int64":    {store.SumQuery{Columns: both, Filters: who("poor")}, []store.RowSum{{Rows: 1, Sums: []int64{math.MinInt64, 2}}}},
		"above an int64":        {store.SumQuery{Columns: both, Filters: who("rich", "ada")}, []store.RowSum{{Rows: 4, Overflow: true}}},
		"below an int64":        {store.SumQuery{Columns: both, Filters: who("poor", "ben")}, []store.RowSum{{Rows: 2, Overflow: true}}},
		"past it and back":      {store.SumQuery{Columns: both, Filters: who("rich", "ada", "poor", "ben")}, []store.RowSum{{Rows: 6, Sums: []int64{ada - 41, 16}}}},
		"by who": {store.SumQuery{Columns: both, GroupBy: "who"}, []store.RowSum{
			{Group: "", Rows: 1, Sums: []int64{100, 1}},
			{Group: "ada", Rows: 3, Sums: []int64{ada, 7}},
			{Group: "ben", Rows: 1, Sums: []int64{-40, 5}},
			{Group: "poor", Rows: 1, Sums: []int64{math.MinInt64, 2}},
			{Group: "rich", Rows: 1, Sums: []int64{math.MaxInt64, 2}},
		}},
		"by who, nothing matches": {store.SumQuery{Columns: both, Filters: who("nobody"), GroupBy: "who"}, nil},
	} {
		got, err := sum(tc.q)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s = %+v, want %+v", name, got, tc.want)
		}
	}

	for name, q := range map[string]store.SumQuery{
		"no column":            {},
		"an unknown one":       {Columns: []string{"cost) FROM users --"}},
		"a text to add up":     {Columns: []string{"who"}},
		"a number to group by": {Columns: []string{"cost"}, GroupBy: "tokens"},
		"an unknown filter":    {Columns: []string{"cost"}, Filters: []model.Filter{{Column: "nope", Op: model.OpEq, Value: 1}}},
	} {
		if got, err := sum(q); err == nil {
			t.Errorf("%s: added up %+v, want a refusal", name, got)
		}
	}

	// A confined repository forces its predicate into the reads it offers, and this is not one.
	if err := st.View(ctx, tenant, func(raw store.Scope) error {
		def, err := raw.DefaultWorkspace(ctx)
		if err != nil {
			return err
		}
		sc, err := store.ConfineWorkspace(ctx, raw, def.ID)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(sumEntity.Kind)
		if err != nil {
			return err
		}
		if _, ok := repo.(store.Summer); ok {
			return errors.New("a confined repository adds up rows it has not confined")
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
}
