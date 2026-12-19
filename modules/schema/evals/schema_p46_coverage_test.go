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

type p46EvalsRegistry struct {
	descs  []model.EntityDescriptor
	failAt int
	err    error
}

func (r *p46EvalsRegistry) Register(d model.EntityDescriptor) error {
	if r.failAt > 0 && len(r.descs)+1 == r.failAt {
		return r.err
	}
	r.descs = append(r.descs, d)
	return nil
}

func (r *p46EvalsRegistry) Migrations(string, fs.FS) error { return nil }
func (r *p46EvalsRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *p46EvalsRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *p46EvalsRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestRegisterDeclaresAllTenEntitiesP46(t *testing.T) {
	reg := &p46EvalsRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}
	if len(reg.descs) != 10 {
		t.Fatalf("registered %d entities, want 10", len(reg.descs))
	}

	wantKinds := []model.Kind{
		ComparisonKind,
		SuiteKind,
		CaseKind,
		RunKind,
		ResultKind,
		BaseKind,
		CalItemKind,
		CalReportKind,
		GateKind,
		CacheKind,
	}
	seenKinds := make(map[model.Kind]bool, len(reg.descs))
	seenTables := make(map[string]bool, len(reg.descs))
	for _, d := range reg.descs {
		seenKinds[d.Kind] = true
		if d.Table == "" || len(d.Table) > 40 {
			t.Errorf("entity %q has invalid table %q", d.Kind, d.Table)
		}
		if seenTables[d.Table] {
			t.Errorf("duplicate table %q", d.Table)
		}
		seenTables[d.Table] = true
	}
	for _, k := range wantKinds {
		if !seenKinds[k] {
			t.Errorf("missing expected entity kind %q", k)
		}
	}
}

func TestRegisterComparisonSchemaAndDeclarationP46(t *testing.T) {
	decl := comparisonDeclaration()
	if decl == nil {
		t.Fatal("comparisonDeclaration() returned nil")
	}

	reg := &p46EvalsRegistry{}
	if err := registerComparisonSchema(reg); err != nil {
		t.Fatalf("registerComparisonSchema() error: %v", err)
	}
	if len(reg.descs) != 1 {
		t.Fatalf("registered %d entities, want 1", len(reg.descs))
	}
	d := reg.descs[0]
	if d.Kind != ComparisonKind || d.Table != "evals_comparison" || !d.AppendOnly {
		t.Fatalf("unexpected comparison descriptor: %+v", d)
	}
	if len(d.Fields) != 5 {
		t.Fatalf("comparison fields = %d, want 5", len(d.Fields))
	}
	if len(d.Indexes) != 2 {
		t.Fatalf("comparison indexes = %d, want 2", len(d.Indexes))
	}
	if !d.Indexes[0].Unique || d.Indexes[0].Columns[0] != model.ColTenantID {
		t.Fatalf("comparison unique index must lead with %q: %+v", model.ColTenantID, d.Indexes[0])
	}
}

func TestRegisterAuditAndAppendOnlyInvariantsP46(t *testing.T) {
	reg := &p46EvalsRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	byKind := make(map[model.Kind]model.EntityDescriptor, len(reg.descs))
	for _, d := range reg.descs {
		byKind[d.Kind] = d
	}

	for _, auditedKind := range []model.Kind{SuiteKind, BaseKind, CalItemKind, GateKind} {
		d := byKind[auditedKind]
		if !d.Audited || d.AppendOnly {
			t.Errorf("entity %q: Audited=%v AppendOnly=%v, want Audited=true AppendOnly=false", auditedKind, d.Audited, d.AppendOnly)
		}
	}
	for _, appendOnlyKind := range []model.Kind{ComparisonKind, CaseKind, ResultKind, CalReportKind, CacheKind} {
		d := byKind[appendOnlyKind]
		if !d.AppendOnly {
			t.Errorf("entity %q: AppendOnly=false, want true", appendOnlyKind)
		}
	}
	runDesc := byKind[RunKind]
	if runDesc.Audited || runDesc.AppendOnly {
		t.Errorf("RunKind: Audited=%v AppendOnly=%v, want both false", runDesc.Audited, runDesc.AppendOnly)
	}
}

func TestRegisterUniqueIndexesLeadWithTenantIDAndNoReservedVersionP46(t *testing.T) {
	reg := &p46EvalsRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	for _, d := range reg.descs {
		for _, f := range d.Fields {
			if f.Name == "version" {
				t.Errorf("entity %q declares reserved column name 'version'", d.Kind)
			}
		}
		for _, idx := range d.Indexes {
			if idx.Unique && (len(idx.Columns) == 0 || idx.Columns[0] != model.ColTenantID) {
				t.Errorf("entity %q unique index %q must lead with %q, got %v", d.Kind, idx.Name, model.ColTenantID, idx.Columns)
			}
		}
	}
}

func TestRegisterPropagatesErrorAtEveryEntityP46(t *testing.T) {
	sentinel := errors.New("evals register failure")
	for failAt := 1; failAt <= 10; failAt++ {
		reg := &p46EvalsRegistry{failAt: failAt, err: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: Register() = %v, want %v", failAt, err, sentinel)
		}
		if len(reg.descs) != failAt-1 {
			t.Fatalf("failAt=%d: recorded %d descriptors, want %d", failAt, len(reg.descs), failAt-1)
		}
	}
}
