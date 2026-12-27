// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package preservationtest

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/schema/compliance/holdtest"
	finopsschema "github.com/olivaresai/olivares/modules/schema/finops"
	knowledgeschema "github.com/olivaresai/olivares/modules/schema/knowledge"
	modelsschema "github.com/olivaresai/olivares/modules/schema/models"
	recordingschema "github.com/olivaresai/olivares/modules/schema/recording"
	reportingschema "github.com/olivaresai/olivares/modules/schema/reporting"
	skillsschema "github.com/olivaresai/olivares/modules/schema/skills"
	voiceschema "github.com/olivaresai/olivares/modules/schema/voice"
	"github.com/olivaresai/olivares/modules/sessions"
)

// registerAll registers every module that has kinds a hold keeps, with knowledge as given.
func registerAll(knowledge func(store.ExtensionRegistry) error) func(store.ExtensionRegistry) error {
	return func(reg store.ExtensionRegistry) error {
		for _, fn := range []func(store.ExtensionRegistry) error{
			complianceschema.Register,
			voiceschema.Register,
			finopsschema.Register,
			knowledge,
			recordingschema.Register,
			reportingschema.Register,
			modelsschema.Register,
			skillsschema.Register,
			sessions.New().RegisterSchema,
		} {
			if err := fn(reg); err != nil {
				return err
			}
		}
		return nil
	}
}

// earlierRegistry is the registry of a release without the access history.
type earlierRegistry struct{ store.ExtensionRegistry }

func (r earlierRegistry) Register(d model.EntityDescriptor) error {
	if d.Kind == knowledgeschema.AccessHistoryKind {
		return nil
	}
	d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool { return f.Name == "last_known_acl" })
	return r.ExtensionRegistry.Register(d)
}

// A database that an earlier release created opens in this one and gets the access history. A
// new append-only table would make the store refuse it.
func TestAnEarlierDatabaseGetsTheAccessHistory(t *testing.T) {
	runPreservationBackends(t, func(t *testing.T, postgres bool) {
		ctx := t.Context()
		cfg := store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "earlier.db")}
		if postgres {
			cfg = store.Config{Engine: store.EnginePostgres, DSN: enginetest.IsolatedPostgres(t).App, MaxConns: 8}
		}
		earlier, err := coreengine.Open(ctx, cfg, registerAll(func(reg store.ExtensionRegistry) error {
			return knowledgeschema.Register(earlierRegistry{reg})
		}))
		if err != nil {
			t.Fatal(err)
		}
		var tenant model.TenantID
		if err := earlier.System(ctx, func(sys store.SystemScope) error {
			if _, err := sys.EnsureSystemTenant(ctx); err != nil {
				return err
			}
			org, err := sys.CreateOrg(ctx, model.Org{Name: "Earlier", Slug: "earlier", Status: model.StatusActive})
			tenant = org.TenantID
			return err
		}); err != nil {
			t.Fatal(err)
		}
		var docID model.ID
		if err := earlier.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(knowledgeschema.DocumentKind)
			if err != nil {
				return err
			}
			doc, err := repo.Create(ctx, model.Record{
				"kb_ref": model.NewID().String(), "source_kind": "upload", "source_doc_id": "d1", "title": "Contract",
				"content_type": "text/plain", "classification": "internal", "residency_region": "eu", "acl": `["group:legal"]`,
				"content_hash": "hash-1", "redaction_count": int64(0), "chunk_count": int64(0), "status": "indexed",
			})
			docID = model.ID(doc.String(model.ColID))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := earlier.Close(); err != nil {
			t.Fatal(err)
		}
		st, err := coreengine.Open(ctx, cfg, registerAll(knowledgeschema.Register))
		if err != nil {
			t.Fatalf("open the earlier database: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(knowledgeschema.AccessHistoryKind)
			if err != nil {
				return err
			}
			if _, err := repo.Create(ctx, model.Record{
				"kb_ref": model.NewID().String(), "acl": `["group:legal"]`, "classification": "internal",
				"occurred_at": model.NewTimestamp(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)).String(),
			}); err != nil {
				return err
			}
			docs, err := sc.Ext(knowledgeschema.DocumentKind)
			if err != nil {
				return err
			}
			doc, err := docs.Get(ctx, docID)
			if err != nil {
				return err
			}
			doc["acl"], doc["last_known_acl"] = `["__acl_stale"]`, doc["acl"]
			_, err = docs.Update(ctx, doc)
			return err
		}); err != nil {
			t.Fatalf("write the access history: %v", err)
		}
	})
}

