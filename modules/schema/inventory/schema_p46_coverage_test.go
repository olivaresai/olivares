// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package inventory

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p46InvRegistry struct {
	descs  []model.EntityDescriptor
	failAt int
	err    error
}

func (r *p46InvRegistry) Register(d model.EntityDescriptor) error {
	if r.failAt > 0 && len(r.descs)+1 == r.failAt {
		return r.err
	}
	r.descs = append(r.descs, d)
	return nil
}

func (r *p46InvRegistry) Migrations(string, fs.FS) error { return nil }
func (r *p46InvRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *p46InvRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *p46InvRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestRegisterDeclaresAllTenEntitiesP46(t *testing.T) {
	reg := &p46InvRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}
	if len(reg.descs) != 10 {
		t.Fatalf("registered %d entities, want 10", len(reg.descs))
	}

	wantKinds := []model.Kind{
		CatalogEntryKind,
		FreshnessSweepKind,
		ObservationReceiptKind,
		ObservationMemberKind,
		ObservationConflictKind,
		CollectionSourceKind,
		CollectionRunKind,
		CollectionScopeKind,
		CollectionAdmissionKind,
		CollectionRejectionKind,
	}
	seenKinds := make(map[model.Kind]bool, len(reg.descs))
	seenTables := make(map[string]bool, len(reg.descs))
	for _, d := range reg.descs {
		seenKinds[d.Kind] = true
		if d.Table == "" || len(d.Table) > 40 {
			t.Errorf("entity %q has invalid table name %q", d.Kind, d.Table)
		}
		if seenTables[d.Table] {
			t.Errorf("duplicate table name %q", d.Table)
		}
		seenTables[d.Table] = true
	}
	for _, k := range wantKinds {
		if !seenKinds[k] {
			t.Errorf("missing expected entity kind %q", k)
		}
	}
}

func TestRegisterFreshnessSweepSchemaAllFieldsNullableP46(t *testing.T) {
	reg := &p46InvRegistry{}
	if err := RegisterFreshnessSweepSchema(reg); err != nil {
		t.Fatalf("RegisterFreshnessSweepSchema() error: %v", err)
	}
	if len(reg.descs) != 1 {
		t.Fatalf("registered %d entities, want 1", len(reg.descs))
	}
	d := reg.descs[0]
	if d.Kind != FreshnessSweepKind || d.Table != FreshnessSweepTable {
		t.Fatalf("descriptor = (%q, %q), want (%q, %q)", d.Kind, d.Table, FreshnessSweepKind, FreshnessSweepTable)
	}
	for _, f := range d.Fields {
		if !f.Nullable {
			t.Errorf("freshness sweep field %q must be nullable for additive reconciliation", f.Name)
		}
	}
	if len(d.Indexes) != 1 || !d.Indexes[0].Unique || len(d.Indexes[0].Columns) != 1 || d.Indexes[0].Columns[0] != model.ColTenantID {
		t.Fatalf("unexpected freshness sweep index: %+v", d.Indexes)
	}
}

func TestRegisterProvenanceSchemaDescriptorsAndErrorsP46(t *testing.T) {
	reg := &p46InvRegistry{}
	if err := RegisterProvenanceSchema(reg); err != nil {
		t.Fatalf("RegisterProvenanceSchema() error: %v", err)
	}
	if len(reg.descs) != 3 {
		t.Fatalf("registered %d provenance entities, want 3", len(reg.descs))
	}
	for _, d := range reg.descs {
		for _, idx := range d.Indexes {
			if idx.Unique && (len(idx.Columns) == 0 || idx.Columns[0] != model.ColTenantID) {
				t.Errorf("provenance entity %q unique index %q must lead with %q", d.Kind, idx.Name, model.ColTenantID)
			}
		}
	}

	sentinel := errors.New("provenance failure")
	for failAt := 1; failAt <= 3; failAt++ {
		freg := &p46InvRegistry{failAt: failAt, err: sentinel}
		if err := RegisterProvenanceSchema(freg); !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: RegisterProvenanceSchema() = %v, want %v", failAt, err, sentinel)
		}
		if len(freg.descs) != failAt-1 {
			t.Fatalf("failAt=%d: recorded %d descriptors, want %d", failAt, len(freg.descs), failAt-1)
		}
	}
}

func TestRegisterCoverageSchemaDescriptorsAndErrorsP46(t *testing.T) {
	reg := &p46InvRegistry{}
	if err := RegisterCoverageSchema(reg); err != nil {
		t.Fatalf("RegisterCoverageSchema() error: %v", err)
	}
	if len(reg.descs) != 5 {
		t.Fatalf("registered %d coverage entities, want 5", len(reg.descs))
	}
	for _, d := range reg.descs {
		if len(d.Indexes) == 0 {
			t.Errorf("coverage entity %q missing unique index", d.Kind)
		}
		for _, idx := range d.Indexes {
			if idx.Unique && (len(idx.Columns) == 0 || idx.Columns[0] != model.ColTenantID) {
				t.Errorf("coverage entity %q unique index %q must lead with %q", d.Kind, idx.Name, model.ColTenantID)
			}
		}
	}

	sentinel := errors.New("coverage failure")
	for failAt := 1; failAt <= 5; failAt++ {
		freg := &p46InvRegistry{failAt: failAt, err: sentinel}
		if err := RegisterCoverageSchema(freg); !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: RegisterCoverageSchema() = %v, want %v", failAt, err, sentinel)
		}
		if len(freg.descs) != failAt-1 {
			t.Fatalf("failAt=%d: recorded %d descriptors, want %d", failAt, len(freg.descs), failAt-1)
		}
	}
}

func TestRegisterPropagatesErrorsAcrossAllStagesP46(t *testing.T) {
	sentinel := errors.New("inventory stage error")
	for _, failAt := range []int{1, 2, 3, 6, 10} {
		reg := &p46InvRegistry{failAt: failAt, err: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: Register() = %v, want %v", failAt, err, sentinel)
		}
		if len(reg.descs) != failAt-1 {
			t.Fatalf("failAt=%d: recorded %d descriptors, want %d", failAt, len(reg.descs), failAt-1)
		}
	}
}
