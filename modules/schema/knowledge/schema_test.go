// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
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
		{BaseKind, BaseTable, false, []string{model.ColTenantID, colName}},
		{DocumentKind, DocumentTable, false, []string{model.ColTenantID, colKBRef, colSourceKind, colSourceName, colSourceDocID}},
		{ChunkKind, ChunkTable, false, []string{model.ColTenantID, colDocRef, colChunkIndex}},
		{PromptKind, PromptTable, false, []string{model.ColTenantID, colName}},
		{RevisionKind, RevisionTable, true, []string{model.ColTenantID, colPromptRef, colRevNum}},
		{MemoryKind, MemoryTable, false, []string{model.ColTenantID, colAgentRef, colMemKey}},
		{ScopedMemoryKind, ScopedMemoryTable, false, []string{model.ColTenantID, colAgentRef, colUserRef, colSessionRef, colMemKey}},
		{CtxPolicyKind, CtxPolicyTable, false, []string{model.ColTenantID, colScopeKind, colScopeRef}},
		{LineageKind, LineageTable, true, nil},
		{LabelKind, LabelTable, false, []string{model.ColTenantID, colSubjectKind, colSubjectRef}},
		{PIIScanKind, PIIScanTable, true, nil},
		{DLPRuleKind, DLPRuleTable, false, []string{model.ColTenantID, colClass}},
		{DLPEventKind, DLPEventTable, true, nil},
		{SyncStateKind, SyncStateTable, false, []string{model.ColTenantID, colKBRef, colSourceName}},
		{ExtLabelKind, ExtLabelTable, false, []string{model.ColTenantID, colDocRef}},
		{DataProductKind, DataProductTable, false, []string{model.ColTenantID, colName}},
		{DataContractKind, DataContractTable, false, []string{model.ColTenantID, colProductRef, colContractVersion}},
		{DPEventKind, DPEventTable, true, nil},
		{MemoryProposalKind, MemoryProposalTable, false, nil},
		{AccessHistoryKind, AccessHistoryTable, false, nil},
		{GroupClearanceKind, GroupClearanceTable, false, []string{model.ColTenantID, colGroupRef}},
	}

	if len(reg.descs) != len(want) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descs), len(want))
	}

	for i, w := range want {
		d := reg.descs[i]
		if d.Kind != w.kind {
			t.Errorf("desc[%d].Kind = %q, want %q", i, d.Kind, w.kind)
		}
		if !d.Kind.Valid() || d.Kind.Namespace() != "knowledge" {
			t.Errorf("desc[%d].Kind = %q invalid or wrong namespace", i, d.Kind)
		}
		if d.Table != w.table {
			t.Errorf("desc[%d].Table = %q, want %q", i, d.Table, w.table)
		}
		if len(d.Table) > 40 || !strings.HasPrefix(d.Table, "knowledge_") {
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
	for failAt := 0; failAt < 19; failAt++ {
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
		orgA, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant A", Slug: "knowledge-a", Status: model.StatusActive})
		if err != nil {
			return err
		}
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "knowledge-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantA, tenantB = model.TenantID(orgA.ID), model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}

	ts := model.NewTimestamp(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)).String()
	kbID := model.NewID().String()
	docID := model.NewID().String()
	promptID := model.NewID().String()
	productID := model.NewID().String()

	uniqueCases := []struct {
		name string
		kind model.Kind
		rec  model.Record
	}{
		{
			name: "base",
			kind: BaseKind,
			rec: model.Record{
				colName: "eng-docs", colClassif: "internal", colResidency: "eu",
				colEmbedPolicy: "local", colDim: int64(384), colOwnerRef: "user:owner-1",
				colStatus: "active", colDocCount: int64(0), colChunkCount: int64(0),
			},
		},
		{
			name: "document",
			kind: DocumentKind,
			rec: model.Record{
				colKBRef: kbID, colSourceKind: "git", colSourceName: "docs-repo", colSourceDocID: "README.md",
				colTitle: "Readme", colContentType: "text/markdown", colClassif: "internal",
				colResidency: "eu", colContentHash: "abc123", colRedactCount: int64(0),
				colDocChunkCnt: int64(1), colStatus: "ready",
			},
		},
		{
			name: "chunk",
			kind: ChunkKind,
			rec: model.Record{
				colKBRef: kbID, colDocRef: docID, colChunkIndex: int64(0),
				colText: "hello world", colDim: int64(384), colTokenCount: int64(2),
				colContentHash: "hash-0", colClassif: "internal", colIndexed: true,
			},
		},
		{
			name: "prompt",
			kind: PromptKind,
			rec: model.Record{
				colName: "summarize", colCurrentRev: int64(1), colOwnerRef: "user:owner-1", colStatus: "active",
			},
		},
		{
			name: "prompt_revision",
			kind: RevisionKind,
			rec: model.Record{
				colPromptRef: promptID, colRevNum: int64(1), colTemplate: "Summarize {{.Input}}",
				colTemplateHash: "tmpl-hash-1", colCreatedBy: "user:owner-1",
			},
		},
		{
			name: "memory",
			kind: MemoryKind,
			rec: model.Record{
				colAgentRef: "agent-1", colMemKey: "pref", colContent: "concise",
				colContentHash: "mem-hash", colClassif: "internal", colResidency: "eu",
				colCreatedBy: "user:owner-1",
			},
		},
		{
			name: "memory_scoped",
			kind: ScopedMemoryKind,
			rec: model.Record{
				colAgentRef: "agent-1", colUserRef: "user:u1", colSessionRef: "sess-1",
				colMemKey: "pref", colContent: "brief", colContentHash: "sm-hash",
				colClassif: "internal", colResidency: "eu", colCreatedBy: "user:owner-1",
			},
		},
		{
			name: "context_policy",
			kind: CtxPolicyKind,
			rec: model.Record{
				colScopeKind: "agent", colScopeRef: "agent-1", colMaxTokens: int64(4096),
				colStrategy: "truncate", colRedactReq: true,
			},
		},
		{
			name: "sensitivity_label",
			kind: LabelKind,
			rec: model.Record{
				colSubjectKind: "document", colSubjectRef: docID, colBasis: "content",
				colContentHash: "lbl-hash", colDetectorVer: "v1", colScannedAt: ts,
			},
		},
		{
			name: "dlp_rule",
			kind: DLPRuleKind,
			rec: model.Record{
				colClass: "secret", colAction: "deny", colCreatedBy: "user:owner-1",
			},
		},
		{
			name: "sync_state",
			kind: SyncStateKind,
			rec: model.Record{
				colKBRef: kbID, colSourceName: "docs-repo", colLastSyncStatus: "ok",
				colDocsSynced: int64(3), colDocsDeleted: int64(0), colACLsRefreshed: int64(3),
			},
		},
		{
			name: "external_label",
			kind: ExtLabelKind,
			rec: model.Record{
				colDocRef: docID, colKBRef: kbID, colSourceKind: "sharepoint",
			},
		},
		{
			name: "data_product",
			kind: DataProductKind,
			rec: model.Record{
				colName: "support-kb", colOwnerRef: "user:owner-1", colStatus: "active",
				colFreshnessSLASeconds: int64(3600), colQualityScore: int64(95),
				colUsageCount: int64(10), colEnforcementMode: "audit",
			},
		},
		{
			name: "data_contract",
			kind: DataContractKind,
			rec: model.Record{
				colProductRef: productID, colContractVersion: int64(1), colValidationMode: "strict",
				colCompletenessThreshold: int64(90), colFreshnessOverrideSeconds: int64(600),
				colStatus: "active", colCreatedBy: "user:owner-1",
			},
		},
	}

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
				return nil
			}); err != nil {
				t.Fatalf("first Create in tenantA: %v", err)
			}

			// Duplicate natural key in the same tenant must fail with ErrConflict.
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

			// Same natural key in tenantB must succeed, and tenantB cannot read tenantA's row.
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
				t.Fatalf("same natural key in tenantB: %v", err)
			}
		})
	}

	appendOnlyCases := []struct {
		name string
		kind model.Kind
		rec  model.Record
	}{
		{
			name: "prompt_revision",
			kind: RevisionKind,
			rec: model.Record{
				colPromptRef: model.NewID().String(), colRevNum: int64(2),
				colTemplate: "Template v2", colTemplateHash: "hash-v2", colCreatedBy: "user:owner-1",
			},
		},
		{
			name: "lineage",
			kind: LineageKind,
			rec: model.Record{
				colKBRef: kbID, colAgentRef: "agent-1", colQueryHash: "qhash-1",
				colResidency: "eu", colDecision: "allow", colEgress: false,
				colResultCount: int64(2), colOccurredAt: ts,
			},
		},
		{
			name: "pii_scan",
			kind: PIIScanKind,
			rec: model.Record{
				colScopeKind: "kb", colScopeRef: kbID, colBasis: "content",
				colDocsScanned: int64(1), colChunksScanned: int64(2), colDocsWithHits: int64(0),
				colRedactedSeen: int64(0), colDetectorVer: "v1", colOccurredAt: ts,
			},
		},
		{
			name: "dlp_event",
			kind: DLPEventKind,
			rec: model.Record{
				colDLPAction: "block", colChunksHeld: int64(1), colOccurredAt: ts,
			},
		},
		{
			name: "dp_event",
			kind: DPEventKind,
			rec: model.Record{
				colProductRef: productID, colEventType: "contract_violation",
				colSeverity: "high", colOccurredAt: ts,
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

type stubHoldGate struct {
	verdict HoldVerdict
}

func (s stubHoldGate) Check(_ context.Context, _ model.TenantID, _, _, _ string) (bool, []HoldRef, error) {
	return s.verdict.Held, s.verdict.Holds, nil
}

func (s stubHoldGate) CheckInScope(_ context.Context, _ store.Scope, queries []HoldQuery) ([]HoldVerdict, error) {
	out := make([]HoldVerdict, len(queries))
	for i := range queries {
		out[i] = s.verdict
	}
	return out, nil
}

func TestContextPolicyAndHoldGateTypes(t *testing.T) {
	uid := model.NewID()
	q := ContextPolicyQuery{
		Principal:    auth.Principal{Kind: auth.KindUser, UserID: uid, DisplayName: "Alice"},
		SessionRef:   "sess-1",
		AgentRef:     "agent-1",
		KBRef:        "kb-1",
		WorkspaceRef: "ws-1",
		Model:        "model-a",
	}
	if q.Principal.UserID != uid || q.Model != "model-a" {
		t.Fatalf("unexpected ContextPolicyQuery: %+v", q)
	}

	eff := EffectivePolicy{
		Deny:              true,
		DenyReason:        "token cap exceeded",
		MaxContextTokens:  8192,
		Strategy:          "summarize",
		RedactionRequired: true,
		ExcludedSources:   []string{"sharepoint"},
		WinningScope:      "agent",
	}
	if !eff.Deny || eff.MaxContextTokens != 8192 || len(eff.ExcludedSources) != 1 {
		t.Fatalf("unexpected EffectivePolicy: %+v", eff)
	}

	ref := HoldRef{ID: "hold-1", MatterRef: "matter-42", ScopeKind: "subject"}
	raw, err := json.Marshal(ref)
	if err != nil {
		t.Fatalf("json.Marshal(HoldRef): %v", err)
	}
	var decoded HoldRef
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(HoldRef): %v", err)
	}
	if decoded != ref {
		t.Fatalf("HoldRef round-trip = %+v, want %+v", decoded, ref)
	}

	var gate HoldGate = stubHoldGate{verdict: HoldVerdict{Held: true, Holds: []HoldRef{ref}}}
	var scoped ScopedHoldGate = stubHoldGate{verdict: HoldVerdict{Held: true, Holds: []HoldRef{ref}}}

	held, holds, err := gate.Check(context.Background(), model.TenantID(model.NewID()), "agent", "agent-1", "agent.memory")
	if err != nil || !held || len(holds) != 1 || holds[0] != ref {
		t.Fatalf("HoldGate.Check = (%v, %+v, %v), want held with ref", held, holds, err)
	}
	verdicts, err := scoped.CheckInScope(context.Background(), nil, []HoldQuery{
		{SubjectKind: "agent", SubjectRef: "agent-1", DataClass: "agent.memory"},
	})
	if err != nil || len(verdicts) != 1 || !verdicts[0].Held {
		t.Fatalf("ScopedHoldGate.CheckInScope = (%+v, %v), want 1 held verdict", verdicts, err)
	}
}
