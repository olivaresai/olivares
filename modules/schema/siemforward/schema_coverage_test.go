// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package siemforward

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type b8RecordingRegistry struct {
	descriptors []model.EntityDescriptor
	failErr     error
}

var _ store.ExtensionRegistry = (*b8RecordingRegistry)(nil)

func (r *b8RecordingRegistry) Register(d model.EntityDescriptor) error {
	if r.failErr != nil {
		return r.failErr
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *b8RecordingRegistry) Migrations(string, fs.FS) error { return nil }
func (r *b8RecordingRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *b8RecordingRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *b8RecordingRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestRegisterSIEMForwardSchemaCoverage(t *testing.T) {
	t.Parallel()

	reg := &b8RecordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
	}
	if len(reg.descriptors) != 1 {
		t.Fatalf("registered %d descriptors, want 1", len(reg.descriptors))
	}

	got := reg.descriptors[0]
	if got.Kind != CursorKind {
		t.Errorf("Kind = %q, want %q", got.Kind, CursorKind)
	}
	if got.Table != CursorTable {
		t.Errorf("Table = %q, want %q", got.Table, CursorTable)
	}
	if len(got.Fields) != 1 {
		t.Fatalf("len(Fields) = %d, want 1", len(got.Fields))
	}
	if got.Fields[0].Name != ColLastForwarded || got.Fields[0].Kind != model.KindInt {
		t.Errorf("Fields[0] = %+v, want Name=%q Kind=%q", got.Fields[0], ColLastForwarded, model.KindInt)
	}
	if len(got.Indexes) != 1 {
		t.Fatalf("len(Indexes) = %d, want 1", len(got.Indexes))
	}
	idx := got.Indexes[0]
	if idx.Name != "siemforward_cursor_uniq" || !idx.Unique {
		t.Errorf("Indexes[0] = %+v, want unique siemforward_cursor_uniq", idx)
	}
	if len(idx.Columns) != 1 || idx.Columns[0] != model.ColTenantID {
		t.Errorf("Indexes[0].Columns = %v, want [%q]", idx.Columns, model.ColTenantID)
	}
}

func TestRegisterSIEMForwardSchemaErrorPropagationCoverage(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("register siemforward boom")
	reg := &b8RecordingRegistry{failErr: sentinel}
	if err := Register(reg); !errors.Is(err, sentinel) {
		t.Fatalf("Register() err = %v, want %v", err, sentinel)
	}
	if len(reg.descriptors) != 0 {
		t.Errorf("registered %d descriptors on error, want 0", len(reg.descriptors))
	}
}
