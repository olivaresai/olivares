// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package security declares the tables of the security module (findings cases, their
// chain of custody and the inline enforcement posture). Every edition registers them,
// so what a person stored stays in the store and in a backup where the build does not
// carry the module; its readers live in modules/security, which the bare citations
// below name.
package security

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and their physical tables. All stay within the 40-char
// module-table cap: the longest, security_enforcement_policy, is 26 chars.
//
// Findings themselves are the CORE Finding entity (sc.Findings()), not a module
// table — the security module is the first producer/consumer of persisted findings
// . What the module owns is the FORENSIC layer on top: an incident CASE, its
// append-only chain-of-custody LINKS, and the inline-ENFORCEMENT policy. The case
// links are APPEND-ONLY because the set of evidence attached to an incident is
// itself evidence and must not be silently rewritten (docs/SECURITY-HARDENING.md).
const (
	CaseKind         model.Kind = "security.case"
	CaseTable                   = "security_case"
	CaseLinkKind     model.Kind = "security.case_link"
	CaseLinkTable               = "security_case_link"
	EnforcementKind  model.Kind = "security.enforcement_policy"
	EnforcementTable            = "security_enforcement_policy"
)

// security_case columns — one incident/forensic case (mutable lifecycle).
const (
	ColTitle           = "title"
	ColStatus          = "status"   // "open" | "investigating" | "contained" | "closed"
	ColSeverity        = "severity" // core severity vocabulary (low..critical)
	ColSubjectKind     = "subject_kind"
	ColSubjectRef      = "subject_ref"
	ColSummary         = "summary"
	ColOpenedBy        = "opened_by"        // audit-actor of the opener (provenance)
	ColIntegrityOK     = "integrity_ok"     // last verified chain integrity for the subject window
	ColIntegrityReason = "integrity_reason" // "" when ok; else the first break reason
	ColAttestedSeq     = "attested_seq"     // highest ledger seq a valid checkpoint attests (0 if none)
	ColOpenedAt        = "opened_at"
	ColClosedAt        = "closed_at"
)

// security_case_link columns — the append-only chain-of-custody: which finding /
// ledger event / anomaly / note was attached to a case, by whom, when.
const (
	ColCaseRef  = "case_ref"
	ColLinkKind = "link_kind" // "finding" | "audit_seq" | "anomaly" | "note"
	ColLinkRef  = "link_ref"  // finding id / ledger seq / anomaly ref
	ColNote     = "note"      // short, non-sensitive operator prose (bounded)
	ColLinkedBy = "linked_by" // audit-actor (provenance)
	ColLinkedAt = "linked_at"
)

// security_enforcement_policy columns — the per-class inline-enforcement posture.
// Default (no row) = DETECTIVE: a guardrail of that class only flags, never blocks.
const (
	ColClass       = "class"        // guardrail class ("pii", "prompt_injection", … or "*" for all)
	ColEnabled     = "enabled"      // inline enforcement on for this class
	ColMinSeverity = "min_severity" // block only at/above this severity (core vocabulary)
	ColGoverned    = "governed"     // whether enabling went through a real gate
	ColSetBy       = "set_by"       // audit-actor that set the posture
	ColUpdatedAt   = "set_at"       // when the posture was set ("updated_at" is a reserved base column)
)

// Principal declarations of the module's text and UUID columns
// (core/model/principal_decl.go). Every None cites the writer or reader lines
// that show the value names no account.
var (
	// pdeclActor is the audit-actor string of the operator who opened, linked or
	// set a row, recorded as evidence (forensic.go:140, forensic.go:338, guardrail.go:455).
	pdeclActor = model.Ref(model.EncodeUserRef, model.ClassEvidence)
	// pdeclOperatorRef is an operator-entered reference. A case subject is matched
	// against ledger actors, targets and metadata and may be an identity-roster id
	// (forensic.go:542, enrich.go:42-58); an anomaly carries no id of its own
	// (anomaly.go:415-426), so a link reference may be an anomaly's subject. It is
	// evidence of what was investigated; no reader grants anything from it.
	pdeclOperatorRef = model.Scan(model.ClassEvidence)

	// Values that name no account.
	pdeclNoneProse       = model.None("bounded operator prose, stored and rendered only: forensic.go:55-57, forensic.go:283-284")
	pdeclNoneCaseStatus  = model.None("a closed case lifecycle state: forensic.go:31, forensic.go:214")
	pdeclNoneSeverity    = model.None("a core severity value, validated before write: forensic.go:119, forensic.go:218, guardrail.go:422")
	pdeclNoneSubjectKind = model.None("a subject-kind label that the only reader compares with fixed kinds: forensic.go:137, enrich.go:48-58")
	pdeclNoneIntegrity   = model.None("the ledger verifier's first break reason: forensic.go:659-663")
	pdeclNoneCaseRef     = model.None("the id of this module's own case row: forensic.go:337")
	pdeclNoneLinkKind    = model.None("a closed link kind: forensic.go:34, forensic.go:308")
	pdeclNoneClass       = model.None("a guardrail class name or the wildcard, matched only against guardrail classes: guardrail.go:308-310")
)

