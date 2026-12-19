// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package evals

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type b8RecordingRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int // 1-based call index to fail; 0 means never fail
	failErr     error
}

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

func (r *b8RecordingRegistry) RolloutControl(store.RolloutControl) error { return nil }

func TestRegisterAllEvalsSchemasCoverage(t *testing.T) {
	t.Parallel()
	reg := &b8RecordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	wantTables := map[model.Kind]string{
		ComparisonKind: "evals_comparison",
		SuiteKind:      SuiteTable,
		CaseKind:       CaseTable,
		RunKind:        RunTable,
		ResultKind:     ResultTable,
		BaseKind:       BaseTable,
		CalItemKind:    CalItemTable,
		CalReportKind:  CalReportTbl,
		GateKind:       GateTable,
		CacheKind:      CacheTable,
	}

	if len(reg.descriptors) != len(wantTables) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descriptors), len(wantTables))
	}

	wantAppendOnly := map[model.Kind]bool{
		ComparisonKind: true,
		CaseKind:       true,
		ResultKind:     true,
		CalReportKind:  true,
		CacheKind:      true,
	}
	wantAudited := map[model.Kind]bool{
		SuiteKind:   true,
		BaseKind:    true,
		CalItemKind: true,
		GateKind:    true,
	}

	seen := make(map[model.Kind]bool, len(wantTables))
	for _, d := range reg.descriptors {
		wantTable, ok := wantTables[d.Kind]
		if !ok {
			t.Errorf("unexpected descriptor kind %q", d.Kind)
			continue
		}
		if d.Table != wantTable {
			t.Errorf("kind %q table = %q, want %q", d.Kind, d.Table, wantTable)
		}
		if len(d.Table) > 40 {
			t.Errorf("kind %q table %q exceeds 40-char cap (%d)", d.Kind, d.Table, len(d.Table))
		}
		if d.AppendOnly != wantAppendOnly[d.Kind] {
			t.Errorf("kind %q AppendOnly = %v, want %v", d.Kind, d.AppendOnly, wantAppendOnly[d.Kind])
		}
		if d.Audited != wantAudited[d.Kind] {
			t.Errorf("kind %q Audited = %v, want %v", d.Kind, d.Audited, wantAudited[d.Kind])
		}
		if len(d.Fields) == 0 {
			t.Errorf("kind %q declared zero fields", d.Kind)
		}
		for _, f := range d.Fields {
			switch f.Kind {
			case model.KindText, model.KindJSON, model.KindUUID:
				if f.Principal == nil {
					t.Errorf("kind %q field %q (%v) missing Principal declaration", d.Kind, f.Name, f.Kind)
				}
			}
		}
		for _, idx := range d.Indexes {
			if idx.Unique && (len(idx.Columns) == 0 || idx.Columns[0] != model.ColTenantID) {
				t.Errorf("unique index %q on %q does not lead with %q: %v", idx.Name, d.Table, model.ColTenantID, idx.Columns)
			}
		}
		seen[d.Kind] = true
	}
	if len(seen) != len(wantTables) {
		t.Errorf("seen %d distinct kinds, want %d", len(seen), len(wantTables))
	}
}

func TestComparisonDeclarationAndSubRegistrarCoverage(t *testing.T) {
	t.Parallel()
	if decl := comparisonDeclaration(); decl == nil {
		t.Fatal("comparisonDeclaration() returned nil")
	}

	reg := &b8RecordingRegistry{}
	if err := registerComparisonSchema(reg); err != nil {
		t.Fatalf("registerComparisonSchema: %v", err)
	}
	if len(reg.descriptors) != 1 {
		t.Fatalf("registerComparisonSchema registered %d descriptors, want 1", len(reg.descriptors))
	}
	d := reg.descriptors[0]
	if d.Kind != ComparisonKind || d.Table != "evals_comparison" || !d.AppendOnly {
		t.Errorf("comparison descriptor = {Kind:%q Table:%q AppendOnly:%v}, want evals.comparison/evals_comparison/true", d.Kind, d.Table, d.AppendOnly)
	}
	if len(d.Indexes) != 2 {
		t.Fatalf("comparison indexes = %d, want 2", len(d.Indexes))
	}

	sentinel := errors.New("comparison register failed")
	errReg := &b8RecordingRegistry{failAt: 1, failErr: sentinel}
	if err := registerComparisonSchema(errReg); !errors.Is(err, sentinel) {
		t.Errorf("registerComparisonSchema error = %v, want %v", err, sentinel)
	}
}

func TestRegisterEvalsErrorPropagationCoverage(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("register evals failed")

	for failAt := 1; failAt <= 10; failAt++ {
		reg := &b8RecordingRegistry{failAt: failAt, failErr: sentinel}
		if err := Register(reg); !errors.Is(err, sentinel) {
			t.Errorf("Register(failAt=%d) = %v, want %v", failAt, err, sentinel)
		}
	}
}
