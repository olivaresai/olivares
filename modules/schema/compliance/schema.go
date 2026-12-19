// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package compliance declares the tables of modules/compliance and keeps what every
// edition does with what they store. It is a Community package: a build that withholds
// modules/compliance registers the same tables through its registry placeholder, so what a
// person stored stays in the store and in a backup, and it still
// honors that data where the floor needs it: a stored legal hold vetoes every destruction
// path and blocks the retirement of the account it names, and a restore applies again every
// erasure the restored store predates (olivares dr, docs/DR-RUNBOOK.md).
//
// The JSON columns are declared over wire shapes with the fields and JSON names of the
// types modules/compliance stores in them. WireShapes lists them, and the module's tests
// hold the two to the same shape. The None citations stay bare: they name the readers in
// modules/compliance, as the census resolves a stand-in's citations.
package compliance

import (
	"reflect"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and tables. All tables are "compliance_"-prefixed and
// within the 40-char cap (the longest, compliance_evidence_package and
// compliance_retention_policy, are 27). An EVIDENCE_PACKAGE and a CONTROL_RESULT are
// APPEND-ONLY (immutable sealed auditor evidence — a re-run is a new package, never an
// edit); a RISK_CLASS and a RESIDENCY attestation are MUTABLE (re-classifiable /
// re-attestable, the change self-audited). Adds the records-management plane: a
// RETENTION_POLICY (mutable schedule document) and a LEGAL_HOLD (mutable lifecycle
// active → released), plus their immutable evidence — the HOLD_EVENT custody trail and
// the RETENTION_RUN disposition certificates, both APPEND-ONLY (docs/SECURITY-HARDENING.md).
const (
	PackageKind         model.Kind = "compliance.evidence_package"
	PackageTable                   = "compliance_evidence_package"
	ResultKind          model.Kind = "compliance.control_result"
	ResultTable                    = "compliance_control_result"
	RiskKind            model.Kind = "compliance.risk_class"
	RiskTable                      = "compliance_risk_class"
	ResidencyKind       model.Kind = "compliance.residency"
	ResidencyTable                 = "compliance_residency"
	RetentionPolicyKind model.Kind = "compliance.retention_policy"
	RetentionPolicyTbl             = "compliance_retention_policy" // 27 chars
	LegalHoldKind       model.Kind = "compliance.legal_hold"
	LegalHoldTable                 = "compliance_legal_hold" // 21 chars
	HoldEventKind       model.Kind = "compliance.hold_event"
	HoldEventTable                 = "compliance_hold_event" // 21 chars
	RetentionRunKind    model.Kind = "compliance.retention_run"
	RetentionRunTable              = "compliance_retention_run" // 24 chars
	// the RTBF/right-to-erasure plane. A SUBJECT_KEY is the crypto-shredding
	// key-ring row (mutable, HARD-deleted on shred — the one deliberate mapping of a
	// data subject's plaintext identifiers, destroyed together with its DEK). An
	// ERASURE_REQUEST is the mutable DSR lifecycle; its custody trail (ERASURE_EVENT)
	// and final certificate (ERASURE_RECEIPT) are APPEND-ONLY evidence that, by
	// construction, reference the subject ONLY through a shreddable token.
	SubjectKeyKind     model.Kind = "compliance.subject_key"
	SubjectKeyTable               = "compliance_subject_key" // 22 chars
	ErasureRequestKind model.Kind = "compliance.erasure_request"
	ErasureRequestTbl             = "compliance_erasure_request" // 26 chars
	ErasureEventKind   model.Kind = "compliance.erasure_event"
	ErasureEventTable             = "compliance_erasure_event" // 24 chars
	ErasureReceiptKind model.Kind = "compliance.erasure_receipt"
	ErasureReceiptTbl             = "compliance_erasure_receipt" // 26 chars
	// a registered OSCAL profile/SSP selection. MUTABLE (re-registering replaces
	// the active selection per framework); register/unregister self-audit semantically.
	// The row holds the resolved control-id selection + back-references + the ingested
	// document's SHA-256 (the document itself is REFERENCED by hash, never copied; docs/SECURITY-HARDENING.md
	// §3,§5). One active selection per (tenant, framework) scopes the OSCAL
	// assessment-results export.
	OscalProfileKind = model.Kind("compliance.oscal_profile")
	OscalProfileTbl  = "compliance_oscal_profile" // 24 chars
	// the DORA named-regulation DEPTH plane (enterprise/doraregister seam). A
	// DORA_REGISTER is the maintained Register of Information (Commission Implementing
	// Regulation (EU) 2024/2956), MUTABLE (re-generate replaces the active register per
	// maintaining entity); a DORA_INCIDENT is a major-incident classification + report draft
	// (RTS (EU) 2024/1772 / 2025/301), MUTABLE (the report evolves initial → intermediate →
	// final). Both are populated ONLY by the enterprise packager (the open generate/classify
	// endpoints answer 501 without it) and self-audit semantically. These tables live in the
	// OPEN module so the community and enterprise builds register IDENTICAL schema (the
	// schema-parity gate); the enterprise add-on adds NO tables of its own.
	DoraRegisterKind model.Kind = "compliance.dora_register"
	DoraRegisterTbl             = "compliance_dora_register" // 24 chars
	DoraIncidentKind model.Kind = "compliance.dora_incident"
	DoraIncidentTbl             = "compliance_dora_incident" // 24 chars
	// the ISO/IEC 42001 AIMS certification-readiness pack (enterprise/iso42001 seam).
	// A MUTABLE artifact (re-generate replaces the active pack per tenant). Populated ONLY
	// by the enterprise packager (the open generate endpoint answers 501 without it) and
	// self-audits semantically. This table lives in the OPEN module so the community and
	// enterprise builds register IDENTICAL schema (the schema-parity gate); the enterprise
	// add-on adds NO tables of its own.
	AimsPackKind = model.Kind("compliance.aims_pack")
	AimsPackTbl  = "compliance_aims_pack" // 20 chars
	// the compliance-depth plane (enterprise/compliancedepth seam). These tables
	// persist the US state law packs, sector overlay packs, CCM snapshots, CCM drift
	// findings, and FedRAMP KSI documents. All populated ONLY by the enterprise depth
	// packager (the open endpoints answer 501 without it) and self-audit semantically.
	// These tables live in the OPEN module so the community and enterprise builds
	// register IDENTICAL schema (the schema-parity gate); the enterprise add-on adds
	// NO tables of its own.
	UsStateLawPackKind model.Kind = "compliance.us_law_pack"
	UsStateLawPackTbl             = "compliance_us_law_pack" // 22 chars
	SectorPackKind     model.Kind = "compliance.sector_pack"
	SectorPackTbl                 = "compliance_sector_pack" // 22 chars
	CcmSnapshotKind    model.Kind = "compliance.ccm_snapshot"
	CcmSnapshotTbl                = "compliance_ccm_snapshot" // 23 chars
	CcmDriftKind       model.Kind = "compliance.ccm_drift"
	CcmDriftTbl                   = "compliance_ccm_drift" // 20 chars
	FedRAMPKSIKind     model.Kind = "compliance.fedramp_ksi"
	FedRAMPKSITbl                 = "compliance_fedramp_ksi" // 22 chars
	// the NIS 2 Directive significant-incident classification + tiered report
	// drafting (enterprise/nis2incident seam). A MUTABLE artifact (the report evolves
	// through phases: early_warning → notification → intermediate → final). Populated
	// ONLY by the enterprise packager (the open classify endpoint answers 501 without it)
	// and self-audits semantically. This table lives in the OPEN module so the community
	// and enterprise builds register IDENTICAL schema (the schema-parity gate); the
	// enterprise add-on adds NO tables of its own.
	Nis2IncidentKind = model.Kind("compliance.nis2_incident")
	Nis2IncidentTbl  = "compliance_nis2_incident" // 25 chars
	// NIS 2 SLA countdown alert deduplication ledger. Records each claimed and
	// fired milestone per incident so countdown notifications fire at most once
	// across process restarts and HA failovers while releasing failed send claims.
	Nis2SLAAlertKind = model.Kind("compliance.nis2_sla_alert")
	Nis2SLAAlertTbl  = "compliance_nis2_sla_alert" // 25 chars
	// GDPR compliance artifacts: Article 30 Record of Processing Activities (RoPA),
	// Article 35 Data Protection Impact Assessment (DPIA) evidence packs, and
	// Articles 15/20 Data Subject Access & Portability (DSAR) exports. Declared here
	// so every edition registers identical schema and stored artifacts remain readable
	// and exportable across edition transitions.
	GdprRopaKind = model.Kind("compliance.gdpr_ropa")
	GdprRopaTbl  = "compliance_gdpr_ropa" // 20 chars
	GdprDpiaKind = model.Kind("compliance.gdpr_dpia")
	GdprDpiaTbl  = "compliance_gdpr_dpia" // 20 chars
	GdprDsarKind = model.Kind("compliance.gdpr_dsar")
	GdprDsarTbl  = "compliance_gdpr_dsar" // 20 chars
	// EU AI Act Art. 26 Deployer & Annex IV technical-documentation bundle.
	// Populated by the enterprise EU AI Act packager and anchored to the audit ledger.
	EUAIActAnnexIVKind = model.Kind("compliance.eu_ai_act_annex_iv")
	EUAIActAnnexIVTbl  = "compliance_eu_ai_act_annex_iv" // 29 chars
)

// compliance_evidence_package columns — a sealed, immutable evidence package derived
// from the ledger (append-only). It records the chain head and the live verify
// result so the package PROVES the evidence it references was not altered (docs/SECURITY-HARDENING.md).
const (
	ColFramework    = "framework"
	ColFrameworkVer = "framework_version"
	ColGeneratedAt  = "generated_at"
	ColGeneratedBy  = "generated_by"
	ColLedgerSeq    = "ledger_seq"  // chain head seq at seal time
	ColLedgerHash   = "ledger_hash" // chain head hash (hex) at seal time
	ColIntegrityOK  = "integrity_ok"
	ColIntegrityN   = "integrity_checked"
	ColIntegrityWhy = "integrity_reason" // nullable: the first break, if any
	ColCtrlTotal    = "controls_total"
	ColSatisfied    = "satisfied"
	ColPartial      = "partial"
	ColGap          = "gap"
	ColUnmapped     = "unmapped"
	ColManifestHash = "manifest_hash" // hash of the canonical assessment (tamper-evidence of the package body)
	ColScopeNote    = "scope_note"    // nullable
)

// compliance_control_result columns — one control's status inside a package
// (append-only). capabilities holds the minimal-data CapabilityEvidence list (JSON).
const (
	ColPackageRef = "package_ref"
	// ColFramework reused
	ColControlID  = "control_id"
	ColTitle      = "title"
	ColStatus     = "status"
	ColEvSummary  = "evidence_summary"
	ColCaps       = "capabilities" // JSON: []CapabilityEvidence
	ColOccurredAt = "occurred_at"
)

// compliance_risk_class columns — an agent/use-case risk classification (mutable,
// audited). suggested_tier is the heuristic output; tier is the effective (possibly
// reviewer-overridden) tier; state governs it.
const (
	ColSubjectKind  = "subject_kind" // "agent" | "use_case"
	ColSubjectRef   = "subject_ref"
	ColAgentID      = "agent_id" // nullable; set when the subject resolves to a core Agent
	ColTier         = "tier"
	ColSuggested    = "suggested_tier"
	ColRiskState    = "state" // suggested | approved | overridden
	ColRationale    = "rationale"
	ColNistFns      = "nist_functions" // JSON: []string
	ColSignals      = "signals"        // JSON: observed signals and separate declared intent
	ColReviewedBy   = "reviewed_by"    // nullable
	ColClassifiedAt = "classified_at"
)

// compliance_residency columns — a per-region residency attestation (mutable,
// audited). self_hosted + encryption_at_rest are operator attestations; the scan
// bumps violations_observed when an existing egress signal contradicts the perimeter.
const (
	ColRegion        = "region"
	ColPerimeter     = "perimeter" // e.g. "self-hosted", "eu-west", "air-gapped"
	ColSelfHosted    = "self_hosted"
	ColEncAtRest     = "encryption_at_rest"
	ColDataClasses   = "data_classes" // JSON: []string, nullable
	ColAttestedBy    = "attested_by"
	ColAttestedAt    = "attested_at"
	ColViolations    = "violations_observed"
	ColLastChecked   = "last_checked" // nullable
	ColResidencyNote = "note"         // nullable
)

// compliance_retention_policy columns — one per-class retention schedule (mutable,
// self-audited). data_class is a registry id (dataclass.go); basis is the bounded
// legal/business basis prose; approval_ref is the approval that ENABLED a purge
// disposition ("" for retain — enabling destruction is the gated act, §6).
const (
	ColDataClass     = "data_class" // shared spelling: policy, hold and run rows
	ColRPDays        = "retention_days"
	ColRPDisposition = "disposition" // retain | purge
	ColRPEnabled     = "enabled"
	ColRPBasis       = "basis"
	ColApprovalRef   = "approval_ref" // shared spelling: policy, hold-event and run rows
)

// compliance_legal_hold columns — one preservation order (mutable LIFECYCLE only:
// active → released; every transition leaves an append-only hold_event). matter_ref
// is the case/matter id; subject_kind/subject_ref reuse the risk-class spellings.
const (
	ColLHMatterRef  = "matter_ref"
	ColLHScopeKind  = "scope_kind" // tenant | data_class | subject
	ColLHReason     = "reason"
	ColLHCreatedBy  = "created_by"
	ColLHReleasedBy = "released_by"
	ColLHReleasedAt = "released_at"
	ColLHReleaseRef = "release_approval_ref"
)

// compliance_hold_event columns — the append-only chain-of-custody trail: each event carries the real actor (+ optional delegation), the approval
// evidence (ref + distinct approver principals, JSON) and the ledger-head anchor
// (seq + hash) at the moment of the event, the evidence-package anchoring pattern.
const (
	ColHEHoldID    = "hold_id"
	ColHEEvent     = "event" // set | release_requested | released
	ColHEActor     = "actor"
	ColHEActorKind = "actor_kind"
	ColHEOnBehalf  = "on_behalf_of" // optional delegation chain
	ColHENote      = "note"
	ColHEApprovers = "approvers" // JSON: []string distinct approving principals
)

// compliance_retention_run columns — one append-only disposition CERTIFICATE per
// class with activity (the Sedona "repeatable, documented destruction" evidence):
// the applied age cutoff, the counts, the hold outcomes, the policy/approval refs,
// the ledger-head anchor and the canonical run-summary hash.
const (
	ColRRTrigger   = "trigger" // sweep | manual
	ColRRCutoff    = "cutoff"
	ColRRExamined  = "examined"
	ColRRPurged    = "purged"
	ColRRExcluded  = "excluded_held"      // rows excluded by a mapped subject-hold
	ColRRSkipped   = "skipped_class_hold" // whole class skipped by a tenant/class hold
	ColRRTruncated = "truncated"          // batch cap reached; the next run continues
	ColRRPolicyID  = "policy_id"
)

// compliance_subject_key columns — the crypto-shredding key-ring
// (mutable, NOT audited by descriptor: every lifecycle step self-audits semantically
// with ids only). New rows store only a deterministic lookup digest in subject_ref
// and the subject identifiers encrypted in subject_payload under the per-subject
// AES-256-GCM DEK. Crypto-shredding HARD-deletes the row, which destroys the
// encrypted data-plane payload and its DEK in one atomic act — every token in
// append-only/WORM media becomes permanently unintelligible without touching a
// hashed byte (docs/SECURITY-HARDENING.md). Legacy rows with plaintext subject_ref/aliases remain
// readable for in-place upgrades and are destroyed by the same hard-delete.
const (
	ColSKSubjectKind = "subject_kind"
	ColSKSubjectRef  = "subject_ref" // lookup digest for new rows; legacy plaintext for old rows
	ColSKAliases     = "aliases"     // legacy JSON []string; new rows keep aliases in subject_payload
	ColSKPayload     = "subject_payload"
	ColSKDEK         = "dek" // 32-byte AES-256-GCM data-encryption key
	ColSKCreatedBy   = "created_by"
)

// compliance_erasure_request columns — one DSR (data-subject request) lifecycle
// (mutable status only; everything identifying rides the token). subject_token is the
// pii-sealed subject reference; key_id points at the subject_key row whose deletion
// anonymizes this request forever. data_classes is the affected §2 class set; case_ref
// is the operator's DSR case/ticket id (an identity reference: rejected over-length,
// never clamped).
const (
	ColERSubjectKind   = "subject_kind"
	ColERToken         = "subject_token"
	ColERSubjectLookup = "subject_lookup"
	ColERKeyID         = "key_id"
	ColERClasses       = "data_classes" // JSON []string of §2 registry ids
	ColCaseRef         = "case_ref"     // shared spelling: request and receipt rows
	ColERReason        = "reason"
	ColERRequestedBy   = "requested_by"
	ColERStatus        = "status"
	ColERPlanHash      = "plan_hash" // bound at first execute; anti-TOCTOU across polls
	// provider_user_ids persists the provider-side subject ids ACROSS executes: a
	// re-execute (after provider_pending or a failure) must not silently skip the
	// provider leg because the operator omitted the ids the first call carried.
	ColERProviderIDs = "provider_user_ids"
)

// compliance_erasure_event columns — the append-only RTBF chain of custody
// (hold_event-aligned): every workflow transition with the real actor, the approval
// evidence and the ledger-head anchor. NO column can carry a subject identifier —
// notes are bounded prose with counts and target labels only.
const (
	ColEEErasureID = "erasure_id"
	ColEEEvent     = "event" // received | hold_blocked | approval_requested | executed | account | provider | key_shredded | sealed | failed
	ColEEActor     = "actor"
	ColEEActorKind = "actor_kind"
	ColEENote      = "note"
	ColEEApprovers = "approvers" // JSON []string distinct approving principals
)

// compliance_erasure_receipt columns — the append-only erasure CERTIFICATE (the
// "recibo" of docs/RECORDS-MANAGEMENT.md §6.2): per-target outcomes (counts only),
// the provider-floor disclosure, the key-shred fact, the post-erasure live chain
// verification, the ledger anchor and the canonical manifest hash. The subject is
// referenced ONLY by the (now shredded) token — the receipt outlives the erasure
// without re-identifying the person.
const (
	ColRCErasureID  = "erasure_id"
	ColRCSubject    = "subject_kind"
	ColRCToken      = "subject_token"
	ColRCTargets    = "targets" // JSON []TargetOutcome: label, examined, erased, scrubbed, excluded_held, status, detail
	ColRCAccount    = "account_outcome"
	ColRCProvider   = "provider_outcome"
	ColRCFloorDays  = "provider_floor_days"
	ColRCFloorKnown = "provider_floor_known"
	ColRCFloorSrc   = "provider_floor_source"
	ColRCShredded   = "key_shredded"
	ColRCVerifyOK   = "verify_ok"
	ColRCVerifyN    = "verify_checked"
	ColRCVerifyWhy  = "verify_reason"
	ColRCRetained   = "retained" // JSON []retainedRecord: what stays + the documented legal basis
	// What the ONE residual scan opened, beside what the request's own data-class
	// scope required. All four are NULLABLE and were added after this table existed:
	// the engine's additive reconciler adds them with ALTER TABLE ADD COLUMN on both
	// engines, every row already sealed keeps NULL in them, and nothing recomputes a
	// stored manifest_hash. residual_scan_depth is empty exactly when the scan opened
	// nothing — the receipt then carries the unestablished declaration on
	// verify_reason instead of a depth it never reached.
	ColRCScanDepth      = "residual_scan_depth"      // the METHOD, "" ⇔ nothing opened
	ColRCScanOpened     = "residual_scan_opened"     // JSON []string, structural labels
	ColRCScanApplicable = "residual_scan_applicable" // JSON []string, opened ⊆ applicable
	ColRCClasses        = "data_classes"             // JSON []string: the scope the two sets are read against
)

// compliance_oscal_profile columns — a registered OSCAL profile/catalog/SSP
// selection. framework is the resolved KNOWN framework id (ColFramework, reused); the
// selection rides selected_ids (JSON []string), the document's identity rides its
// SHA-256 (reference, not copy) and the OSCAL back-references (profile/ssp uuid,
// import-profile href, source href) anchor the assessment-results export.
const (
	ColOPDocKind      = "doc_kind"            // profile | catalog | system-security-plan
	ColOPProfileUUID  = "profile_uuid"        // nullable
	ColOPSSPUUID      = "ssp_uuid"            // nullable
	ColOPImportHref   = "import_profile_href" // nullable: ssp.import-profile.href
	ColOPSourceHref   = "source_href"         // nullable: profile import/catalog source
	ColOPSelected     = "selected_ids"        // JSON []string: the resolved selection
	ColOPDropped      = "dropped_ids"         // JSON []string, nullable: selected-but-unmappable ids
	ColOPOscalVer     = "oscal_version"       // nullable: metadata.oscal-version of the ingested doc
	ColOPDocSHA       = "doc_sha256"          // SHA-256 of the ingested document (reference, not copy)
	ColOPNote         = "oscal_note"          // nullable: honest coverage caveat
	ColOPRegisteredBy = "registered_by"
	ColOPRegisteredAt = "registered_at"
)

// compliance_dora_register columns — the maintained DORA Register of Information,
// structured to Commission Implementing Regulation (EU) 2024/2956. entity_lei is the
// maintaining entity (B_01.01.0010) and the register's identity key. register holds the
// structured B_xx.xx templates (the operator's OWN register artifact — the deliverable they
// maintain, deliberately stored so the plane is the re-exportable system of record, NOT
// third-party telemetry); validation/reconciliation are the packager's honest findings;
// doc_sha256 anchors the operator's submitted bytes; the ledger seq+hash give tamper-evidence.
const (
	ColDREntityLEI   = "entity_lei"
	ColDREntityName  = "entity_name"    // nullable
	ColDRRefDate     = "reference_date" // nullable: B_01.01.0060
	ColDRRegulation  = "regulation"
	ColDRRegister    = "register"       // JSON: the structured B_xx.xx templates
	ColDRValidation  = "validation"     // JSON []RegisterIssue, nullable
	ColDRReconcile   = "reconciliation" // JSON []RegisterIssue, nullable
	ColDRCounts      = "counts"         // JSON map[string]int, nullable
	ColDRNote        = "register_note"  // nullable: honest caveat
	ColDRDocSHA      = "doc_sha256"
	ColDRGeneratedBy = "generated_by" // shared spelling reused by the incident plane
	ColDRGeneratedAt = "generated_at" // reuses the spelling of the evidence package
)

// compliance_dora_incident columns — a provisional major-incident classification +
// report draft. reference is the operator's incident reference (identity key). classification
// holds the report draft + deadlines + basis (JSON); the indexed scalars (major,
// critical_services, criteria_met) drive filtering. doc_sha256 anchors the operator's impact
// input; the ledger seq+hash give tamper-evidence.
const (
	ColDIReference    = "reference"
	ColDIFindingID    = "finding_id" // nullable: optional link to a governed finding
	ColDIMajor        = "major"
	ColDICritical     = "critical_services" // the Art 6 gating precondition
	ColDICriteria     = "criteria_met"      // JSON []string, nullable: Art 9 thresholds met
	ColDIClassif      = "classification"    // JSON: report draft + deadlines + basis
	ColDIRationale    = "rationale"         // nullable
	ColDINote         = "incident_note"     // nullable
	ColDIDocSHA       = "doc_sha256"
	ColDIClassifiedBy = "classified_by"
	ColDIClassifiedAt = "classified_at"
)

// compliance_nis2_incident columns — a provisional NIS 2 Art 23 significant-incident
// classification + tiered report drafts (early warning / notification / final). reference is
// the operator's incident reference (identity key). classification holds the report drafts +
// deadlines + basis (JSON); the indexed scalars (significant, cross_border, suspected_crime)
// drive filtering. phase tracks the current reporting phase (forward-only:
// early_warning → notification → intermediate → final). doc_sha256 anchors the operator's
// impact input; the ledger seq+hash give tamper-evidence.
const (
	ColNIReference    = "reference"
	ColNIFindingID    = "finding_id"      // nullable: optional link to a governed finding
	ColNISignificant  = "significant"     // Art 23(3) verdict
	ColNICrossBorder  = "cross_border"    // cross-border impact indicator
	ColNICrime        = "suspected_crime" // suspected unlawful/malicious action (Art 23(4)(a))
	ColNICriteria     = "criteria_met"    // JSON []string, nullable: Art 23(3) criteria
	ColNIClassif      = "classification"  // JSON: report drafts + deadlines + basis
	ColNIRationale    = "rationale"       // nullable
	ColNINote         = "incident_note"   // nullable
	ColNIPhase        = "phase"           // current reporting phase
	ColNIDocSHA       = "doc_sha256"
	ColNIClassifiedBy = "classified_by"
	ColNIClassifiedAt = "classified_at"
)

// compliance_nis2_sla_alert columns — append-only deduplication ledger for NIS 2
// SLA countdown notifications. Each row records one milestone firing for one
// classified incident so alerts fire at most once across restarts and failovers.
const (
	ColNSIncidentID = "incident_id"
	ColNSReference  = "reference"
	ColNSMilestone  = "milestone"
	ColNSFiredAt    = "fired_at"
	ColNSDeliveryID = "notify_delivery_id"
)

// compliance_eu_ai_act_annex_iv columns — sealed EU AI Act Art. 26 Deployer &
// Annex IV technical-documentation bundle snapshots.
const (
	ColAIVSystemRef = "system_ref"
	ColAIVPayload   = "payload_json"
	ColAIVDocSHA    = "doc_sha256"
	ColAIVScopeNote = "scope_note"
	ColAIVNote      = "bundle_note"
	ColAIVCreatedBy = "created_by"
	ColAIVCreatedAt = "generated_at"
)

// compliance_aims_pack columns — the maintained ISO/IEC 42001 AIMS certification-
// readiness pack. organization_name is the entity this pack is prepared for (identity key).
// The sections (soa, policy, risk_register, impact_assessments, lifecycle_controls,
// supplier_governance) are the structured deliverables the enterprise add-on produces from
// the live assessment + operator-supplied context; validation carries the packager's honest
// findings; doc_sha256 anchors the operator's submitted bytes; the ledger seq+hash give
// tamper-evidence. One active pack per tenant (replace-on-regenerate).
const (
	ColAPStandard    = "standard"
	ColAPOrgName     = "organisation_name"   //nolint:misspell // JSON, config or column key, a user contract
	ColAPSoA         = "soa"                 // JSON: Statement of Applicability (Annex A)
	ColAPPolicy      = "policy"              // JSON: AI policy (clauses 4–10)
	ColAPRiskReg     = "risk_register"       // JSON: AI risk register (clause 6.1 + Annex A.5.2)
	ColAPImpact      = "impact_assessments"  // JSON: impact assessments (A.5.2/A.5.4)
	ColAPLifecycle   = "lifecycle_controls"  // JSON: lifecycle control mapping (A.6.2.x)
	ColAPSupplier    = "supplier_governance" // JSON: supplier/AI-component governance (A.10.3/A.7.5)
	ColAPValidation  = "aims_validation"     // JSON []AIMSIssue, nullable
	ColAPScopeNote   = "scope_note"          // nullable
	ColAPDocSHA      = "doc_sha256"
	ColAPGeneratedBy = "generated_by"
	ColAPGeneratedAt = "generated_at"
	ColAPDisclaimer  = "disclaimer" // nullable for packs generated before snapshots
)

// compliance_us_law_pack / compliance_sector_pack columns — shared by both
// depth pack types. pack_type distinguishes them ("us_state_law" | "sector_overlay").
// sections holds the structured deliverable (jurisdiction results or sector results);
// validation carries the packager's honest findings; doc_sha256 anchors the operator's
// submitted bytes; the ledger seq+hash give tamper-evidence.
const (
	ColDPPackType   = "pack_type"
	ColDPRegulation = "regulation"
	ColDPSections   = "sections"         // JSON: the structured deliverable
	ColDPValidation = "depth_validation" // JSON []DepthIssue, nullable
	ColDPNote       = "depth_note"       // nullable
	ColDPDocSHA     = "doc_sha256"
	ColDPScopeNote  = "scope_note" // nullable — reuses the spelling from evidence packages
)

// compliance_ccm_snapshot columns — a point-in-time controls monitoring snapshot.
// frameworks holds the per-framework assessment results at snapshot time (JSON); summary
// is the cross-framework aggregate (JSON).
const (
	ColCSSnapshotAt = "snapshot_at"
	ColCSFrameworks = "frameworks"    // JSON
	ColCSSummary    = "summary"       // JSON
	ColCSNote       = "snapshot_note" // nullable
)

// compliance_ccm_drift columns — a detected status change between two CCM
// snapshots. One row per control that changed. snapshot_ref links to the current
// (newer) snapshot.
const (
	ColCDSnapshotRef = "snapshot_ref"
	ColCDFrameworkID = "framework_id"
	ColCDControlID   = "control_id"
	ColCDTitle       = "title" // reuses the existing spelling
	ColCDPrevStatus  = "prev_status"
	ColCDCurrStatus  = "curr_status"
	ColCDDirection   = "direction"
	ColCDDetail      = "detail" // nullable
	ColCDDetectedAt  = "detected_at"
)

// compliance_fedramp_ksi columns — a FedRAMP 20x Key Security Indicators
// document. system_name identifies the system under authorization; impact_level is
// IL2/IL4/IL5; ksis holds the machine-readable KSIs (OSCAL v1.1.3); auth_package
// holds the authorization package structure.
const (
	ColFKSystemName  = "system_name"
	ColFKImpactLevel = "impact_level"
	ColFKKSIs        = "ksis" // JSON
	ColFKOscalVer    = "oscal_version"
	ColFKAuthPkg     = "auth_package"       // JSON
	ColFKValidation  = "fedramp_validation" // JSON []DepthIssue, nullable
	ColFKNote        = "fedramp_note"       // nullable
	ColFKDocSHA      = "doc_sha256"
	ColFKScopeNote   = "scope_note"
)

// compliance_gdpr_ropa, compliance_gdpr_dpia, and compliance_gdpr_dsar columns —
// sealed GDPR Article 30 RoPA snapshots, Article 35 DPIA evidence dossiers, and
// Articles 15/20 DSAR subject access exports. Each row is anchored to the audit
// ledger head (seq + hash) and carries a SHA-256 digest of its canonical payload.
const (
	ColGDPRPayload          = "payload_json"
	ColGDPRDocSHA           = "doc_sha256"
	ColGDPRSubjectID        = "subject_id"
	ColGDPRRedactionSummary = "redaction_summary_json"
	ColGDPRRequestedBy      = "requested_by"
)

// Principal declarations shared by several columns below. Each cited line holds
// for every column that uses the declaration.
var (
	// pdeclActorEvidence is the acting principal's audit actor string ("user:<id>"
	// or "token:<id>", written by auth.Principal.Actor), kept as a record of who
	// acted. Every reader only renders it.
	pdeclActorEvidence = model.Ref(model.EncodeUserRef, model.ClassEvidence)
	// pdeclApproversEvidence is the approval gate's list of approving credentials,
	// each an audit actor string (ports.go:111-115), kept as custody evidence.
	pdeclApproversEvidence = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.Ref(model.EncodeUserRef, model.ClassEvidence)))
	pdeclNoneDigest      = model.None("a SHA-256 hex digest produced by hashHex, only compared or rendered: helpers.go:174")
	pdeclNoneLedgerHash  = model.None("the hex hash of the audit-chain head at seal time: regpackage.go:512, evidence.go:201, holds.go:78, retention.go:677, erasure.go:210, erasure.go:1390")
	pdeclNoneApprovalRef = model.None("an approval reference issued by the approval gate: ports.go:109")
	pdeclNoneDataClass   = model.None("a registered data-class id: dataclass.go:139, dataclass.go:161, holds.go:213, retention.go:582")
	pdeclNoneFramework   = model.None("a stored framework id returned as evidence or resolved through the framework registry, never to a principal: evidence.go:196, oscalprofile.go:277")
	pdeclNoneActorKind   = model.None("the acting principal's audit actor kind, a fixed vocabulary: core/auth/principal.go:251-259, core/model/audit.go:115-125, holds.go:258, erasure.go:350")
	pdeclNoneErasureKind = model.None("an erasure subject kind from a closed set: erasure.go:260, erasuretargets.go:64")
	// pdeclNoneStoredDoc is untyped packager output (map[string]any) that the
	// module stores verbatim and returns without interpreting it.
	pdeclNoneStoredDoc = model.None("an untyped packager document, only decoded and returned: regpackage.go:209, aimspack.go:197-202, depthhandlers.go:92, depthhandlers.go:163-164")
	// pdeclDepthIssues is the depth packager's validation findings.
	pdeclDepthIssues = model.Nested([]depthIssue{}, model.ClassEvidence,
		model.Leaf("[].severity", model.None("a validation severity, only counted: depthhandlers.go:191")),
		model.Leaf("[].section", model.None("a validation finding's section label, only returned: depthhandlers.go:94, depthhandlers.go:166")),
		model.Leaf("[].field", model.None("a validation finding's field label, only returned: depthhandlers.go:94, depthhandlers.go:166")),
		model.Leaf("[].message", model.None("a validation finding's message, only returned: depthhandlers.go:94, depthhandlers.go:166")))
	// pdeclRegisterIssues is the register packager's validation or
	// reconciliation findings.
	pdeclRegisterIssues = model.Nested([]registerIssue{}, model.ClassEvidence,
		model.Leaf("[].severity", model.None("a finding severity, only counted: regpackage.go:240")),
		model.Leaf("[].template", model.None("a register template code, only returned: regpackage.go:210-211")),
		model.Leaf("[].field", model.None("a register field label, only returned: regpackage.go:210-211")),
		model.Leaf("[].message", model.None("a finding message, only returned: regpackage.go:210-211")))
	// pdeclCriteria is a list of regulatory criterion labels the classifier met.
	pdeclCriteria = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("a regulatory criterion label, only returned: doraincident.go:70, nis2incident.go:82")))
	// pdeclErasureClasses is an erasure's registered data-class scope.
	pdeclErasureClasses = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("a registered data-class id: erasure.go:291, erasuretargets.go:194")))
	// pdeclScanLabels is a residual scan's structural target labels.
	pdeclScanLabels = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("a structural target label fixed in code: ports.go:315-326")))
)

