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

// What a person confined to a department writes under a parent and reads by admission,
// on the real store: the two named, least-privilege admissions of the confined
// Scope, each with its refusals.

func confinedAppendDescriptors() (parent, child, noAppend, config model.EntityDescriptor) {
	parent = model.EntityDescriptor{
		Kind: "cap.parent", Table: "cap_parent",
		WorkspaceLineage: model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetHidden},
		Fields:           []model.FieldSpec{{Name: "workspace_id", Kind: model.KindUUID, Nullable: true}, {Name: "ref", Kind: model.KindText}},
		Indexes:          []model.IndexSpec{{Name: "cap_parent_ref_uniq", Columns: []string{model.ColTenantID, "ref"}, Unique: true}},
	}
	child = model.EntityDescriptor{
		Kind: "cap.child", Table: "cap_child", AppendOnly: true,
		Fields:                   []model.FieldSpec{{Name: "parent_ref", Kind: model.KindText}, {Name: "detail", Kind: model.KindText}},
		WorkspaceInheritedRead:   model.WorkspaceInheritedReadSpec{ParentKind: parent.Kind, ParentColumn: "ref", Column: "parent_ref"},
		WorkspaceInheritedAppend: true,
	}
	noAppend = child
	noAppend.Kind, noAppend.Table, noAppend.WorkspaceInheritedAppend = "cap.readonly", "cap_readonly", false
	config = model.EntityDescriptor{
		Kind: "cap.config", Table: "cap_config",
		Fields: []model.FieldSpec{{Name: "name", Kind: model.KindText}},
	}
	return parent, child, noAppend, config
}

func registerConfinedAppend(reg store.ExtensionRegistry) error {
	parent, child, noAppend, config := confinedAppendDescriptors()
	for _, d := range []model.EntityDescriptor{parent, child, noAppend, config} {
		if err := reg.Register(d); err != nil {
			return err
		}
	}
	return nil
}

// An inherited append is a named opt-in of a child that also declares its inherited read.
func TestInheritedAppendRequiresTheInheritedRead(t *testing.T) {
	parent, child, _, _ := confinedAppendDescriptors()
	child.WorkspaceInheritedRead = model.WorkspaceInheritedReadSpec{}
	r := newRegistry()
	if err := r.Register(parent); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(child); !errors.Is(err, store.ErrInvalidDescriptor) {
		t.Fatalf("an inherited append without an inherited read registered: %v", err)
	}
}

type confinedAppendFixture struct {
	st                    store.Store
	tenant                model.TenantID
	mine, other           model.ID // workspaces
	inside, outside       model.ID // parent rows
	configA, configB      model.ID // rows of a kind with no lineage
	insideRef, outsideRef string
}

