// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package finops holds the table declarations of the FinOps module (Olivares AI Business),
// which the Community export withholds, and its account-retirement step over
// them. Both builds register the same tables: the licensed build through the module, which
// delegates here, and a Community build through the module's registry placeholder.
package finops

import (
	"github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// pdeclLeaves classifies every listed leaf path of a Nested type with decl.
func pdeclLeaves(decl *model.ColumnDecl, paths ...string) []model.LeafDecl {
	out := make([]model.LeafDecl, 0, len(paths))
	for _, p := range paths {
		out = append(out, model.Leaf(p, decl))
	}
	return out
}

// What the columns of this module say about principals. A None reason cites the
// reader or validator lines that show its value names no account.
var (
	// pdeclSpendActor is who incurred a cost as its source reports it: an actor
	// ref, an account id or a developer email (sdk/model/observation.go:183-186).
	// It is spend history: the spend-limit and seat readers only sum and count it
	// (spendlimits.go:875, seats.go:253).
	pdeclSpendActor = model.Scan(model.ClassEvidence)
	// pdeclSpendPerson is the person an API token's spend also counts for, spend
	// history like the actor beside it: the engine writes it as user:<id>
	// (token_spend.go) and the period sums only match it.
	pdeclSpendPerson = model.Ref(model.EncodeUserRef, model.ClassEvidence)
	// pdeclAPIKeyRef is a key or service-account reference, matched against the
	// identity roster's external ids when a sample is ingested (ingest.go:538-549).
	pdeclAPIKeyRef = model.Scan(model.ClassEvidence)
	// pdeclIdentityRef is the external id of the roster identity a sample or an
	// outcome resolved to (ingest.go:555-558, value.go:226-227, value.go:269).
	pdeclIdentityRef = model.Ref(model.EncodeExternalID, model.ClassEvidence)
	// pdeclBudgetKeyEvidence is a recorded budget key or scope value. Under the
	// actor or identity dimension it names who a budget scoped
	// (budgets.go:212-213, budgets.go:226-227); the row is history of a crossing.
	pdeclBudgetKeyEvidence = model.Scan(model.ClassEvidence)
	// pdeclBudgetKeyRestrict is a live reservation's scope key: a budget key, or
	// the actor of a per-seat spend limit. Active rows only reduce the headroom
	// left under that key (reservation.go:1152-1167).
	pdeclBudgetKeyRestrict = model.Scan(model.ClassRestrict)
	// pdeclCostCenterOwner is the owner an operator typed for a cost center; it
	// is rendered only (costcenter.go:48).
	pdeclCostCenterOwner = model.Scan(model.ClassEvidence)
	// pdeclMappingKey is the dimension value a mapping rule matches. Under the
	// identity dimension it is a roster identity's external id
	// (costcenter.go:432-433, costcenter.go:459-462).
	pdeclMappingKey = model.Scan(model.ClassEvidence)
	// pdeclAdmissionKey is an admission's idempotency key. The engine's gates build
	// it from a prefix and a fresh id or a run reference
	// (cmd/olivares/budgetgate.go:84, cmd/olivares/sessiongov.go:307-318), but the
	// reserve route stores the key its caller chose (admission_api.go:64), checked
	// only for presence and length (admission.go:173-179). Readers only look a row
	// up by it (admission_row.go:161-163).
	pdeclAdmissionKey = model.Scan(model.ClassEvidence)

	pdeclNoneNaturalKey        = model.None("a SHA-256 of the row's natural key, used only to deduplicate: ingest.go:687-696, value.go:209-216")
	pdeclNoneCostLabel         = model.None("a provider, model, team, project, provenance, tier, window, region, gateway or cost-type label of a sample, grouped and filtered on only: ingest.go:645-676, analytics.go:30-62, analytics.go:73-75")
	pdeclNoneAgentRef          = model.None("an agent's external id or name, never an account: value.go:239-245, value.go:259-262")
	pdeclNoneSessionRef        = model.None("a session's external id, resolved only against sessions: value.go:229-231")
	pdeclNoneProviderWorkspace = model.None("the provider's own billing workspace, neither a core workspace nor an account: core/model/descriptor.go:143-146, sdk/model/observation.go:179-181")
	pdeclNoneIdentityLabel     = model.None("the kind and provider of the resolved roster identity, copied at ingest and rendered only: ingest.go:555-558")
	pdeclNoneCostRecordID      = model.None("the id of the core cost-ledger entry a sample mirrors: ingest.go:249, ingest.go:648")
	pdeclNoneCostCenterCode    = model.None("a cost-center accounting code, copied onto samples from an active cost center and filtered on: costcenter.go:495-498, statements.go:184")
	pdeclNoneSeat              = model.None("the provider and UTC day of a seat-count snapshot: seats.go:110, seats.go:216-227")
	pdeclNoneOutcomeLabel      = model.None("an outcome's subject kind, outcome id, verdict or source, rendered only: value.go:50-52, value.go:111, dto.go:312-324")
	pdeclNoneBudgetID          = model.None("the id of the budget policy an alert belongs to: budgets.go:542, alert_record_evidence.go:428-429")
	pdeclNoneAlertLabel        = model.None("a budget period, dimension or severity, compared with the digest-bound envelope and rendered: alert_record_evidence.go:985-988, dto.go:265-272")
	pdeclNoneAlertHash         = model.None("a SHA-256 of the alert evidence envelope, recomputed and compared: alert_record_evidence.go:409, alert_record_evidence.go:434-435")
	pdeclNoneAlertEnvelope     = model.None("a field of the digest-bound alert envelope, recomputed, checked and rendered only: alert_record_evidence.go:190-258, alert_record_evidence.go:407-451")
	pdeclNoneSpendAudit        = model.None("the audit action or spend-limit wire id the mutation records: spendlimits.go:293, spendlimits.go:320, spendlimits.go:370")
	pdeclNoneSpendLimitField   = model.None("a spend limit's wire id, type, timestamp, scope type, group id, amount, currency or period, built by spendLimitFromPolicy: spendlimits.go:220-238")
	pdeclNoneCostCenterText    = model.None("operator display text or tags of a cost center, rendered only: costcenter.go:42-56")
	pdeclNoneCostCenterStatus  = model.None("active or archived; attribution requires active: costcenter.go:84, costcenter.go:495")
	pdeclNoneCostCenterID      = model.None("the id of the cost center a mapping rule or statement points at: costcenter.go:475, costcenter.go:488, statements.go:70")
	pdeclNoneMappingDimension  = model.None("a closed mapping dimension: costcenter.go:116, costcenter.go:450")
	pdeclNoneRate              = model.None("a provider, model or note of the admin price sheet: ratecatalog.go:45-56, ratecatalog.go:309-310")
	pdeclNoneStatement         = model.None("a statement key, cost-center code or name, period or status, written by the generator and rendered: statements.go:67-85, statements.go:213-243")
	pdeclNoneStatementLine     = model.None("the statement id or the model, provider or agent reference a line aggregates: statements.go:87-97, statements.go:266-270")
	pdeclNoneReservation       = model.None("a policy id, policy kind, dimension, period, state or handle of a reservation, filtered on to sum held headroom: reservation.go:884-897, reservation.go:1154-1167")
	pdeclNoneAttemptRef        = model.None("an attempt reference of 32 lowercase hex characters: attempt_types.go:319-337, attempt_reconcile.go:1026-1033")
	pdeclNoneAdmissionHash     = model.None("an unkeyed SHA-256 of an admission request, compared only with a retry's: admission.go:186-211, admission_replay.go:77")
	pdeclNoneAdmissionHold     = model.None("a hold identity, or a JSON list of them, each a canonical UUID the module minted and decoded strictly: admission_hold.go:46, admission_hold.go:53-62, admission_hold.go:79-106")
	pdeclNoneAdmissionState    = model.None("a closed admission scope or row state, or the module clock's instant the row entered its state: admission.go:159-165, admission_row.go:18-30, admission_row.go:110-120")

	// pdeclSpendLimitState is a spend limit's wire object as the audit trail
	// recorded it. A user scope's user_id is "user:<id>" or "token:<id>"
	// (spendlimits.go:152-155, spendlimits.go:223-225).
	pdeclSpendLimitState = model.Nested(admission.SpendLimit{}, model.ClassEvidence, append(
		pdeclLeaves(pdeclNoneSpendLimitField, "type", "id", "created_at", "updated_at", "scope.type",
			"scope.rbac_group_id", "amount", "currency", "period"),
		model.Leaf("scope.user_id", model.Ref(model.EncodeUserRef, "")))...)
	// pdeclAlertEvidence is the budget-alert evidence envelope. Its policy key and
	// scope value are the budget's key, which names a principal under the actor
	// or identity dimension (alert_record_evidence.go:198-199,
	// alert_record_evidence.go:232-237).
	pdeclAlertEvidence = model.Nested(AlertEvidenceEnvelope{}, model.ClassEvidence, append(
		pdeclLeaves(pdeclNoneAlertEnvelope, "alert_id", "tenant_id", "budget_id",
			"policy.id", "policy.name", "policy.dimension", "policy.period", "policy.currency", "policy.action",
			"policy.limit_micro_usd", "policy.reserved_micro_usd", "policy.config_fault",
			"amount.class", "amount.value_micro_usd", "amount.currency", "amount.causes[]",
			"decision.result", "decision.threshold", "decision.target_micro_usd", "decision.target_numerator",
			"decision.target_denominator", "decision.causes[]",
			"context.window_start", "context.window_end", "context.window_bounds", "context.provenance_filter",
			"context.scope_column", "context.evaluated_at", "context.sample_occurred_at", "context.read_consistency",
			"legacy.value_kind", "legacy.note"),
		model.Leaf("policy.key", pdeclBudgetKeyEvidence),
		model.Leaf("context.scope_value", pdeclBudgetKeyEvidence),
		model.Leaf("context.scope_values[]", pdeclBudgetKeyEvidence),
		model.TypeLeaves(AlertEvidenceComponent{}, pdeclLeaves(pdeclNoneAlertEnvelope, "state", "value_micro_usd", "causes[]")...))...)
)

// finops.cost_sample columns — the denormalized, by-name FinOps read-model and
// the ingestion dedup guard.
const (
	ColSampleKey    = "sample_key"
	ColProviderRef  = "provider_ref"
	ColModelRef     = "model_ref"
	ColAgentRef     = "agent_ref"
	ColSessionRef   = "session_ref"
	ColTeam         = "team"
	ColProject      = "project"
	ColInputTokens  = "input_tokens"
	ColOutputTokens = "output_tokens"
	ColCostMicroUSD = "cost_micro_usd"
	ColOccurredAt   = "occurred_at"

	// Provenance discriminator: "estimated" (derived from list pricing) or
	// "billed" (provider cost API). Default aggregations exclude billed rows so the
	// two streams never double-count; reconciliation reads billed explicitly.
	ColProvenance = "provenance"
	// Attribution dimensions — the dimensions finance allocates on.
	ColWorkspaceRef  = "workspace_ref"
	ColAPIKeyRef     = "api_key_ref"
	ColActor         = "actor"
	ColServiceTier   = "service_tier"
	ColContextWindow = "context_window"
	ColInferenceGeo  = "inference_geo"
	ColGateway       = "gateway"
	ColCostType      = "cost_type"
	// Firm identity — the resolved roster Identity (core model.Identity, module
	// VI) the spend is attributed to, distinct from the free-text actor/workspace/
	// api_key refs. identity_ref is the roster Identity.ExternalID (a SPIFFE id, an
	// Anthropic svac_/apikey_, a Vault entity, …) — the FIRM key a per-identity dollar
	// budget scopes on; identity_kind/source carry its classification + provenance so a
	// panel can tell a SPIFFE workload from an Anthropic service account. Empty = the
	// sample did not resolve to a roster identity (honest, never fabricated).
	ColIdentityRef    = "identity_ref"
	ColIdentityKind   = "identity_kind"
	ColIdentitySource = "identity_source"
	// Cache breakdown — the dominant Claude cost lever, now measurable.
	ColCacheReadTokens       = "cache_read_tokens"
	ColCacheCreation1hTokens = "cache_creation_1h_tokens"
	ColCacheCreation5mTokens = "cache_creation_5m_tokens"
	// colCostRecordID links the read-model row to its canonical CostRecord ledger
	// entry, so a re-pulled bucket (whose value grew/re-settled) updates BOTH the
	// read-model and the ledger instead of inserting a duplicate (the dedup key
	// is the natural key, not a content hash, so a changed re-delivery is an upsert).
	ColCostRecordID = "cost_record_id"
	// colCostCenterRef is the resolved cost center code, denormalized at
	// ingestion time from the cost_center_mapping rules. Nullable: NULL = no mapping
	// matched (unmapped traffic — a useful finding in itself). Indexed: a per-CC
	// budget aggregates on cost_center_ref, and chargeback statements filter on it.
	ColCostCenterRef = "cost_center_ref"
	// ColPersonRef is the person whose API token spent it, "user:<id>", beside the
	// "token:<id>" in actor, so a token's spend counts for the token and for its
	// person. NULL on every other row: a person's own spend already names them in
	// actor. Nullable, so the reconciler adds it to a populated table in place; rows
	// stored before it existed name nobody. Indexed: a person's and a group's period
	// sums filter on it.
	ColPersonRef = "person_ref"
)

// finops.budget_reservation columns — the dynamic per-request reserve
// ledger. policy_ref is the governing Policy id (a budget OR a spend_limit — the
// mechanism is shared). period_start buckets the reservation to the policy's
// period. seq is the monotonic per-(policy, period) serialization key under the
// UNIQUE index. amount is the reserved estimate; actual is stamped at commit.
// state ∈ {active, committed, released, expired}; only active + unexpired rows
// count toward the ceiling, so expiry (expires_at) drops a reservation from the
// sum WITHOUT any decrement bookkeeping — there is no counter to double-count.
const (
	ColResvPolicyRef  = "policy_ref"
	ColResvPolicyKind = "policy_kind" // "budget" | "spend_limit" (observability)
	ColResvDimension  = "dimension"
	// colResvScopeKey is the per-scope discriminator so ONE policy can cap many
	// subjects independently: for a budget it is the budget's key (dimension value,
	// "" for global — one scope per policy); for a per-seat spend limit it is the
	// ACTOR, so an org/group cap reserves per-actor headroom rather than a single
	// shared pool. Stored as "" (never NULL) so it is a real component of the seq
	// UNIQUE index (NULLs would compare distinct and defeat the serialization).
	ColResvScopeKey    = "dim_key"
	ColResvPeriod      = "period"
	ColResvPeriodStart = "period_start"
	ColResvSeq         = "seq"
	ColResvAmount      = "amount_micro_usd"
	ColResvActual      = "actual_micro_usd"
	ColResvState       = "state"
	ColResvHandle      = "handle" // groups the rows of one Reserve* call
	ColResvExpiresAt   = "expires_at"
	ColResvSettledAt   = "settled_at" // when it left the active state
)

const (
	costSampleTable           = "finops_cost_sample"
	budgetAlertTable          = "finops_budget_alert"
	spendLimitAuditTable      = "finops_spend_limit_audit"
	seatCountTable            = "finops_seat_count"
	outcomeTable              = "finops_outcome"
	costCenterTable           = "finops_cost_center"
	costCenterMappingTable    = "finops_cost_center_mapping"
	modelRateTable            = "finops_model_rate"
	chargebackStatementTable  = "finops_chargeback_statement"
	statementLineTable        = "finops_statement_line"
	BudgetReservationTable    = "finops_budget_reservation"
	admissionIdempotencyTable = "finops_admission_idempotency"
)

// finops.chargeback_statement columns — periodic statement snapshots.
const (
	ColStmtKey            = "statement_key"
	ColStmtCostCenterID   = "cost_center_id"
	ColStmtCostCenterCode = "cost_center_code"
	ColStmtCostCenterName = "cost_center_name"
	ColStmtPeriod         = "stmt_period"
	ColStmtPeriodStart    = "period_start"
	ColStmtPeriodEnd      = "period_end"
	ColStmtTotalMicroUSD  = "total_micro_usd"
	ColStmtLineCount      = "line_count"
	ColStmtPriorTotal     = "prior_period_total_micro_usd"
	ColStmtDeltaPct       = "delta_pct"
	ColStmtStatus         = "stmt_status"
	ColStmtGeneratedAt    = "generated_at"
)

// finops.model_rate columns — admin-configured per-model token rates.
const (
	ColRateProvider              = "rate_provider"
	ColRateModel                 = "rate_model"
	ColRateInputMicroUSD         = "input_rate_micro_usd"
	ColRateOutputMicroUSD        = "output_rate_micro_usd"
	ColRateCacheReadMicroUSD     = "cache_read_rate_micro_usd"
	ColRateCacheCreationMicroUSD = "cache_creation_rate_micro_usd"
	ColRateEffectiveFrom         = "effective_from"
	ColRateEffectiveUntil        = "effective_until"
	ColRateNotes                 = "notes"
)

// finops.budget_alert columns — the alert history and per-period crossing dedup.
const (
	ColBudgetID     = "budget_id"
	ColPeriod       = "period"
	ColPeriodStart  = "period_start"
	ColThresholdPct = "threshold_pct"
	ColDimension    = "dimension"
	ColDimKey       = "dim_key"
	ColAlertSpend   = "spend_micro_usd"
	ColAlertLimit   = "limit_micro_usd"
	ColSeverity     = "severity"
	ColTriggeredAt  = "triggered_at"
	// A4.2 durable financial evidence of the crossing. Both are NULLABLE and have no
	// default: a historical row keeps NULL and is read as legacy_unversioned, never
	// back-filled into a certainty it never had.
	ColAlertEvidence     = "amount_evidence"
	ColAlertEvidenceHash = "evidence_hash"
)

// finops.statement_line columns — line items within a chargeback statement.
const (
	ColLineStatementID  = "statement_id"
	ColLineModelRef     = "line_model_ref"
	ColLineProviderRef  = "line_provider_ref"
	ColLineAgentRef     = "line_agent_ref"
	ColLineInputTokens  = "line_input_tokens"
	ColLineOutputTokens = "line_output_tokens"
	ColLineCostMicroUSD = "line_cost_micro_usd"
	ColLineSampleCount  = "line_sample_count"
)

// finops.outcome columns — the value-attribution read-model. subject_kind ∈
// {session, agent, identity}; verdict is the grader vocabulary (satisfied|failed|
// max_iterations_reached|interrupted|…). value_micro_usd is the OPERATOR-supplied
// business value (0 = not reported — never inferred). agent_ref/identity_ref/
// session_ref are the resolved join keys (stamped at ingest), so the cost↔outcome
// join is a column match, not a per-query re-resolution.
const (
	ColOutcomeKey         = "outcome_key" // unique dedup key
	ColOutcomeSubjectKind = "subject_kind"
	ColOutcomeSubjectRef  = "subject_ref"
	ColOutcomeRef         = "outcome_ref" // the outcome/task id (e.g. outc_…); optional
	ColOutcomeVerdict     = "verdict"
	ColOutcomeValue       = "value_micro_usd"
	ColOutcomeSource      = "source" // cma|operator|eval|…
)

// finops.admission_idempotency columns. One row per (tenant, key). The first eight
// are the row as an earlier build wrote it and keep their meaning; owed_handles is
// the one column this build adds.
const (
	ColAdmKey         = "idempotency_key"
	ColAdmPayloadHash = "payload_hash"
	ColAdmHandle      = "handle"
	ColAdmSpendHandle = "spend_handle"
	ColAdmScope       = "scope"
	ColAdmEstimate    = "estimate_micro_usd"
	ColAdmState       = "state"
	// colAdmStateAt is when the row entered the state it is in, by the MODULE's
	// clock: it bounds a replay and a claim, and the store's updated_at is the
	// store's own observation, never the injected application clock. Nullable: a row
	// written before the column existed has none, and is undated.
	ColAdmStateAt = "state_at"
	// colAdmOwedHandles lists the hold identities of superseded generations whose
	// money this row still owes back: NULL, or a JSON array of one to sixteen
	// distinct identities. Nullable, so the reconciler adds it to a populated table
	// in place and every existing row reads as owing nothing.
	ColAdmOwedHandles = "owed_handles"
)

// finops.spend_limit_audit columns. Before/after are canonical wire objects
// encoded as JSON so the audit view remains an exact mutation snapshot.
const (
	ColSpendAuditActor   = "admin_actor"
	ColSpendAuditAction  = "action"
	ColSpendAuditLimitID = "spend_limit_id"
	ColSpendAuditBefore  = "before_state"
	ColSpendAuditAfter   = "after_state"
)

// finops.cost_center columns — the accounting code entity.
const (
	ColCCCode        = "code"
	ColCCName        = "cc_name"
	ColCCDescription = "description"
	ColCCOwner       = "owner"
	ColCCStatus      = "status"
	ColCCMetadata    = "metadata"
)

// finops.cost_center_mapping columns — dimension-to-CC binding rules.
const (
	ColCCMappingCostCenterID = "cost_center_id"
	ColCCMappingDimension    = "source_dimension"
	ColCCMappingKey          = "source_key"
	ColCCMappingPriority     = "priority"
)

// The module's owned entities. Budgets reuse the core Policy entity (Kind="budget"
// — ARCHITECTURE.md names budget as a Policy kind), so the only things core does not
// model are the cost read-model (dedup + by-name analytics substrate) and the
// budget-alert history, registered here.
const (
	CostSampleKind  model.Kind = "finops.cost_sample"
	BudgetAlertKind model.Kind = "finops.budget_alert"
	// spendLimitAuditKind is the administrator mutation trail for apps-gateway
	// spend limits. The limit itself remains a core Policy (Kind="spend_limit").
	SpendLimitAuditKind model.Kind = "finops.spend_limit_audit"
	// SeatCountKind is the per-provider/day seat denominator for the
	// per-seat utilization view: assigned (and premium) seat counts an operator/
	// automation posts (the Enterprise Analytics summary carries them; the
	// connector cannot reach module HTTP — license boundary — so this ingest is
	// the sanctioned bridge).
	SeatCountKind model.Kind = "finops.seat_count"
	// OutcomeKind is the value-attribution substrate: a graded outcome of a
	// task/session/agent (a CMA outcome verdict, an operator-declared business
	// result, …), posted via the SAME operator/automation bridge as seats (the
	// producing connector cannot reach module HTTP, and the $-value of an outcome is
	// a business input the plane must never fabricate). Joined to the cost stream by
	// the resolved subject ref it yields cost-per-outcome and the cancellation-risk
	// signal (burn without successful outcomes).
	OutcomeKind model.Kind = "finops.outcome"
	// costCenterKind is the first-class cost center entity: an accounting
	// code used by finance to attribute AI spend to internal business units. Flat
	// list (no hierarchy). Each cost center has an admin-assigned code, name, owner
	// and status (active/archived).
	CostCenterKind model.Kind = "finops.cost_center"
	// costCenterMappingKind maps attribution dimensions (team, workspace,
	// project, agent, provider, identity) to cost centers. Resolution at ingestion
	// time stamps cost_center_ref on each cost_sample row — the same denormalized
	// pattern as team/project/workspace_ref.
	CostCenterMappingKind model.Kind = "finops.cost_center_mapping"
	// ModelRateKind is the admin-configured price sheet: per-model token
	// rates (input/output/cache-read/cache-creation) in micro-USD per 1M tokens.
	// Used by the model cost comparison (retrospective re-pricing + prospective
	// projection) and chargeback statement generation.
	ModelRateKind model.Kind = "finops.model_rate"
	// ChargebackStatementKind is the periodic chargeback snapshot: a
	// per-cost-center, per-period (monthly/weekly) statement with line items by
	// model/provider/agent — the artifact finance consumes for internal billing.
	ChargebackStatementKind model.Kind = "finops.chargeback_statement"
	// StatementLineKind is a line item within a chargeback statement:
	// one row per (model, provider, agent) combination with aggregated token
	// counts and cost.
	StatementLineKind model.Kind = "finops.statement_line"
	// budgetReservationKind is the DYNAMIC per-request reserve-ledger that
	// closes the TOCTOU race between the pre-flight check (CheckBudget /
	// CheckSpendLimit) and the moment the actual spend is recorded. A pre-flight
	// RESERVES its estimated cost against a policy's remaining headroom; the ceiling
	// is evaluated on spend + static ReservedMicroUSD + SUM(active, unexpired
	// reservations), so N concurrent requests under the limit can no longer all pass
	// and collectively exceed it. Distinct from the STATIC budgetSpec.ReservedMicroUSD
	// (a Priority-Tier capacity commitment): this is a short-lived, per-request row
	// committed/released as the actuation completes. Atomicity is cross-store (SQLite
	// single-writer + Postgres READ COMMITTED) via a monotonic per-(policy, period)
	// seq under a UNIQUE index — concurrent reservers collide on the seq and one
	// retries, so the reserve→check→insert is serialized WITHOUT a process lock.
	BudgetReservationKind model.Kind = "finops.budget_reservation"
	// admissionIdempotencyKind is the admission row: one per (tenant, idempotency
	// key). From the claim until the money of a request is settled, the row names the
	// hold identity every ledger row of that money carries. It is not a second money
	// ledger: the reservation rows remain the authority for headroom.
	AdmissionIdempotencyKind model.Kind = "finops.admission_idempotency"
)

// finops.seat_count columns — the seat denominators per provider/day.
// Premium seats = the Claude-Code-enabled tier on Claude Enterprise; 0 = not
// reported (never inferred from assigned).
const (
	ColSeatProvider   = "provider"
	ColSeatDay        = "day" // UTC day, YYYY-MM-DD
	ColAssignedSeats  = "assigned_seats"
	ColPremiumSeats   = "premium_seats"
	ColPendingInvites = "pending_invites"
)

// Register declares the FinOps module's owned entities: the module registers them through
// it, and so does its registry placeholder where a build withholds the module.
//
// The cost_sample table is deliberately NOT audited: cost ingestion is
// high-frequency automated ingestion (like inventory's catalog and the
// AccessEdge upsert), not a security-sensitive human mutation, and its reads are
// RBAC-gated at the API. The budget_alert table is likewise written only by the
// automated evaluator (no human actor in context), so it is not audited either;
// the durable, tamper-evident record of an alert is the FindingReport the module
// emits to the bus, which an output connector forwards to an external SIEM/WORM
// store (docs/SECURITY-HARDENING.md).
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  CostSampleKind,
		Table: costSampleTable,
		Fields: []model.FieldSpec{
			{Name: ColSampleKey, Kind: model.KindText, Principal: pdeclNoneNaturalKey},
			{Name: ColProviderRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneCostLabel},
			{Name: ColModelRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneCostLabel},
			{Name: ColAgentRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneAgentRef},
			{Name: ColSessionRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSessionRef},
			{Name: ColTeam, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneCostLabel},
			{Name: ColProject, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneCostLabel},
			{Name: ColInputTokens, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColOutputTokens, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColCostMicroUSD, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColOccurredAt, Kind: model.KindTimestamp, Indexed: true},
			// Additive dimensions. All nullable/zero-default so existing rows and
			// connectors that do not report a dimension stay valid.
			{Name: ColProvenance, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneCostLabel},
			{Name: ColWorkspaceRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneProviderWorkspace},
			{Name: ColAPIKeyRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclAPIKeyRef},
			{Name: ColActor, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclSpendActor},
			{Name: ColServiceTier, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneCostLabel},
			{Name: ColContextWindow, Kind: model.KindText, Nullable: true, Principal: pdeclNoneCostLabel},
			{Name: ColInferenceGeo, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneCostLabel},
			{Name: ColGateway, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneCostLabel},
			{Name: ColCostType, Kind: model.KindText, Nullable: true, Principal: pdeclNoneCostLabel},
			// Firm identity — resolved at ingest from agent.IdentityID, else
			// api_key/actor matched to a roster Identity.ExternalID. Indexed: a
			// per-identity budget aggregates on identity_ref.
			{Name: ColIdentityRef, Kind: model.KindText, Nullable: true, Indexed: true, Held: model.HeldFills, Principal: pdeclIdentityRef},
			{Name: ColIdentityKind, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: pdeclNoneIdentityLabel},
			{Name: ColIdentitySource, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: pdeclNoneIdentityLabel},
			{Name: ColCacheReadTokens, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColCacheCreation1hTokens, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColCacheCreation5mTokens, Kind: model.KindInt, Held: model.HeldGrows},
			{Name: ColCostRecordID, Kind: model.KindText, Nullable: true, Principal: pdeclNoneCostRecordID},
			// cost center resolved at ingestion from mapping rules.
			{Name: ColCostCenterRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneCostCenterCode},
			{Name: ColPersonRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclSpendPerson},
		},
		Indexes: []model.IndexSpec{{
			// One read-model row per NATURAL key (provider/model/dims/instant, NOT the
			// value): the ingestion dedup/upsert guard, so a re-pulled bucket replaces
			// its row instead of double-counting. Leads with tenant_id so it
			// never couples tenants.
			Name:    "finops_cost_sample_uniq",
			Columns: []string{model.ColTenantID, ColSampleKey},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  SeatCountKind,
		Table: seatCountTable,
		Fields: []model.FieldSpec{
			{Name: ColSeatProvider, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSeat},
			{Name: ColSeatDay, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSeat},
			{Name: ColAssignedSeats, Kind: model.KindInt},
			{Name: ColPremiumSeats, Kind: model.KindInt},
			{Name: ColPendingInvites, Kind: model.KindInt},
		},
		Indexes: []model.IndexSpec{{
			// One row per (provider, day): a re-posted day REPLACES its values
			// (the same upsert spirit as the cost natural key) — seat counts are
			// a state snapshot, never additive.
			Name:    "finops_seat_count_uniq",
			Columns: []string{model.ColTenantID, ColSeatProvider, ColSeatDay},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  OutcomeKind,
		Table: outcomeTable,
		Fields: []model.FieldSpec{
			{Name: ColOutcomeKey, Kind: model.KindText, Principal: pdeclNoneNaturalKey},
			{Name: ColOutcomeSubjectKind, Kind: model.KindText, Indexed: true, Principal: pdeclNoneOutcomeLabel},
			// The graded subject as posted: for the identity kind it is a roster
			// identity's reference (value.go:226-227). History of a result only.
			{Name: ColOutcomeSubjectRef, Kind: model.KindText, Indexed: true, Principal: model.Scan(model.ClassEvidence)},
			{Name: ColOutcomeRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneOutcomeLabel},
			{Name: ColOutcomeVerdict, Kind: model.KindText, Indexed: true, Principal: pdeclNoneOutcomeLabel},
			{Name: ColOutcomeValue, Kind: model.KindInt},
			{Name: ColOccurredAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColOutcomeSource, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneOutcomeLabel},
			// Resolved join keys (stamped at ingest) — all nullable: an outcome may
			// name a subject that does not resolve to an agent/identity (honest).
			{Name: ColAgentRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneAgentRef},
			{Name: ColIdentityRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclIdentityRef},
			{Name: ColSessionRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneSessionRef},
		},
		Indexes: []model.IndexSpec{{
			// One row per outcome natural key (source/subject/outcome_ref/instant): a
			// re-posted outcome REPLACES its row instead of double-counting, the same
			// upsert spirit as the cost natural key. Leads with tenant_id.
			Name:    "finops_outcome_uniq",
			Columns: []string{model.ColTenantID, ColOutcomeKey},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  BudgetAlertKind,
		Table: budgetAlertTable,
		Fields: []model.FieldSpec{
			{Name: ColBudgetID, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneBudgetID},
			{Name: ColPeriod, Kind: model.KindText, Principal: pdeclNoneAlertLabel},
			{Name: ColPeriodStart, Kind: model.KindTimestamp},
			{Name: ColThresholdPct, Kind: model.KindInt},
			{Name: ColDimension, Kind: model.KindText, Principal: pdeclNoneAlertLabel},
			{Name: ColDimKey, Kind: model.KindText, Nullable: true, Principal: pdeclBudgetKeyEvidence},
			{Name: ColAlertSpend, Kind: model.KindInt},
			{Name: ColAlertLimit, Kind: model.KindInt},
			{Name: ColSeverity, Kind: model.KindText, Principal: pdeclNoneAlertLabel},
			{Name: ColTriggeredAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColAlertEvidence, Kind: model.KindJSON, Nullable: true, Principal: pdeclAlertEvidence},
			{Name: ColAlertEvidenceHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAlertHash},
		},
		Indexes: []model.IndexSpec{{
			Name:    "finops_budget_alert_uniq",
			Columns: []string{model.ColTenantID, ColBudgetID, ColPeriodStart, ColThresholdPct},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  SpendLimitAuditKind,
		Table: spendLimitAuditTable,
		Fields: []model.FieldSpec{
			// The administrator who changed a limit, as the caller's actor ref
			// "user:<id>" or "token:<id>" (spendlimits.go:320, spendlimits.go:370).
			{Name: ColSpendAuditActor, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColSpendAuditAction, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSpendAudit},
			{Name: ColSpendAuditLimitID, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSpendAudit},
			{Name: ColSpendAuditBefore, Kind: model.KindJSON, Nullable: true, Principal: pdeclSpendLimitState},
			{Name: ColSpendAuditAfter, Kind: model.KindJSON, Nullable: true, Principal: pdeclSpendLimitState},
		},
	}); err != nil {
		return err
	}

	// cost center entity — the accounting code.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  CostCenterKind,
		Table: costCenterTable,
		Fields: []model.FieldSpec{
			{Name: ColCCCode, Kind: model.KindText, Principal: pdeclNoneCostCenterCode},
			{Name: ColCCName, Kind: model.KindText, Principal: pdeclNoneCostCenterText},
			{Name: ColCCDescription, Kind: model.KindText, Nullable: true, Principal: pdeclNoneCostCenterText},
			{Name: ColCCOwner, Kind: model.KindText, Nullable: true, Principal: pdeclCostCenterOwner},
			{Name: ColCCStatus, Kind: model.KindText, Indexed: true, Principal: pdeclNoneCostCenterStatus},
			{Name: ColCCMetadata, Kind: model.KindText, Nullable: true, Principal: pdeclNoneCostCenterText},
		},
		Indexes: []model.IndexSpec{{
			Name:    "finops_cost_center_code_uniq",
			Columns: []string{model.ColTenantID, ColCCCode},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// cost center mapping rules.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  CostCenterMappingKind,
		Table: costCenterMappingTable,
		Fields: []model.FieldSpec{
			{Name: ColCCMappingCostCenterID, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneCostCenterID},
			{Name: ColCCMappingDimension, Kind: model.KindText, Indexed: true, Principal: pdeclNoneMappingDimension},
			{Name: ColCCMappingKey, Kind: model.KindText, Principal: pdeclMappingKey},
			{Name: ColCCMappingPriority, Kind: model.KindInt},
		},
		Indexes: []model.IndexSpec{{
			Name:    "finops_cc_mapping_dim_key_uniq",
			Columns: []string{model.ColTenantID, ColCCMappingDimension, ColCCMappingKey},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// model rate catalog — admin-configured per-model token rates.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  ModelRateKind,
		Table: modelRateTable,
		Fields: []model.FieldSpec{
			{Name: ColRateProvider, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRate},
			{Name: ColRateModel, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRate},
			{Name: ColRateInputMicroUSD, Kind: model.KindInt},
			{Name: ColRateOutputMicroUSD, Kind: model.KindInt},
			{Name: ColRateCacheReadMicroUSD, Kind: model.KindInt},
			{Name: ColRateCacheCreationMicroUSD, Kind: model.KindInt},
			{Name: ColRateEffectiveFrom, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColRateEffectiveUntil, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColRateNotes, Kind: model.KindText, Nullable: true, Principal: pdeclNoneRate},
		},
		Indexes: []model.IndexSpec{{
			Name:    "finops_model_rate_uniq",
			Columns: []string{model.ColTenantID, ColRateProvider, ColRateModel, ColRateEffectiveFrom},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// chargeback statement — periodic per-CC snapshot.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  ChargebackStatementKind,
		Table: chargebackStatementTable,
		Fields: []model.FieldSpec{
			{Name: ColStmtKey, Kind: model.KindText, Principal: pdeclNoneStatement},
			{Name: ColStmtCostCenterID, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneCostCenterID},
			{Name: ColStmtCostCenterCode, Kind: model.KindText, Indexed: true, Principal: pdeclNoneStatement},
			{Name: ColStmtCostCenterName, Kind: model.KindText, Principal: pdeclNoneStatement},
			{Name: ColStmtPeriod, Kind: model.KindText, Principal: pdeclNoneStatement},
			{Name: ColStmtPeriodStart, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColStmtPeriodEnd, Kind: model.KindTimestamp},
			{Name: ColStmtTotalMicroUSD, Kind: model.KindInt},
			{Name: ColStmtLineCount, Kind: model.KindInt},
			{Name: ColStmtPriorTotal, Kind: model.KindInt},
			{Name: ColStmtDeltaPct, Kind: model.KindInt},
			{Name: ColStmtStatus, Kind: model.KindText, Indexed: true, Principal: pdeclNoneStatement},
			{Name: ColStmtGeneratedAt, Kind: model.KindTimestamp},
		},
		Indexes: []model.IndexSpec{{
			Name:    "finops_chargeback_stmt_uniq",
			Columns: []string{model.ColTenantID, ColStmtKey},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// statement line items.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  StatementLineKind,
		Table: statementLineTable,
		Fields: []model.FieldSpec{
			{Name: ColLineStatementID, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneStatementLine},
			{Name: ColLineModelRef, Kind: model.KindText, Principal: pdeclNoneStatementLine},
			{Name: ColLineProviderRef, Kind: model.KindText, Principal: pdeclNoneStatementLine},
			{Name: ColLineAgentRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneStatementLine},
			{Name: ColLineInputTokens, Kind: model.KindInt},
			{Name: ColLineOutputTokens, Kind: model.KindInt},
			{Name: ColLineCostMicroUSD, Kind: model.KindInt},
			{Name: ColLineSampleCount, Kind: model.KindInt},
		},
	}); err != nil {
		return err
	}

	// The attempt-lifecycle parent and the per-tenant activation frontier.
	// Registered BEFORE the reservation ledger below because the reservation's new
	// nullable linkage columns only mean something once the parent they point at
	// exists as a declared entity.
	if err := registerAttemptSchema(reg); err != nil {
		return err
	}

	// The admission row. A database without the table gets it whole
	// (applyModuleTables); one that has the earlier eight columns gets owed_handles
	// added in place (reconcileColumns). Additive and nullable only: no column is
	// altered or dropped, and no index is added to an existing table.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  AdmissionIdempotencyKind,
		Table: admissionIdempotencyTable,
		Fields: []model.FieldSpec{
			{Name: ColAdmKey, Kind: model.KindText, Indexed: true, Principal: pdeclAdmissionKey},
			{Name: ColAdmPayloadHash, Kind: model.KindText, Principal: pdeclNoneAdmissionHash},
			{Name: ColAdmHandle, Kind: model.KindText, Indexed: true, Principal: pdeclNoneAdmissionHold},
			{Name: ColAdmSpendHandle, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAdmissionHold},
			{Name: ColAdmScope, Kind: model.KindText, Principal: pdeclNoneAdmissionState},
			{Name: ColAdmEstimate, Kind: model.KindInt},
			{Name: ColAdmState, Kind: model.KindText, Indexed: true, Principal: pdeclNoneAdmissionState},
			{Name: ColAdmStateAt, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAdmissionState},
			// Text: the codec in admission_hold.go, not the store, decides what a
			// valid list is, and an undecodable one is kept byte for byte.
			{Name: ColAdmOwedHandles, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAdmissionHold},
		},
		Indexes: []model.IndexSpec{{
			Name:    "finops_admission_idempotency_key_uniq",
			Columns: []string{model.ColTenantID, ColAdmKey},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the dynamic reserve ledger (TOCTOU fix). A fresh table, added additively
	// — applyModuleTables creates it on both a fresh DB and an in-place upgrade (it is
	// a missing module table), so this is the "new migration" in descriptor form; no
	// existing descriptor is modified.
	return reg.Register(model.EntityDescriptor{
		Kind:  BudgetReservationKind,
		Table: BudgetReservationTable,
		Fields: []model.FieldSpec{
			{Name: ColResvPolicyRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneReservation},
			{Name: ColResvPolicyKind, Kind: model.KindText, Principal: pdeclNoneReservation},
			{Name: ColResvDimension, Kind: model.KindText, Nullable: true, Principal: pdeclNoneReservation},
			{Name: ColResvScopeKey, Kind: model.KindText, Principal: pdeclBudgetKeyRestrict},
			{Name: ColResvPeriod, Kind: model.KindText, Principal: pdeclNoneReservation},
			{Name: ColResvPeriodStart, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColResvSeq, Kind: model.KindInt},
			{Name: ColResvAmount, Kind: model.KindInt},
			{Name: ColResvActual, Kind: model.KindInt},
			{Name: ColResvState, Kind: model.KindText, Indexed: true, Principal: pdeclNoneReservation},
			{Name: ColResvHandle, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneReservation},
			{Name: ColResvExpiresAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColResvSettledAt, Kind: model.KindTimestamp, Nullable: true},
			// Attempt-lifecycle linkage. BOTH are nullable and BOTH stay NULL on every
			// row this module writes today: the engine's additive reconciliation adds
			// them to an existing populated table on an in-place upgrade, and a NULL
			// pair is exactly what the legacy read branch selects on.
			//
			// "Legacy" is the pair being NULL, not either column being empty: an empty
			// attempt_ref, an unknown lifecycle version or one column set without the
			// other is a MALFORMED row, and reading it as legacy would hand a v1
			// obligation to a branch that can expire it on a TTL.
			{Name: ColResvAttemptRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAttemptRef},
			{Name: ColResvLifecycleVersion, Kind: model.KindInt, Nullable: true},
		},
		Indexes: []model.IndexSpec{{
			// The serialization constraint: a monotonic seq per
			// (policy, period, scope_key). Two concurrent reservers on the same scope
			// compute the SAME next seq and both INSERT; the UNIQUE index lets exactly
			// one commit and maps the other to store.ErrConflict (mapWriteErr) — the
			// reserve loop retries and re-reads the now-committed reservation, so
			// read-check-insert is atomic without a process lock. scope_key keeps a
			// per-seat spend limit's actors on independent seq lines. Leads with
			// tenant_id.
			Name:    "finops_budget_reservation_seq_uniq",
			Columns: []string{model.ColTenantID, ColResvPolicyRef, ColResvPeriodStart, ColResvScopeKey, ColResvSeq},
			Unique:  true,
		}, {
			// One v1 child per (attempt, policy, scope, period). NULL attempt_ref
			// rows do not collide on either engine — SQLite and PostgreSQL both treat
			// NULLs as distinct in a unique index — so every legacy row stays outside
			// this constraint while a v1 group cannot acquire two children for one
			// target.
			Name:    "finops_reservation_attempt_target_uniq",
			Columns: []string{model.ColTenantID, ColResvAttemptRef, ColResvPolicyRef, ColResvScopeKey, ColResvPeriodStart},
			Unique:  true,
		}, {
			// The lookup a v1 hold read issues: a parent's complete child set.
			Name:    "finops_reservation_attempt_idx",
			Columns: []string{model.ColTenantID, ColResvAttemptRef},
		}},
	})
}
