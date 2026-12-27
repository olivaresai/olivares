// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package compliance

import "github.com/olivaresai/olivares/core/model"

// The DATA-CLASS REGISTRY: a fixed, in-code catalog (versioned in the binary,
// like the capability catalog) of what the server stores and how it may be disposed
// of. Every ext kind string and column below was VERIFIED against the owning module's
// schema before being pinned (file references inline); the registry probes by KIND
// string only and imports no sibling module. It is every edition's: the store's
// disposition policy (disposition.go) reads it to know what a stored legal hold
// protects, and modules/compliance schedules retention over it.

// Registry data-class ids. They travel as plain strings in the cross-module hold
// contract (knowledge quote them without importing this package).
const (
	ClassAgentMemory      = "agent.memory"
	ClassSessionTimeline  = "session.timeline"
	ClassVoiceSession     = "voice.session"
	ClassCostSample       = "finops.cost_sample"
	ClassRecording        = "privileged-session-recording"
	ClassKnowledgeContent = "knowledge.content"
	ClassAuditLedger      = "audit.ledger"
	ClassEvidenceAppend   = "evidence.append_only"
)

// Hold subject-kind vocabulary referenced by the registry (the §4 open vocabulary;
// these are the kinds the registry relates to classes).
const (
	SubjectKindAgent    = "agent"
	SubjectKindUser     = "user"
	SubjectKindSession  = "session"
	SubjectKindKB       = "kb"
	SubjectKindDocument = "document"
)

// DataClass declares one disposable (or deliberately non-disposable) class of
// stored data: the ext kinds it covers, the age column the sweep cuts on, whether
// it may be purged at all, whether it carries model I/O (⇒ the provider retention
// floor of §7 applies), the hold subject kinds RELATED to it and — where a column
// maps a subject to its rows — the fine-grained exclusion mapping. A related
// subject kind WITHOUT a column mapping forces a conservative whole-class skip
// under a subject hold (over-preservation is the safe direction, §6).
type DataClass struct {
	ID        string
	ExtKinds  []model.Kind
	AgeColumn string // "" ⇒ no age predicate (non-purgeable in v1)
	Purgeable bool
	ModelIO   bool
	// RecommendedDays is ADVISORY only (exposed by GET /retention/classes); the
	// engine never applies it without an explicit tenant policy. 0 = no number.
	RecommendedDays int
	// SubjectKinds are the hold subject kinds related to this class: a subject hold
	// of one of these kinds affects the class (fine exclusion if mapped, whole-class
	// skip if not). Kinds outside this list are unrelated and never block the class.
	SubjectKinds []string
	// SubjectColumns maps a related subject kind to the row column carrying its ref,
	// enabling fine-grained exclusion instead of a whole-class skip.
	SubjectColumns map[string]string
	// WholeRecordingRelease marks a class whose rows are append-only evidence that leaves the
	// store only as a whole sealed recording (store.RecordingFrameReleaser), never by a row
	// delete: its sweep lists the sealed recordings sealed before the cutoff and releases each.
	WholeRecordingRelease bool
	Note                  string
}