func newConfinedAppendFixture(t *testing.T) confinedAppendFixture {
	t.Helper()
	ctx := context.Background()
	f := confinedAppendFixture{st: openSQLiteTest(t, registerConfinedAppend), insideRef: "inside-run", outsideRef: "outside-run"}
	f.tenant = provisionTenant(t, f.st, "confined-append")
	if err := f.st.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		for i, target := range []*model.ID{&f.mine, &f.other} {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: []string{"Finance", "Sales"}[i], Slug: []string{"finance", "sales"}[i], Status: model.StatusActive})
			if err != nil {
				return err
			}
			*target = ws.ID
		}
		parents, err := sc.Ext("cap.parent")
		if err != nil {
			return err
		}
		for _, p := range []struct {
			id  *model.ID
			ref string
			ws  model.ID
		}{{&f.inside, f.insideRef, f.mine}, {&f.outside, f.outsideRef, f.other}} {
			rec, err := parents.Create(ctx, model.Record{"ref": p.ref, "workspace_id": p.ws.String()})
			if err != nil {
				return err
			}
			*p.id = model.ID(rec.String(model.ColID))
		}
		configs, err := sc.Ext("cap.config")
		if err != nil {
			return err
		}
		for _, target := range []*model.ID{&f.configA, &f.configB} {
			rec, err := configs.Create(ctx, model.Record{"name": "config"})
			if err != nil {
				return err
			}
			*target = model.ID(rec.String(model.ColID))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

// confined runs fn in one transaction confined to the person's department, with reads.
func (f confinedAppendFixture) confined(t *testing.T, reads store.ConfinedReads, fn func(ctx context.Context, sc store.Scope) error) error {
	t.Helper()
	ctx := context.Background()
	return f.st.Mutate(ctx, f.tenant, func(raw store.Scope) error {
		sc, err := store.ConfineWorkspaceWith(ctx, raw, f.mine, "", reads)
		if err != nil {
			return err
		}
		return fn(ctx, sc)
	})
}

func TestAConfinedPersonAppendsUnderAParentOfTheirDepartmentOnly(t *testing.T) {
	f := newConfinedAppendFixture(t)
	none := store.ConfinedReads{}

	// Inserted under the parent inside the department, keyed from the parent row.
	if err := f.confined(t, none, func(ctx context.Context, sc store.Scope) error {
		got, err := store.AppendInheritedExtension(ctx, sc, "cap.child", f.inside, model.Record{"detail": "launched"})
		if err != nil {
			return err
		}
		if got.String("parent_ref") != f.insideRef {
			t.Errorf("the appended child names %q, want the parent's key %q", got.String("parent_ref"), f.insideRef)
		}
		rows, _, err := store.ListInheritedExtension(ctx, sc, "cap.child", f.inside, model.Query{Limit: 10})
		if err != nil || len(rows) != 1 || rows[0].String("detail") != "launched" {
			t.Errorf("the parent's children = %v %v, want the appended one", rows, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("appending under a parent of the department: %v", err)
	}

	for _, c := range []struct {
		name   string
		kind   model.Kind
		parent model.ID
		rec    model.Record
		want   error
	}{
		{"a row naming another parent", "cap.child", f.inside, model.Record{"parent_ref": f.outsideRef, "detail": "x"}, store.ErrLineageUnavailable},
		{"a parent of another department", "cap.child", f.outside, model.Record{"detail": "x"}, store.ErrNotFound},
		{"a missing parent", "cap.child", model.NewID(), model.Record{"detail": "x"}, store.ErrNotFound},
		{"a child without the opt-in", "cap.readonly", f.inside, model.Record{"detail": "x"}, store.ErrWorkspaceConfinement},
	} {
		err := f.confined(t, none, func(ctx context.Context, sc store.Scope) error {
			_, err := store.AppendInheritedExtension(ctx, sc, c.kind, c.parent, c.rec)
			return err
		})
		if !errors.Is(err, c.want) {
			t.Errorf("appending %s = %v, want %v", c.name, err, c.want)
		}
	}

	// Update and delete stay out of reach: the direct handle on the child is closed.
	if err := f.confined(t, none, func(ctx context.Context, sc store.Scope) error {
		_, err := sc.Ext("cap.child")
		return err
	}); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
		t.Errorf("the direct child handle of a confined Scope = %v, want refused (no update, no delete)", err)
	}

	// Nothing was written outside the parent of the department.
	if err := f.st.View(context.Background(), f.tenant, func(sc store.Scope) error {
		children, err := sc.Ext("cap.child")
		if err != nil {
			return err
		}
		rows, _, err := children.List(context.Background(), model.Query{Limit: 10})
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].String("parent_ref") != f.insideRef {
			t.Errorf("children written = %v, want only the one under the department's parent", rows)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAConfinedTransactionReadsOnlyTheRowItsAdmissionNamed(t *testing.T) {
	f := newConfinedAppendFixture(t)
	admitted := store.ConfinedReads{Admitted: map[model.Kind][]model.ID{"cap.config": {f.configA}}}

	if err := f.confined(t, admitted, func(ctx context.Context, sc store.Scope) error {
		configs, err := sc.Ext("cap.config")
		if err != nil {
			return err
		}
		if got, err := configs.Get(ctx, f.configA); err != nil || got.String(model.ColID) != f.configA.String() {
			t.Errorf("a Get of the admitted row = %v %v", got, err)
		}
		if _, err := configs.Get(ctx, f.configB); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a Get of another row of the kind = %v, want not found", err)
		}
		if _, _, err := configs.List(ctx, model.Query{Limit: 10}); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
			t.Errorf("a List of the kind = %v, want refused", err)
		}
		if _, _, err := configs.List(ctx, model.Query{Limit: 10, Filters: []model.Filter{{Column: model.ColID, Op: model.OpEq, Value: f.configA.String()}}}); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
			t.Errorf("a List naming the admitted row = %v, want refused", err)
		}
		row, _ := configs.Get(ctx, f.configA)
		if _, err := configs.Update(ctx, row); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Errorf("an update of the admitted row = %v, want refused", err)
		}
		if err := configs.Delete(ctx, f.configA); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Errorf("a delete of the admitted row = %v, want refused", err)
		}
		if _, err := configs.Create(ctx, model.Record{"name": "new"}); !errors.Is(err, store.ErrWorkspaceConfinement) {
			t.Errorf("a create of the kind = %v, want refused", err)
		}
		return nil
	}); err != nil {
		t.Fatalf("the admitted transaction: %v", err)
	}

	// The same row, in a transaction its admission was not marked for, is not readable.
	if err := f.confined(t, store.ConfinedReads{}, func(ctx context.Context, sc store.Scope) error {
		_, err := sc.Ext("cap.config")
		return err
	}); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
		t.Errorf("the admitted row outside its transaction = %v, want refused", err)
	}
}
