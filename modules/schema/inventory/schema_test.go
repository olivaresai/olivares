// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package inventory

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
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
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

func TestRegisterDescriptorsAndSubRegistrars(t *testing.T) {
	reg := &recordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	wantKinds := []struct {
		kind        model.Kind
		table       string
		uniqueCount int
	}{
		{CatalogEntryKind, CatalogEntryTable, 1},
		{FreshnessSweepKind, FreshnessSweepTable, 1},
		{ObservationReceiptKind, "inventory_observation_receipt", 1},
		{ObservationMemberKind, "inventory_observation_member", 1},
		{ObservationConflictKind, "inventory_observation_conflict", 1},
		{CollectionSourceKind, "inventory_collection_source", 1},
		{CollectionRunKind, "inventory_collection_run", 1},
		{CollectionScopeKind, "inventory_collection_scope", 1},
		{CollectionAdmissionKind, "inventory_collection_admission", 2},
		{CollectionRejectionKind, "inventory_collection_rejection", 1},
	}

	if len(reg.descs) != len(wantKinds) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descs), len(wantKinds))
	}

	for i, w := range wantKinds {
		d := reg.descs[i]
		if d.Kind != w.kind || d.Table != w.table {
			t.Errorf("desc[%d] = (%q, %q), want (%q, %q)", i, d.Kind, d.Table, w.kind, w.table)
		}
		if !d.Kind.Valid() || d.Kind.Namespace() != "inventory" {
			t.Errorf("desc[%d].Kind = %q invalid or wrong namespace", i, d.Kind)
		}
		if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "inventory_") {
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
		uniqSeen := 0
		for _, idx := range d.Indexes {
			if idx.Unique {
				uniqSeen++
				if len(idx.Columns) == 0 || idx.Columns[0] != model.ColTenantID {
					t.Errorf("%s unique index %q must lead with %s", d.Kind, idx.Name, model.ColTenantID)
				}
			}
		}
		if uniqSeen != w.uniqueCount {
			t.Errorf("%s unique indexes = %d, want %d", d.Kind, uniqSeen, w.uniqueCount)
		}
	}

	// Verify each exported sub-registrar registers its expected entities standalone.
	subTests := []struct {
		name      string
		fn        func(store.ExtensionRegistry) error
		wantKinds []model.Kind
	}{
		{"freshness", RegisterFreshnessSweepSchema, []model.Kind{FreshnessSweepKind}},
		{"provenance", RegisterProvenanceSchema, []model.Kind{ObservationReceiptKind, ObservationMemberKind, ObservationConflictKind}},
		{"coverage", RegisterCoverageSchema, []model.Kind{CollectionSourceKind, CollectionRunKind, CollectionScopeKind, CollectionAdmissionKind, CollectionRejectionKind}},
	}
	for _, st := range subTests {
		t.Run(st.name, func(t *testing.T) {
			r := &recordingRegistry{}
			if err := st.fn(r); err != nil {
				t.Fatalf("%s: %v", st.name, err)
			}
			got := make([]model.Kind, len(r.descs))
			for i, d := range r.descs {
				got[i] = d.Kind
			}
			if !reflect.DeepEqual(got, st.wantKinds) {
				t.Errorf("%s kinds = %v, want %v", st.name, got, st.wantKinds)
			}
		})
	}
}

