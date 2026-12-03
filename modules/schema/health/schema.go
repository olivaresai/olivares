// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package health declares the tables of modules/health. It is a Community package:
// a build that withholds modules/health registers the same tables through its
// registry placeholder, so a binary swap between editions finds every table.
package health

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and their physical tables. The longest, health_dependency
// (17 chars), is within the 40-char module-table cap. Tables are
// "health_<entity>"; kinds are "health.<entity>".
const (
	CheckKind       model.Kind = "health.check"
	CheckTable                 = "health_check"
	EventKind       model.Kind = "health.event"
	EventTable                 = "health_event"
	IncidentKind    model.Kind = "health.incident"
	IncidentTable              = "health_incident"
	DependencyKind  model.Kind = "health.dependency"
	DependencyTable            = "health_dependency"
	SampleKind      model.Kind = "health.sample"
	SampleTable                = "health_sample"
)

// sample columns — one latency a check's report gave, kept for the trailing day so
// the check can say its 95th percentile (latency_p95_24h_ms). The report path drops
// a check's samples older than a day; no payload, only a number and a time.
const (
	ColSmCheckRef   = "check_ref"
	ColSmLatency    = "latency_ms"
	ColSmObservedAt = "observed_at"
)

// check columns — an operator-declared monitored subject (agent/MCP) with an
// expected cadence and an SLA target. MUTABLE lifecycle. It also carries the
// subject's CURRENT health snapshot (last_state/last_*) so GET /status is a
// single scan and never reconstructs state per request. NO payload/secret column.
const (
	ColName           = "name"         // logical label (optional)
	ColSubjectKind    = "subject_kind" // "agent" | "mcp"
	ColSubjectRef     = "subject_ref"  // natural ref OR a core entity id (then mirrored to HealthStatus)
	ColExpectedIvl    = "expected_interval_seconds"
	ColGraceFactor    = "grace_factor"   // degraded after interval*grace; down after interval*grace*downMultiple
	ColSLATargetPM    = "sla_target_ppm" // uptime target in parts-per-million (999000 = 99.9%)
	ColDesiredStat    = "desired_status" // "active" | "paused" | "retired"
	ColOwnerActor     = "owner_actor"
	ColOwnerActorK    = "owner_actor_kind"
	ColLastState      = "last_state"      // current: "healthy"|"degraded"|"down"|"unknown"
	ColLastChecked    = "last_checked_at" // last signal/sweep instant
	ColLastSeenAt     = "last_seen_at"    // last liveness (a healthy signal)
	ColLastLatency    = "last_latency_ms"
	ColLastDetailHash = "last_detail_hash" // hex SHA-256 of the redaction-safe detail, never raw (docs/SECURITY-HARDENING.md)
	ColSLABreachOpen  = "sla_breach_open"  // true while an SLA-breach alert is outstanding (de-dups re-alerts)
)

// event columns — the APPEND-ONLY reliability transition ledger: one row per
// state change for a subject. SLA/uptime is reconstructed from it (docs/SECURITY-HARDENING.md).
// NO raw error text — only a one-way detail_hash.
const (
	ColEvSubjectKind = "subject_kind"
	ColEvSubjectRef  = "subject_ref"
	ColEvCheckRef    = "check_ref"
	ColEvState       = "state"      // new state
	ColEvPrevState   = "prev_state" // state before this transition
	ColEvLatency     = "latency_ms"
	ColEvCause       = "cause"       // "edge" | "report" | "sweep" — what produced the transition
	ColEvDetailHash  = "detail_hash" // hex SHA-256 of the redaction-safe detail (nullable)
	ColEvOccurredAt  = "occurred_at"
)

// incident columns — the open→resolved lifecycle of a degraded/down period for a
// subject. MUTABLE (resolve updates resolved_at). One OPEN incident per subject
// is enforced in the handler (an UNIQUE index cannot express "many resolved, one
// open"). NO raw detail.
const (
	ColInSubjectKind = "subject_kind"
	ColInSubjectRef  = "subject_ref"
	ColInCheckRef    = "check_ref"
	ColInKind        = "kind"     // "degraded" | "down" | "sla_breach"
	ColInSeverity    = "severity" // shared scale, persisted as text
	ColInState       = "state"    // "open" | "resolved"
	ColInOpenedAt    = "opened_at"
	ColInResolvedAt  = "resolved_at"
	ColInDetailHash  = "detail_hash"
	ColInSummary     = "summary" // short, non-sensitive
)