// DataClassRegistry is the fixed catalog, in presentation order. Verification notes
// (2026-06-10, this tree):
//   - knowledge.memory: agent_ref column at modules/knowledge/schema.go:117,322;
//     age = the engine-injected updated_at base column (model.ColUpdatedAt).
//   - sessions.live / sessions.timeline: kinds at modules/sessions/schema.go:13-14;
//     live carries agent_ref/session_ref, timeline only session_ref — no uniform
//     subject column across the class, so agent/session holds skip conservatively.
//   - voice.session: kind at modules/voice/schema.go:13; agent_ref/session_ref exist
//     but the class keeps the conservative posture (no mapping declared in §2).
//   - finops.cost_sample: kind at modules/finops/schema.go:16; age = created_at base
//     column (samples are write-once; occurred_at is a payload timestamp, not the
//     storage age the schedule governs).
var DataClassRegistry = []DataClass{
	{
		ID: ClassAgentMemory,
		// knowledge.memory_scoped is the per-user/per-session namespace
		// twin (modules/knowledge/schema.go scopedMemoryKind). user/session join
		// as MAPPED subject kinds: only the scoped kind carries user_ref/
		// session_ref, and SubjectHeld reads the column off each row in code, so
		// an agent-global row (no such column) reads "" and is simply not
		// user/session-attributable — a user/session hold finely excludes
		// exactly the scoped rows it names and never freezes the whole class.
		ExtKinds:     []model.Kind{"knowledge.memory", "knowledge.memory_scoped"},
		AgeColumn:    model.ColUpdatedAt,
		Purgeable:    true,
		ModelIO:      true,
		SubjectKinds: []string{SubjectKindAgent, SubjectKindUser, SubjectKindSession},
		SubjectColumns: map[string]string{
			SubjectKindAgent:   "agent_ref",
			SubjectKindUser:    "user_ref",
			SubjectKindSession: "session_ref",
		},
		Note: "Governed agent memory (agent-global + user/session-scoped). Carries its own TTL (expires_at, lazy + explicit purge); age-based purge is opt-in on top.",
	},
	{
		ID:              ClassSessionTimeline,
		ExtKinds:        []model.Kind{"sessions.live", "sessions.timeline"},
		AgeColumn:       model.ColUpdatedAt,
		Purgeable:       true,
		ModelIO:         true,
		RecommendedDays: 365,
		SubjectKinds:    []string{SubjectKindAgent, SubjectKindSession},
		Note:            "Session live state + replayable timelines. Related agent/session subject holds skip the whole class (no uniform subject column).",
	},
	{
		ID:              ClassVoiceSession,
		ExtKinds:        []model.Kind{"voice.session"},
		AgeColumn:       model.ColUpdatedAt,
		Purgeable:       true,
		ModelIO:         true,
		RecommendedDays: 365,
		SubjectKinds:    []string{SubjectKindAgent, SubjectKindSession},
		Note:            "Voice/realtime session metadata. Related agent/session subject holds skip the whole class.",
	},
	{
		ID:              ClassCostSample,
		ExtKinds:        []model.Kind{"finops.cost_sample"},
		AgeColumn:       model.ColCreatedAt,
		Purgeable:       true,
		ModelIO:         false,
		RecommendedDays: 730,
		Note:            "FinOps cost read-model samples (counts and refs, no content).",
	},
	{
		ID:                    ClassRecording,
		ExtKinds:              []model.Kind{"recording.session", "recording.frame"},
		AgeColumn:             "sealed_at",
		Purgeable:             true,
		WholeRecordingRelease: true,
		RecommendedDays:       180,
		SubjectKinds:          []string{SubjectKindUser, SubjectKindSession},
		// A hold on a person names the recorded user; a hold on a session names the recording.
		SubjectColumns: map[string]string{SubjectKindUser: "subject_user", SubjectKindSession: model.ColID},
		Note:           "Privileged recording sessions and append-only frames. A purge schedule releases the frames of each whole sealed recording sealed before its window, keeping the session, its seal and a ledger entry with the seal digest; open recordings and those a legal hold covers are kept. Without a purge schedule recordings are kept forever. Recording config retention_days is advisory and does not enable deletion.",
	},
	{
		ID:           ClassKnowledgeContent,
		ExtKinds:     []model.Kind{"knowledge.base", "knowledge.document", "knowledge.chunk", "knowledge.access_history"},
		Purgeable:    false,
		SubjectKinds: []string{SubjectKindKB, SubjectKindDocument},
		Note:         "KBs/documents/chunks. Not age-purgeable in v1: deletion goes through KB delete / erasure, where the hold-gate is enforced in the knowledge module (§5). A policy here documents the schedule (evidence).",
	},
	{
		ID:              ClassAuditLedger,
		Purgeable:       false,
		RecommendedDays: 2555,
		Note:            "The append-only audit ledger (audit_events, a core table — no ext kind). Never purged in v1: the multi-year story is continuous WORM archival (§8), 'you archive it, you don't change it'.",
	},
	{
		ID:              ClassEvidenceAppend,
		Purgeable:       false,
		RecommendedDays: 2555,
		Note:            "Every AppendOnly module table (decision trails, custody, certificates). Retention ≥ audit.ledger. Privileged append-only purge is the documented DropTenant seam (core/internal/store/sqlstore/system.go), future work.",
	},
}

// DataClassByID indexes the registry for validation and the sweep.
var DataClassByID = func() map[string]DataClass {
	m := make(map[string]DataClass, len(DataClassRegistry))
	for _, dc := range DataClassRegistry {
		m[dc.ID] = dc
	}
	return m
}()
