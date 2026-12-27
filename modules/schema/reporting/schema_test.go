// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package reporting

import (
	"context"
	"errors"
	"io/fs"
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

func TestRegisterDescriptorsAndPreservationContracts(t *testing.T) {
	reg := &recordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	want := []struct {
		kind         model.Kind
		table        string
		preservation model.PreservationRole
	}{
		{ScheduleKind, ScheduleTable, model.PreservationOrdinary},
		{ScheduleRunKind, ScheduleRunTbl, model.PreservationMaterial},
		{RecipientKind, RecipientTable, model.PreservationOrdinary},
		{DeliveryKind, DeliveryTable, model.PreservationMaterial},
		{BrandingKind, BrandingTable, model.PreservationOrdinary},
		{TemplateKind, TemplateTable, model.PreservationOrdinary},
	}

	if len(reg.descs) != len(want) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descs), len(want))
	}

	for i, w := range want {
		d := reg.descs[i]
		if d.Kind != w.kind || d.Table != w.table {
			t.Errorf("desc[%d] = (%q, %q), want (%q, %q)", i, d.Kind, d.Table, w.kind, w.table)
		}
		if !d.Kind.Valid() || d.Kind.Namespace() != "reporting" {
			t.Errorf("desc[%d].Kind = %q invalid or wrong namespace", i, d.Kind)
		}
		if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "reporting_") {
			t.Errorf("desc[%d].Table = %q violates table naming bounds", i, d.Table)
		}
		if d.Preservation != w.preservation {
			t.Errorf("%s: Preservation = %v, want %v", d.Kind, d.Preservation, w.preservation)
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

func TestSQLiteCRUDTenantIsolationAndMaterialPreservation(t *testing.T) {
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "reporting-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "reporting-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	ts := model.NewTimestamp(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)).String()

	// Ordinary entities support full Create/Get/Update/Delete and tenant isolation.
	ordinaryCases := []struct {
		name      string
		kind      model.Kind
		rec       model.Record
		updateCol string
		updateVal any
	}{
		{
			name:      "schedule",
			kind:      ScheduleKind,
			rec:       model.Record{ColSchedReportType: "executive", ColSchedFormat: "pdf", ColSchedCron: "0 8 * * 1", ColSchedEnabled: true},
			updateCol: ColSchedEnabled,
			updateVal: false,
		},
		{
			name:      "recipient",
			kind:      RecipientKind,
			rec:       model.Record{ColRcptScheduleID: "sched-1", ColRcptUserID: model.NewID().String()},
			updateCol: ColRcptScheduleID,
			updateVal: "sched-2",
		},
		{
			name:      "branding",
			kind:      BrandingKind,
			rec:       model.Record{ColBrandCompany: "Acme AI", ColBrandPrimary: "#112233"},
			updateCol: ColBrandCompany,
			updateVal: "Acme Enterprise",
		},
		{
			name:      "template",
			kind:      TemplateKind,
			rec:       model.Record{ColTmplReportType: "executive", ColTmplHTML: "<h1>Report</h1>"},
			updateCol: ColTmplHTML,
			updateVal: "<h1>Updated</h1>",
		},
	}

	for _, tc := range ordinaryCases {
		t.Run("ordinary/"+tc.name, func(t *testing.T) {
			var created model.Record
			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				created, err = repo.Create(ctx, tc.rec)
				return err
			}); err != nil {
				t.Fatalf("Create: %v", err)
			}

			createdID := model.ID(created.String(model.ColID))
			if err := st.View(ctx, tenantB, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				_, err = repo.Get(ctx, createdID)
				return err
			}); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("cross-tenant Get = %v, want ErrNotFound", err)
			}

			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				created[tc.updateCol] = tc.updateVal
				if _, err := repo.Update(ctx, created); err != nil {
					return err
				}
				return repo.Delete(ctx, createdID)
			}); err != nil {
				t.Fatalf("Update/Delete: %v", err)
			}
		})
	}

	// PreservationMaterial tables allow Create/Get, but fail closed on destructive
	// Update/Delete when no disposition authority is registered on the store.
	materialCases := []struct {
		name   string
		kind   model.Kind
		status string // the stored column the update replaces
		rec    model.Record
	}{
		{
			name:   "schedule_run",
			kind:   ScheduleRunKind,
			status: ColRunStatus,
			rec: model.Record{
				ColRunScheduleID: "sched-1", ColRunReportType: "executive",
				ColRunFormat: "pdf", ColRunRanAt: ts, ColRunStatus: "ok",
				ColRunOutput: []byte("%PDF-1.7"),
			},
		},
		{
			name:   "schedule_delivery",
			kind:   DeliveryKind,
			status: ColDlvStatus,
			rec: model.Record{
				ColDlvRunID: "run-1", ColDlvScheduleID: "sched-1", ColDlvStatus: "sent",
				ColDlvRecipients: int64(2), ColDlvSent: int64(2), ColDlvFailed: int64(0), ColDlvAttempts: int64(1),
			},
		},
	}

	for _, tc := range materialCases {
		t.Run("material/"+tc.name, func(t *testing.T) {
			var created model.Record
			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				created, err = repo.Create(ctx, tc.rec)
				return err
			}); err != nil {
				t.Fatalf("Create: %v", err)
			}

			createdID := model.ID(created.String(model.ColID))
			if err := st.View(ctx, tenantB, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				_, err = repo.Get(ctx, createdID)
				return err
			}); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("cross-tenant Get = %v, want ErrNotFound", err)
			}

			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				created[tc.status] = "failed"
				_, err = repo.Update(ctx, created)
				return err
			}); !errors.Is(err, store.ErrInvalidDescriptor) {
				t.Errorf("Update without disposition authority = %v, want ErrInvalidDescriptor", err)
			}

			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				return repo.Delete(ctx, createdID)
			}); !errors.Is(err, store.ErrInvalidDescriptor) {
				t.Errorf("Delete without disposition authority = %v, want ErrInvalidDescriptor", err)
			}
		})
	}
}