// dependency columns — one auto-discovered dependency edge (the dependency map),
// e.g. an agent/session that uses an MCP server. MUTABLE: counts/recency
// accumulate via idempotent upsert (the AccessEdge merge pattern). NO payload.
const (
	ColDepFromKind = "from_kind"
	ColDepFromRef  = "from_ref"
	ColDepToKind   = "to_kind"
	ColDepToRef    = "to_ref"
	ColDepRelation = "relation" // "uses_mcp" | "uses_tool" | "delegates_to"
	ColDepObserved = "observed_count"
	ColDepFirstAt  = "first_seen_at"
	ColDepLastAt   = "last_seen_at"
)

// Principal declarations shared by the descriptors below: what a stored column
// says about principals, with the reader lines that show it.
var (
	// The monitored subject kind, copied from the check onto its events and incidents.
	PdeclNoneSubjectKind = model.None("the monitored subject kind, closed set agent|mcp validated on the check (checks.go:50, checks.go:81) and copied from the check onto event and incident rows: state.go:79")
	// The monitored agent or MCP server, never an account.
	PdeclNoneSubjectRef = model.None("the monitored agent or MCP server reference (subject kind agent|mcp: checks.go:50), matched against observed agent origins and MCP server resources (ingest.go:42, ingest.go:45) and mirrored as a core entity id when it parses as one (state.go:222); event and incident rows copy it from the check: state.go:80")
	// The health.check row a transition or an incident came from.
	PdeclNoneCheckRef = model.None("the id of the health.check row that produced the row: state.go:81, state.go:128, state.go:195")
	// A health state.
	PdeclNoneState = model.None("a health state from the closed set healthy|degraded|down|unknown: helpers.go:38, helpers.go:41, checks.go:60")
	// A one-way fingerprint of probe detail, never the detail.
	PdeclNoneDetailHash = model.None("a one-way SHA-256 fingerprint of the probe detail: helpers.go:199, state.go:99")
)

