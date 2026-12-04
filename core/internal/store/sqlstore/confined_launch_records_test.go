// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Entry 3 of the confined-read allowlist, on the real store: a launch's own session records,
// marked on its save, answer a Get of exactly their ids, read-only, in that transaction; every
// other read of their kinds keeps its own rule; and the same rows are out of reach in a
// transaction they were not marked for.
func TestAConfinedTransactionReadsTheLaunchsOwnRecordsByIDOnly(t *testing.T) {
	f := newConfinedAppendFixture(t)
	ctx := context.Background()
	var org model.ID
	if err := f.st.View(ctx, f.tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(ctx)
		org = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	launch := store.ConfinedReads{Launch: store.LaunchRecords{
		// A row of a kind with no lineage, a row of another department, and that department.
		Rows:      map[model.Kind][]model.ID{"cap.config": {f.configA}, "cap.parent": {f.outside}},
		Workspace: f.other,
	}}

	if err := f.confined(t, launch, func(ctx context.Context, sc store.Scope) error {
		configs, err := sc.Ext("cap.config")
		if err != nil {
			return err
		}
		if got, err := configs.Get(ctx, f.configA); err != nil || got.String(model.ColID) != f.configA.String() {
			t.Errorf("a Get of the marked row = %v %v", got, err)
		}
		if _, err := configs.Get(ctx, f.configB); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
			t.Errorf("a Get of another row of a kind with no lineage = %v, want refused", err)
		}
		if _, _, err := configs.List(ctx, model.Query{Limit: 10, Filters: []model.Filter{{Column: model.ColID, Op: model.OpEq, Value: f.configA.String()}}}); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
			t.Errorf("a List naming the marked row = %v, want refused", err)
		}
		row, _ := configs.Get(ctx, f.configA)
		if _, err := configs.Update(ctx, row); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Errorf("an update of the marked row = %v, want refused", err)
		}
		if err := configs.Delete(ctx, f.configA); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Errorf("a delete of the marked row = %v, want refused", err)
		}
		if _, err := configs.Create(ctx, model.Record{"name": "new"}); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Errorf("a create of the kind = %v, want refused", err)
		}

		parents, err := sc.Ext("cap.parent")
		if err != nil {
			return err
		}
		if got, err := parents.Get(ctx, f.outside); err != nil || got.String("ref") != f.outsideRef {
			t.Errorf("a Get of the marked row of another department = %v %v", got, err)
		}
		if got, err := parents.Get(ctx, f.inside); err != nil || got.String("ref") != f.insideRef {
			t.Errorf("a Get of the department's own row = %v %v, want its own rule to answer", got, err)
		}
		rows, _, err := parents.List(ctx, model.Query{Limit: 10})
		if err != nil || len(rows) != 1 || rows[0].String("ref") != f.insideRef {
			t.Errorf("a List of the kind = %v %v, want the department's own row only", rows, err)
		}
		if _, err := parents.Create(ctx, model.Record{"ref": "new", "workspace_id": f.mine.String()}); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Errorf("a create of a marked kind = %v, want refused", err)
		}

		if ws, err := sc.Workspaces().Get(ctx, f.other); err != nil || ws.ID != f.other {
			t.Errorf("a Get of the launch's workspace = %v %v", ws, err)
		}
		if _, err := sc.Workspaces().Get(ctx, org); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a Get of a workspace the launch does not name = %v, want not found", err)
		}
		if listed, _, err := sc.Workspaces().List(ctx, model.Query{Limit: 10}); err != nil || len(listed) != 1 || listed[0].ID != f.mine {
			t.Errorf("a List of workspaces = %v %v, want the department's own only", listed, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("the launch's save: %v", err)
	}

	// The same rows, in a transaction they were not marked for, are not readable.
	if err := f.confined(t, store.ConfinedReads{}, func(ctx context.Context, sc store.Scope) error {
		parents, err := sc.Ext("cap.parent")
		if err != nil {
			return err
		}
		if _, err := parents.Get(ctx, f.outside); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("another department's row outside the launch's save = %v, want not found", err)
		}
		if _, err := sc.Workspaces().Get(ctx, f.other); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("the launch's workspace outside its save = %v, want not found", err)
		}
		_, err = sc.Ext("cap.config")
		return err
	}); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
		t.Errorf("the marked row of a kind with no lineage outside the launch's save = %v, want refused", err)
	}
}