func TestRegisterErrorPropagation(t *testing.T) {
	sentinel := errors.New("register failed")
	for failAt := 0; failAt < 10; failAt++ {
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
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "inventory-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "inventory-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	ts := model.NewTimestamp(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)).String()
	entityID := model.NewID().String()
	receiptID := model.NewID().String()

	cases := []struct {
		name string
		kind model.Kind
		rec  model.Record
	}{
		{
			name: "catalog_entry",
			kind: CatalogEntryKind,
			rec: model.Record{
				ColEntityKind: KindAgent, ColEntityID: entityID, ColName: "billing-agent",
				ColStatus: StatusActive, ColFirstSeen: ts, ColLastSeen: ts, ColOccurrence: int64(1),
			},
		},
		{
			name: "freshness_sweep_singleton",
			kind: FreshnessSweepKind,
			rec:  model.Record{ColCycleCutoffAt: ts, ColCatalogCursor: "cur-1"},
		},
		{
			name: "observation_receipt",
			kind: ObservationReceiptKind,
			rec: model.Record{
				ColReceiptKey: "rk-1", ColFactsHash: "digest-1", ColFacts: `{"version":1}`,
				ColFirstSeen: ts, ColLastSeen: ts, ColDeliveries: int64(1), ColMemberCount: int64(1),
			},
		},
		{
			name: "observation_member",
			kind: ObservationMemberKind,
			rec: model.Record{
				ColReceiptID: receiptID, ColMemberOrdinal: int64(0), ColEntityKind: KindTool,
				ColEntityID: entityID, ColFacts: `{"kind":"tool"}`,
			},
		},
		{
			name: "observation_conflict",
			kind: ObservationConflictKind,
			rec: model.Record{
				ColReceiptID: receiptID, ColFactsHash: "digest-conflict", ColFacts: `{"version":1}`,
				ColFirstSeen: ts, ColLastSeen: ts, ColDeliveries: int64(1),
			},
		},
		{
			name: "collection_source",
			kind: CollectionSourceKind,
			rec: model.Record{
				CSourceKey: "sk-1", ColSourceID: "src-1", CRevision: int64(1),
				CEnvironment: "env-1", COrder: int64(1), CRun: "run-1",
			},
		},
		{
			name: "collection_run",
			kind: CollectionRunKind,
			rec: model.Record{
				CRun: "run-1", CSourceKey: "sk-1", ColSourceID: "src-1", CRevision: int64(1),
				CEnvironment: "env-1", COrder: int64(1), CHostStart: ts, CState: "complete",
				CReason: "ok", CAdmitted: int64(1), CCommitted: int64(1), CExpected: int64(1),
				CProjection: "committed",
			},
		},
		{
			name: "collection_scope",
			kind: CollectionScopeKind,
			rec: model.Record{
				CScopeKey: "scope-1", CLastQualified: "run-1", COrder: int64(1),
			},
		},
		{
			name: "collection_admission",
			kind: CollectionAdmissionKind,
			rec: model.Record{
				CRun: "run-1", ColEventID: "evt-1", ColMemberOrdinal: int64(0), ColFactsHash: "digest-1",
			},
		},
		{
			name: "collection_rejection",
			kind: CollectionRejectionKind,
			rec: model.Record{
				ColReceiptKey: "rej-1", CRun: "run-1", ColEventID: "evt-bad",
				CReason: "invalid", ColFirstSeen: ts,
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

	// Verify the second unique index on CollectionAdmissionKind: (tenant_id, run_id, member_ordinal).
	err = st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(CollectionAdmissionKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			CRun: "run-1", ColEventID: "evt-different", ColMemberOrdinal: int64(0), ColFactsHash: "digest-2",
		})
		return err
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate (run_id, member_ordinal) = %v, want ErrConflict", err)
	}
}

func TestProvenanceProjectionJSONRoundTrip(t *testing.T) {
	facts := FactsV1{
		Version:            1,
		Type:               event.Type("access.observed"),
		SourceLabel:        "collector-1",
		RegistrationState:  "registered",
		EnvelopeOccurredAt: "2026-06-01T12:00:00Z",
		Edge: &ProjectedEdge{
			OriginKind:   KindAgent,
			OriginRef:    "agent-1",
			ResourceKind: KindMCPServer,
			ResourceRef:  "mcp-1",
			ToolRef:      "search",
			Mode:         sdkmodel.AccessMode("read"),
			Signal:       sdkmodel.SignalSource("otel"),
			Confidence:   sdkmodel.Confidence("high"),
			OccurredAt:   "2026-06-01T12:00:00Z",
		},
		Cost: &ProjectedCost{
			ProviderRef: "anthropic",
			ModelRef:    "claude-sonnet",
			Gateway:     "proxy",
			OccurredAt:  "2026-06-01T12:00:00Z",
		},
	}
	raw, err := json.Marshal(facts)
	if err != nil {
		t.Fatalf("json.Marshal(FactsV1): %v", err)
	}
	var gotFacts FactsV1
	if err := json.Unmarshal(raw, &gotFacts); err != nil {
		t.Fatalf("json.Unmarshal(FactsV1): %v", err)
	}
	if !reflect.DeepEqual(gotFacts, facts) {
		t.Fatalf("FactsV1 round-trip = %+v, want %+v", gotFacts, facts)
	}

	member := ObservationMember{
		Kind:       KindTool,
		EntityID:   model.NewID(),
		Native:     NativeReference{Namespace: "mcp", Parent: "server-1", Ref: "search"},
		Name:       "search",
		Ref:        "server-1/search",
		Signal:     "otel",
		Host:       "node-1",
		OccurredAt: "2026-06-01T12:00:00Z",
	}
	mraw, err := json.Marshal(member)
	if err != nil {
		t.Fatalf("json.Marshal(ObservationMember): %v", err)
	}
	var gotMember ObservationMember
	if err := json.Unmarshal(mraw, &gotMember); err != nil {
		t.Fatalf("json.Unmarshal(ObservationMember): %v", err)
	}
	if !reflect.DeepEqual(gotMember, member) {
		t.Fatalf("ObservationMember round-trip = %+v, want %+v", gotMember, member)
	}
}
