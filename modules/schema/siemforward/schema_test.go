// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package siemforward

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type recordingRegistry struct {
	descs []model.EntityDescriptor
	err   error
}

func (r *recordingRegistry) Register(d model.EntityDescriptor) error {
	if r.err != nil {
		return r.err
	}
	r.descs = append(r.descs, d)
	return nil
}

func (r *recordingRegistry) Migrations(string, fs.FS) error { return nil }

func (r *recordingRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}

func (r *recordingRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }

func (r *recordingRegistry) RolloutControl(store.RolloutControl) error { return nil }

func TestRegisterDescriptorAndErrorPropagation(t *testing.T) {
	reg := &recordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if len(reg.descs) != 1 {
		t.Fatalf("registered %d descriptors, want 1", len(reg.descs))
	}
	d := reg.descs[0]
	if d.Kind != CursorKind || d.Table != CursorTable {
		t.Errorf("desc = (%q, %q), want (%q, %q)", d.Kind, d.Table, CursorKind, CursorTable)
	}
	if !d.Kind.Valid() || d.Kind.Namespace() != "siemforward" {
		t.Errorf("Kind = %q invalid or wrong namespace", d.Kind)
	}
	if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "siemforward_") {
		t.Errorf("Table = %q violates table naming bounds", d.Table)
	}
	if len(d.Fields) != 1 || d.Fields[0].Name != ColLastForwarded || d.Fields[0].Kind != model.KindInt {
		t.Errorf("Fields = %+v, want single int field %q", d.Fields, ColLastForwarded)
	}
	if model.IsReservedColumn(d.Fields[0].Name) {
		t.Errorf("declares reserved column %q", d.Fields[0].Name)
	}
	if len(d.Indexes) != 1 || !d.Indexes[0].Unique || !reflect.DeepEqual(d.Indexes[0].Columns, []string{model.ColTenantID}) {
		t.Errorf("Indexes = %+v, want per-tenant singleton unique index", d.Indexes)
	}

	sentinel := errors.New("register failed")
	if err := Register(&recordingRegistry{err: sentinel}); !errors.Is(err, sentinel) {
		t.Fatalf("Register error = %v, want %v", err, sentinel)
	}
}

func TestSQLitePerTenantSingletonAndIsolation(t *testing.T) {
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "siem-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "siem-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	var cursorA model.Record
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(CursorKind)
		if err != nil {
			return err
		}
		cursorA, err = repo.Create(ctx, model.Record{ColLastForwarded: int64(10)})
		return err
	}); err != nil {
		t.Fatalf("Create cursor in tenantA: %v", err)
	}

	// Second cursor in same tenant violates per-tenant singleton unique index.
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(CursorKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{ColLastForwarded: int64(20)})
		return err
	}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second cursor in tenantA = %v, want ErrConflict", err)
	}

	// Cursor advances via Update within tenantA.
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(CursorKind)
		if err != nil {
			return err
		}
		cursorA[ColLastForwarded] = int64(25)
		updated, err := repo.Update(ctx, cursorA)
		if err != nil {
			return err
		}
		if updated.Int(ColLastForwarded) != 25 {
			t.Errorf("updated cursor seq = %d, want 25", updated.Int(ColLastForwarded))
		}
		return nil
	}); err != nil {
		t.Fatalf("Update cursor in tenantA: %v", err)
	}

	// tenantB cannot see tenantA's cursor and can create its own singleton cursor.
	cursorAID := model.ID(cursorA.String(model.ColID))
	if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
		repo, err := sc.Ext(CursorKind)
		if err != nil {
			return err
		}
		if _, err := repo.Get(ctx, cursorAID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("cross-tenant Get = %v, want ErrNotFound", err)
		}
		_, err = repo.Create(ctx, model.Record{ColLastForwarded: int64(1)})
		return err
	}); err != nil {
		t.Fatalf("Create cursor in tenantB: %v", err)
	}
}
