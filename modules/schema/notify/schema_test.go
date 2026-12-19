// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package notify

import (
	"context"
	"encoding/json"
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

func TestRegisterDescriptorsAndRouteRevisionDescriptor(t *testing.T) {
	revDesc := RouteRevisionDescriptor()
	if revDesc.Kind != RouteRevisionKind || revDesc.Table != RouteRevisionTable || !revDesc.AppendOnly {
		t.Fatalf("unexpected RouteRevisionDescriptor: %+v", revDesc)
	}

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
		{RouteRevisionKind, RouteRevisionTable, true, nil},
		{RouteKind, RouteTable, false, []string{model.ColTenantID, ColName}},
		{DeliveryKind, DeliveryTable, true, nil},
		{OutboxKind, OutboxTable, false, nil},
	}

	if len(reg.descs) != len(want) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descs), len(want))
	}

	for i, w := range want {
		d := reg.descs[i]
		if d.Kind != w.kind || d.Table != w.table {
			t.Errorf("desc[%d] = (%q, %q), want (%q, %q)", i, d.Kind, d.Table, w.kind, w.table)
		}
		if !d.Kind.Valid() || d.Kind.Namespace() != "notify" {
			t.Errorf("desc[%d].Kind = %q invalid or wrong namespace", i, d.Kind)
		}
		if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "notify_") {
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
	for failAt := 0; failAt < 4; failAt++ {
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
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "notify-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "notify-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	ts := model.NewTimestamp(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)).String()

	routeRec := model.Record{
		ColName: "high-sev-pager", ColEnabled: true, ColDestination: "pagerduty-prod",
		ColDedupWindow: int64(300), ColThrottleWin: int64(60), ColPriority: int64(10),
		ColOwnerActor: "user:u1", ColOwnerActorK: "user",
	}

	var routeID model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(RouteKind)
		if err != nil {
			return err
		}
		rec, err := repo.Create(ctx, routeRec)
		if err != nil {
			return err
		}
		routeID = model.ID(rec.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("Create route in tenantA: %v", err)
	}

	// Duplicate route name in same tenant conflicts; same name in tenantB succeeds.
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(RouteKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, routeRec)
		return err
	}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate route in tenantA = %v, want ErrConflict", err)
	}

	if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
		repo, err := sc.Ext(RouteKind)
		if err != nil {
			return err
		}
		if _, err := repo.Get(ctx, routeID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("cross-tenant Get route = %v, want ErrNotFound", err)
		}
		_, err = repo.Create(ctx, routeRec)
		return err
	}); err != nil {
		t.Fatalf("same route name in tenantB: %v", err)
	}

	// Outbox is mutable (queued -> delivering -> delivered).
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		outbox, err := sc.Ext(OutboxKind)
		if err != nil {
			return err
		}
		rec, err := outbox.Create(ctx, model.Record{
			ColObStatus: ObStatusQueued, ColObAttempts: int64(0),
			ColObNextAt: ts, ColObLastAt: ts, ColObDestination: "pagerduty-prod",
			ColObNotifyJSON: `{"title":"Alert"}`, ColObEventType: "finding.reported",
			ColObKind: "security_alert", ColObSeverity: "high", ColObSubjectKind: "agent",
			ColObSubjectRef: "agent-1", ColObDedupKey: "dedup-1", ColObOccurredAt: ts,
		})
		if err != nil {
			return err
		}
		rec[ColObStatus] = ObStatusDelivering
		rec[ColObAttempts] = int64(1)
		rec, err = outbox.Update(ctx, rec)
		if err != nil {
			return err
		}
		rec[ColObStatus] = ObStatusDelivered
		_, err = outbox.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("outbox transition: %v", err)
	}

	// Append-only ledgers: RouteRevisionKind and DeliveryKind reject Update and Delete.
	appendOnlyCases := []struct {
		name string
		kind model.Kind
		rec  model.Record
	}{
		{
			name: "route_revision",
			kind: RouteRevisionKind,
			rec: model.Record{
				ColRevSubject: routeID.String(), ColRevOp: "create",
				ColRevSnapshot: `{"name":"high-sev-pager"}`, ColRevActor: "user:u1", ColRevActorK: "user",
			},
		},
		{
			name: "delivery",
			kind: DeliveryKind,
			rec: model.Record{
				ColDelDestination: "pagerduty-prod", ColDelEventType: "finding.reported",
				ColDelKind: "security_alert", ColDelSeverity: "high", ColDelSubjectKind: "agent",
				ColDelSubjectRef: "agent-1", ColDelDedupKey: "dedup-1", ColDelStatus: "delivered",
				ColDelOccurredAt: ts,
			},
		},
	}

	for _, tc := range appendOnlyCases {
		t.Run("append_only/"+tc.name, func(t *testing.T) {
			var rec model.Record
			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				rec, err = repo.Create(ctx, tc.rec)
				return err
			}); err != nil {
				t.Fatalf("Create: %v", err)
			}

			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				_, err = repo.Update(ctx, rec)
				return err
			}); !errors.Is(err, store.ErrAppendOnly) {
				t.Errorf("Update = %v, want ErrAppendOnly", err)
			}

			if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
				repo, err := sc.Ext(tc.kind)
				if err != nil {
					return err
				}
				return repo.Delete(ctx, model.ID(rec.String(model.ColID)))
			}); !errors.Is(err, store.ErrAppendOnly) {
				t.Errorf("Delete = %v, want ErrAppendOnly", err)
			}
		})
	}
}

func TestRouteDTOJSONRoundTripAndStatusConstants(t *testing.T) {
	statuses := []string{ObStatusQueued, ObStatusDelivering, ObStatusDelivered, ObStatusDead}
	seen := make(map[string]bool, len(statuses))
	for _, s := range statuses {
		if s == "" || seen[s] {
			t.Fatalf("invalid or duplicate outbox status constant %q", s)
		}
		seen[s] = true
	}

	dto := RouteDTO{
		ID:                    "route-1",
		Name:                  "sec-critical",
		Enabled:               true,
		MatchTypes:            []string{"finding.reported"},
		MatchKinds:            []string{"security_*"},
		MinSeverity:           "high",
		MatchSources:          []string{"security"},
		MatchSubjectKinds:     []string{"agent"},
		Destination:           "slack-sec",
		DedupWindowSeconds:    300,
		ThrottleWindowSeconds: 60,
		Priority:              1,
		OwnerActor:            "user:u1",
		CreatedAt:             "2026-06-01T12:00:00Z",
	}
	raw, err := json.Marshal(dto)
	if err != nil {
		t.Fatalf("json.Marshal(RouteDTO): %v", err)
	}
	var got RouteDTO
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("json.Unmarshal(RouteDTO): %v", err)
	}
	if !reflect.DeepEqual(got, dto) {
		t.Fatalf("RouteDTO round-trip = %+v, want %+v", got, dto)
	}
}