func openAllPreservationSchemasStore(t *testing.T, postgres bool) (store.Store, model.TenantID) {
	t.Helper()
	ctx := context.Background()
	cfg := store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}
	if postgres {
		pg := enginetest.IsolatedPostgres(t)
		cfg = store.Config{Engine: store.EnginePostgres, DSN: pg.App, MaxConns: 8}
	}
	st, err := coreengine.Open(ctx, cfg, registerAll(knowledgeschema.Register))
	if err != nil {
		t.Fatalf("coreengine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{
			Name: "Preservation", Slug: "pres-" + model.NewID().String()[:8], Status: model.StatusActive,
		})
		if err != nil {
			return err
		}
		tenant = org.TenantID
		return nil
	}); err != nil {
		t.Fatalf("create org: %v", err)
	}
	return st, tenant
}

func runPreservationBackends(t *testing.T, fn func(t *testing.T, postgres bool)) {
	t.Run("sqlite", func(t *testing.T) { fn(t, false) })
	if !enginetest.PostgresAvailable(t) {
		t.Logf("%s unset: PostgreSQL NOT exercised (SQLite-only this run)", enginetest.EnvSuperuserDSN)
		return
	}
	t.Run("postgres", func(t *testing.T) { fn(t, true) })
}

// TestAllPreservationMaterialKindsAdditiveAndDestructiveMatrix verifies EVERY
// PreservationMaterial kind registered across the product (both via DataClassRegistry
// and via explicit descriptors) on SQLite and PostgreSQL:
//   - Create (append) succeeds under an active tenant hold for every kind.
//   - An Update that only adds (a count that grows, a value filled for the first
//     time) succeeds under an active tenant hold, and so does one that changes
//     nothing, for every kind.
//   - An Update that replaces a stored value and Delete stay refused
//     (store.ErrDispositionHeld) for EVERY PreservationMaterial kind.
func TestAllPreservationMaterialKindsAdditiveAndDestructiveMatrix(t *testing.T) {
	runPreservationBackends(t, func(t *testing.T, postgres bool) {
		ctx := context.Background()
		st, tenant := openAllPreservationSchemasStore(t, postgres)

		// Place an active tenant-wide hold before exercising every kind.
		if err := holdtest.Place(ctx, st, tenant, holdtest.Hold{Scope: complianceschema.HoldScopeTenant}); err != nil {
			t.Fatalf("place tenant hold: %v", err)
		}

		t1 := model.NewTimestamp(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)).String()
		t2 := model.NewTimestamp(time.Date(2026, 12, 20, 12, 5, 0, 0, time.UTC)).String()
		t0 := model.NewTimestamp(time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC)).String()
		kbID := model.NewID().String()
		docID := model.NewID().String()

		type kindCase struct {
			kind        model.Kind
			create      model.Record
			additive    func(model.Record) // nil => every update must be refused
			destructive func(model.Record)
		}

		cases := []kindCase{
			{
				kind: "sessions.live",
				create: model.Record{
					"session_ref": "sess-1", "agent_ref": "agent-1",
					"input_tokens": int64(10), "output_tokens": int64(5), "cost_micro_usd": int64(25),
					"event_count": int64(1), "tool_call_count": int64(1),
					"first_event_at": t1, "last_event_at": t1,
					"current_action": "Read", "current_mode": "read",
				},
				additive: func(r model.Record) {
					r["input_tokens"] = int64(20)
					r["event_count"] = int64(2)
					r["last_event_at"] = t2
					r["ended_at"] = t2
				},
				destructive: func(r model.Record) { r["input_tokens"] = int64(1) },
			},
			{
				kind: "sessions.timeline",
				create: model.Record{
					"session_ref": "sess-1", "at": t1, "kind": "tool", "title": "Read notes.md",
				},
				destructive: func(r model.Record) { r["title"] = "rewritten" },
			},
			{
				kind: voiceschema.SessionKind,
				create: model.Record{
					voiceschema.ColSessionRef: "vs-1", voiceschema.ColAgentRef: "agent-1",
					voiceschema.ColUserTurns: int64(1), voiceschema.ColAgentTurns: int64(1),
					voiceschema.ColDurationMS: int64(1000), voiceschema.ColLatencyCount: int64(1),
					voiceschema.ColLatencySumMS: int64(100), voiceschema.ColLatencyMaxMS: int64(100),
					voiceschema.ColGoverned: false, voiceschema.ColFirstEventAt: t1, voiceschema.ColLastEventAt: t1,
				},
				additive: func(r model.Record) {
					r[voiceschema.ColUserTurns] = int64(2)
					r[voiceschema.ColLastEventAt] = t2
					r[voiceschema.ColLanguageCode] = "es-ES"
					r[voiceschema.ColGoverned] = true
				},
				destructive: func(r model.Record) { r[voiceschema.ColAgentRef] = "agent-2" },
			},
			{
				kind: finopsschema.CostSampleKind,
				create: model.Record{
					finopsschema.ColSampleKey: "nk-1", finopsschema.ColProviderRef: "anthropic",
					finopsschema.ColModelRef: "claude-sonnet-4", finopsschema.ColInputTokens: int64(100),
					finopsschema.ColOutputTokens: int64(50), finopsschema.ColCostMicroUSD: int64(500),
					finopsschema.ColOccurredAt: t1, finopsschema.ColCacheReadTokens: int64(0),
					finopsschema.ColCacheCreation1hTokens: int64(0), finopsschema.ColCacheCreation5mTokens: int64(0),
				},
				additive: func(r model.Record) {
					r[finopsschema.ColCostMicroUSD] = int64(900)
					r[finopsschema.ColIdentityRef] = "ada@example.test"
				},
				destructive: func(r model.Record) { r[finopsschema.ColCostMicroUSD] = int64(500) },
			},
			{
				kind: recordingschema.SessionKind,
				create: model.Record{
					recordingschema.ColSubject: "user:u1", recordingschema.ColSubjectKind: "user",
					recordingschema.ColSubjectUser: "u1", recordingschema.ColCred: "cred-1",
					recordingschema.ColStatus: "active", recordingschema.ColOpenedAt: t1,
					recordingschema.ColLastAt: t1, recordingschema.ColReserved: int64(1),
					recordingschema.ColWritten: int64(1), recordingschema.ColTipHash: "aaa",
					recordingschema.ColOpenSeq: int64(1), recordingschema.ColAnchorSeq: int64(0),
					recordingschema.ColSealSeq: int64(0), recordingschema.ColConsentMode: "auto",
					recordingschema.ColRetention: "privileged-session-recording",
					recordingschema.ColOpenGuard: recordingschema.OpenGuard,
				},
				additive: func(r model.Record) {
					r[recordingschema.ColWritten] = int64(2)
					r[recordingschema.ColLastAt] = t2
					r[recordingschema.ColSummary] = "initial summary"
					r[recordingschema.ColSummaryMeta] = `{"derived":true}`
				},
				destructive: func(r model.Record) { r[recordingschema.ColSummary] = "replaced summary" },
			},
			{
				kind: knowledgeschema.BaseKind,
				create: model.Record{
					"name": "kb-held", "classification": "internal", "residency_region": "eu",
					"embed_policy": "local", "dim": int64(384), "owner_ref": "user:u1",
					"status": "active", "doc_count": int64(1), "chunk_count": int64(2),
				},
				additive: func(r model.Record) {
					r["doc_count"], r["chunk_count"] = int64(2), int64(5)
					r["default_acl"], r["classification"] = `["group:legal"]`, "secret"
				},
				destructive: func(r model.Record) { r["name"] = "another name" },
			},
			{
				kind: knowledgeschema.DocumentKind,
				create: model.Record{
					"kb_ref": kbID, "source_kind": "upload", "source_doc_id": "d1",
					"title": "Contract", "content_type": "text/plain", "classification": "internal",
					"residency_region": "eu", "content_hash": "hash-1", "acl": `["anyone"]`,
					"redaction_count": int64(0), "chunk_count": int64(1), "status": "indexed",
				},
				additive: func(r model.Record) {
					r["acl"], r["last_known_acl"], r["classification"] = `["__acl_stale"]`, `["anyone"]`, "secret"
				},
				destructive: func(r model.Record) { r["content_hash"] = "hash-2" },
			},
			{
				kind: knowledgeschema.ChunkKind,
				create: model.Record{
					"kb_ref": kbID, "doc_ref": docID, "chunk_index": int64(0),
					"text": "original evidence text", "dim": int64(0), "token_count": int64(4),
					"content_hash": "chash-1", "classification": "internal", "acl": `["anyone"]`, "indexed": false,
				},
				additive: func(r model.Record) {
					r["acl"], r["classification"] = `["group:legal"]`, "secret"
					r["indexed"], r["dim"], r["embed_model"], r["embedding"] = true, int64(384), "local", []byte{1, 2, 3, 4}
				},
				destructive: func(r model.Record) { r["text"] = "rewritten" },
			},
			{
				kind: knowledgeschema.AccessHistoryKind,
				create: model.Record{
					"kb_ref": kbID, "doc_ref": docID, "acl": `["anyone"]`, "classification": "internal",
					"content_hash": "hash-1", "occurred_at": t1,
				},
				destructive: func(r model.Record) { r["acl"] = `["group:legal"]` },
			},
			{
				kind: knowledgeschema.MemoryKind,
				create: model.Record{
					"agent_ref": "agent-1", "mkey": "k1", "content": "fact",
					"content_hash": "h1", "classification": "internal",
					"residency_region": "eu", "created_by": "user:u1",
				},
				destructive: func(r model.Record) { r["content"] = "overwritten" },
			},
			{
				kind: knowledgeschema.ScopedMemoryKind,
				create: model.Record{
					"agent_ref": "agent-1", "user_ref": "u1", "session_ref": "s1",
					"mkey": "k1", "content": "scoped fact", "content_hash": "h2",
					"classification": "internal", "residency_region": "eu", "created_by": "user:u1",
				},
				destructive: func(r model.Record) { r["content"] = "overwritten" },
			},
			{
				kind: reportingschema.ScheduleRunKind,
				create: model.Record{
					reportingschema.ColRunScheduleID: "sched-1", reportingschema.ColRunReportType: "executive",
					reportingschema.ColRunFormat: "pdf", reportingschema.ColRunRanAt: t1,
					reportingschema.ColRunStatus: "ok", reportingschema.ColRunOutput: []byte("%PDF"),
				},
				destructive: func(r model.Record) { r[reportingschema.ColRunStatus] = "failed" },
			},
			{
				kind: reportingschema.DeliveryKind,
				create: model.Record{
					reportingschema.ColDlvRunID: "run-1", reportingschema.ColDlvScheduleID: "sched-1",
					reportingschema.ColDlvStatus: "sent", reportingschema.ColDlvRecipients: int64(1),
					reportingschema.ColDlvSent: int64(1), reportingschema.ColDlvFailed: int64(0),
					reportingschema.ColDlvAttempts: int64(1),
				},
				destructive: func(r model.Record) { r[reportingschema.ColDlvStatus] = "failed" },
			},
			{
				kind: complianceschema.SubjectKeyKind,
				create: model.Record{
					complianceschema.ColSKSubjectKind: "user", complianceschema.ColSKSubjectRef: "u-key-1",
					complianceschema.ColSKDEK: []byte("0123456789abcdef0123456789abcdef"), complianceschema.ColSKCreatedBy: "dpo",
				},
				destructive: func(r model.Record) { r[complianceschema.ColSKDEK] = []byte("fedcba9876543210fedcba9876543210") },
			},
			{
				kind: complianceschema.RiskKind,
				create: model.Record{
					complianceschema.ColSubjectKind: "agent", complianceschema.ColSubjectRef: "agent-1",
					complianceschema.ColTier: "limited", complianceschema.ColSuggested: "limited",
					complianceschema.ColRiskState: "suggested", complianceschema.ColClassifiedAt: t1,
				},
				destructive: func(r model.Record) { r[complianceschema.ColTier] = "high" },
			},
			{
				kind: complianceschema.ResidencyKind,
				create: model.Record{
					complianceschema.ColRegion: "eu", complianceschema.ColPerimeter: "eu-only",
					complianceschema.ColSelfHosted: true, complianceschema.ColEncAtRest: true,
					complianceschema.ColAttestedBy: "dpo", complianceschema.ColAttestedAt: t1,
					complianceschema.ColViolations: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColViolations] = int64(1) },
			},
			{
				kind: complianceschema.AimsPackKind,
				create: model.Record{
					complianceschema.ColAPStandard: "ISO/IEC 42001", complianceschema.ColAPOrgName: "Acme",
					complianceschema.ColAPSoA: "{}", complianceschema.ColAPDocSHA: "sha-aims",
					complianceschema.ColAPGeneratedBy: "dpo", complianceschema.ColAPGeneratedAt: t1,
					complianceschema.ColLedgerSeq: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColAPDocSHA] = "sha-aims-2" },
			},
			{
				kind: complianceschema.FedRAMPKSIKind,
				create: model.Record{
					complianceschema.ColFKSystemName: "sys-1", complianceschema.ColFKImpactLevel: "moderate",
					complianceschema.ColFKKSIs: "{}", complianceschema.ColFKOscalVer: "1.1.3",
					complianceschema.ColFKDocSHA: "sha-fk", complianceschema.ColGeneratedBy: "dpo",
					complianceschema.ColGeneratedAt: t1, complianceschema.ColLedgerSeq: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColFKDocSHA] = "sha-fk-2" },
			},
			{
				kind: complianceschema.SectorPackKind,
				create: model.Record{
					complianceschema.ColDPPackType: "healthcare", complianceschema.ColDPRegulation: `["HIPAA"]`,
					complianceschema.ColDPSections: "{}", complianceschema.ColDPDocSHA: "sha-sp",
					complianceschema.ColGeneratedBy: "dpo", complianceschema.ColGeneratedAt: t1,
					complianceschema.ColLedgerSeq: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColDPDocSHA] = "sha-sp-2" },
			},
			{
				kind: complianceschema.UsStateLawPackKind,
				create: model.Record{
					complianceschema.ColDPPackType: "us_state", complianceschema.ColDPRegulation: `["CO"]`,
					complianceschema.ColDPSections: "{}", complianceschema.ColDPDocSHA: "sha-up",
					complianceschema.ColGeneratedBy: "dpo", complianceschema.ColGeneratedAt: t1,
					complianceschema.ColLedgerSeq: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColDPDocSHA] = "sha-up-2" },
			},
			{
				kind: complianceschema.DoraIncidentKind,
				create: model.Record{
					complianceschema.ColDIReference: "INC-1", complianceschema.ColDIMajor: true,
					complianceschema.ColDICritical: true, complianceschema.ColDIClassif: "{}",
					complianceschema.ColDIDocSHA: "sha-di", complianceschema.ColDIClassifiedBy: "dpo",
					complianceschema.ColDIClassifiedAt: t1, complianceschema.ColLedgerSeq: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColDIDocSHA] = "sha-di-2" },
			},
			{
				kind: complianceschema.DoraRegisterKind,
				create: model.Record{
					complianceschema.ColDREntityLEI:  "529900T8BM49AURSDO55",
					complianceschema.ColDRRegulation: "DORA", complianceschema.ColDRRegister: "{}",
					complianceschema.ColDRDocSHA: "sha-dr", complianceschema.ColDRGeneratedBy: "dpo",
					complianceschema.ColDRGeneratedAt: t1, complianceschema.ColLedgerSeq: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColDRDocSHA] = "sha-dr-2" },
			},
			{
				kind: complianceschema.Nis2IncidentKind,
				create: model.Record{
					complianceschema.ColNIReference: "NIS-1", complianceschema.ColNISignificant: true,
					complianceschema.ColNICrossBorder: false, complianceschema.ColNICrime: false,
					complianceschema.ColNIPhase: "early_warning", complianceschema.ColNIClassif: "{}",
					complianceschema.ColNIDocSHA: "sha-ni", complianceschema.ColNIClassifiedBy: "dpo",
					complianceschema.ColNIClassifiedAt: t1, complianceschema.ColLedgerSeq: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColNIDocSHA] = "sha-ni-2" },
			},
			{
				kind: complianceschema.EUAIActAnnexIVKind,
				create: model.Record{
					complianceschema.ColAIVSystemRef: "sys-1", complianceschema.ColAIVPayload: "{}",
					complianceschema.ColAIVDocSHA: "sha-a4", complianceschema.ColAIVCreatedBy: "dpo",
					complianceschema.ColAIVCreatedAt: t1, complianceschema.ColLedgerSeq: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColAIVDocSHA] = "sha-a4-2" },
			},
			{
				kind: complianceschema.GdprRopaKind,
				create: model.Record{
					complianceschema.ColGDPRPayload: "{}", complianceschema.ColGDPRDocSHA: "sha-ropa",
					complianceschema.ColGeneratedBy: "dpo", complianceschema.ColGeneratedAt: t1,
					complianceschema.ColLedgerSeq: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColGDPRDocSHA] = "sha-ropa-2" },
			},
			{
				kind: complianceschema.GdprDpiaKind,
				create: model.Record{
					complianceschema.ColTitle: "DPIA-1", complianceschema.ColGDPRPayload: "{}",
					complianceschema.ColGDPRDocSHA: "sha-dpia", complianceschema.ColGeneratedBy: "dpo",
					complianceschema.ColGeneratedAt: t1, complianceschema.ColLedgerSeq: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColGDPRDocSHA] = "sha-dpia-2" },
			},
			{
				kind: complianceschema.GdprDsarKind,
				create: model.Record{
					complianceschema.ColGDPRSubjectID: "u1", complianceschema.ColSubjectKind: "user",
					complianceschema.ColGDPRRedactionSummary: "{}", complianceschema.ColGDPRPayload: "{}",
					complianceschema.ColGDPRDocSHA: "sha-dsar", complianceschema.ColGDPRRequestedBy: "dpo",
					complianceschema.ColGeneratedAt: t1, complianceschema.ColLedgerSeq: int64(0),
				},
				destructive: func(r model.Record) { r[complianceschema.ColGDPRDocSHA] = "sha-dsar-2" },
			},
			{
				kind:        modelsschema.DatasetKind,
				create:      model.Record{"name": "claims-2026", "verified": false},
				destructive: func(r model.Record) { r["verified"] = true },
			},
			{
				kind: modelsschema.AgentArtifactKind,
				create: model.Record{
					"artifact_class": "mcp_server", "name": "tickets", "posture_issues": int64(0), "posture_scanned": false, "verified": false,
				},
				destructive: func(r model.Record) { r["name"] = "tickets-2" },
			},
			{
				kind:   "sessions.template",
				create: model.Record{"name": "Reviewer", "description": "", "author": "user:u1", "owner": "user:u1", "builtin": false, "body": "{}"},
				additive: func(r model.Record) {
					r["archived_at"], r["owner"] = t2, "user:u2"
				},
				destructive: func(r model.Record) { r["body"] = `{"settings":{}}` },
			},
			{
				kind: skillsschema.PackKind,
				create: model.Record{
					"name": "review", "state": "active", "latest_revision_id": model.NewID().String(), "latest_revision": int64(1), "created_by": "user:u1",
				},
				additive: func(r model.Record) {
					r["state"], r["latest_revision_id"], r["latest_revision"] = "retired", model.NewID().String(), int64(2)
				},
				destructive: func(r model.Record) { r["name"] = "review-2" },
			},
		}

		// Sanity-check backdating t0 usage to keep unused vars impossible.
		_ = t0

		for _, tc := range cases {
			t.Run(string(tc.kind), func(t *testing.T) {
				var id model.ID
				// 1. Create under active tenant hold MUST succeed.
				if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					repo, err := sc.Ext(tc.kind)
					if err != nil {
						return err
					}
					rec, err := repo.Create(ctx, tc.create)
					if err != nil {
						return err
					}
					id = model.ID(rec.String(model.ColID))
					return nil
				}); err != nil {
					t.Fatalf("Create %s under tenant hold = %v, want nil", tc.kind, err)
				}

				// 2. If audited additive update exists, it MUST succeed under the hold.
				if tc.additive != nil {
					if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
						repo, err := sc.Ext(tc.kind)
						if err != nil {
							return err
						}
						rec, err := repo.Get(ctx, id)
						if err != nil {
							return err
						}
						tc.additive(rec)
						_, err = repo.Update(ctx, rec)
						return err
					}); err != nil {
						t.Fatalf("additive Update %s under tenant hold = %v, want nil", tc.kind, err)
					}
				}

				// 3. Writing the row back as it is replaces nothing.
				if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					repo, err := sc.Ext(tc.kind)
					if err != nil {
						return err
					}
					rec, err := repo.Get(ctx, id)
					if err != nil {
						return err
					}
					_, err = repo.Update(ctx, rec)
					return err
				}); err != nil {
					t.Fatalf("unchanged Update %s under tenant hold = %v, want nil", tc.kind, err)
				}

				// 4. Destructive Update MUST be refused under the hold.
				if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					repo, err := sc.Ext(tc.kind)
					if err != nil {
						return err
					}
					rec, err := repo.Get(ctx, id)
					if err != nil {
						return err
					}
					tc.destructive(rec)
					_, err = repo.Update(ctx, rec)
					return err
				}); !errors.Is(err, store.ErrDispositionHeld) {
					t.Fatalf("destructive Update %s under tenant hold = %v, want store.ErrDispositionHeld", tc.kind, err)
				}

				// 5. Delete MUST be refused under the hold.
				if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					repo, err := sc.Ext(tc.kind)
					if err != nil {
						return err
					}
					return repo.Delete(ctx, id)
				}); !errors.Is(err, store.ErrDispositionHeld) {
					t.Fatalf("Delete %s under tenant hold = %v, want store.ErrDispositionHeld", tc.kind, err)
				}
			})
		}
	})
}

