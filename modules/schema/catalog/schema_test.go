// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package catalog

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
	descs  []model.EntityDescriptor
	failAt int
	err    error
}

func (r *recordingRegistry) Register(d model.EntityDescriptor) error {
	if r.err != nil && len(r.descs) == r.failAt {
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

func TestRegisterDescriptorsAndContracts(t *testing.T) {
	reg := &recordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	want := []struct {
		kind     model.Kind
		table    string
		uniqCols []string
	}{
		{EntryKind, EntryTable, []string{model.ColTenantID, ColEntryKind, ColSlug, ColVersion}},
		{MCPAdmissionPolicyKind, MCPAdmissionPolicyTable, []string{model.ColTenantID, ColMAPScope}},
		{MCPAdmissionKind, MCPAdmissionTable, []string{model.ColTenantID, ColMAdmEntry}},
		{ConnectorAdmissionPolicyKind, ConnectorAdmissionPolicyTable, []string{model.ColTenantID, ColCAPScope}},
		{ConnectorAdmissionKind, ConnectorAdmissionTable, []string{model.ColTenantID, ColCAdmEntry}},
		{InstanceKind, InstanceTable, []string{model.ColTenantID, ColEntryID, ColInstName}},
	}

	if len(reg.descs) != len(want) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descs), len(want))
	}

	for i, w := range want {
		d := reg.descs[i]
		if d.Kind != w.kind || d.Table != w.table {
			t.Errorf("desc[%d] = (%q, %q), want (%q, %q)", i, d.Kind, d.Table, w.kind, w.table)
		}
		if !d.Kind.Valid() || d.Kind.Namespace() != "catalog" {
			t.Errorf("desc[%d].Kind = %q invalid or wrong namespace", i, d.Kind)
		}
		if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "catalog_") {
			t.Errorf("desc[%d].Table = %q violates table naming bounds", i, d.Table)
		}
		for _, f := range d.Fields {
			if model.IsReservedColumn(f.Name) {
				t.Errorf("%s declares reserved column %q", d.Kind, f.Name)
			}
			if !f.Kind.Valid() {
				t.Errorf("%s.%s has invalid SQLKind %v", d.Kind, f.Name, f.Kind)
			}
			switch f.Kind {
			case model.KindText, model.KindJSON, model.KindUUID, model.KindBytes:
				if f.Principal == nil {
					t.Errorf("%s.%s (%s) missing Principal declaration", d.Kind, f.Name, f.Kind)
				}
			}
		}
		var gotUniq []string
		for _, idx := range d.Indexes {
			if idx.Unique {
				if len(idx.Columns) == 0 || idx.Columns[0] != model.ColTenantID {
					t.Errorf("%s unique index %q must lead with %s", d.Kind, idx.Name, model.ColTenantID)
				}
				gotUniq = idx.Columns
			}
		}
		if !reflect.DeepEqual(gotUniq, w.uniqCols) {
			t.Errorf("%s unique index columns = %v, want %v", d.Kind, gotUniq, w.uniqCols)
		}
	}
}

func TestRegisterErrorPropagation(t *testing.T) {
	sentinel := errors.New("register failed")
	for failAt := 0; failAt < 6; failAt++ {
		reg := &recordingRegistry{failAt: failAt, err: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: err = %v, want %v", failAt, err, sentinel)
		}
		if len(reg.descs) != failAt {
			t.Fatalf("failAt=%d: registered %d descriptors before failure, want %d", failAt, len(reg.descs), failAt)
		}
	}
}

func TestSQLiteUniqueIndexesAndTenantIsolation(t *testing.T) {
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "catalog-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "catalog-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	entryID := model.NewID().String()

	cases := []struct {
		name string
		kind model.Kind
		rec  model.Record
	}{
		{
			name: "entry",
			kind: EntryKind,
			rec: model.Record{
				ColEntryKind: "mcp_server", ColName: "GitHub MCP", ColSlug: "github-mcp",
				ColVersion: "1.0.0", ColStatus: "approved",
			},
		},
		{
			name: "mcp_admission_policy",
			kind: MCPAdmissionPolicyKind,
			rec: model.Record{
				ColMAPScope: "tenant", ColMAPRequire: true, ColMAPRequireDigest: true,
			},
		},
		{
			name: "mcp_admission",
			kind: MCPAdmissionKind,
			rec: model.Record{
				ColMAdmEntry: entryID, ColMAdmVerified: true, ColMAdmArtifact: true,
				ColMAdmTLogSeen: true, ColMAdmTLogOK: true,
			},
		},
		{
			name: "connector_admission_policy",
			kind: ConnectorAdmissionPolicyKind,
			rec: model.Record{
				ColCAPScope: "tenant", ColCAPRequire: true, ColCAPRequireDigest: false,
			},
		},
		{
			name: "connector_admission",
			kind: ConnectorAdmissionKind,
			rec: model.Record{
				ColCAdmEntry: entryID, ColCAdmVerified: true, ColCAdmArtifact: false,
				ColCAdmTLogSeen: false, ColCAdmTLogOK: false,
			},
		},
		{
			name: "instance",
			kind: InstanceKind,
			rec: model.Record{
				ColEntryID: entryID, ColEntryKind: "mcp_server", ColEntrySlug: "github-mcp",
				ColEntryVersion: "1.0.0", ColInstName: "prod-github", ColInstStatus: "active",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var createdID model.ID
			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				rec, err := repo.Create(ctx, tc.rec)
				if err != nil {
					return err
				}
				createdID = model.ID(rec.String(model.ColID))
				return nil
			}); err != nil {
				t.Fatalf("Create in tenantA: %v", err)
			}

			err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				_, err = repo.Create(ctx, tc.rec)
				return err
			})
			if !errors.Is(err, store.ErrConflict) {
				t.Fatalf("duplicate Create in tenantA = %v, want ErrConflict", err)
			}

			if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				if _, err := repo.Get(ctx, createdID); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("cross-tenant Get = %v, want ErrNotFound", err)
				}
				_, err = repo.Create(ctx, tc.rec)
				return err
			}); err != nil {
				t.Fatalf("same key in tenantB: %v", err)
			}
		})
	}
}
