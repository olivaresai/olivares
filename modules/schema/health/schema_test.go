// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package health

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
		kind       model.Kind
		table      string
		appendOnly bool
		uniqCols   []string
	}{
		{CheckKind, CheckTable, false, []string{model.ColTenantID, ColSubjectKind, ColSubjectRef}},
		{EventKind, EventTable, true, nil},
		{IncidentKind, IncidentTable, false, nil},
		{SampleKind, SampleTable, false, nil},
		{DependencyKind, DependencyTable, false, []string{model.ColTenantID, ColDepFromRef, ColDepToRef, ColDepRelation}},
	}

	if len(reg.descs) != len(want) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descs), len(want))
	}

	for i, w := range want {
		d := reg.descs[i]
		if d.Kind != w.kind || d.Table != w.table {
			t.Errorf("desc[%d] = (%q, %q), want (%q, %q)", i, d.Kind, d.Table, w.kind, w.table)
		}
		if !d.Kind.Valid() || d.Kind.Namespace() != "health" {
			t.Errorf("desc[%d].Kind = %q invalid or wrong namespace", i, d.Kind)
		}
		if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "health_") {
			t.Errorf("desc[%d].Table = %q violates table naming bounds", i, d.Table)
		}
		if d.AppendOnly != w.appendOnly {
			t.Errorf("%s: AppendOnly = %v, want %v", d.Kind, d.AppendOnly, w.appendOnly)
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
	for failAt := 0; failAt < 5; failAt++ {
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

func TestSQLiteUniqueIndexesTenantIsolationAndAppendOnly(t *testing.T) {
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "health-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "health-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	ts := model.NewTimestamp(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)).String()

	uniqueCases := []struct {
		name string
		kind model.Kind
		rec  model.Record
	}{
		{
			name: "check",
			kind: CheckKind,
			rec: model.Record{
				ColSubjectKind: "agent", ColSubjectRef: "billing-agent",
				ColExpectedIvl: int64(60), ColGraceFactor: int64(2), ColSLATargetPM: int64(999000),
				ColDesiredStat: "active", ColOwnerActor: "user:u1", ColOwnerActorK: "user",
				ColLastState: "healthy", ColLastLatency: int64(42), ColSLABreachOpen: false,
			},
		},
		{
			name: "dependency",
			kind: DependencyKind,
			rec: model.Record{
				ColDepFromKind: "agent", ColDepFromRef: "billing-agent",
				ColDepToKind: "mcp", ColDepToRef: "github-mcp", ColDepRelation: "uses_mcp",
				ColDepObserved: int64(3), ColDepFirstAt: ts, ColDepLastAt: ts,
			},
		},
	}

	var checkID string
	for _, tc := range uniqueCases {
		t.Run("unique/"+tc.name, func(t *testing.T) {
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
				if tc.kind == CheckKind {
					checkID = createdID.String()
				}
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

	// IncidentKind and SampleKind support mutable lifecycle and cleanup.
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		incidents, err := sc.Ext(IncidentKind)
		if err != nil {
			return err
		}
		inc, err := incidents.Create(ctx, model.Record{
			ColInSubjectKind: "agent", ColInSubjectRef: "billing-agent", ColInCheckRef: checkID,
			ColInKind: "degraded", ColInSeverity: "high", ColInState: "open", ColInOpenedAt: ts,
		})
		if err != nil {
			return err
		}
		inc[ColInState] = "resolved"
		inc[ColInResolvedAt] = ts
		if _, err := incidents.Update(ctx, inc); err != nil {
			return err
		}

		samples, err := sc.Ext(SampleKind)
		if err != nil {
			return err
		}
		sm, err := samples.Create(ctx, model.Record{
			ColSmCheckRef: checkID, ColSmLatency: int64(55), ColSmObservedAt: ts,
		})
		if err != nil {
			return err
		}
		return samples.Delete(ctx, model.ID(sm.String(model.ColID)))
	}); err != nil {
		t.Fatalf("incident/sample lifecycle: %v", err)
	}

	// EventKind is append-only: Update and Delete fail with ErrAppendOnly.
	var evRec model.Record
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		events, err := sc.Ext(EventKind)
		if err != nil {
			return err
		}
		evRec, err = events.Create(ctx, model.Record{
			ColEvSubjectKind: "agent", ColEvSubjectRef: "billing-agent", ColEvCheckRef: checkID,
			ColEvState: "degraded", ColEvPrevState: "healthy", ColEvLatency: int64(250),
			ColEvCause: "report", ColEvOccurredAt: ts,
		})
		return err
	}); err != nil {
		t.Fatalf("Create event: %v", err)
	}

	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		events, err := sc.Ext(EventKind)
		if err != nil {
			return err
		}
		_, err = events.Update(ctx, evRec)
		return err
	}); !errors.Is(err, store.ErrAppendOnly) {
		t.Errorf("Update event = %v, want ErrAppendOnly", err)
	}

	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		events, err := sc.Ext(EventKind)
		if err != nil {
			return err
		}
		return events.Delete(ctx, model.ID(evRec.String(model.ColID)))
	}); !errors.Is(err, store.ErrAppendOnly) {
		t.Errorf("Delete event = %v, want ErrAppendOnly", err)
	}
}