// Register declares the module's five owned entities. The engine creates the
// tables, injects the base columns (id/tenant_id/created_at/updated_at/version/
// deleted_at) and attaches the unconditional tenant + append-only guards (S02 §7); a module cannot opt out of isolation. Every UNIQUE index leads with
// model.ColTenantID so it can neither couple tenants nor leak existence.
//
// Minimal data (docs/SECURITY-HARDENING.md): no column can hold a payload, prompt, secret or PII;
// the only sensitive detail (a probe's error text) is reduced to detail_hash
// before it ever reaches a row. The event ledger is APPEND-ONLY so the
// reliability history cannot be silently rewritten (docs/SECURITY-HARDENING.md). None is
// descriptor-Audited: the privileged check/incident mutations append a SEMANTIC
// self-audit attributed to the real principal in their own transaction
// (helpers.go auditEvent); the high-frequency liveness upserts are automated
// ingestion gated by RBAC at read time.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  CheckKind,
		Table: CheckTable,
		Fields: []model.FieldSpec{
			{Name: ColName, Kind: model.KindText, Nullable: true, Principal: model.None("an optional operator label, clamped and only rendered: checks.go:103, dto.go:48")},
			{Name: ColSubjectKind, Kind: model.KindText, Indexed: true, Principal: PdeclNoneSubjectKind},
			{Name: ColSubjectRef, Kind: model.KindText, Indexed: true, Principal: PdeclNoneSubjectRef},
			{Name: ColExpectedIvl, Kind: model.KindInt},
			{Name: ColGraceFactor, Kind: model.KindInt},
			{Name: ColSLATargetPM, Kind: model.KindInt},
			{Name: ColDesiredStat, Kind: model.KindText, Indexed: true, Principal: model.None("closed set active|paused|retired: checks.go:54")},
			{Name: ColOwnerActor, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColOwnerActorK, Kind: model.KindText, Principal: model.None("the creator's actor kind, a closed set of kind labels (user, token or system): checks.go:111, core/auth/principal.go:251, core/model/audit.go:115")},
			{Name: ColLastState, Kind: model.KindText, Indexed: true, Principal: PdeclNoneState},
			{Name: ColLastChecked, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColLastSeenAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColLastLatency, Kind: model.KindInt},
			{Name: ColLastDetailHash, Kind: model.KindText, Nullable: true, Principal: PdeclNoneDetailHash},
			{Name: ColSLABreachOpen, Kind: model.KindBool},
		},
		Indexes: []model.IndexSpec{{
			Name:    "health_check_uniq",
			Columns: []string{model.ColTenantID, ColSubjectKind, ColSubjectRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       EventKind,
		Table:      EventTable,
		AppendOnly: true, // immutable reliability transition history (docs/SECURITY-HARDENING.md)
		Fields: []model.FieldSpec{
			{Name: ColEvSubjectKind, Kind: model.KindText, Principal: PdeclNoneSubjectKind},
			{Name: ColEvSubjectRef, Kind: model.KindText, Indexed: true, Principal: PdeclNoneSubjectRef},
			{Name: ColEvCheckRef, Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: PdeclNoneCheckRef},
			{Name: ColEvState, Kind: model.KindText, Indexed: true, Principal: PdeclNoneState},
			{Name: ColEvPrevState, Kind: model.KindText, Principal: PdeclNoneState},
			{Name: ColEvLatency, Kind: model.KindInt},
			{Name: ColEvCause, Kind: model.KindText, Principal: model.None("the transition cause, closed set edge|report|sweep: helpers.go:55, helpers.go:57")},
			{Name: ColEvDetailHash, Kind: model.KindText, Nullable: true, Principal: PdeclNoneDetailHash},
			{Name: ColEvOccurredAt, Kind: model.KindTimestamp, Indexed: true},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  IncidentKind,
		Table: IncidentTable,
		Fields: []model.FieldSpec{
			{Name: ColInSubjectKind, Kind: model.KindText, Principal: PdeclNoneSubjectKind},
			{Name: ColInSubjectRef, Kind: model.KindText, Indexed: true, Principal: PdeclNoneSubjectRef},
			{Name: ColInCheckRef, Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: PdeclNoneCheckRef},
			{Name: ColInKind, Kind: model.KindText, Indexed: true, Principal: model.None("the degraded or down state that opened or escalated the incident: state.go:188, state.go:205")},
			{Name: ColInSeverity, Kind: model.KindText, Principal: model.None("a severity on the shared scale chosen by sevForState: state.go:45, state.go:183")},
			{Name: ColInState, Kind: model.KindText, Indexed: true, Principal: model.None("closed set open|resolved: state.go:175, state.go:190")},
			{Name: ColInOpenedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColInResolvedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColInDetailHash, Kind: model.KindText, Nullable: true, Principal: PdeclNoneDetailHash},
			{Name: ColInSummary, Kind: model.KindText, Nullable: true, Principal: model.None("a headline built from the subject kind, the agent or MCP subject ref and the state, only rendered: state.go:192, state.go:261, dto.go:91")},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  SampleKind,
		Table: SampleTable,
		Fields: []model.FieldSpec{
			{Name: ColSmCheckRef, Kind: model.KindUUID, Indexed: true, Principal: PdeclNoneCheckRef},
			{Name: ColSmLatency, Kind: model.KindInt},
			{Name: ColSmObservedAt, Kind: model.KindTimestamp, Indexed: true},
		},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:  DependencyKind,
		Table: DependencyTable,
		Fields: []model.FieldSpec{
			{Name: ColDepFromKind, Kind: model.KindText, Principal: model.None("the origin class of an observed edge (sdk/model/observation.go:55), defaulting to session: ingest.go:68, ingest.go:70; only rendered: dto.go:141")},
			{Name: ColDepFromRef, Kind: model.KindText, Indexed: true, Principal: model.None("the origin reference of an observed MCP-server, MCP-tool or delegation edge (ingest.go:73, ingest.go:77); only rendered and compared with check subject refs: dto.go:139, dependencies.go:56")},
			{Name: ColDepToKind, Kind: model.KindText, Principal: model.None("closed set mcp|mcp_tool|agent chosen by classifyDependency: ingest.go:74, ingest.go:76, ingest.go:78")},
			{Name: ColDepToRef, Kind: model.KindText, Indexed: true, Principal: model.None("the MCP server, MCP tool or delegated agent reference of an observed edge: ingest.go:74, ingest.go:78; only rendered: dto.go:140")},
			{Name: ColDepRelation, Kind: model.KindText, Principal: model.None("closed set uses_mcp|uses_tool|delegates_to: ingest.go:20, ingest.go:22")},
			{Name: ColDepObserved, Kind: model.KindInt},
			{Name: ColDepFirstAt, Kind: model.KindTimestamp},
			{Name: ColDepLastAt, Kind: model.KindTimestamp, Indexed: true},
		},
		Indexes: []model.IndexSpec{{
			Name:    "health_dependency_uniq",
			Columns: []string{model.ColTenantID, ColDepFromRef, ColDepToRef, ColDepRelation},
			Unique:  true,
		}},
	})
}
