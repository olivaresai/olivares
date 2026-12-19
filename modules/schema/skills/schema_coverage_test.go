// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skills

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type b8RecordingRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

var _ store.ExtensionRegistry = (*b8RecordingRegistry)(nil)

func (r *b8RecordingRegistry) Register(d model.EntityDescriptor) error {
	call := len(r.descriptors) + 1
	if r.failAt > 0 && call == r.failAt {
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

func TestRegisterSkillsSchemasCoverage(t *testing.T) {
	t.Parallel()

	reg := &b8RecordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
	}

	wantOrder := []struct {
		kind             model.Kind
		table            string
		appendOnly       bool
		readOnlyConfined bool
		lineageCol       string
		lineageUnset     model.WorkspaceUnsetSemantics
		fieldCount       int
		uniqName         string
		uniqCols         []string
	}{
		{
			kind:             PackKind,
			table:            "skills_pack",
			appendOnly:       false,
			readOnlyConfined: true,
			lineageCol:       "workspace_id",
			lineageUnset:     model.WorkspaceUnsetMeansDefault,
			fieldCount:       6,
			uniqName:         "name_uniq",
			uniqCols:         []string{model.ColTenantID, "name"},
		},
		{
			kind:             RevisionKind,
			table:            "skills_revision",
			appendOnly:       true,
			readOnlyConfined: true,
			lineageCol:       "workspace_id",
			lineageUnset:     model.WorkspaceUnsetMeansDefault,
			fieldCount:       4,
		},
		{
			kind:         ReceiptKind,
			table:        "skills_import_receipt",
			appendOnly:   false,
			fieldCount:   5,
			uniqName:     "key_uniq",
			uniqCols:     []string{model.ColTenantID, "key_hash"},
			lineageCol:   "",
			lineageUnset: "",
		},
		{
			kind:             AssignmentKind,
			table:            "skills_assignment",
			appendOnly:       false,
			readOnlyConfined: false,
			lineageCol:       "workspace_id",
			lineageUnset:     model.WorkspaceUnsetHidden,
			fieldCount:       8,
			uniqName:         "target_pack_uniq",
			uniqCols:         []string{model.ColTenantID, "target_kind", "target_id", "pack_id"},
		},
		{
			kind:             ProposalKind,
			table:            ProposalTable,
			appendOnly:       false,
			readOnlyConfined: false,
			lineageCol:       "workspace_id",
			lineageUnset:     model.WorkspaceUnsetMeansDefault,
			fieldCount:       17,
		},
	}

	if len(reg.descriptors) != len(wantOrder) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descriptors), len(wantOrder))
	}

	for i, want := range wantOrder {
		got := reg.descriptors[i]
		if got.Kind != want.kind {
			t.Errorf("descriptor[%d].Kind = %q, want %q", i, got.Kind, want.kind)
		}
		if got.Table != want.table {
			t.Errorf("descriptor[%d].Table = %q, want %q", i, got.Table, want.table)
		}
		if got.AppendOnly != want.appendOnly {
			t.Errorf("descriptor[%d].AppendOnly = %v, want %v", i, got.AppendOnly, want.appendOnly)
		}
		if got.WorkspaceConfinedReadOnly != want.readOnlyConfined {
			t.Errorf("descriptor[%d].WorkspaceConfinedReadOnly = %v, want %v", i, got.WorkspaceConfinedReadOnly, want.readOnlyConfined)
		}
		if got.WorkspaceLineage.Column != want.lineageCol {
			t.Errorf("descriptor[%d].WorkspaceLineage.Column = %q, want %q", i, got.WorkspaceLineage.Column, want.lineageCol)
		}
		if want.lineageCol != "" {
			if got.WorkspaceLineage.Encoding != model.WorkspaceLineageID {
				t.Errorf("descriptor[%d].WorkspaceLineage.Encoding = %q, want %q", i, got.WorkspaceLineage.Encoding, model.WorkspaceLineageID)
			}
			if got.WorkspaceLineage.Unset != want.lineageUnset {
				t.Errorf("descriptor[%d].WorkspaceLineage.Unset = %q, want %q", i, got.WorkspaceLineage.Unset, want.lineageUnset)
			}
		}
		if len(got.Fields) != want.fieldCount {
			t.Errorf("descriptor[%d] (%s) has %d fields, want %d", i, got.Kind, len(got.Fields), want.fieldCount)
		}
		if want.uniqName == "" {
			if len(got.Indexes) != 0 {
				t.Errorf("descriptor[%d] (%s) has %d indexes, want 0", i, got.Kind, len(got.Indexes))
			}
			continue
		}
		if len(got.Indexes) != 1 {
			t.Fatalf("descriptor[%d] (%s) has %d indexes, want 1", i, got.Kind, len(got.Indexes))
		}
		idx := got.Indexes[0]
		if idx.Name != want.uniqName || !idx.Unique {
			t.Errorf("descriptor[%d] index = %+v, want unique %q", i, idx, want.uniqName)
		}
		if len(idx.Columns) != len(want.uniqCols) {
			t.Fatalf("descriptor[%d] index columns = %v, want %v", i, idx.Columns, want.uniqCols)
		}
		for j, col := range want.uniqCols {
			if idx.Columns[j] != col {
				t.Errorf("descriptor[%d] index column[%d] = %q, want %q", i, j, idx.Columns[j], col)
			}
		}
	}
}

func TestRegisterSkillsSchemasErrorPropagationCoverage(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("register skills boom")
	for failAt := 1; failAt <= 4; failAt++ {
		reg := &b8RecordingRegistry{failAt: failAt, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Errorf("failAt=%d: Register() err = %v, want %v", failAt, err, sentinel)
		}
		if len(reg.descriptors) != failAt-1 {
			t.Errorf("failAt=%d: registered %d descriptors before failing, want %d", failAt, len(reg.descriptors), failAt-1)
		}
	}
}