// Register declares the module's three owned entities. The module's RegisterSchema
// (the engine-side runtime.SchemaProvider seam) and the Community placeholder call it
// once, at store construction, before any Scope exists: the engine creates
// the tables, injects the base columns and attaches the tenant, audit and
// append-only guards. A module cannot opt out of isolation.
//
// Minimal data (docs/SECURITY-HARDENING.md): no column can hold a usable secret/PII. A case summary
// / link note is bounded operator prose; a subject_ref is a non-sensitive entity
// reference; evidence detail lives only as a hash on the linked Finding. The case
// links are APPEND-ONLY (the chain of custody cannot be rewritten, docs/SECURITY-HARDENING.md).
//
// None is descriptor-Audited: every privileged mutation appends a SEMANTIC
// self-audit attributed to the real principal in its own transaction (helpers.go
// auditEvent) — the who/what the per-row engine audit (ActorSystem) could not
// attribute.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  CaseKind,
		Table: CaseTable,
		Fields: []model.FieldSpec{
			{Name: ColTitle, Kind: model.KindText, Principal: pdeclNoneProse},
			{Name: ColStatus, Kind: model.KindText, Indexed: true, Principal: pdeclNoneCaseStatus},
			{Name: ColSeverity, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSeverity},
			{Name: ColSubjectKind, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSubjectKind},
			{Name: ColSubjectRef, Kind: model.KindText, Indexed: true, Principal: pdeclOperatorRef},
			{Name: ColSummary, Kind: model.KindText, Nullable: true, Principal: pdeclNoneProse},
			{Name: ColOpenedBy, Kind: model.KindText, Principal: pdeclActor},
			{Name: ColIntegrityOK, Kind: model.KindBool},
			{Name: ColIntegrityReason, Kind: model.KindText, Nullable: true, Principal: pdeclNoneIntegrity},
			{Name: ColAttestedSeq, Kind: model.KindInt},
			{Name: ColOpenedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColClosedAt, Kind: model.KindTimestamp, Nullable: true},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       CaseLinkKind,
		Table:      CaseLinkTable,
		AppendOnly: true, // immutable chain of custody (docs/SECURITY-HARDENING.md)
		Fields: []model.FieldSpec{
			{Name: ColCaseRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneCaseRef},
			{Name: ColLinkKind, Kind: model.KindText, Indexed: true, Principal: pdeclNoneLinkKind},
			{Name: ColLinkRef, Kind: model.KindText, Indexed: true, Principal: pdeclOperatorRef},
			{Name: ColNote, Kind: model.KindText, Nullable: true, Principal: pdeclNoneProse},
			{Name: ColLinkedBy, Kind: model.KindText, Principal: pdeclActor},
			{Name: ColLinkedAt, Kind: model.KindTimestamp, Indexed: true},
		},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:  EnforcementKind,
		Table: EnforcementTable,
		Fields: []model.FieldSpec{
			{Name: ColClass, Kind: model.KindText, Indexed: true, Principal: pdeclNoneClass},
			{Name: ColEnabled, Kind: model.KindBool},
			{Name: ColMinSeverity, Kind: model.KindText, Principal: pdeclNoneSeverity},
			{Name: ColGoverned, Kind: model.KindBool},
			{Name: ColSetBy, Kind: model.KindText, Principal: pdeclActor},
			{Name: ColUpdatedAt, Kind: model.KindTimestamp},
		},
		Indexes: []model.IndexSpec{{
			// One posture row per (tenant, class). Unique index leads with
			// tenant_id so it cannot couple tenants or leak existence.
			Name:    "security_enforcement_policy_uniq",
			Columns: []string{model.ColTenantID, ColClass},
			Unique:  true,
		}},
	})
}
