// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package catalog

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

func TestRegisterAllCatalogSchemasCoverage(t *testing.T) {
	t.Parallel()
	reg := &b8RecordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	wantTables := map[model.Kind]string{
		EntryKind:                    EntryTable,
		MCPAdmissionPolicyKind:       MCPAdmissionPolicyTable,
		MCPAdmissionKind:             MCPAdmissionTable,
		ConnectorAdmissionPolicyKind: ConnectorAdmissionPolicyTable,
		ConnectorAdmissionKind:       ConnectorAdmissionTable,
		InstanceKind:                 InstanceTable,
	}

	if len(reg.descriptors) != len(wantTables) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descriptors), len(wantTables))
	}

	wantUniqueIndexes := map[model.Kind]string{
		EntryKind:                    "catalog_entry_uniq",
		MCPAdmissionPolicyKind:       "catalog_mcp_admission_policy_uniq",
		MCPAdmissionKind:             "catalog_mcp_admission_uniq",
		ConnectorAdmissionPolicyKind: "catalog_connector_admission_policy_uniq",
		ConnectorAdmissionKind:       "catalog_connector_admission_uniq",
		InstanceKind:                 "catalog_instance_uniq",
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
		for _, f := range d.Fields {
			switch f.Kind {
			case model.KindText, model.KindJSON, model.KindUUID:
				if f.Principal == nil {
					t.Errorf("kind %q field %q (%v) missing Principal declaration", d.Kind, f.Name, f.Kind)
				}
			}
		}
		if len(d.Indexes) != 1 || !d.Indexes[0].Unique || d.Indexes[0].Name != wantUniqueIndexes[d.Kind] {
			t.Errorf("kind %q indexes = %+v, want single unique index %q", d.Kind, d.Indexes, wantUniqueIndexes[d.Kind])
		} else if len(d.Indexes[0].Columns) == 0 || d.Indexes[0].Columns[0] != model.ColTenantID {
			t.Errorf("unique index %q on %q does not lead with %q: %v", d.Indexes[0].Name, d.Table, model.ColTenantID, d.Indexes[0].Columns)
		}
		seen[d.Kind] = true
	}
	if len(seen) != len(wantTables) {
		t.Errorf("seen %d distinct kinds, want %d", len(seen), len(wantTables))
	}
}

func TestCatalogAdmissionSubRegistrarsCoverage(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("admission register failed")

	mcpReg := &b8RecordingRegistry{}
	if err := registerMCPAdmissionSchemas(mcpReg); err != nil {
		t.Fatalf("registerMCPAdmissionSchemas: %v", err)
	}
	if len(mcpReg.descriptors) != 2 {
		t.Fatalf("registerMCPAdmissionSchemas registered %d descriptors, want 2", len(mcpReg.descriptors))
	}
	for failAt := 1; failAt <= 2; failAt++ {
		if err := registerMCPAdmissionSchemas(&b8RecordingRegistry{failAt: failAt, failErr: sentinel}); !errors.Is(err, sentinel) {
			t.Errorf("registerMCPAdmissionSchemas(failAt=%d) = %v, want %v", failAt, err, sentinel)
		}
	}

	connReg := &b8RecordingRegistry{}
	if err := registerConnectorAdmissionSchemas(connReg); err != nil {
		t.Fatalf("registerConnectorAdmissionSchemas: %v", err)
	}
	if len(connReg.descriptors) != 2 {
		t.Fatalf("registerConnectorAdmissionSchemas registered %d descriptors, want 2", len(connReg.descriptors))
	}
	for failAt := 1; failAt <= 2; failAt++ {
		if err := registerConnectorAdmissionSchemas(&b8RecordingRegistry{failAt: failAt, failErr: sentinel}); !errors.Is(err, sentinel) {
			t.Errorf("registerConnectorAdmissionSchemas(failAt=%d) = %v, want %v", failAt, err, sentinel)
		}
	}
}

func TestRegisterCatalogErrorPropagationCoverage(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("register catalog failed")

	for failAt := 1; failAt <= 6; failAt++ {
		reg := &b8RecordingRegistry{failAt: failAt, failErr: sentinel}
		if err := Register(reg); !errors.Is(err, sentinel) {
			t.Errorf("Register(failAt=%d) = %v, want %v", failAt, err, sentinel)
		}
	}
}
