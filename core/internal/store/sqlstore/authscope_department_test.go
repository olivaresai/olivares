// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The department tree is read upwards for a person and downwards for a group. On both engines
// the two answer the same tree: a department is under another one exactly when that one is in
// its lineage.
func TestTheDepartmentTreeReadsTheSameBothWays(t *testing.T) {
	for engine, open := range map[string]func(*testing.T) store.Store{
		"sqlite": func(t *testing.T) store.Store { return openInitializedSQLiteTest(t, initializedSQLiteCore) },
		"postgres": func(t *testing.T) store.Store {
			st, err := Open(context.Background(), store.Config{Engine: store.EnginePostgres, DSN: isolatedPG(t).App}, nil)
			if err != nil {
				t.Fatalf("open postgres: %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })
			return st
		},
	} {
		t.Run(engine, func(t *testing.T) { testTheDepartmentTreeReadsTheSameBothWays(t, open(t)) })
	}
}

func testTheDepartmentTreeReadsTheSameBothWays(t *testing.T, st store.Store) {
	ctx := context.Background()
	tenant, other := provisionTenant(t, st, "tree-one"), provisionTenant(t, st, "tree-two")
	department := func(tenant model.TenantID, slug string, parent model.ID) model.ID {
		t.Helper()
		var id model.ID
		if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive, ParentID: parent})
			id = ws.ID
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	var organization model.ID
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(ctx)
		organization = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	operations := department(tenant, "operations", organization)
	finance := department(tenant, "finance", operations)
	payroll := department(tenant, "payroll", finance)
	sales := department(tenant, "sales", operations)
	alone := department(tenant, "alone", "") // hangs from nothing
	foreign := department(other, "foreign", "")
	all := []model.ID{organization, operations, finance, payroll, sales, alone, foreign, model.NewID(), "not-an-id"}

	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		lineages, tree := as.(store.AuthDepartmentLineageScope), as.(store.AuthPeopleScope)
		for _, root := range all {
			under, err := tree.ReadDepartmentsUnder(ctx, tenant, []model.ID{root})
			if err != nil {
				return err
			}
			for _, d := range all {
				lineage, err := lineages.ReadDepartmentLineage(ctx, tenant, d)
				if err != nil {
					return err
				}
				if below, above := slices.Contains(under, d), slices.Contains(lineage, root); below != above {
					t.Errorf("%s under %s: %v; %s in the lineage of %s: %v", d, root, below, root, d, above)
				}
			}
		}
		under, err := tree.ReadDepartmentsUnder(ctx, tenant, []model.ID{finance, operations, payroll})
		if err != nil {
			return err
		}
		slices.Sort(under)
		want := []model.ID{operations, finance, payroll, sales}
		slices.Sort(want)
		if !slices.Equal(under, want) {
			t.Errorf("under three departments of one branch = %v, want each once: %v", under, want)
		}
		// The auth partition is back: the accounts are read from it after the tree.
		_, _, err = as.Users().List(ctx, model.Query{Limit: 1})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
