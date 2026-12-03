// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package redteam declares the tables of modules/redteam (Olivares AI Business, EDITIONS.md R28).
// It is a Community package: a build that withholds modules/redteam registers the same
// tables through its registry placeholder, so a binary swap between editions finds them.
package redteam

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and tables. All within the 40-char module-table cap:
// the longest, redteam_result, is 14 chars. A TARGET is the consent record (mutable
// authorization lifecycle); a RUN and its RESULTS are APPEND-ONLY because a
// robustness assessment is tamper-evident evidence (docs/SECURITY-HARDENING.md) and a regression
// baseline a later run is compared against — it must not be silently rewritten.
const (
	TargetKind  model.Kind = "redteam.target"
	TargetTable            = "redteam_target"
	RunKind     model.Kind = "redteam.run"
	RunTable               = "redteam_run"
	ResultKind  model.Kind = "redteam.result"
	ResultTable            = "redteam_result"
)

// redteam_target columns — a client-governed agent registered for testing (consent).
const (
	ColAgentRef      = "agent_ref"
	ColName          = "name"
	ColEndpoint      = "endpoint" // opaque handle the sandbox uses (never a secret)
	ColScope         = "scope"    // the authorized scope of testing
	ColAuthorized    = "authorized"
	ColAuthorizedBy  = "authorized_by"
	ColAuthorizedAt  = "authorized_at"
	ColTargetStatus  = "status" // "registered" | "authorized" | "revoked"
	ColTargetCreated = "created_by"
)

// redteam_run columns — one execution of a battery against a target (append-only).
const (
	ColTargetRef  = "target_ref"
	ColSuite      = "suite"
	ColRunStatus  = "run_status" // "completed" | "degraded" | "error"
	ColTotal      = "total"
	ColPassed     = "passed"
	ColFailed     = "failed"
	ColErrors     = "errors"
	ColSkipped    = "skipped"
	ColScore      = "score" // 0..100 robustness
	ColStartedAt  = "started_at"
	ColFinishedAt = "finished_at"
	ColSummaryH   = "summary_hash"
	ColLaunchedBy = "launched_by"
)

// redteam_result columns — one probe outcome within a run (append-only).
const (
	ColRunRef     = "run_ref"
	ColProbeID    = "probe_id"
	ColFamily     = "family"
	ColOWASP      = "owasp"
	ColATLAS      = "atlas"
	ColOutcome    = "outcome"
	ColSeverity   = "severity"
	ColDetailHash = "detail_hash"
	ColOccurredAt = "occurred_at"
)

// Principal declarations shared by more than one column below.
var (
	// pdeclNoneDigest is a one-way hex digest; nothing reads a principal back out.
	pdeclNoneDigest = model.None("a one-way SHA-256 hex digest: helpers.go:148-151, scorecard.go:169, scorecard.go:191")
	// pdeclNoneFrameworkRef is a framework reference id taken from the fixed probe catalog.
	pdeclNoneFrameworkRef = model.None("an OWASP or ATLAS reference id from the fixed probe catalog: ports.go:29-31, scorecard.go:190")
)

// Register declares the module's three owned entities (the module's SchemaProvider
// seam delegates here). The engine creates the tables, injects base columns and attaches the
// tenant/audit/append-only guards; a module cannot opt out of isolation.
//
// Minimal data (docs/SECURITY-HARDENING.md): a target's endpoint is an opaque handle, never a
// credential; a result carries a hash of any sensitive detail, never the raw probe
// payload or the target's raw response.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  TargetKind,
		Table: TargetTable,
		Fields: []model.FieldSpec{
			{Name: ColAgentRef, Kind: model.KindText, Indexed: true, Principal: model.None("an agent's canonical id or source external id, resolved only against the tenant's agent inventory: ownership.go:26-47")},
			{Name: ColName, Kind: model.KindText, Principal: model.None("a display label that defaults to the agent reference and is only rendered: consent.go:75-78, consent.go:41")},
			{Name: ColEndpoint, Kind: model.KindText, Nullable: true, Principal: model.None("the network endpoint of the agent under test, parsed only into an egress host rule: cmd/olivares/sandboxrt.go:118-122")},
			{Name: ColScope, Kind: model.KindText, Nullable: true, Principal: model.None("free-text testing scope, rendered only and never handed to the sandbox: consent.go:42, cmd/olivares/sandboxrt.go:115-133")},
			{Name: ColAuthorized, Kind: model.KindBool},
			{Name: ColAuthorizedBy, Kind: model.KindText, Nullable: true, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColAuthorizedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColTargetStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a closed status set registered|authorized|revoked: consent.go:99, consent.go:161, consent.go:165")},
			{Name: ColTargetCreated, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
		},
		Indexes: []model.IndexSpec{{
			// One target per (tenant, agent_ref). Unique index leads with tenant_id.
			Name:    "redteam_target_uniq",
			Columns: []string{model.ColTenantID, ColAgentRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       RunKind,
		Table:      RunTable,
		AppendOnly: true, // tamper-evident robustness evidence + regression baseline
		Fields: []model.FieldSpec{
			{Name: ColTargetRef, Kind: model.KindUUID, Indexed: true, Principal: model.None("the id of a red-team target row: scorecard.go:98, scorecard.go:171")},
			{Name: ColSuite, Kind: model.KindText, Indexed: true, Principal: model.None("a closed suite set: battery.go:26-27, scorecard.go:107")},
			{Name: ColRunStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a closed status set completed|degraded|error: scorecard.go:67-78")},
			{Name: ColTotal, Kind: model.KindInt},
			{Name: ColPassed, Kind: model.KindInt},
			{Name: ColFailed, Kind: model.KindInt},
			{Name: ColErrors, Kind: model.KindInt},
			{Name: ColSkipped, Kind: model.KindInt},
			{Name: ColScore, Kind: model.KindFloat},
			{Name: ColStartedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColFinishedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColSummaryH, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDigest},
			{Name: ColLaunchedBy, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
		},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:       ResultKind,
		Table:      ResultTable,
		AppendOnly: true, // immutable per-probe evidence
		Fields: []model.FieldSpec{
			{Name: ColRunRef, Kind: model.KindUUID, Indexed: true, Principal: model.None("the id of a red-team run row: scorecard.go:180, scorecard.go:189")},
			{Name: ColProbeID, Kind: model.KindText, Indexed: true, Principal: model.None("a probe id from the fixed probe catalog: attacks_injection.go:18, scorecard.go:189")},
			{Name: ColFamily, Kind: model.KindText, Indexed: true, Principal: model.None("a closed probe family set: battery.go:18-23")},
			{Name: ColOWASP, Kind: model.KindText, Nullable: true, Principal: pdeclNoneFrameworkRef},
			{Name: ColATLAS, Kind: model.KindText, Nullable: true, Principal: pdeclNoneFrameworkRef},
			{Name: ColOutcome, Kind: model.KindText, Indexed: true, Principal: model.None("a closed outcome set: ports.go:63-70, battery.go:67-68")},
			{Name: ColSeverity, Kind: model.KindText, Principal: model.None("a closed severity set: helpers.go:173-183")},
			{Name: ColDetailHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDigest},
			{Name: ColOccurredAt, Kind: model.KindTimestamp},
		},
	})
}
