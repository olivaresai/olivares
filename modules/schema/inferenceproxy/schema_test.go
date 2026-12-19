// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package inferenceproxy

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"time"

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
		uniqSets [][]string
	}{
		{ConfigKind, ConfigTable, [][]string{{model.ColTenantID}}},
		{DLPRuleKind, DLPRuleTable, [][]string{{model.ColTenantID, ColClass}}},
		{DeviceGrantKind, DeviceGrantTable, [][]string{
			{model.ColTenantID, ColDeviceCode},
			{model.ColTenantID, ColUserCode},
		}},
	}

	if len(reg.descs) != len(want) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descs), len(want))
	}

	for i, w := range want {
		d := reg.descs[i]
		if d.Kind != w.kind || d.Table != w.table {
			t.Errorf("desc[%d] = (%q, %q), want (%q, %q)", i, d.Kind, d.Table, w.kind, w.table)
		}
		if !d.Kind.Valid() || d.Kind.Namespace() != "inferenceproxy" {
			t.Errorf("desc[%d].Kind = %q invalid or wrong namespace", i, d.Kind)
		}
		if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "inferenceproxy_") {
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
		var gotUniq [][]string
		for _, idx := range d.Indexes {
			if idx.Unique {
				if len(idx.Columns) == 0 || idx.Columns[0] != model.ColTenantID {
					t.Errorf("%s unique index %q must lead with %s", d.Kind, idx.Name, model.ColTenantID)
				}
				gotUniq = append(gotUniq, idx.Columns)
			}
		}
		if !reflect.DeepEqual(gotUniq, w.uniqSets) {
			t.Errorf("%s unique indexes = %v, want %v", d.Kind, gotUniq, w.uniqSets)
		}
	}

	// Verify expand-only nullable posture column stays last and nullable on ConfigKind.
	cfgFields := reg.descs[0].Fields
	last := cfgFields[len(cfgFields)-1]
	if last.Name != ColRecordMandatoryChosen || !last.Nullable || last.Kind != model.KindBool {
		t.Errorf("last config field = %+v, want nullable bool %q", last, ColRecordMandatoryChosen)
	}
}

func TestRegisterErrorPropagation(t *testing.T) {
	sentinel := errors.New("register failed")
	for failAt := 0; failAt < 3; failAt++ {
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

func TestSQLiteSingletonDualUniqueIndexesAndTenantIsolation(t *testing.T) {
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "ip-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "ip-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	expTS := model.NewTimestamp(time.Date(2026, 6, 1, 13, 0, 0, 0, time.UTC)).String()

	cases := []struct {
		name string
		kind model.Kind
		rec  model.Record
	}{
		{
			name: "config_singleton",
			kind: ConfigKind,
			rec: model.Record{
				ColFailOpen: false, ColResponseDLPMode: "buffer", ColRecordMandatory: false,
				ColGateModelAccess: true, ColGateBudget: true, ColGateResidency: true,
				ColGateContextWin: true, ColGateDLPRequest: true, ColGateDLPResponse: true,
				ColUpdatedBy: "user:u1",
			},
		},
		{
			name: "dlp_rule",
			kind: DLPRuleKind,
			rec: model.Record{
				ColClass: "secret", ColAction: "deny", ColCreatedBy: "user:u1",
			},
		},
		{
			name: "device_grant",
			kind: DeviceGrantKind,
			rec: model.Record{
				ColDeviceCode: "dev-code-1", ColUserCode: "ABCD-1234",
				ColGrantState: "pending", ColGrantExpires: expTS,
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

			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				_, err = repo.Create(ctx, tc.rec)
				return err
			}); !errors.Is(err, store.ErrConflict) {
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

	// Verify BOTH independent unique constraints on DeviceGrantKind:
	// duplicate device_code with fresh user_code AND duplicate user_code with fresh device_code.
	dupGrants := []struct {
		name string
		rec  model.Record
	}{
		{
			name: "duplicate_device_code",
			rec: model.Record{
				ColDeviceCode: "dev-code-1", ColUserCode: "WXYZ-9999",
				ColGrantState: "pending", ColGrantExpires: expTS,
			},
		},
		{
			name: "duplicate_user_code",
			rec: model.Record{
				ColDeviceCode: "dev-code-2", ColUserCode: "ABCD-1234",
				ColGrantState: "pending", ColGrantExpires: expTS,
			},
		},
	}
	for _, tc := range dupGrants {
		t.Run("device_grant/"+tc.name, func(t *testing.T) {
			err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(DeviceGrantKind)
				if err != nil {
					return err
				}
				_, err = repo.Create(ctx, tc.rec)
				return err
			})
			if !errors.Is(err, store.ErrConflict) {
				t.Fatalf("%s = %v, want ErrConflict", tc.name, err)
			}
		})
	}
}
