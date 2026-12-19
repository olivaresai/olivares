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

type p47CatalogRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

func (r *p47CatalogRegistry) Register(d model.EntityDescriptor) error {
	if r.failAt > 0 && len(r.descriptors)+1 == r.failAt {
		return r.failErr
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *p47CatalogRegistry) Migrations(string, fs.FS) error { return nil }
func (r *p47CatalogRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (r *p47CatalogRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (r *p47CatalogRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func p47FindCatalogDescriptor(t *testing.T, descs []model.EntityDescriptor, kind model.Kind) model.EntityDescriptor {
	t.Helper()
	for _, d := range descs {
		if d.Kind == kind {
			return d
		}
	}
	t.Fatalf("descriptor %q not found", kind)
	return model.EntityDescriptor{}
}

func TestRegisterDeclaresAllSixCatalogEntitiesP47(t *testing.T) {
	reg := &p47CatalogRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() returned unexpected error: %v", err)
	}
	if len(reg.descriptors) != 6 {
		t.Fatalf("len(descriptors) = %d, want 6", len(reg.descriptors))
	}

	wantOrder := []struct {
		kind  model.Kind
		table string
	}{
		{EntryKind, EntryTable},
		{MCPAdmissionPolicyKind, MCPAdmissionPolicyTable},
		{MCPAdmissionKind, MCPAdmissionTable},
		{ConnectorAdmissionPolicyKind, ConnectorAdmissionPolicyTable},
		{ConnectorAdmissionKind, ConnectorAdmissionTable},
		{InstanceKind, InstanceTable},
	}

	for i, w := range wantOrder {
		got := reg.descriptors[i]
		if got.Kind != w.kind || got.Table != w.table {
			t.Fatalf("descriptor[%d] = (%q, %q), want (%q, %q)", i, got.Kind, got.Table, w.kind, w.table)
		}
		if !got.Kind.Valid() {
			t.Fatalf("descriptor[%d] kind %q is invalid", i, got.Kind)
		}
		if got.Kind.Namespace() != "catalog" {
			t.Fatalf("descriptor[%d] namespace = %q, want catalog", i, got.Kind.Namespace())
		}
	}
}

func TestRegisterUniqueIndexesLeadWithTenantIDP47(t *testing.T) {
	reg := &p47CatalogRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	for _, d := range reg.descriptors {
		if len(d.Indexes) == 0 {
			t.Fatalf("descriptor %q declared no unique index", d.Kind)
		}
		for _, idx := range d.Indexes {
			if !idx.Unique {
				t.Fatalf("descriptor %q index %q expected Unique=true", d.Kind, idx.Name)
			}
			if len(idx.Columns) < 2 || idx.Columns[0] != model.ColTenantID {
				t.Fatalf("descriptor %q index %q columns %v must lead with %q", d.Kind, idx.Name, idx.Columns, model.ColTenantID)
			}
		}
	}
}

func TestRegisterFieldsAvoidReservedBaseColumnsAndDuplicatesP47(t *testing.T) {
	reg := &p47CatalogRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	for _, d := range reg.descriptors {
		seen := make(map[string]bool, len(d.Fields))
		for _, f := range d.Fields {
			if model.IsReservedColumn(f.Name) {
				t.Fatalf("descriptor %q declares reserved base column %q", d.Kind, f.Name)
			}
			if seen[f.Name] {
				t.Fatalf("descriptor %q declares duplicate field %q", d.Kind, f.Name)
			}
			seen[f.Name] = true
		}
	}
}

func TestRegisterMCPAndConnectorAdmissionSchemasAreSymmetricP47(t *testing.T) {
	reg := &p47CatalogRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	mcpPolicy := p47FindCatalogDescriptor(t, reg.descriptors, MCPAdmissionPolicyKind)
	connPolicy := p47FindCatalogDescriptor(t, reg.descriptors, ConnectorAdmissionPolicyKind)
	if len(mcpPolicy.Fields) != len(connPolicy.Fields) {
		t.Fatalf("policy field counts differ: mcp=%d connector=%d", len(mcpPolicy.Fields), len(connPolicy.Fields))
	}
	for i := range mcpPolicy.Fields {
		if mcpPolicy.Fields[i].Name != connPolicy.Fields[i].Name || mcpPolicy.Fields[i].Kind != connPolicy.Fields[i].Kind {
			t.Fatalf("policy field[%d] mismatch: mcp=(%q,%v) connector=(%q,%v)",
				i, mcpPolicy.Fields[i].Name, mcpPolicy.Fields[i].Kind, connPolicy.Fields[i].Name, connPolicy.Fields[i].Kind)
		}
	}

	mcpAdm := p47FindCatalogDescriptor(t, reg.descriptors, MCPAdmissionKind)
	connAdm := p47FindCatalogDescriptor(t, reg.descriptors, ConnectorAdmissionKind)
	if len(mcpAdm.Fields) != len(connAdm.Fields) {
		t.Fatalf("admission field counts differ: mcp=%d connector=%d", len(mcpAdm.Fields), len(connAdm.Fields))
	}
	for i := range mcpAdm.Fields {
		if mcpAdm.Fields[i].Name != connAdm.Fields[i].Name || mcpAdm.Fields[i].Kind != connAdm.Fields[i].Kind {
			t.Fatalf("admission field[%d] mismatch: mcp=(%q,%v) connector=(%q,%v)",
				i, mcpAdm.Fields[i].Name, mcpAdm.Fields[i].Kind, connAdm.Fields[i].Name, connAdm.Fields[i].Kind)
		}
	}
}

func TestRegisterPropagatesRegistryErrorAtEveryStepP47(t *testing.T) {
	sentinel := errors.New("p47 catalog register failure")
	for step := 1; step <= 6; step++ {
		reg := &p47CatalogRegistry{failAt: step, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("step %d: Register() error = %v, want %v", step, err, sentinel)
		}
		if len(reg.descriptors) != step-1 {
			t.Fatalf("step %d: registered %d descriptors before failing, want %d", step, len(reg.descriptors), step-1)
		}
	}
}