// TestVoiceSessionSubjectHoldPreservesWholeClass verifies that voice.session keeps
// conservative whole-class preservation under agent/session subject holds (matching
// 1.0.0-1.0.5): an active agent or session subject hold refuses Delete of another
// agent's voice.session row and of an unattributed (empty agent_ref) row.
func TestVoiceSessionSubjectHoldPreservesWholeClass(t *testing.T) {
	runPreservationBackends(t, func(t *testing.T, postgres bool) {
		ctx := context.Background()
		st, tenant := openAllPreservationSchemasStore(t, postgres)
		t1 := model.NewTimestamp(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)).String()

		seedVoice := func(sessRef, agentRef string) model.ID {
			var id model.ID
			if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(voiceschema.SessionKind)
				if err != nil {
					return err
				}
				rec, err := repo.Create(ctx, model.Record{
					voiceschema.ColSessionRef: sessRef, voiceschema.ColAgentRef: agentRef,
					voiceschema.ColUserTurns: int64(1), voiceschema.ColAgentTurns: int64(1),
					voiceschema.ColDurationMS: int64(100), voiceschema.ColLatencyCount: int64(1),
					voiceschema.ColLatencySumMS: int64(50), voiceschema.ColLatencyMaxMS: int64(50),
					voiceschema.ColGoverned: false, voiceschema.ColFirstEventAt: t1, voiceschema.ColLastEventAt: t1,
				})
				if err != nil {
					return err
				}
				id = model.ID(rec.String(model.ColID))
				return nil
			}); err != nil {
				t.Fatalf("seed voice %s: %v", sessRef, err)
			}
			return id
		}

		heldAgentRow := seedVoice("vs-held-agent", "agent-a")
		otherAgentRow := seedVoice("vs-other-agent", "agent-b")
		unattributedRow := seedVoice("vs-unattributed", "")

		if err := holdtest.Place(ctx, st, tenant, holdtest.Subject(complianceschema.SubjectKindAgent, "agent-a")); err != nil {
			t.Fatalf("place agent hold: %v", err)
		}

		del := func(id model.ID) error {
			return st.Mutate(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(voiceschema.SessionKind)
				if err != nil {
					return err
				}
				return repo.Delete(ctx, id)
			})
		}

		for _, tc := range []struct {
			name string
			id   model.ID
		}{
			{"held_agent", heldAgentRow},
			{"other_agent_conservative_class_preserve", otherAgentRow},
			{"unattributed_conservative_class_preserve", unattributedRow},
		} {
			if err := del(tc.id); !errors.Is(err, store.ErrDispositionHeld) {
				t.Fatalf("delete %s voice row = %v, want ErrDispositionHeld", tc.name, err)
			}
		}
	})
}
