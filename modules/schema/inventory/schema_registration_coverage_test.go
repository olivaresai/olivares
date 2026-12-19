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

func TestRegisterAllInventorySchemasCoverage(t *testing.T) {
	t.Parallel()
	reg := &b8RecordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Register installs 1 catalog + 1 freshness sweep + 3 provenance + 5 coverage tables = 10 descriptors.
	if len(reg.descriptors) != 10 {
		t.Fatalf("registered %d descriptors, want 10", len(reg.descriptors))
	}

	wantTables := map[model.Kind]string{
		CatalogEntryKind:        CatalogEntryTable,
		FreshnessSweepKind:      FreshnessSweepTable,
		ObservationReceiptKind:  "inventory_observation_receipt",
		ObservationMemberKind:   "inventory_observation_member",
		ObservationConflictKind: "inventory_observation_conflict",
		CollectionSourceKind:    "inventory_collection_source",
		CollectionRunKind:       "inventory_collection_run",
		CollectionScopeKind:     "inventory_collection_scope",
		CollectionAdmissionKind: "inventory_collection_admission",
		CollectionRejectionKind: "inventory_collection_rejection",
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
		if len(d.Fields) == 0 {
			t.Errorf("kind %q declared zero fields", d.Kind)
		}
		// Every unique index must lead with model.ColTenantID for tenant isolation.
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

	// Verify freshness sweep fields are all nullable (additive reconciliation contract).
	sweepReg := &b8RecordingRegistry{}
	if err := RegisterFreshnessSweepSchema(sweepReg); err != nil {
		t.Fatalf("RegisterFreshnessSweepSchema: %v", err)
	}
	if len(sweepReg.descriptors) != 1 {
		t.Fatalf("freshness sweep registered %d descriptors, want 1", len(sweepReg.descriptors))
	}
	for _, f := range sweepReg.descriptors[0].Fields {
		if !f.Nullable {
			t.Errorf("freshness sweep field %q must be nullable", f.Name)
		}
	}
}

func TestRegisterErrorPropagationCoverage(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("register failed")

	// Failing at any of the 10 registration calls must propagate the error.
	for failAt := 1; failAt <= 10; failAt++ {
		reg := &b8RecordingRegistry{failAt: failAt, failErr: sentinel}
		if err := Register(reg); !errors.Is(err, sentinel) {
			t.Errorf("Register(failAt=%d) = %v, want %v", failAt, err, sentinel)
		}
	}

	// Sub-registrars propagate errors directly too.
	if err := RegisterFreshnessSweepSchema(&b8RecordingRegistry{failAt: 1, failErr: sentinel}); !errors.Is(err, sentinel) {
		t.Errorf("RegisterFreshnessSweepSchema error = %v, want %v", err, sentinel)
	}
	if err := RegisterProvenanceSchema(&b8RecordingRegistry{failAt: 2, failErr: sentinel}); !errors.Is(err, sentinel) {
		t.Errorf("RegisterProvenanceSchema error = %v, want %v", err, sentinel)
	}
	if err := RegisterCoverageSchema(&b8RecordingRegistry{failAt: 3, failErr: sentinel}); !errors.Is(err, sentinel) {
		t.Errorf("RegisterCoverageSchema error = %v, want %v", err, sentinel)
	}
}