// Register declares the compliance module's sixteen owned entities (the SchemaProvider
// seam, S02 §7). The engine creates the tables, injects the base columns and attaches
// the tenant/audit/append-only guards; a module cannot opt out of isolation.
//
// Minimal data (docs/SECURITY-HARDENING.md): every column is a control/evidence metadatum — a status,
// a count, a hash, a ledger sequence reference, a non-sensitive label — never a
// payload or PII. The candidate evidence (the ledger) is REFERENCED (seq+hash), never
// copied. ONE deliberate, documented exception: compliance_subject_key
// holds the per-subject DEK and, for new rows, an AEAD-sealed subject payload so that
// ONE hard delete destroys both the data-plane ciphertext opener and the key — it is
// the erasure mechanism, not a data sink, and nothing else may copy its plaintext.
func Register(reg store.ExtensionRegistry) error { return RegisterWith(reg, Disposition{}) }

// RegisterWith is Register with the store's disposition policy over the stored legal
// holds (disposition.go): modules/compliance gives it the permission that reads a hold.
func RegisterWith(reg store.ExtensionRegistry, policy Disposition) error {
	if registry, ok := reg.(store.DispositionRegistry); ok {
		if err := registry.RegisterDispositionPolicy(LegalHoldKind, policy); err != nil {
			return err
		}
	}
	if err := reg.Register(model.EntityDescriptor{
		Kind:       PackageKind,
		Table:      PackageTable,
		AppendOnly: true, // a sealed evidence package is immutable; a re-run is a new package
		Fields: []model.FieldSpec{
			{Name: ColFramework, Kind: model.KindText, Indexed: true, Principal: pdeclNoneFramework},
			{Name: ColFrameworkVer, Kind: model.KindText, Principal: model.None("the stored framework version label, only rendered: evidence.go:197")},
			{Name: ColGeneratedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColGeneratedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
			{Name: ColIntegrityOK, Kind: model.KindBool},
			{Name: ColIntegrityN, Kind: model.KindInt},
			{Name: ColIntegrityWhy, Kind: model.KindText, Nullable: true, Principal: model.None("the stored chain-verification reason, only rendered: evidence.go:204")},
			{Name: ColCtrlTotal, Kind: model.KindInt},
			{Name: ColSatisfied, Kind: model.KindInt},
			{Name: ColPartial, Kind: model.KindInt},
			{Name: ColGap, Kind: model.KindInt},
			{Name: ColUnmapped, Kind: model.KindInt},
			{Name: ColManifestHash, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColScopeNote, Kind: model.KindText, Nullable: true, Principal: model.None("stored operator scope prose, only rendered: evidence.go:213")},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       ResultKind,
		Table:      ResultTable,
		AppendOnly: true, // immutable per-control evidence within a sealed package
		Fields: []model.FieldSpec{
			{Name: ColPackageRef, Kind: model.KindUUID, Indexed: true, Principal: model.None("the evidence package row id, only used as a filter: evidence.go:174")},
			{Name: ColFramework, Kind: model.KindText, Indexed: true, Principal: pdeclNoneFramework},
			{Name: ColControlID, Kind: model.KindText, Indexed: true, Principal: model.None("a stored control id, only rendered: evidence.go:181")},
			{Name: ColTitle, Kind: model.KindText, Principal: model.None("a stored control title, only rendered: evidence.go:183")},
			{Name: ColStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a stored control status from a closed set, only rendered: types.go:143-161, evidence.go:184")},
			{Name: ColEvSummary, Kind: model.KindText, Nullable: true, Principal: model.None("a stored evidence summary line, only rendered: evidence.go:185")},
			{Name: ColCaps, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]capabilityEvidence{}, model.ClassEvidence,
				model.Leaf("[].key", model.None("a stored capability key decoded and returned as evidence, never resolved to a principal: helpers.go:245, evidence.go:186")),
				model.Leaf("[].class", model.None("a capability class from a closed set returned as evidence: types.go:17-25, evidence.go:186")),
				model.Leaf("[].state", model.None("an evidence state from a closed set: types.go:104-115")),
				model.Leaf("[].detail", model.None("stored probe summary text returned as evidence, never resolved to a principal: helpers.go:245, evidence.go:186")),
				model.Leaf("[].refs[].kind", model.None("stored reference metadata returned as evidence, never resolved to a principal: helpers.go:245, evidence.go:186")),
				model.Leaf("[].refs[].detail", model.None("stored reference text returned as evidence, never resolved to a principal: helpers.go:245, evidence.go:186")))},
			{Name: ColOccurredAt, Kind: model.KindTimestamp},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:         RiskKind,
		Preservation: model.PreservationMaterial,
		Table:        RiskTable,
		Audited:      true, // a classification and every review is auditable evidence
		Fields: []model.FieldSpec{
			{Name: ColSubjectKind, Kind: model.KindText, Indexed: true, Principal: model.None("the classified AI system's kind label, only matched for equality and rendered: risk.go:117, risk.go:363")},
			{Name: ColSubjectRef, Kind: model.KindText, Indexed: true, Principal: model.None("the classified AI system's reference, read only as an agent id: risk.go:101, risk.go:338-344, risk.go:364")},
			{Name: ColAgentID, Kind: model.KindUUID, Nullable: true, Principal: model.None("a core agent id: risk.go:338-344, risk.go:259")},
			{Name: ColTier, Kind: model.KindText, Indexed: true, Principal: model.None("a risk tier from a closed set: risk.go:186, risk.go:329-336")},
			{Name: ColSuggested, Kind: model.KindText, Principal: model.None("a heuristic risk tier from a closed set: risk.go:109, types.go:197-208")},
			{Name: ColRiskState, Kind: model.KindText, Indexed: true, Principal: model.None("a review state from a closed set: types.go:212-220")},
			{Name: ColRationale, Kind: model.KindText, Nullable: true, Principal: model.None("generated and reviewer rationale prose, only rendered: risk.go:369")},
			{Name: ColNistFns, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string{}, model.ClassEvidence,
				model.Leaf("[]", model.None("a framework function name fixed in code: types.go:225-236")))},
			{Name: ColSignals, Kind: model.KindJSON, Nullable: true, Principal: model.Nested(riskSignals{}, model.ClassEvidence,
				model.Leaf("declared_autonomy.state", model.None("a closed declaration-evidence state, retained and returned only: risk.go:128-136, risk.go:377-397")))},
			{Name: ColReviewedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: ColClassifiedAt, Kind: model.KindTimestamp, Indexed: true},
		},
		Indexes: []model.IndexSpec{{
			// One active classification per (tenant, subject). Unique index leads with tenant_id.
			Name:    "compliance_risk_uniq",
			Columns: []string{model.ColTenantID, ColSubjectKind, ColSubjectRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:         ResidencyKind,
		Preservation: model.PreservationMaterial,
		Table:        ResidencyTable,
		Audited:      true, // a residency attestation and a scan are auditable evidence
		Fields: []model.FieldSpec{
			{Name: ColRegion, Kind: model.KindText, Indexed: true, Principal: model.None("an operator region label, compared only with a region pin and rendered: residency.go:262, residency.go:486")},
			{Name: ColPerimeter, Kind: model.KindText, Principal: model.None("an operator perimeter label, only rendered: residency.go:487")},
			{Name: ColSelfHosted, Kind: model.KindBool},
			{Name: ColEncAtRest, Kind: model.KindBool},
			{Name: ColDataClasses, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string{}, model.ClassEvidence,
				model.Leaf("[]", model.None("an operator data-class label, only rendered: residency.go:490")))},
			{Name: ColAttestedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColAttestedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColViolations, Kind: model.KindInt},
			{Name: ColLastChecked, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColResidencyNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator attestation prose, only rendered: residency.go:495")},
		},
		Indexes: []model.IndexSpec{{
			// One attestation per (tenant, region). Unique index leads with tenant_id.
			Name:    "compliance_residency_uniq",
			Columns: []string{model.ColTenantID, ColRegion},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the per-class retention schedule. Mutable and deliberately NOT
	// descriptor-Audited: the privileged mutations (put/delete/enable) each append a
	// SEMANTIC self-audit attributed to the real principal in their own transaction
	// (the governance pattern, modules/governance/schema.go). The destruction record
	// is NOT this row — it is the append-only retention_run certificate below.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  RetentionPolicyKind,
		Table: RetentionPolicyTbl,
		Fields: []model.FieldSpec{
			{Name: ColDataClass, Kind: model.KindText, Indexed: true, Principal: pdeclNoneDataClass},
			{Name: ColRPDays, Kind: model.KindInt},
			{Name: ColRPDisposition, Kind: model.KindText, Principal: model.None("a disposition from a closed set: dataclass.go:168-177")},
			{Name: ColRPEnabled, Kind: model.KindBool},
			{Name: ColRPBasis, Kind: model.KindText, Nullable: true, Principal: model.None("operator legal-basis prose, only rendered: retention.go:142")},
			{Name: ColApprovalRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneApprovalRef},
		},
		Indexes: []model.IndexSpec{{
			// One policy per (tenant, class). Unique index leads with tenant_id.
			Name:    "compliance_retention_policy_uniq",
			Columns: []string{model.ColTenantID, ColDataClass},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the legal hold — a preservation order whose ONLY mutation is the governed
	// lifecycle transition active → released (CRITICAL, dual-control, no break-glass).
	// Not descriptor-Audited: set/release-request/release each self-audit semantically
	// AND leave an append-only hold_event in the same transaction.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         LegalHoldKind,
		Preservation: model.PreservationAuthority,
		Table:        LegalHoldTable,
		Fields: []model.FieldSpec{
			{Name: ColLHMatterRef, Kind: model.KindText, Indexed: true, Principal: model.None("a case or matter reference, only rendered: holds.go:98, holds.go:127")},
			{Name: ColTitle, Kind: model.KindText, Nullable: true, Principal: model.None("operator title prose, only rendered: holds.go:128")},
			{Name: ColLHScopeKind, Kind: model.KindText, Indexed: true, Principal: model.None("a hold scope from a closed set: holds.go:206-231, holds.go:82-92")},
			{Name: ColDataClass, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDataClass},
			{Name: ColSubjectKind, Kind: model.KindText, Nullable: true, Principal: model.None("the kind half of a held subject pair, only compared for equality with a queried kind: holds.go:89, retention.go:755")},
			// The held subject's reference is free text in any alias spelling; the
			// preservation duty it states keeps the subject's identity.
			{Name: ColSubjectRef, Kind: model.KindText, Nullable: true, Principal: model.Scan(model.ClassObligation)},
			{Name: ColLHReason, Kind: model.KindText, Principal: model.None("operator reason prose, only rendered: holds.go:133")},
			{Name: ColStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a hold status from a closed set: holds.go:25-26, holds.go:64")},
			{Name: ColLHCreatedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColLHReleasedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: ColLHReleasedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColLHReleaseRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneApprovalRef},
		},
	}); err != nil {
		return err
	}

	// the hold chain-of-custody trail. APPEND-ONLY: who set, who requested the
	// release, who released under WHICH approval with WHICH distinct approvers, each
	// event anchored to the ledger head (seq + hash) at that moment — custody that can
	// never be silently rewritten (docs/SECURITY-HARDENING.md). No column can hold customer content.
	if err := reg.Register(model.EntityDescriptor{
		Kind:       HoldEventKind,
		Table:      HoldEventTable,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColHEHoldID, Kind: model.KindUUID, Indexed: true, Principal: model.None("the legal hold row id, only used as a filter: holds.go:81, holds.go:349")},
			{Name: ColHEEvent, Kind: model.KindText, Indexed: true, Principal: model.None("a custody event from a closed set: holds.go:28-30")},
			{Name: ColHEActor, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColHEActorKind, Kind: model.KindText, Principal: pdeclNoneActorKind},
			// on_behalf_of is the operator's free-text delegation chain; it may name
			// a principal in any spelling and is kept only as custody evidence.
			{Name: ColHEOnBehalf, Kind: model.KindText, Nullable: true, Principal: model.Scan(model.ClassEvidence)},
			{Name: ColHENote, Kind: model.KindText, Nullable: true, Principal: model.None("bounded custody prose, only rendered: holds.go:357")},
			// approval_ref is plain text, "" for an ungated event ("set") — never
			// NULL, so the dedupe index below compares with plain equality and has
			// no NULLs-are-distinct hole.
			{Name: ColApprovalRef, Kind: model.KindText, Principal: pdeclNoneApprovalRef},
			{Name: ColHEApprovers, Kind: model.KindJSON, Nullable: true, Principal: pdeclApproversEvidence},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
		Indexes: []model.IndexSpec{{
			// Custody dedupe backstop: handleReleaseHold's pending branch is
			// read-then-insert, which cannot exclude a concurrent twin — two polls
			// of the same pending approval can both pass the findOne guard. The
			// engine therefore enforces at most ONE custody row per (tenant, hold,
			// event, approval_ref); the loser's Create surfaces the unique
			// violation as store.ErrConflict, which the handler treats as
			// already-sealed. The key cannot collide with legitimate rows: a hold
			// has exactly one "set" (approval_ref "", written in the same tx that
			// creates the hold), at most one "released" (under the single approval
			// that lifted it; the active-status guard forbids a second release),
			// and one "release_requested" PER approval_ref (a re-request after
			// expiry opens a NEW approval ⇒ a new ref). Unique index leads with
			// tenant_id.
			Name:    "compliance_hold_event_uniq",
			Columns: []string{model.ColTenantID, ColHEHoldID, ColHEEvent, ColApprovalRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the disposition certificate. APPEND-ONLY: every sweep pass with activity
	// (rows examined, or a whole class skipped by a hold) seals an immutable record of
	// WHAT was destroyed (counts only), under WHICH policy/approval, with WHICH cutoff
	// — the defensible-deletion log of destruction (Sedona pillar 3). The certificate
	// is anchored to the ledger head and carries the canonical run-summary hash.
	if err := reg.Register(model.EntityDescriptor{
		Kind:       RetentionRunKind,
		Table:      RetentionRunTable,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColDataClass, Kind: model.KindText, Indexed: true, Principal: pdeclNoneDataClass},
			{Name: ColRRTrigger, Kind: model.KindText, Principal: model.None("a run trigger from a closed set: retention.go:36-37")},
			{Name: ColRRCutoff, Kind: model.KindTimestamp},
			{Name: ColRRExamined, Kind: model.KindInt},
			{Name: ColRRPurged, Kind: model.KindInt},
			{Name: ColRRExcluded, Kind: model.KindInt},
			{Name: ColRRSkipped, Kind: model.KindBool},
			{Name: ColRRTruncated, Kind: model.KindBool},
			{Name: ColRRPolicyID, Kind: model.KindUUID, Principal: model.None("the retention policy row id the run applied: retention.go:556, retention.go:466")},
			{Name: ColApprovalRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneApprovalRef},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
			{Name: ColManifestHash, Kind: model.KindText, Principal: pdeclNoneDigest},
		},
	}); err != nil {
		return err
	}

	// the crypto-shredding key-ring. MUTABLE with a HARD delete (no
	// SoftDelete — a tombstoned key would defeat the shred; no AppendOnly — deletion
	// IS the feature). The DEK is plain KindBytes, deliberately NOT FieldSpec.Redact
	// (Redact one-way-hashes on write; the key must open tokens/payload until it is
	// destroyed). subject_payload is AEAD ciphertext under that DEK; subject_ref is
	// only the lookup digest for NEW rows, retaining legacy plaintext compatibility.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         SubjectKeyKind,
		Preservation: model.PreservationMaterial,
		Table:        SubjectKeyTable,
		Fields: []model.FieldSpec{
			{Name: ColSKSubjectKind, Kind: model.KindText, Indexed: true, Principal: pdeclNoneErasureKind},
			// subject_ref is a lookup digest on new rows; a legacy row keeps the
			// erasure subject's plaintext reference, which may be any alias of an
			// account. aliases is the legacy plaintext alias list. Both are kept
			// only to carry out the erasure and grant nothing.
			{Name: ColSKSubjectRef, Kind: model.KindText, Indexed: true, Principal: model.Scan(model.ClassEvidence)},
			{Name: ColSKAliases, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string{}, model.ClassEvidence,
				model.Leaf("[]", model.Scan(model.ClassEvidence)))},
			{Name: ColSKPayload, Kind: model.KindText, Nullable: true, Principal: model.None("AEAD ciphertext sealed under the row's own key: pii.go:214, pii.go:195-201")},
			{Name: ColSKDEK, Kind: model.KindBytes, Principal: model.None("a random 32-byte data-encryption key: pii.go:105-107, pii.go:193")},
			{Name: ColSKCreatedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
		},
		Indexes: []model.IndexSpec{{
			// One live key per (tenant, subject). Unique index leads with tenant_id
			//. A NEW request for the SAME subject after a shred mints a new
			// row — the old tokens stay dead (their key id no longer resolves).
			Name:    "compliance_subject_key_uniq",
			Columns: []string{model.ColTenantID, ColSKSubjectKind, ColSKSubjectRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the DSR lifecycle row. Mutable STATUS only (there is no update endpoint:
	// subject, classes and case are immutable after creation, so the plan the
	// approvers see cannot drift — anti-TOCTOU at the data layer). Not descriptor-
	// Audited: every transition self-audits semantically with ids only.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  ErasureRequestKind,
		Table: ErasureRequestTbl,
		Fields: []model.FieldSpec{
			{Name: ColERSubjectKind, Kind: model.KindText, Indexed: true, Principal: pdeclNoneErasureKind},
			{Name: ColERToken, Kind: model.KindText, Principal: model.None("a subject token sealed under the subject key: pii.go:274, erasure.go:392")},
			{Name: ColERSubjectLookup, Kind: model.KindText, Indexed: true, Nullable: true, Principal: model.None("a salted lookup digest, only compared for equality: pii.go:206-208, erasure.go:956")},
			{Name: ColERKeyID, Kind: model.KindUUID, Indexed: true, Principal: model.None("the subject key row id: erasure.go:400")},
			// data_classes is nullable: a subject kind whose targets carry no §2
			// class (e.g. "identity") legitimately affects none — encodeJSON encodes
			// an empty list as NULL.
			{Name: ColERClasses, Kind: model.KindJSON, Nullable: true, Principal: pdeclErasureClasses},
			{Name: ColCaseRef, Kind: model.KindText, Indexed: true, Principal: model.None("the operator's case or ticket id, only rendered: erasure.go:394")},
			{Name: ColERReason, Kind: model.KindText, Nullable: true, Principal: model.None("operator reason prose, only rendered: erasure.go:395")},
			{Name: ColERRequestedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColERStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a request status from a closed set: erasure.go:68-75")},
			{Name: ColERPlanHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDigest},
			{Name: ColERProviderIDs, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string{}, model.ClassEvidence,
				model.Leaf("[]", model.None("a model provider's own user id, passed only to the provider leg: ports.go:164-166, erasure.go:1219")))},
		},
	}); err != nil {
		return err
	}

	// the RTBF chain of custody. APPEND-ONLY, ledger-anchored, dedupe-indexed
	// exactly like the hold_event trail; approval_ref is plain text "" when ungated so
	// the unique index compares plain equality (no NULLs-are-distinct hole).
	if err := reg.Register(model.EntityDescriptor{
		Kind:       ErasureEventKind,
		Table:      ErasureEventTable,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColEEErasureID, Kind: model.KindUUID, Indexed: true, Principal: model.None("the erasure request row id, only used as a filter: erasure.go:480")},
			{Name: ColEEEvent, Kind: model.KindText, Indexed: true, Principal: model.None("a custody event from a closed set: erasure.go:84-94")},
			{Name: ColEEActor, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColEEActorKind, Kind: model.KindText, Principal: pdeclNoneActorKind},
			{Name: ColEENote, Kind: model.KindText, Nullable: true, Principal: model.None("bounded custody prose of counts and target labels, only rendered: erasure.go:195-197, erasure.go:487")},
			{Name: ColApprovalRef, Kind: model.KindText, Principal: pdeclNoneApprovalRef},
			{Name: ColEEApprovers, Kind: model.KindJSON, Nullable: true, Principal: pdeclApproversEvidence},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
		Indexes: []model.IndexSpec{{
			// Same backstop as compliance_hold_event_uniq: at most ONE custody row per
			// (tenant, request, event, approval_ref) — a poll while pending must not
			// multiply custody; the loser's Create surfaces store.ErrConflict and the
			// handler answers like the winner. "executed"/"failed" events carry the
			// EXECUTING approval_ref, so a re-execute after a failure (same approval
			// within its time-box) dedupes too — by design: custody records the
			// attempt under that approval once; the receipt carries final counts.
			Name:    "compliance_erasure_event_uniq",
			Columns: []string{model.ColTenantID, ColEEErasureID, ColEEEvent, ColApprovalRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the erasure certificate. APPEND-ONLY: counts, outcomes, the provider-floor
	// disclosure (§7: deleting our copy does not delete the provider's), the key-shred
	// fact, the post-erasure LIVE chain verification (the evidence-package integrity
	// pattern), what the residual scan opened against what the request's scope
	// required, and the documented retained-records reconciliation. Anchored to the
	// ledger head; manifest-hashed for tamper evidence of the body.
	if err := reg.Register(model.EntityDescriptor{
		Kind:       ErasureReceiptKind,
		Table:      ErasureReceiptTbl,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColRCErasureID, Kind: model.KindUUID, Indexed: true, Principal: model.None("the erasure request row id, only used as a filter: erasure.go:517")},
			{Name: ColRCSubject, Kind: model.KindText, Principal: pdeclNoneErasureKind},
			{Name: ColRCToken, Kind: model.KindText, Principal: model.None("the request's sealed subject token, copied verbatim: erasure.go:1400, pii.go:274")},
			{Name: ColRCTargets, Kind: model.KindJSON, Principal: model.Nested([]TargetOutcome{}, model.ClassEvidence,
				model.Leaf("[].target", model.None("an erasure target label fixed in code: erasuretargets.go:242, erasuretargets.go:424, erasuretargets.go:538, erasuretargets.go:579")),
				model.Leaf("[].mode", model.None("an erasure mode from a closed set: erasuretargets.go:71-72")),
				model.Leaf("[].status", model.None("a target outcome status from a closed set: erasuretargets.go:187")),
				model.Leaf("[].detail", model.None("bounded outcome prose, only rendered: erasure.go:565")))},
			{Name: ColRCAccount, Kind: model.KindText, Principal: model.None("a generated summary of counts and non-identifying detail: erasure.go:1482-1487, records.go:93-94")},
			{Name: ColRCProvider, Kind: model.KindText, Principal: model.None("a generated summary of provider-leg counts: erasure.go:1489-1497, erasure.go:542")},
			{Name: ColRCFloorDays, Kind: model.KindInt},
			{Name: ColRCFloorKnown, Kind: model.KindBool},
			{Name: ColRCFloorSrc, Kind: model.KindText, Nullable: true, Principal: model.None("the provider retention floor's source label, only rendered: retention.go:132, erasure.go:562")},
			{Name: ColRCShredded, Kind: model.KindBool},
			{Name: ColRCVerifyOK, Kind: model.KindBool},
			{Name: ColRCVerifyN, Kind: model.KindInt},
			{Name: ColRCVerifyWhy, Kind: model.KindText, Nullable: true, Principal: model.None("generated verification prose of reasons and structural labels, only rendered: erasure.go:1360-1376, erasure.go:546")},
			{Name: ColRCScanDepth, Kind: model.KindText, Nullable: true, Principal: model.None("a residual scan method from a closed set: ports.go:297-307")},
			{Name: ColRCScanOpened, Kind: model.KindJSON, Nullable: true, Principal: pdeclScanLabels},
			{Name: ColRCScanApplicable, Kind: model.KindJSON, Nullable: true, Principal: pdeclScanLabels},
			{Name: ColRCClasses, Kind: model.KindJSON, Nullable: true, Principal: pdeclErasureClasses},
			{Name: ColRCRetained, Kind: model.KindJSON, Principal: model.Nested([]retainedRecord{}, model.ClassEvidence,
				model.Leaf("[].records", model.None("a fixed retained-records description: erasure.go:109")),
				model.Leaf("[].basis", model.None("a fixed legal-basis description: erasure.go:109")))},
			{Name: ColCaseRef, Kind: model.KindText, Indexed: true, Principal: model.None("the operator's case or ticket id, only rendered: erasure.go:553")},
			{Name: ColApprovalRef, Kind: model.KindText, Principal: pdeclNoneApprovalRef},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
			{Name: ColManifestHash, Kind: model.KindText, Principal: pdeclNoneDigest},
		},
	}); err != nil {
		return err
	}

	// the registered OSCAL profile/SSP selection. MUTABLE (re-register replaces).
	// Deliberately NOT descriptor-Audited: register and unregister each append a SEMANTIC
	// self-audit attributed to the real principal in their own transaction (the governance
	// pattern, like the retention/hold planes) — one rich audit per act (framework,
	// selection size, document SHA-256), not a generic mutation row. One active selection
	// per (tenant, framework). Minimal data: the resolved control-id selection +
	// back-references + the ingested document's SHA-256 (the document is referenced by
	// hash, never copied; docs/SECURITY-HARDENING.md,§5).
	if err := reg.Register(model.EntityDescriptor{
		Kind:  OscalProfileKind,
		Table: OscalProfileTbl,
		Fields: []model.FieldSpec{
			{Name: ColFramework, Kind: model.KindText, Indexed: true, Principal: pdeclNoneFramework},
			{Name: ColOPDocKind, Kind: model.KindText, Principal: model.None("an OSCAL document-kind label, only rendered: oscalprofile.go:219, oscalprofile.go:449")},
			{Name: ColOPProfileUUID, Kind: model.KindText, Nullable: true, Principal: model.None("an OSCAL profile uuid back-reference, only rendered: oscalprofile.go:220, oscalprofile.go:450")},
			{Name: ColOPSSPUUID, Kind: model.KindText, Nullable: true, Principal: model.None("an OSCAL system-security-plan uuid back-reference, only rendered: oscalprofile.go:221, oscalprofile.go:451")},
			{Name: ColOPImportHref, Kind: model.KindText, Nullable: true, Principal: model.None("an OSCAL import href, only rendered: oscalprofile.go:222, oscalprofile.go:452")},
			{Name: ColOPSourceHref, Kind: model.KindText, Nullable: true, Principal: model.None("an OSCAL source href, only rendered: oscalprofile.go:223, oscalprofile.go:453")},
			{Name: ColOPSelected, Kind: model.KindJSON, Principal: model.Nested([]string{}, model.ClassEvidence,
				model.Leaf("[]", model.None("a control id of a known framework: oscalprofile.go:215, oscalprofile.go:444")))},
			{Name: ColOPDropped, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string{}, model.ClassEvidence,
				model.Leaf("[]", model.None("an unmappable control id, only rendered: oscalprofile.go:225")))},
			{Name: ColOPOscalVer, Kind: model.KindText, Nullable: true, Principal: model.None("an OSCAL version label, only rendered: oscalprofile.go:227, oscalprofile.go:455")},
			{Name: ColOPDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColTitle, Kind: model.KindText, Nullable: true, Principal: model.None("the OSCAL document's title, only rendered: oscalprofile.go:229")},
			{Name: ColOPNote, Kind: model.KindText, Nullable: true, Principal: model.None("a coverage caveat, only rendered: oscalprofile.go:230")},
			{Name: ColScopeNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator scope prose, only rendered: oscalprofile.go:231")},
			{Name: ColOPRegisteredBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColOPRegisteredAt, Kind: model.KindTimestamp, Indexed: true},
		},
		Indexes: []model.IndexSpec{{
			// One active selection per (tenant, framework). Unique index leads with
			// tenant_id; re-register Updates the row, never a second one.
			Name:    "compliance_oscal_profile_uniq",
			Columns: []string{model.ColTenantID, ColFramework},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the maintained DORA Register of Information. MUTABLE (re-generate replaces the
	// active register per maintaining entity); NOT descriptor-Audited — generate/delete
	// self-audit semantically with rich meta. One active register per (tenant, entity_lei).
	// register holds the operator's structured RoI body (the deliverable they maintain),
	// anchored to the ledger head (seq + hash) for tamper-evidence.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         DoraRegisterKind,
		Preservation: model.PreservationMaterial,
		Table:        DoraRegisterTbl,
		Fields: []model.FieldSpec{
			{Name: ColDREntityLEI, Kind: model.KindText, Indexed: true, Principal: model.None("a financial entity's LEI code, only rendered: regpackage.go:287, regpackage.go:216")},
			{Name: ColDREntityName, Kind: model.KindText, Nullable: true, Principal: model.None("the maintaining entity's display name, only rendered: regpackage.go:217")},
			{Name: ColDRRefDate, Kind: model.KindText, Nullable: true, Principal: model.None("a reporting reference date, only rendered: regpackage.go:218")},
			{Name: ColDRRegulation, Kind: model.KindText, Principal: model.None("a regulation citation, only rendered: regpackage.go:215")},
			{Name: ColDRRegister, Kind: model.KindJSON, Principal: pdeclNoneStoredDoc},
			{Name: ColDRValidation, Kind: model.KindJSON, Nullable: true, Principal: pdeclRegisterIssues},
			{Name: ColDRReconcile, Kind: model.KindJSON, Nullable: true, Principal: pdeclRegisterIssues},
			{Name: ColDRCounts, Kind: model.KindJSON, Nullable: true, Principal: model.Nested(map[string]int{}, model.ClassEvidence,
				model.Leaf("{key}", model.None("a register template code, only rendered: regpackage.go:212")))},
			{Name: ColDRNote, Kind: model.KindText, Nullable: true, Principal: model.None("a packager coverage caveat, only rendered: regpackage.go:223")},
			{Name: ColDRDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColDRGeneratedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColDRGeneratedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
		Indexes: []model.IndexSpec{{
			// One active register per (tenant, maintaining entity). Unique index leads with
			// tenant_id; re-generate Updates the row, never a second one.
			Name:    "compliance_dora_register_uniq",
			Columns: []string{model.ColTenantID, ColDREntityLEI},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the DORA major-incident classification + report draft. MUTABLE (the report
	// evolves initial → intermediate → final, re-classify replaces); NOT descriptor-Audited —
	// classify/delete self-audit semantically. One active classification per (tenant,
	// reference). classification holds the report/deadlines/basis; the ledger seq+hash anchor
	// it for tamper-evidence.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         DoraIncidentKind,
		Preservation: model.PreservationMaterial,
		Table:        DoraIncidentTbl,
		Fields: []model.FieldSpec{
			{Name: ColDIReference, Kind: model.KindText, Indexed: true, Principal: model.None("the operator's incident reference, only rendered: doraincident.go:65")},
			{Name: ColDIFindingID, Kind: model.KindText, Nullable: true, Principal: model.None("an optional link to a governed finding, only rendered: doraincident.go:66")},
			{Name: ColDIMajor, Kind: model.KindBool, Indexed: true},
			{Name: ColDICritical, Kind: model.KindBool},
			{Name: ColDICriteria, Kind: model.KindJSON, Nullable: true, Principal: pdeclCriteria},
			{Name: ColDIClassif, Kind: model.KindJSON, Principal: model.Nested(incidentClassificationBody{}, model.ClassEvidence,
				model.Leaf("report{key}", model.None("a report field name, only returned: doraincident.go:80-81")),
				model.Leaf("report{}", model.None("an untyped report draft value, only returned: doraincident.go:80-81")),
				model.Leaf("deadlines{key}", model.None("a reporting phase name, only returned: doraincident.go:80-81")),
				model.Leaf("deadlines{}", model.None("an untyped deadline value, only returned: doraincident.go:80-81")),
				model.Leaf("basis[]{key}", model.None("a basis citation field name, only returned: doraincident.go:80-81")),
				model.Leaf("basis[]{}", model.None("a basis citation value, only returned: doraincident.go:80-81")))},
			{Name: ColDIRationale, Kind: model.KindText, Nullable: true, Principal: model.None("the classifier's rationale prose, only rendered: doraincident.go:71")},
			{Name: ColDINote, Kind: model.KindText, Nullable: true, Principal: model.None("a classifier caveat, only rendered: doraincident.go:72")},
			{Name: ColDIDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColDIClassifiedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColDIClassifiedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
		Indexes: []model.IndexSpec{{
			// One active classification per (tenant, reference). Unique index leads with
			// tenant_id; re-classify Updates the row, never a second one.
			Name:    "compliance_dora_incident_uniq",
			Columns: []string{model.ColTenantID, ColDIReference},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the ISO/IEC 42001 AIMS certification-readiness pack. MUTABLE (re-generate
	// replaces); NOT descriptor-Audited — generate/export/delete self-audit semantically
	// with rich meta. One active pack per tenant. The pack holds the structured
	// deliverables (SoA, AI policy, risk register, impact assessments, lifecycle controls,
	// supplier governance) anchored to the ledger head for tamper-evidence.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         AimsPackKind,
		Preservation: model.PreservationMaterial,
		Table:        AimsPackTbl,
		Fields: []model.FieldSpec{
			{Name: ColAPStandard, Kind: model.KindText, Principal: model.None("a standard citation, only rendered: aimspack.go:206")},
			{Name: ColAPOrgName, Kind: model.KindText, Indexed: true, Principal: model.None("the organisation's display name, only rendered: aimspack.go:207")},
			{Name: ColAPSoA, Kind: model.KindJSON, Principal: pdeclNoneStoredDoc},
			{Name: ColAPPolicy, Kind: model.KindJSON, Nullable: true, Principal: pdeclNoneStoredDoc},
			{Name: ColAPRiskReg, Kind: model.KindJSON, Nullable: true, Principal: pdeclNoneStoredDoc},
			{Name: ColAPImpact, Kind: model.KindJSON, Nullable: true, Principal: pdeclNoneStoredDoc},
			{Name: ColAPLifecycle, Kind: model.KindJSON, Nullable: true, Principal: pdeclNoneStoredDoc},
			{Name: ColAPSupplier, Kind: model.KindJSON, Nullable: true, Principal: pdeclNoneStoredDoc},
			{Name: ColAPValidation, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]aimsIssue{}, model.ClassEvidence,
				model.Leaf("[].severity", model.None("a finding severity, only counted: aimspack.go:230")),
				model.Leaf("[].field", model.None("a finding field label, only returned: aimspack.go:203")),
				model.Leaf("[].message", model.None("a finding message, only returned: aimspack.go:203")))},
			{Name: ColAPScopeNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator scope prose, only rendered: aimspack.go:210")},
			{Name: ColAPDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColAPGeneratedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColAPGeneratedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColAPDisclaimer, Kind: model.KindText, Nullable: true, Principal: model.None("a built-in disclaimer snapshotted at generation, only rendered: aimspack.go:161-178, aimspack.go:212-226")},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
		Indexes: []model.IndexSpec{{
			// One active pack per tenant. Unique index leads with tenant_id;
			// re-generate Updates the row, never a second one.
			Name:    "compliance_aims_pack_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the NIS 2 Directive significant-incident classification + tiered report
	// drafts. MUTABLE (the report evolves through phases: early_warning → notification
	// → intermediate → final, re-classify replaces); NOT descriptor-Audited —
	// classify/update/delete self-audit semantically. One active classification per
	// (tenant, reference). classification holds the report drafts/deadlines/basis;
	// the ledger seq+hash anchor it for tamper-evidence.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         Nis2IncidentKind,
		Preservation: model.PreservationMaterial,
		Table:        Nis2IncidentTbl,
		Fields: []model.FieldSpec{
			{Name: ColNIReference, Kind: model.KindText, Indexed: true, Principal: model.None("the operator's incident reference, only rendered: nis2incident.go:76")},
			{Name: ColNIFindingID, Kind: model.KindText, Nullable: true, Principal: model.None("an optional link to a governed finding, only rendered: nis2incident.go:77")},
			{Name: ColNISignificant, Kind: model.KindBool, Indexed: true},
			{Name: ColNICrossBorder, Kind: model.KindBool},
			{Name: ColNICrime, Kind: model.KindBool},
			{Name: ColNICriteria, Kind: model.KindJSON, Nullable: true, Principal: pdeclCriteria},
			{Name: ColNIClassif, Kind: model.KindJSON, Principal: model.Nested(nis2ClassificationBody{}, model.ClassEvidence,
				model.Leaf("report_drafts{key}", model.None("a reporting phase name, only returned: nis2incident.go:93-94")),
				model.Leaf("report_drafts{}", model.None("an untyped report draft value, only returned: nis2incident.go:93-94")),
				model.Leaf("deadlines{key}", model.None("a reporting phase name, only returned: nis2incident.go:93-94")),
				model.Leaf("deadlines{}", model.None("an untyped deadline value, only returned: nis2incident.go:93-94")),
				model.Leaf("basis[]{key}", model.None("a basis citation field name, only returned: nis2incident.go:93-94")),
				model.Leaf("basis[]{}", model.None("a basis citation value, only returned: nis2incident.go:93-94")))},
			{Name: ColNIRationale, Kind: model.KindText, Nullable: true, Principal: model.None("the classifier's rationale prose, only rendered: nis2incident.go:83")},
			{Name: ColNINote, Kind: model.KindText, Nullable: true, Principal: model.None("a classifier caveat, only rendered: nis2incident.go:85")},
			{Name: ColNIPhase, Kind: model.KindText, Indexed: true, Principal: model.None("a reporting phase from a closed set: nis2incident.go:298, nis2seam.go:104-111")},
			{Name: ColNIDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColNIClassifiedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColNIClassifiedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
		Indexes: []model.IndexSpec{{
			Name:    "compliance_nis2_incident_uniq",
			Columns: []string{model.ColTenantID, ColNIReference},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// NIS 2 SLA countdown alert deduplication ledger. Mutable operational claim
	// table: each milestone is claimed once per (tenant, incident, milestone) before
	// external delivery so concurrent HA nodes never emit duplicate alerts, and a
	// failed delivery deletes its claim row so the next tick retries cleanly.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  Nis2SLAAlertKind,
		Table: Nis2SLAAlertTbl,
		Fields: []model.FieldSpec{
			{Name: ColNSIncidentID, Kind: model.KindUUID, Indexed: true, Principal: model.None("the NIS 2 incident row id, only used for SLA deduplication: nis2slapump.go:185, nis2slapump.go:392")},
			{Name: ColNSReference, Kind: model.KindText, Indexed: true, Principal: model.None("the operator's incident reference, only recorded in SLA alert rows: nis2slapump.go:256")},
			{Name: ColNSMilestone, Kind: model.KindText, Indexed: true, Principal: model.None("a NIS 2 SLA milestone label from a closed set: nis2slapump.go:186, nis2slapump.go:393")},
			{Name: ColNSFiredAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColNSDeliveryID, Kind: model.KindText, Nullable: true, Principal: model.None("an opaque notification delivery identifier, only recorded for auditability: nis2slapump.go:259, nis2slapump.go:315")},
		},
		Indexes: []model.IndexSpec{{
			Name:    "compliance_nis2_sla_alert_uniq",
			Columns: []string{model.ColTenantID, ColNSIncidentID, ColNSMilestone},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// EU AI Act Art. 26 Deployer & Annex IV technical-documentation bundles.
	// Mutable (deletable under hold rules); generate/export/delete self-audit
	// semantically. Anchored to the audit ledger head for tamper-evidence.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         EUAIActAnnexIVKind,
		Preservation: model.PreservationMaterial,
		Table:        EUAIActAnnexIVTbl,
		Fields: []model.FieldSpec{
			{Name: ColAIVSystemRef, Kind: model.KindText, Indexed: true, Principal: model.None("the AI system reference or tenant scope identifier, only rendered: euaiact.go:70")},
			{Name: ColAIVPayload, Kind: model.KindJSON, Principal: pdeclNoneStoredDoc},
			{Name: ColAIVDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColAIVScopeNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator scope prose, only rendered: euaiact.go:72")},
			{Name: ColAIVNote, Kind: model.KindText, Nullable: true, Principal: model.None("packager coverage caveat, only rendered: euaiact.go:73")},
			{Name: ColAIVCreatedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColAIVCreatedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
		Indexes: []model.IndexSpec{{
			Name:    "compliance_eu_ai_act_annex_iv_sys_idx",
			Columns: []string{model.ColTenantID, ColAIVSystemRef},
		}},
	}); err != nil {
		return err
	}

	// the US state AI law compliance-depth pack. MUTABLE (re-generate replaces the
	// active pack per tenant); NOT descriptor-Audited — generate/delete self-audit
	// semantically with rich meta. One active pack per tenant. The pack holds the
	// structured jurisdiction results anchored to the ledger head for tamper-evidence.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         UsStateLawPackKind,
		Preservation: model.PreservationMaterial,
		Table:        UsStateLawPackTbl,
		Fields: []model.FieldSpec{
			{Name: ColDPPackType, Kind: model.KindText, Indexed: true, Principal: model.None("a depth pack type written from a literal: depthhandlers.go:291, depthhandlers.go:570, depthhandlers.go:95")},
			{Name: ColDPRegulation, Kind: model.KindText, Principal: model.None("a JSON list of law or sector names, only rendered: depthhandlers.go:1486-1492, depthhandlers.go:1514-1519, depthhandlers.go:103")},
			{Name: ColDPSections, Kind: model.KindJSON, Principal: pdeclNoneStoredDoc},
			{Name: ColDPValidation, Kind: model.KindJSON, Nullable: true, Principal: pdeclDepthIssues},
			{Name: ColDPNote, Kind: model.KindText, Nullable: true, Principal: model.None("a packager coverage caveat, only rendered: depthhandlers.go:106")},
			{Name: ColDPDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColDPScopeNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator scope prose, only rendered: depthhandlers.go:108")},
			{Name: ColGeneratedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColGeneratedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
		Indexes: []model.IndexSpec{{
			// One active pack per tenant. Unique index leads with tenant_id;
			// re-generate Updates the row, never a second one.
			Name:    "compliance_us_law_pack_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the sector overlay compliance-depth pack. MUTABLE (re-generate replaces the
	// active pack per tenant); NOT descriptor-Audited — generate/delete self-audit
	// semantically with rich meta. One active pack per tenant. Same column structure as the
	// US state law pack; pack_type distinguishes them.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         SectorPackKind,
		Preservation: model.PreservationMaterial,
		Table:        SectorPackTbl,
		Fields: []model.FieldSpec{
			{Name: ColDPPackType, Kind: model.KindText, Indexed: true, Principal: model.None("a depth pack type written from a literal: depthhandlers.go:291, depthhandlers.go:570, depthhandlers.go:95")},
			{Name: ColDPRegulation, Kind: model.KindText, Principal: model.None("a JSON list of law or sector names, only rendered: depthhandlers.go:1486-1492, depthhandlers.go:1514-1519, depthhandlers.go:103")},
			{Name: ColDPSections, Kind: model.KindJSON, Principal: pdeclNoneStoredDoc},
			{Name: ColDPValidation, Kind: model.KindJSON, Nullable: true, Principal: pdeclDepthIssues},
			{Name: ColDPNote, Kind: model.KindText, Nullable: true, Principal: model.None("a packager coverage caveat, only rendered: depthhandlers.go:106")},
			{Name: ColDPDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColDPScopeNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator scope prose, only rendered: depthhandlers.go:108")},
			{Name: ColGeneratedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColGeneratedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
		Indexes: []model.IndexSpec{{
			// One active pack per tenant. Unique index leads with tenant_id;
			// re-generate Updates the row, never a second one.
			Name:    "compliance_sector_pack_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the CCM (Continuous Controls Monitoring) snapshot. APPEND-ONLY (a snapshot is
	// immutable once taken — a new assessment creates a new snapshot row, never edits an
	// existing one). Multiple snapshots allowed per tenant (historical series).
	if err := reg.Register(model.EntityDescriptor{
		Kind:       CcmSnapshotKind,
		Table:      CcmSnapshotTbl,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColCSSnapshotAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColCSFrameworks, Kind: model.KindJSON, Principal: model.Nested([]ccmFrameworkSnapshot{}, model.ClassEvidence,
				model.Leaf("[].FrameworkID", model.None("a framework id, read back only for drift comparison and returned: depthhandlers.go:1527-1530, depthhandlers.go:124")),
				model.Leaf("[].Name", model.None("a framework display name, only returned: depthhandlers.go:124")),
				model.Leaf("[].Controls[].ControlID", model.None("a control id, read back only for drift comparison and returned: depthhandlers.go:1527-1530, depthhandlers.go:124")),
				model.Leaf("[].Controls[].Title", model.None("a control title, only returned: depthhandlers.go:124")),
				model.Leaf("[].Controls[].Status", model.None("a control status from a closed set: depthseam.go:198, types.go:143-161")))},
			{Name: ColCSSummary, Kind: model.KindJSON, Principal: model.Nested(ccmSummary{}, model.ClassEvidence)},
			{Name: ColCSNote, Kind: model.KindText, Nullable: true, Principal: model.None("a packager coverage caveat, only rendered: depthhandlers.go:129")},
			{Name: ColGeneratedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColGeneratedAt, Kind: model.KindTimestamp, Indexed: true},
		},
	}); err != nil {
		return err
	}

	// the CCM drift finding. APPEND-ONLY (a drift finding is immutable — it records
	// the detected change between two snapshots). One row per control that changed.
	// snapshot_ref links to the current (newer) snapshot.
	if err := reg.Register(model.EntityDescriptor{
		Kind:       CcmDriftKind,
		Table:      CcmDriftTbl,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColCDSnapshotRef, Kind: model.KindUUID, Indexed: true, Principal: model.None("the compared snapshot's row id, only rendered: depthhandlers.go:1068-1069, depthhandlers.go:146")},
			{Name: ColCDFrameworkID, Kind: model.KindText, Indexed: true, Principal: model.None("a framework id from the drift detector, only rendered: depthseam.go:214, depthhandlers.go:147")},
			{Name: ColCDControlID, Kind: model.KindText, Indexed: true, Principal: model.None("a control id from the drift detector, only rendered: depthseam.go:215, depthhandlers.go:148")},
			{Name: ColCDTitle, Kind: model.KindText, Principal: model.None("a control title, only rendered: depthhandlers.go:149")},
			{Name: ColCDPrevStatus, Kind: model.KindText, Principal: model.None("a control status label, only rendered: depthhandlers.go:150")},
			{Name: ColCDCurrStatus, Kind: model.KindText, Principal: model.None("a control status label, only rendered: depthhandlers.go:151")},
			{Name: ColCDDirection, Kind: model.KindText, Indexed: true, Principal: model.None("a drift direction label: depthseam.go:219-221, depthhandlers.go:152")},
			{Name: ColCDDetail, Kind: model.KindText, Nullable: true, Principal: model.None("a capability-change description, only rendered: depthseam.go:222-223, depthhandlers.go:153")},
			{Name: ColCDDetectedAt, Kind: model.KindTimestamp, Indexed: true},
		},
	}); err != nil {
		return err
	}

	// the FedRAMP 20x Key Security Indicators document. MUTABLE (re-generate
	// replaces the active KSI doc per tenant); NOT descriptor-Audited — generate/delete
	// self-audit semantically with rich meta. One active KSI doc per tenant. The document
	// holds the machine-readable KSIs (OSCAL v1.1.3) and authorization package structure,
	// anchored to the ledger head for tamper-evidence.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         FedRAMPKSIKind,
		Preservation: model.PreservationMaterial,
		Table:        FedRAMPKSITbl,
		Fields: []model.FieldSpec{
			{Name: ColFKSystemName, Kind: model.KindText, Indexed: true, Principal: model.None("the system under authorization's display name, only rendered: depthhandlers.go:169")},
			{Name: ColFKImpactLevel, Kind: model.KindText, Indexed: true, Principal: model.None("an impact level label, only rendered: depthhandlers.go:170")},
			{Name: ColFKKSIs, Kind: model.KindJSON, Principal: pdeclNoneStoredDoc},
			{Name: ColFKOscalVer, Kind: model.KindText, Principal: model.None("an OSCAL version label, only rendered: depthhandlers.go:171")},
			{Name: ColFKAuthPkg, Kind: model.KindJSON, Nullable: true, Principal: pdeclNoneStoredDoc},
			{Name: ColFKValidation, Kind: model.KindJSON, Nullable: true, Principal: pdeclDepthIssues},
			{Name: ColFKNote, Kind: model.KindText, Nullable: true, Principal: model.None("a packager coverage caveat, only rendered: depthhandlers.go:174")},
			{Name: ColFKDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColFKScopeNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator scope prose, only rendered: depthhandlers.go:176")},
			{Name: ColGeneratedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColGeneratedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
		Indexes: []model.IndexSpec{{
			// One active KSI doc per tenant. Unique index leads with tenant_id;
			// re-generate Updates the row, never a second one.
			Name:    "compliance_fedramp_ksi_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// GDPR Article 30 Record of Processing Activities (RoPA) snapshots.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         GdprRopaKind,
		Preservation: model.PreservationMaterial,
		Table:        GdprRopaTbl,
		Fields: []model.FieldSpec{
			{Name: ColGDPRPayload, Kind: model.KindJSON, Principal: pdeclNoneStoredDoc},
			{Name: ColGDPRDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColGeneratedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColGeneratedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
	}); err != nil {
		return err
	}

	// GDPR Article 35 Data Protection Impact Assessment (DPIA) evidence dossiers.
	if err := reg.Register(model.EntityDescriptor{
		Kind:         GdprDpiaKind,
		Preservation: model.PreservationMaterial,
		Table:        GdprDpiaTbl,
		Fields: []model.FieldSpec{
			{Name: ColTitle, Kind: model.KindText, Indexed: true, Principal: model.None("an operator-supplied DPIA title, only rendered: gdpr.go:137")},
			{Name: ColSubjectRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: model.None("the system or processing scope reference under DPIA assessment, only rendered: gdpr.go:138")},
			{Name: ColGDPRPayload, Kind: model.KindJSON, Principal: pdeclNoneStoredDoc},
			{Name: ColGDPRDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColGeneratedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColGeneratedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
	}); err != nil {
		return err
	}

	// GDPR Articles 15 and 20 Data Subject Access & Portability (DSAR) exports.
	return reg.Register(model.EntityDescriptor{
		Kind:         GdprDsarKind,
		Preservation: model.PreservationMaterial,
		Table:        GdprDsarTbl,
		Fields: []model.FieldSpec{
			{Name: ColGDPRSubjectID, Kind: model.KindText, Indexed: true, Principal: model.Scan(model.ClassEvidence)},
			{Name: ColSubjectKind, Kind: model.KindText, Indexed: true, Principal: pdeclNoneErasureKind},
			{Name: ColGDPRRedactionSummary, Kind: model.KindJSON, Principal: pdeclNoneStoredDoc},
			{Name: ColGDPRPayload, Kind: model.KindJSON, Principal: pdeclNoneStoredDoc},
			{Name: ColGDPRDocSHA, Kind: model.KindText, Principal: pdeclNoneDigest},
			{Name: ColGDPRRequestedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColGeneratedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColLedgerSeq, Kind: model.KindInt},
			{Name: ColLedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneLedgerHash},
		},
	})
}

// The wire shapes the JSON columns are declared over: the fields and JSON names of the
// types modules/compliance stores there (types.go, risk.go, erasure.go, doraincident.go,
// aimspack.go, nis2incident.go, depthseam.go, regpackage.go). The module's own types stay
// with the module, which a Community build does not carry.

type capabilityEvidence struct {
	Key    string        `json:"key"`
	Class  string        `json:"class"`
	State  string        `json:"state"`
	Detail string        `json:"detail"`
	Count  int64         `json:"count,omitempty"`
	More   bool          `json:"more,omitempty"`
	Refs   []evidenceRef `json:"refs,omitempty"`
}

type evidenceRef struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

type riskSignals struct {
	RWEdges          int64            `json:"rw_edges"`
	TotalEdges       int64            `json:"total_edges"`
	Resources        int64            `json:"distinct_resources"`
	High             int64            `json:"high_severity_findings"`
	Scheduled        bool             `json:"scheduled"`
	Autonomous       bool             `json:"autonomous"`
	DeclaredAutonomy declaredAutonomy `json:"declared_autonomy"`
	Truncated        bool             `json:"truncated,omitempty"`
}

type declaredAutonomy struct {
	State      string `json:"state"`
	Scheduled  bool   `json:"scheduled"`
	Autonomous bool   `json:"autonomous"`
}

type retainedRecord struct {
	Records string `json:"records"`
	Basis   string `json:"basis"`
}

type incidentClassificationBody struct {
	Report    map[string]any      `json:"report,omitempty"`
	Deadlines map[string]any      `json:"deadlines,omitempty"`
	Basis     []map[string]string `json:"basis,omitempty"`
}

type aimsIssue struct {
	Severity string `json:"severity"`
	Field    string `json:"field"`
	Message  string `json:"message"`
}

type nis2ClassificationBody struct {
	ReportDrafts map[string]any      `json:"report_drafts,omitempty"`
	Deadlines    map[string]any      `json:"deadlines,omitempty"`
	Basis        []map[string]string `json:"basis,omitempty"`
}

type ccmFrameworkSnapshot struct {
	FrameworkID string
	Name        string
	Controls    []ccmControlState
	Summary     assessmentSummary
}

type ccmControlState struct {
	ControlID string
	Title     string
	Status    string
}

type assessmentSummary struct {
	Total     int `json:"total"`
	Satisfied int `json:"satisfied"`
	ByDesign  int `json:"by_design"`
	Partial   int `json:"partial"`
	Gap       int `json:"gap"`
	Unmapped  int `json:"unmapped"`
}

type ccmSummary struct {
	FrameworksMonitored int
	TotalControls       int
	Satisfied           int
	ByDesign            int
	Partial             int
	Gap                 int
	Unmapped            int
}

type depthIssue struct {
	Severity string `json:"severity"`
	Section  string `json:"section,omitempty"`
	Field    string `json:"field,omitempty"`
	Message  string `json:"message"`
}

type registerIssue struct {
	Severity string `json:"severity"`
	Template string `json:"template,omitempty"`
	Field    string `json:"field,omitempty"`
	Message  string `json:"message"`
}

// WireShapes returns the Go types the principal declarations sample, by the name of the
// type modules/compliance stores in that column. The module's tests hold each to the same
// shape as the module's type.
func WireShapes() map[string]reflect.Type {
	return map[string]reflect.Type{
		"CapabilityEvidence":         reflect.TypeOf(capabilityEvidence{}),
		"riskSignals":                reflect.TypeOf(riskSignals{}),
		"TargetOutcome":              reflect.TypeOf(TargetOutcome{}),
		"retainedRecord":             reflect.TypeOf(retainedRecord{}),
		"incidentClassificationBody": reflect.TypeOf(incidentClassificationBody{}),
		"AIMSIssue":                  reflect.TypeOf(aimsIssue{}),
		"nis2ClassificationBody":     reflect.TypeOf(nis2ClassificationBody{}),
		"CCMFrameworkSnapshot":       reflect.TypeOf(ccmFrameworkSnapshot{}),
		"CCMSummary":                 reflect.TypeOf(ccmSummary{}),
		"DepthIssue":                 reflect.TypeOf(depthIssue{}),
		"RegisterIssue":              reflect.TypeOf(registerIssue{}),
	}
}
