// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package orchestration declares the tables of modules/orchestration and keeps what every
// edition does with them: an account's retirement over them and the autonomy an agent's
// stored schedules declare. It is a Community package: a build that withholds
// modules/orchestration registers the same tables, and runs the same retirement step,
// through its registry placeholder, so a binary swap between editions finds them and the
// removal of an account still accounts for what they store.
//
// The step configurations, the run step state and the schedule snapshot are declared over
// wire shapes with the fields and JSON names of the types modules/orchestration decodes the
// stored values into (schema_metadata.go). WireShapes lists them, and the module's tests hold
// the two to the same shape.
package orchestration

import (
	"encoding/json"
	"reflect"
	"sort"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and their physical tables (longest, orchestration_schedule,
// is 22 chars — within the 40-char module-table cap).
const (
	RelationKind  model.Kind = "orchestration.relation"
	RelationTable            = "orchestration_relation"
	ScheduleKind  model.Kind = "orchestration.schedule"
	ScheduleTable            = "orchestration_schedule"
	DecisionKind  model.Kind = "orchestration.decision"
	DecisionTable            = "orchestration_decision"
	// operation is the durable, SINGLE-USE identity of one governed effect (D-05/D-06, sdk/evidence.go contract). It is the mutable claim the append-
	// only decision ledger cannot be: an acting path reserves the operation (its
	// OperationID) and its evidence anchor + outbox in ONE transaction BEFORE the
	// effect leaves, so the gate's pure-read Status can never authorize a second
	// dispatch of the same approval, and a retry after a lost outcome replays the
	// recorded result instead of re-actuating. UNIQUE(tenant, operation_id) is the
	// idempotency identity; UNIQUE(tenant, approval_ref) makes the direct-fire
	// reservation atomic under concurrency (the loser's insert collides as
	// store.ErrConflict and re-reads).
	OperationKind  = model.Kind("orchestration.operation")
	OperationTable = "orchestration_operation"
	// outbox is the durable dispatch intent: the effect is emitted ONLY by
	// draining an outbox row whose reconstructed receipt AnchoredFor its binding.
	// A CAS ready→dispatch_started makes a duplicate drain a no-op; the SAME
	// OperationID propagates downstream for receiver-side dedup.
	OutboxKind  = model.Kind("orchestration.outbox")
	OutboxTable = "orchestration_outbox"
	// runTargetBinding freezes, immutably per run+step, the HMAC fingerprint of
	// the effect-bearing target a human approved (D-06). Execution recomputes it
	// against the CURRENT config and BLOCKS on any change — a re-pointed schedule/
	// route or a rotated secret voids the approval rather than acting on it.
	RunTargetBindingKind  = model.Kind("orchestration.run_target_binding")
	RunTargetBindingTable = "orchestration_run_target_binding"
)

// relation columns — one derived communication/delegation edge (the comm graph).
// MUTABLE: counts/timing accumulate via idempotent upsert. NO payload column.
const (
	ColSupervisorRef = "supervisor_ref" // origin: the session/agent that delegates or talks
	ColWorkerRef     = "worker_ref"     // target: the subagent/agent/mcp endpoint
	ColLinkKind      = "link_kind"      // "delegation" | "mcp_server" | "mcp_tool"
	ColToolRef       = "tool_ref"       // the tool/verb (e.g. "Task", an MCP tool); "" when none
	ColMode          = "mode"           // R/RW class carried by the underlying edge ("unknown" for delegation)
	ColSignalSource  = "signal_source"  // the observing signal (e.g. "otel", "mcp_annotation")
	ColConfidence    = "confidence"     // "attributed" | "approximate" — shown, never faked
	ColDelegationCnt = "delegation_count"
	ColFirstSeenAt   = "first_seen_at"
	ColLastSeenAt    = "last_seen_at"
)

// schedule columns — a governed desired-state declaration for a scheduled/
// autonomous agent. MUTABLE lifecycle. NO action-payload/credential/code column.
const (
	ColSchedName   = "name"         // logical schedule name (unique per tenant)
	ColSubjectKind = "subject_kind" // "agent" | "swarm"
	ColSubjectRef  = "subject_ref"  // the agent/swarm external ref this schedule governs
	ColTriggerKind = "trigger_kind" // "cron" | "event" | "manual"
	ColCadenceSpec = "cadence_spec" // OPAQUE cron expr OR event-type ref — never parsed-to-fire here
	ColExpectedIvl = "expected_interval_seconds"
	ColGraceFactor = "grace_factor"
	ColDesiredStat = "desired_status" // "active" | "paused" | "retired"
	ColOwnerActor  = "owner_actor"    // declaring principal — the accountable actor for autonomous fires
	ColOwnerActorK = "owner_actor_kind"
	ColLastFiredAt = "last_fired_at"
	ColMissedAt    = "missed_at" // sticky cadence-miss marker; set/cleared by the read-time cadence scan
	// Review MF1: the cadence RESERVATION, stamped BEFORE a fire leaves.
	// last_fired_at only advances after the dispatch settles, so on its own the
	// floor is a check-then-act: two approved fires read the same old stamp and
	// both dispatch inside the prohibited interval. This is committed under the
	// admission fence before the effect, so the second caller sees it. A fire
	// that then fails leaves the reservation standing — delaying the next
	// attempt by the floor is the safe direction.
	ColFireReservedAt = "fire_reserved_at"
	// the routine's own GOVERNANCE SCOPE, frozen at declaration. The
	// Routine policy scopes to tenant | workspace | user, so enforcing it
	// on a later patch/restore/fire requires the OWNER's axes, not the current
	// caller's: an admin (or a token) may act on a schedule they did not
	// declare, and resolving user/workspace policy from the live principal
	// would let them step outside the owner's policy. owner_actor above is an
	// audit string ("user:<id>"/"token:<id>"), not a scope key — these are.
	ColOwnerUserRef = "owner_user_ref" // declaring principal's user id ("" when none)
	ColWorkspaceRef = "workspace_ref"  // declaring principal's confined workspace ("" when unconfined)
)

// admission fence — the per-tenant serialization point for every change
// to the ACTIVE routine population. Counting active schedules inside Mutate is
// NOT sufficient on its own: PostgreSQL's default Read Committed lets two
// transactions both read N-1 and both insert, so the max_active_routines
// cap would be exceeded by concurrent creates (the same phantom the existing
// workflow-count and user-seat caps accept). Every admitting transaction first
// version-CASes this single row, so the loser conflicts, retries, and re-counts
// against the winner's committed row.
const (
	AdmissionFenceKind  = model.Kind("orchestration.admission_fence")
	AdmissionFenceTable = "orchestration_admission_fence"

	ColFenceKey = "fence_key" // constant per fence family; "routine" today
	// activation claim (review M1) — the SINGLE-USE identity of one
	// consumed activation approval. ApprovalGate.Status is a pure READ: it
	// reports "approved" for as long as the row says so, so without a claim the
	// same approval re-activates a routine an operator paused, forever. The
	// fire path already learned this and reserves a durable operation keyed on
	// UNIQUE(tenant, approval_ref); this is the same guard for the declaration
	// side, minus the evidence anchoring a non-actuating write does not need.
	ActivationClaimKind  = model.Kind("orchestration.activation_claim")
	ActivationClaimTable = "orchestration_activation_claim"

	ColAcApprovalRef = "approval_ref" // the spent approval (unique per tenant)
	ColAcScheduleRef = "schedule_ref" // what it activated (evidence)
	ColAcPlanHash    = "plan_hash"    // the shape it was bound to (evidence)
	// FenceKeyRoutine is the single routine-admission fence per tenant.
	// Deliberately COARSE: routine declarations are low-volume, and one lock
	// order is far easier to prove correct than per-scope fences.
	FenceKeyRoutine = "routine"
)

// decision columns — the APPEND-ONLY fire/miss governance-evidence ledger (the
// deploy_operation shape: docs/SECURITY-HARDENING.md/compliance consumes op_status).
const (
	ColDecSubjectKind = "subject_kind"
	ColDecSubjectRef  = "subject_ref"
	ColScheduleRef    = "schedule_ref"
	ColOp             = "op"           // "fire_request" | "fire" | "cadence_miss" | "disable"
	ColPlanHash       = "plan_hash"    // hash of the exact schedule+cadence the approval is bound to (anti-TOCTOU)
	ColApprovalRef    = "approval_ref" // governance approval id (when gated)
	ColGateStatus     = "gate_status"  // effective gate decision: approved/pending/rejected/expired/no_gate/not_required
	ColOpStatus       = "op_status"    // requested | blocked | dispatched | declared_not_fired | failed
	ColDispatchRef    = "dispatch_ref"
	ColActor          = "actor" // REAL principal — never the system actor
	ColActorKind      = "actor_kind"
	ColDetailHash     = "detail_hash"
	ColResult         = "result" // short, non-sensitive outcome summary
	ColOccurredAt     = "occurred_at"
)

// operation columns — the durable single-use identity of one governed effect
// (sdk/evidence.go). MUTABLE lifecycle: claimed → (outbox drained) →
// dispatched|declared|failed|unknown. Minimal data: refs and opaque digests
// only, never a payload/command/secret.
const (
	ColOpApprovalRef  = "approval_ref"           // the single-use approval this operation consumes (unique)
	ColOpOperationID  = "operation_id"           // the server-minted sdk.OperationID (unique idempotency identity)
	ColOpEffectDigest = "effect_digest"          // sdk.EffectDigest binding (retry vs FailureReplay guard)
	ColOpSurface      = "surface"                // the acting PEP surface (e.g. schedule-fire, workflow-step)
	ColOpAction       = "action"                 // the governed action (orchestration.schedule.fire, …)
	ColOpPlanHash     = "plan_hash"              // the approved plan hash the operation is bound to
	ColOpBindProfile  = "target_binding_profile" // versioned target-binding profile id
	ColOpTargetFp     = "target_fingerprint"     // the approved target fingerprint (opaque HMAC)
	ColOpEvidenceRef  = "evidence_ref"           // the ledger anchor of the claim (sdk EvidenceReceipt.EvidenceRef)
	ColOpState        = "state"                  // internal lifecycle (NOT an EvidenceFault): claimed|dispatched|declared|failed|unknown
	ColOpDispatchRef  = "dispatch_ref"           // the settled dispatcher ref
	ColOpOutcome      = "outcome"                // short, non-sensitive terminal summary
	ColOpScheduleRef  = "schedule_ref"           // the fired schedule (correlation, direct fire)
)

// outbox columns — the durable dispatch intent for one operation. MUTABLE:
// ready → dispatch_started (CAS) → dispatched|failed|unknown.
const (
	ColObOperationID  = "operation_id"        // the operation this outbox drains (unique)
	ColObEffectDigest = "effect_digest"       // the binding digest (receipt reconstruction)
	ColObTargetFp     = "target_fingerprint"  // the approved target fingerprint
	ColObState        = "state"               // ready|dispatch_started|dispatched|failed|unknown
	ColObStartedAt    = "dispatch_started_at" // when the CAS claimed the dispatch (crash window marker)
	ColObDispatchRef  = "dispatch_ref"        // the settled dispatcher ref
	ColObOutcome      = "outcome"             // short, non-sensitive terminal summary
)

// run_target_binding columns — the immutable approved-target fingerprint per
// run+step (D-06). NEVER an executable copy of a URL/command/header/secret —
// only an opaque HMAC and non-sensitive labels.
const (
	ColRtbRunRef      = "run_ref"
	ColRtbStepRef     = "step_ref"
	ColRtbProfile     = "binding_profile"    // versioned binding profile id
	ColRtbMacKeyID    = "mac_key_id"         // the target-binding HMAC key id (custody, rotation)
	ColRtbFingerprint = "target_fingerprint" // the approved opaque HMAC of the effect-bearing target
	ColRtbGeneration  = "config_generation"  // the dispatcher config generation the approval saw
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
// reader or writer lines that show its value names no account.
var (
	// pdeclActorEvidence is the caller who made a change or a decision, as its
	// actor ref "user:<id>" or "token:<id>", or the system actor of a detected
	// cadence miss (revisions.go:79, schedules.go:300, workflow.go:139).
	pdeclActorEvidence = model.Ref(model.EncodeUserRef, model.ClassEvidence)
	// pdeclObservedOrigin is the origin of an observed edge: a connector's natural
	// reference for an agent, a session or an identity
	// (sdk/model/observation.go:55-59, ingest.go:96-114). Graph history only.
	pdeclObservedOrigin = model.Scan(model.ClassEvidence)
	// pdeclScheduleOwnerActor and pdeclScheduleOwnerUser are a schedule's owner,
	// as its actor ref and as its bare account id. The writer fences what they
	// name and the retirement step reads them (fence.go, retirement.go).
	pdeclScheduleOwnerActor = model.Ref(model.EncodeUserRef, model.ClassObligation)
	pdeclScheduleOwnerUser  = model.Ref(model.EncodeUserID, model.ClassObligation)

	pdeclNoneActorKind      = model.None("the caller's actor kind, recorded beside its actor ref and rendered only: revisions.go:80, dto.go:284, workflow.go:321")
	pdeclNoneName           = model.None("a schedule or workflow name, rendered, searched and hashed into a plan only: dto.go:236, search.go:40, workflow.go:46-55")
	pdeclNoneScheduleEnum   = model.None("a closed subject kind, trigger kind or desired status the schedule validator checks: schedules.go:67-69, schedules.go:383")
	pdeclNoneSubjectRef     = model.None("the agent, swarm or workflow a schedule or decision governs; subject kinds are agent, swarm or workflow only: schedules.go:67, schedules.go:383, workflow_run.go:1680")
	pdeclNoneCadence        = model.None("a cron expression or event-type reference, hashed into the fire plan, checked against the cron allowlist and bound into the target: schedules.go:128-131, schedules.go:1090-1091, targetbind.go:94-95")
	pdeclNoneWorkspaceRef   = model.None("the declaring caller's confined core workspace id, a routine-policy scope key: routinepolicy.go:149-150, routinepolicy.go:550")
	pdeclNoneRevisionOf     = model.None("the id of the schedule or workflow a revision belongs to, compared before a restore: revisions.go:269, workflow.go:651")
	pdeclNoneRevisionOp     = model.None("create, update or restore: revisions.go:42-44, revisions.go:328")
	pdeclNoneObservedTarget = model.None("the observed worker, tool or MCP endpoint and the edge's kind, mode, signal and confidence labels: ingest.go:65-87, ingest.go:145-147, dto.go:51-65")
	pdeclNoneApprovalClaim  = model.None("a spent approval id, the schedule it activated or the plan hash it was bound to: routinepolicy.go:684-685")
	pdeclNoneFenceKey       = model.None("the constant fence family key: routinepolicy.go:492-499")
	pdeclNoneDecision       = model.None("an op, schedule id, plan hash, approval id, gate or op status, dispatch ref, detail digest or short result of the decision ledger, rendered only: schedules.go:158-172, dto.go:271-288")
	pdeclNoneOperation      = model.None("a ref, digest, label or state of the module's own governed-effect claim and outbox, compared for replay only: operation.go:189-196, operation.go:207-210, operation.go:276-282, operation.go:297-303")
	pdeclNoneTargetBinding  = model.None("the run, step, profile, key id, fingerprint or generation of an approved target binding: workflow_run.go:393-397")
	pdeclNoneRunState       = model.None("a workflow or work-item id, status, plan hash, approval id or pause reason of a run: workflow_run.go:834-836, workflow_run.go:1668-1670, workflow_run.go:1721")
	pdeclNoneRunCaller      = model.None("the initiator's actor kind, agent identity, session identity or runtime generation, replayed into the step actor beside its account id: workflow_run.go:837-842, workflow_work_run.go:18-28")
	pdeclNoneWorkflowText   = model.None("operator prose, bounded and rendered only: workflow.go:51, workflow.go:323")
	pdeclNoneSnapshotField  = model.None("a field of the schedule as it stood; restore re-validates and re-applies only its status, subject, cadence, interval and grace: revisions.go:274-292, dto.go:229-251")

	// pdeclScheduleSnapshot is a schedule revision's post-state snapshot. Its
	// owner_actor is the declaring caller's actor ref, which a restore never
	// re-applies (revisions.go:284-292).
	pdeclScheduleSnapshot = model.Nested(scheduleDTO{}, model.ClassEvidence, append(
		pdeclLeaves(pdeclNoneSnapshotField, "id", "name", "subject_kind", "subject_ref", "trigger_kind",
			"cadence_spec", "desired_status", "last_fired_at", "last_observed_at", "missed_at", "health", "created_at"),
		model.Leaf("owner_actor", model.Ref(model.EncodeUserRef, "")))...)
)

// Register declares the entities of modules/orchestration. The module's RegisterSchema, or
// its registry placeholder in a build that withholds it, calls it once. The engine creates
// the tables, injects the base columns and attaches the tenant/append-only guards
// (S02 §7 /); a module cannot opt out of isolation. Every UNIQUE index
// leads model.ColTenantID so it can neither couple tenants nor leak existence.
//
// Minimal data (docs/SECURITY-HARDENING.md): no column can hold a message payload, prompt, tool
// argument or secret. The decision ledger is APPEND-ONLY so the fire/miss evidence
// cannot be silently rewritten (docs/SECURITY-HARDENING.md). None is descriptor-Audited: the
// privileged mutations each append a SEMANTIC self-audit attributed to the real
// principal in their own transaction (helpers.go auditEvent); the high-frequency
// relation upserts are automated ingestion gated by RBAC at read time.
func Register(reg store.ExtensionRegistry) error {
	// the append-only schedule revision ledger (change history + restore).
	if err := reg.Register(schedRevisionDescriptor()); err != nil {
		return err
	}
	// the DAG-workflow entities (workflow + revision ledger + run state).
	if err := registerWorkflowSchema(reg); err != nil {
		return err
	}
	if err := reg.Register(model.EntityDescriptor{
		Kind:  RelationKind,
		Table: RelationTable,
		Fields: []model.FieldSpec{
			{Name: ColSupervisorRef, Kind: model.KindText, Indexed: true, Principal: pdeclObservedOrigin},
			{Name: ColWorkerRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneObservedTarget},
			{Name: ColLinkKind, Kind: model.KindText, Principal: pdeclNoneObservedTarget},
			// tool_ref is NOT nullable and defaults to "" so it is a stable part of
			// the unique key (a NULL would make every link distinct and break the
			// idempotent upsert dedup).
			{Name: ColToolRef, Kind: model.KindText, Principal: pdeclNoneObservedTarget},
			{Name: ColMode, Kind: model.KindText, Principal: pdeclNoneObservedTarget},
			{Name: ColSignalSource, Kind: model.KindText, Principal: pdeclNoneObservedTarget},
			{Name: ColConfidence, Kind: model.KindText, Principal: pdeclNoneObservedTarget},
			{Name: ColDelegationCnt, Kind: model.KindInt},
			{Name: ColFirstSeenAt, Kind: model.KindTimestamp},
			{Name: ColLastSeenAt, Kind: model.KindTimestamp, Indexed: true},
		},
		Indexes: []model.IndexSpec{{
			Name:    "orchestration_relation_uniq",
			Columns: []string{model.ColTenantID, ColSupervisorRef, ColWorkerRef, ColLinkKind, ColToolRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  ScheduleKind,
		Table: ScheduleTable,
		Fields: []model.FieldSpec{
			{Name: ColSchedName, Kind: model.KindText, Indexed: true, Principal: pdeclNoneName},
			{Name: ColSubjectKind, Kind: model.KindText, Principal: pdeclNoneScheduleEnum},
			{Name: ColSubjectRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSubjectRef},
			{Name: ColTriggerKind, Kind: model.KindText, Principal: pdeclNoneScheduleEnum},
			{Name: ColCadenceSpec, Kind: model.KindText, Nullable: true, Principal: pdeclNoneCadence},
			{Name: ColExpectedIvl, Kind: model.KindInt},
			{Name: ColGraceFactor, Kind: model.KindInt},
			{Name: ColDesiredStat, Kind: model.KindText, Indexed: true, Principal: pdeclNoneScheduleEnum},
			// The declaring caller, "user:<id>" or "token:<id>": the accountable
			// party of every autonomous fire, and the owner a routine policy is
			// resolved for when owner_user_ref is absent (routinepolicy.go:160-165).
			{Name: ColOwnerActor, Kind: model.KindText, Principal: pdeclScheduleOwnerActor},
			{Name: ColOwnerActorK, Kind: model.KindText, Principal: pdeclNoneActorKind},
			{Name: ColLastFiredAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColMissedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColFireReservedAt, Kind: model.KindTimestamp, Nullable: true},
			// Nullable so an existing deployment reconciles additively
			// (reconcileColumns refuses a new NON-null column). A pre row
			// has neither, so the enforcement path recovers the owner from
			// owner_actor ("user:<id>") and resolves an absent workspace to the
			// tenant's DEFAULT workspace — the engine's own rule for an entity
			// with an unset WorkspaceID. Without that recovery a single
			// user- or workspace-scoped policy would refuse every patch,
			// restore and fire of every routine that predates this session.
			//
			// owner_user_ref is the declaring caller's bare account id, the user
			// axis every later patch, restore and fire resolves the routine policy
			// for (routinepolicy.go:147-154).
			{Name: ColOwnerUserRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclScheduleOwnerUser},
			{Name: ColWorkspaceRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneWorkspaceRef},
		},
		Indexes: []model.IndexSpec{{
			Name:    "orchestration_schedule_uniq",
			Columns: []string{model.ColTenantID, ColSchedName},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// Review M1: the single-use activation-approval claim.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  ActivationClaimKind,
		Table: ActivationClaimTable,
		Fields: []model.FieldSpec{
			{Name: ColAcApprovalRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneApprovalClaim},
			{Name: ColAcScheduleRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneApprovalClaim},
			{Name: ColAcPlanHash, Kind: model.KindText, Principal: pdeclNoneApprovalClaim},
		},
		Indexes: []model.IndexSpec{{
			Name:    "orchestration_activation_claim_uniq",
			Columns: []string{model.ColTenantID, ColAcApprovalRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// the routine admission fence (one row per tenant).
	if err := reg.Register(model.EntityDescriptor{
		Kind:  AdmissionFenceKind,
		Table: AdmissionFenceTable,
		Fields: []model.FieldSpec{
			{Name: ColFenceKey, Kind: model.KindText, Indexed: true, Principal: pdeclNoneFenceKey},
		},
		Indexes: []model.IndexSpec{{
			Name:    "orchestration_admission_fence_uniq",
			Columns: []string{model.ColTenantID, ColFenceKey},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       DecisionKind,
		Table:      DecisionTable,
		AppendOnly: true, // immutable fire/miss governance evidence (docs/SECURITY-HARDENING.md)
		Fields: []model.FieldSpec{
			{Name: ColDecSubjectKind, Kind: model.KindText, Principal: pdeclNoneSubjectRef},
			{Name: ColDecSubjectRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSubjectRef},
			{Name: ColScheduleRef, Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: pdeclNoneDecision},
			{Name: ColOp, Kind: model.KindText, Indexed: true, Principal: pdeclNoneDecision},
			{Name: ColPlanHash, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneDecision},
			{Name: ColApprovalRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDecision},
			{Name: ColGateStatus, Kind: model.KindText, Principal: pdeclNoneDecision},
			{Name: ColOpStatus, Kind: model.KindText, Indexed: true, Principal: pdeclNoneDecision},
			{Name: ColDispatchRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDecision},
			{Name: ColActor, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColActorKind, Kind: model.KindText, Principal: pdeclNoneActorKind},
			{Name: ColDetailHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDecision},
			{Name: ColResult, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDecision},
			{Name: ColOccurredAt, Kind: model.KindTimestamp, Indexed: true},
		},
	}); err != nil {
		return err
	}

	// the durable operation identity. UNIQUE(tenant, operation_id) is the
	// idempotency identity; UNIQUE(tenant, approval_ref) makes a direct-fire
	// reservation atomic so two concurrent phase-2 fires cannot both win and a
	// re-POST of a spent approval finds the row instead of re-dispatching.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  OperationKind,
		Table: OperationTable,
		Fields: []model.FieldSpec{
			{Name: ColOpApprovalRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneOperation},
			{Name: ColOpOperationID, Kind: model.KindText, Indexed: true, Principal: pdeclNoneOperation},
			{Name: ColOpEffectDigest, Kind: model.KindText, Principal: pdeclNoneOperation},
			{Name: ColOpSurface, Kind: model.KindText, Principal: pdeclNoneOperation},
			{Name: ColOpAction, Kind: model.KindText, Principal: pdeclNoneOperation},
			{Name: ColOpPlanHash, Kind: model.KindText, Principal: pdeclNoneOperation},
			{Name: ColOpBindProfile, Kind: model.KindText, Principal: pdeclNoneOperation},
			{Name: ColOpTargetFp, Kind: model.KindText, Principal: pdeclNoneOperation},
			{Name: ColOpEvidenceRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneOperation},
			{Name: ColOpState, Kind: model.KindText, Indexed: true, Principal: pdeclNoneOperation},
			{Name: ColOpDispatchRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneOperation},
			{Name: ColOpOutcome, Kind: model.KindText, Nullable: true, Principal: pdeclNoneOperation},
			{Name: ColOpScheduleRef, Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: pdeclNoneOperation},
		},
		Indexes: []model.IndexSpec{
			{Name: "orchestration_operation_id_uniq", Columns: []string{model.ColTenantID, ColOpOperationID}, Unique: true},
			{Name: "orchestration_operation_appr_uniq", Columns: []string{model.ColTenantID, ColOpApprovalRef}, Unique: true},
		},
	}); err != nil {
		return err
	}

	// the durable dispatch intent. UNIQUE(tenant, operation_id) so an
	// operation has at most one outbox row; the CAS ready→dispatch_started makes
	// a duplicate drain a no-op.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  OutboxKind,
		Table: OutboxTable,
		Fields: []model.FieldSpec{
			{Name: ColObOperationID, Kind: model.KindText, Indexed: true, Principal: pdeclNoneOperation},
			{Name: ColObEffectDigest, Kind: model.KindText, Principal: pdeclNoneOperation},
			{Name: ColObTargetFp, Kind: model.KindText, Principal: pdeclNoneOperation},
			{Name: ColObState, Kind: model.KindText, Indexed: true, Principal: pdeclNoneOperation},
			{Name: ColObStartedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColObDispatchRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneOperation},
			{Name: ColObOutcome, Kind: model.KindText, Nullable: true, Principal: pdeclNoneOperation},
		},
		Indexes: []model.IndexSpec{{
			Name: "orchestration_outbox_op_uniq", Columns: []string{model.ColTenantID, ColObOperationID}, Unique: true,
		}},
	}); err != nil {
		return err
	}

	// D-06: the immutable approved-target binding per run+step.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  RunTargetBindingKind,
		Table: RunTargetBindingTable,
		Fields: []model.FieldSpec{
			{Name: ColRtbRunRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneTargetBinding},
			{Name: ColRtbStepRef, Kind: model.KindText, Principal: pdeclNoneTargetBinding},
			{Name: ColRtbProfile, Kind: model.KindText, Principal: pdeclNoneTargetBinding},
			{Name: ColRtbMacKeyID, Kind: model.KindText, Principal: pdeclNoneTargetBinding},
			{Name: ColRtbFingerprint, Kind: model.KindText, Principal: pdeclNoneTargetBinding},
			{Name: ColRtbGeneration, Kind: model.KindText, Principal: pdeclNoneTargetBinding},
		},
		Indexes: []model.IndexSpec{{
			Name: "orchestration_rtb_uniq", Columns: []string{model.ColTenantID, ColRtbRunRef, ColRtbStepRef}, Unique: true,
		}},
	}); err != nil {
		return err
	}

	return registerSessionScheduleSchema(reg)

	// FOLLOW-UP (D-05, deferred — see sessions/ report): the
	// (tenant, approval_ref) UNIQUE index on the EXISTING orchestration_workflow_run
	// table plus its duplicate-quarantine preflight migration. It is boot-brick-
	// risky on a populated table and NOT exercisable in the fresh in-memory
	// harness (no pre-existing duplicates), so it is documented for the upgrade/
	// enterprise migration harness rather than shipped unverified here. The
	// direct-fire single-use defect the RED tests exercise is already closed by
	// the orchestration_operation UNIQUE(tenant, approval_ref) claim above.
}

// workflow_schema.go declares the DAG-workflow entities: a governed,
// revisioned workflow declaration (its step graph rides as ONE bounded JSON
// document — the graph is edited and approved as a whole, never step-by-step),
// its append-only revision ledger (the schedule-revision pattern), and the
// run state row (per-step execution state as a JSON document; the IMMUTABLE
// evidence of every actuating step lives in the shared decision ledger, not
// here — state is mutable and compact, evidence is append-only).
//
// Minimal data (docs/SECURITY-HARDENING.md): a step config holds REFERENCES and bounded labels
// only — a schedule id, a route id, a wait duration, an approval reason. There
// is no step kind that carries a command line, an HTTP target, a payload or a
// secret; arbitrary side-effect steps are explicitly out of scope.
const (
	WorkflowKind  = model.Kind("orchestration.workflow")
	WorkflowTable = "orchestration_workflow"

	WfRevisionKind  = model.Kind("orchestration.workflow_revision")
	WfRevisionTable = "orchestration_workflow_revision"

	WfRunKind  = model.Kind("orchestration.workflow_run")
	WfRunTable = "orchestration_workflow_run"
)

// workflow columns — the governed DAG declaration. MUTABLE (name immutable
// after create: it is the tenant-unique identity, the schedule-name rule).
const (
	ColWfName    = "name"        // logical workflow name (unique per tenant)
	ColWfDesc    = "description" // operator prose, bounded
	ColWfEnabled = "enabled"     // disabled workflows accept no new run (running runs finish)
	ColWfSteps   = "steps"       // the FULL step graph as canonical JSON ([]stepDTO)
	ColWfOwnerA  = "owner_actor" // declaring principal — accountable for autonomous runs
	ColWfOwnerK  = "owner_actor_kind"
	// The user-facing config version is the engine's own optimistic-concurrency
	// counter (model.ColVersion): the workflow row is written ONLY by config
	// mutations, so the base column IS the config revision number — no shadow
	// column (the updated_at lesson: base columns are reserved).
)

// workflow_revision columns — the append-only config history (pattern:
// full post-state snapshot in the SAME transaction as the mutation).
const (
	ColWfRevSubject  = "subject_id" // the workflow this revision belongs to
	ColWfRevOp       = "op"         // create | update | restore
	ColWfRevSnapshot = "snapshot"   // workflowDetailDTO JSON
	ColWfRevActor    = "actor"
	ColWfRevActorK   = "actor_kind"
)

// workflow_run columns — one governed execution. The per-step state rides as a
// JSON document (bounded by the step cap); every actuating step ALSO appends an
// immutable row to the shared decision ledger.
const (
	ColWrWorkflow          = "workflow_ref"      // the workflow this run executes
	ColWrRootWork          = "root_work_item_id" // nullable until work-create materializes the root
	ColWrStatus            = "status"            // running | completed | failed
	ColWrPlanHash          = "plan_hash"         // the exact graph the approval was bound to (anti-TOCTOU)
	ColWrApproval          = "approval_ref"      // the phase-1 approval consumed to start the run
	ColWrPaused            = "paused_reason"     // "" | "kill_switch" — set/cleared by the runner, visible state
	ColWrSteps             = "steps"             // []runStepState JSON — per-step execution state
	ColWrActor             = "actor"             // the phase-2 initiator — the accountable principal for every step
	ColWrActorKind         = "actor_kind"
	ColWrActorAdmin        = "actor_work_admin"
	ColWrUserIdentity      = "actor_user_identity"
	ColWrAgentIdentity     = "actor_agent_identity"
	ColWrSessionIdentity   = "actor_session_identity"
	ColWrSessionRunRef     = "actor_session_run_ref"
	ColWrSessionFence      = "actor_session_fence"
	ColWrPurposeRestricted = "actor_purpose_restricted"
	ColWrCredentialBinding = "actor_credential_binding" // opaque core/auth handle; never projected
	ColWrStartedAt         = "started_at"
	ColWrFinished          = "finished_at"
)

// Run statuses (ColWrStatus).
const (
	RunStatusRunning   = "running"
	RunStatusCompleted = "completed"
	RunStatusFailed    = "failed"
)

// A run's initiator, as its actor ref and as its bare account id. The run
// creation fences what they name and the retirement step reads them (fence.go,
// retirement.go).
var (
	pdeclRunActor        = model.Ref(model.EncodeUserRef, model.ClassAuthority)
	pdeclRunUserIdentity = model.Ref(model.EncodeUserID, model.ClassAuthority)
)

// registerWorkflowSchema declares the three entities; called from
// RegisterSchema so the engine creates the tables with tenant isolation and the
// append-only guard on the revision ledger.
func registerWorkflowSchema(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  WorkflowKind,
		Table: WorkflowTable,
		Fields: []model.FieldSpec{
			{Name: ColWfName, Kind: model.KindText, Indexed: true, Principal: pdeclNoneName},
			{Name: ColWfDesc, Kind: model.KindText, Nullable: true, Principal: pdeclNoneWorkflowText},
			{Name: ColWfEnabled, Kind: model.KindBool, Indexed: true},
			{Name: ColWfSteps, Kind: model.KindJSON, Principal: workflowStepsDecl},
			// The declaring caller's actor ref (workflow.go:320); a run acts for its
			// own initiator, never for this owner.
			{Name: ColWfOwnerA, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColWfOwnerK, Kind: model.KindText, Principal: pdeclNoneActorKind},
		},
		Indexes: []model.IndexSpec{{
			Name:    "orchestration_workflow_uniq",
			Columns: []string{model.ColTenantID, ColWfName},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       WfRevisionKind,
		Table:      WfRevisionTable,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColWfRevSubject, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRevisionOf},
			{Name: ColWfRevOp, Kind: model.KindText, Principal: pdeclNoneRevisionOp},
			// A past workflow detail, steps included. History: it acts again only
			// through the restore, which re-validates the graph (workflow.go:655-678).
			{Name: ColWfRevSnapshot, Kind: model.KindText, Principal: model.Scan(model.ClassEvidence)},
			{Name: ColWfRevActor, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColWfRevActorK, Kind: model.KindText, Principal: pdeclNoneActorKind},
		},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:  WfRunKind,
		Table: WfRunTable,
		Fields: []model.FieldSpec{
			{Name: ColWrWorkflow, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneRunState},
			{Name: ColWrRootWork, Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: pdeclNoneRunState},
			{Name: ColWrStatus, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRunState},
			{Name: ColWrPlanHash, Kind: model.KindText, Principal: pdeclNoneRunState},
			{Name: ColWrApproval, Kind: model.KindText, Nullable: true, Principal: pdeclNoneRunState},
			{Name: ColWrPaused, Kind: model.KindText, Nullable: true, Principal: pdeclNoneRunState},
			{Name: ColWrSteps, Kind: model.KindJSON, Principal: runStepsDecl},
			// The initiator every step of the run acts for: its actor ref and its
			// account id are replayed into each step's actor (workflow_work_run.go:18-28).
			{Name: ColWrActor, Kind: model.KindText, Principal: pdeclRunActor},
			{Name: ColWrActorKind, Kind: model.KindText, Principal: pdeclNoneRunCaller},
			{Name: ColWrActorAdmin, Kind: model.KindBool, Nullable: true},
			{Name: ColWrUserIdentity, Kind: model.KindUUID, Nullable: true, Principal: pdeclRunUserIdentity},
			{Name: ColWrAgentIdentity, Kind: model.KindText, Nullable: true, Principal: pdeclNoneRunCaller},
			{Name: ColWrSessionIdentity, Kind: model.KindText, Nullable: true, Principal: pdeclNoneRunCaller},
			{Name: ColWrSessionRunRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneRunCaller},
			{Name: ColWrSessionFence, Kind: model.KindInt, Nullable: true},
			{Name: ColWrPurposeRestricted, Kind: model.KindBool, Nullable: true},
			// The opaque handle of the run's credential binding. Only core/auth
			// resolves it, and only for this run's own subject; it names no account.
			{Name: ColWrCredentialBinding, Kind: model.KindText, Nullable: true, Principal: model.None(
				"an opaque credential-binding handle, parsed as such: modules/orchestration/workflow_work_run.go:20")},
			{Name: ColWrStartedAt, Kind: model.KindTimestamp},
			{Name: ColWrFinished, Kind: model.KindTimestamp, Nullable: true},
		},
	})
}

const (
	stepScheduleFire = "schedule-fire" // dispatch an EXISTING governed schedule
	stepEventingEmit = "eventing-emit" // publish a workflow.signal event (fixed type)
	stepNotifyTest   = "notify-test"   // send the synthetic test through an alert route
	stepWait         = "wait"          // pause the run for a bounded duration
	stepApprovalGate = "approval-gate" // open a HITL approval and pause until resolved

	// K4 work steps are governed verbs over the sessions work kernel. Their
	// configs carry bounded data and exact references only; execution leaves
	// through composition-root ports and never through an arbitrary HTTP/exec
	// escape hatch.
	stepWorkCreate     = "work-create"
	stepWorkAssign     = "work-assign"
	stepWorkClaim      = "work-claim"
	stepSessionLaunch  = "session-launch"
	stepWorkMessage    = "work-message"
	stepWorkWaitAck    = "work-wait-ack"
	stepWorkHandoff    = "work-handoff"
	stepWorkTransition = "work-transition"
	stepWorkCancel     = "work-cancel"
	stepWorkReconcile  = "work-reconcile"

	// K5 remote-work steps expose the complete governed lifecycle. They are
	// deliberately separate so Plan/Test remain non-effecting review points and
	// Start/Cancel carry their own durable semantic idempotency receipts.
	stepRemotePlan    = "remote-plan"
	stepRemoteTest    = "remote-test"
	stepRemoteStart   = "remote-start"
	stepRemoteObserve = "remote-observe"
	stepRemoteCancel  = "remote-cancel"
)

var stepConfigs = stepKindTable{
	stepScheduleFire: model.Nested(scheduleFireConfig{}, model.ClassEvidence, model.Leaf("schedule_id", stepLeafID)),
	stepEventingEmit: model.Nested(eventingEmitConfig{}, model.ClassEvidence, model.Leaf("label", stepLeafText)),
	stepNotifyTest:   model.Nested(notifyTestConfig{}, model.ClassEvidence, model.Leaf("route_id", stepLeafID)),
	stepWait:         model.Nested(waitConfig{}, model.ClassEvidence),
	stepApprovalGate: model.Nested(approvalGateConfig{}, model.ClassEvidence, model.Leaf("reason", stepLeafText)),
	stepWorkCreate: model.Nested(workCreateConfig{}, model.ClassObligation, stepParticipantLeaves,
		model.Leaf("workspace_id", stepLeafID), model.Leaf("work_kind", stepLeafSlug),
		model.Leaf("title", stepLeafText), model.Leaf("brief_md", stepLeafText), model.Leaf("brief_ref", stepLeafText),
		model.Leaf("priority", stepLeafClosed), model.Leaf("criteria[].key", stepLeafSlug),
		model.Leaf("criteria[].statement", stepLeafText), model.Leaf("provenance.kind", stepLeafClosed),
		model.Leaf("provenance.ref", model.Scan(model.ClassEvidence)), model.Leaf("provenance.hash", stepLeafHash),
		model.Leaf("due_at", stepLeafTime)),
	stepWorkAssign: model.Nested(workAssignConfig{}, model.ClassObligation, stepParticipantLeaves,
		model.Leaf("work_item_id", stepLeafID), model.Leaf("work_item_step_ref", stepLeafSlug),
		model.Leaf("channel_id", stepLeafID), model.Leaf("context", stepLeafText), model.Leaf("context_ref", stepLeafText),
		model.Leaf("ack_deadline", stepLeafTime)),
	stepWorkClaim: model.Nested(workClaimConfig{}, model.ClassEvidence,
		model.Leaf("work_item_id", stepLeafID), model.Leaf("work_item_step_ref", stepLeafSlug),
		model.Leaf("sid", model.None("a runtime session id, bounded by validWorkText: workflow_graph.go:627"))),
	stepSessionLaunch: model.Nested(sessionLaunchConfig{}, model.ClassEvidence,
		model.Leaf("work_item_id", stepLeafID), model.Leaf("work_item_step_ref", stepLeafSlug),
		model.Leaf("fence_step_ref", stepLeafSlug), model.Leaf("runtime_profile_ref", stepLeafExternal),
		model.Leaf("workspace_ref", model.None("a registered sessions workspace ref, never an account: workflow_work_ports.go:152")),
		model.Leaf("isolation", model.None("a closed session isolation mode: openapi.go:320")),
		model.Leaf("attempt_kind", stepLeafSlug)),
	stepWorkMessage: model.Nested(workMessageConfig{}, model.ClassObligation, stepParticipantLeaves,
		model.Leaf("work_item_id", stepLeafID), model.Leaf("work_item_step_ref", stepLeafSlug),
		model.Leaf("channel_id", stepLeafID), model.Leaf("body", stepLeafText), model.Leaf("body_ref", stepLeafText),
		model.Leaf("ack_due_at", stepLeafTime), model.Leaf("urgency", stepLeafClosed)),
	stepWorkWaitAck: model.Nested(workWaitAckConfig{}, model.ClassEvidence,
		model.Leaf("target_kind", stepLeafClosed), model.Leaf("target_id", stepLeafID),
		model.Leaf("target_step_ref", stepLeafSlug), model.Leaf("deadline", stepLeafTime)),
	stepWorkHandoff: model.Nested(workHandoffConfig{}, model.ClassObligation, stepParticipantLeaves,
		model.Leaf("work_item_id", stepLeafID), model.Leaf("work_item_step_ref", stepLeafSlug),
		model.Leaf("channel_id", stepLeafID), model.Leaf("context", stepLeafText), model.Leaf("context_ref", stepLeafText),
		model.Leaf("ack_deadline", stepLeafTime)),
	stepWorkTransition: model.Nested(workTransitionConfig{}, model.ClassEvidence,
		model.Leaf("work_item_id", stepLeafID), model.Leaf("work_item_step_ref", stepLeafSlug),
		model.Leaf("target_state", stepLeafClosed), model.Leaf("evidence_ref", stepLeafText), model.Leaf("reason", stepLeafText)),
	stepWorkCancel: model.Nested(workCancelConfig{}, model.ClassEvidence,
		model.Leaf("work_item_id", stepLeafID), model.Leaf("work_item_step_ref", stepLeafSlug),
		model.Leaf("binding_id", stepLeafID), model.Leaf("reason", stepLeafText)),
	stepWorkReconcile: model.Nested(workReconcileConfig{}, model.ClassEvidence, model.Leaf("binding_id", stepLeafID)),
	stepRemotePlan: model.Nested(remotePlanConfig{}, model.ClassEvidence,
		model.Leaf("workspace_id", stepLeafID), model.Leaf("work_item_id", stepLeafID),
		model.Leaf("work_item_step_ref", stepLeafSlug), model.Leaf("binding_spec_id", stepLeafID),
		model.Leaf("protocol", stepLeafClosed), model.Leaf("protocol_version", stepLeafExternal),
		model.Leaf("authority", stepLeafExternal), model.Leaf("agent_ref", stepLeafExternal),
		model.Leaf("skill", stepLeafExternal), model.Leaf("scope", stepLeafExternal), model.Leaf("brief_hash", stepLeafHash)),
	stepRemoteTest:    model.Nested(remoteTestConfig{}, model.ClassEvidence, model.Leaf("plan_step_ref", stepLeafSlug)),
	stepRemoteStart:   model.Nested(remoteStartConfig{}, model.ClassEvidence, model.Leaf("plan_step_ref", stepLeafSlug)),
	stepRemoteObserve: model.Nested(remoteBindingConfig{}, model.ClassEvidence, model.Leaf("binding_id", stepLeafID), model.Leaf("binding_step_ref", stepLeafSlug)),
	stepRemoteCancel: model.Nested(remoteCancelConfig{}, model.ClassEvidence,
		model.Leaf("binding_id", stepLeafID), model.Leaf("binding_step_ref", stepLeafSlug),
		model.Leaf("work_item_id", stepLeafID), model.Leaf("work_item_step_ref", stepLeafSlug), model.Leaf("reason", stepLeafText)),
}

type stepKindTable map[string]*model.ColumnDecl

func (t stepKindTable) Kinds() []string {
	out := make([]string, 0, len(t))
	for kind := range t {
		out = append(out, kind)
	}
	sort.Strings(out)
	return out
}

func (t stepKindTable) Variant(kind string) (*model.ColumnDecl, bool) {
	decl, ok := t[kind]
	return decl, ok && decl != nil
}

var _ model.KindTable = stepKindTable{}

var (
	stepLeafID       = model.None("an id of a non-principal row, parsed by canonicalConfigID: workflow_graph.go:373")
	stepLeafSlug     = model.None("a step ref or slug, matched by stepRefPattern: workflow_graph.go:183")
	stepLeafText     = model.None("operator text, bounded by validWorkText and rendered only: workflow_graph.go:378")
	stepLeafClosed   = model.None("a closed value set checked by the step validator: workflow_graph.go:358-368,669,685,781")
	stepLeafTime     = model.None("a canonical timestamp, parsed by canonicalTimestamp: workflow_graph.go:417")
	stepLeafHash     = model.None("a content digest bounded and compared for integrity: workflow_graph.go:566,784")
	stepLeafExternal = model.None("a remote peer, skill or runtime profile, never an account: workflow_graph.go:781-784")
)

var stepParticipantLeaves = model.TypeLeaves(workParticipantConfig{},
	model.Leaf("kind", model.None("a closed participant kind: workflow_graph.go:358")),
	model.Leaf("ref", model.KindRef("kind", "")),
)

type scheduleFireConfig struct {
	ScheduleID string `json:"schedule_id"`
}

type eventingEmitConfig struct {
	Label string `json:"label"`
}

type notifyTestConfig struct {
	RouteID string `json:"route_id"`
}

type waitConfig struct {
	Seconds int64 `json:"seconds"`
}

type approvalGateConfig struct {
	Reason string `json:"reason,omitempty"`
}

type workParticipantConfig struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

type workCriterionConfig struct {
	Key       string `json:"key"`
	Ordinal   int64  `json:"ordinal"`
	Statement string `json:"statement"`
	Required  bool   `json:"required"`
}

type workProvenanceConfig struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	Hash string `json:"hash,omitempty"`
}

type workCreateConfig struct {
	WorkspaceID string                `json:"workspace_id"`
	WorkKind    string                `json:"work_kind"`
	Title       string                `json:"title"`
	BriefMD     string                `json:"brief_md,omitempty"`
	BriefRef    string                `json:"brief_ref,omitempty"`
	Priority    string                `json:"priority"`
	Owner       workParticipantConfig `json:"owner"`
	Criteria    []workCriterionConfig `json:"criteria"`
	Provenance  workProvenanceConfig  `json:"provenance"`
	DueAt       string                `json:"due_at,omitempty"`
}

type workAssignConfig struct {
	WorkItemID         string                `json:"work_item_id,omitempty"`
	WorkItemStepRef    string                `json:"work_item_step_ref,omitempty"`
	ExpectedOwnerEpoch int64                 `json:"expected_owner_epoch"`
	Target             workParticipantConfig `json:"target"`
	RequireAck         bool                  `json:"require_ack"`
	ChannelID          string                `json:"channel_id,omitempty"`
	Context            string                `json:"context,omitempty"`
	ContextRef         string                `json:"context_ref,omitempty"`
	AckDeadline        string                `json:"ack_deadline,omitempty"`
}

type workClaimConfig struct {
	WorkItemID      string `json:"work_item_id,omitempty"`
	WorkItemStepRef string `json:"work_item_step_ref,omitempty"`
	SID             string `json:"sid"`
	TTLSeconds      int64  `json:"ttl_seconds"`
}

type sessionLaunchConfig struct {
	WorkItemID        string `json:"work_item_id,omitempty"`
	WorkItemStepRef   string `json:"work_item_step_ref,omitempty"`
	OwnerEpoch        int64  `json:"owner_epoch,omitempty"`
	Fence             int64  `json:"fence,omitempty"`
	FenceStepRef      string `json:"fence_step_ref,omitempty"`
	RuntimeProfileRef string `json:"runtime_profile_ref"`
	WorkspaceRef      string `json:"workspace_ref,omitempty"`
	Isolation         string `json:"isolation,omitempty"`
	AttemptKind       string `json:"attempt_kind,omitempty"`
}

type workMessageConfig struct {
	WorkItemID      string                `json:"work_item_id,omitempty"`
	WorkItemStepRef string                `json:"work_item_step_ref,omitempty"`
	ChannelID       string                `json:"channel_id"`
	Recipient       workParticipantConfig `json:"recipient"`
	Body            string                `json:"body,omitempty"`
	BodyRef         string                `json:"body_ref,omitempty"`
	AckDueAt        string                `json:"ack_due_at,omitempty"`
	Urgency         string                `json:"urgency,omitempty"`
}

type workWaitAckConfig struct {
	TargetKind    string `json:"target_kind"`
	TargetID      string `json:"target_id,omitempty"`
	TargetStepRef string `json:"target_step_ref,omitempty"`
	Deadline      string `json:"deadline"`
	AfterEventSeq int64  `json:"after_event_seq,omitempty"`
}

type workHandoffConfig struct {
	WorkItemID      string                `json:"work_item_id,omitempty"`
	WorkItemStepRef string                `json:"work_item_step_ref,omitempty"`
	ChannelID       string                `json:"channel_id"`
	Target          workParticipantConfig `json:"target"`
	Context         string                `json:"context,omitempty"`
	ContextRef      string                `json:"context_ref,omitempty"`
	AckDeadline     string                `json:"ack_deadline"`
}

type workTransitionConfig struct {
	WorkItemID      string `json:"work_item_id,omitempty"`
	WorkItemStepRef string `json:"work_item_step_ref,omitempty"`
	TargetState     string `json:"target_state"`
	EvidenceRef     string `json:"evidence_ref,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

type workCancelConfig struct {
	WorkItemID      string `json:"work_item_id,omitempty"`
	WorkItemStepRef string `json:"work_item_step_ref,omitempty"`
	BindingID       string `json:"binding_id,omitempty"`
	Reason          string `json:"reason"`
}

type workReconcileConfig struct {
	BindingID string `json:"binding_id"`
}

type remotePlanConfig struct {
	WorkspaceID           string `json:"workspace_id"`
	WorkItemID            string `json:"work_item_id,omitempty"`
	WorkItemStepRef       string `json:"work_item_step_ref,omitempty"`
	BindingSpecID         string `json:"binding_spec_id"`
	BindingSpecGeneration int64  `json:"binding_spec_generation"`
	Protocol              string `json:"protocol"`
	ProtocolVersion       string `json:"protocol_version"`
	Authority             string `json:"authority"`
	AgentRef              string `json:"agent_ref"`
	Skill                 string `json:"skill"`
	Scope                 string `json:"scope"`
	OwnerEpoch            int64  `json:"owner_epoch"`
	LeaseFence            int64  `json:"lease_fence"`
	BriefHash             string `json:"brief_hash"`
	CriteriaRevision      int64  `json:"criteria_revision"`
}

type remoteTestConfig struct {
	PlanStepRef string `json:"plan_step_ref"`
}

type remoteStartConfig struct {
	PlanStepRef string `json:"plan_step_ref"`
}

type remoteBindingConfig struct {
	BindingID      string `json:"binding_id,omitempty"`
	BindingStepRef string `json:"binding_step_ref,omitempty"`
}

type remoteCancelConfig struct {
	BindingID       string `json:"binding_id,omitempty"`
	BindingStepRef  string `json:"binding_step_ref,omitempty"`
	WorkItemID      string `json:"work_item_id,omitempty"`
	WorkItemStepRef string `json:"work_item_step_ref,omitempty"`
	Reason          string `json:"reason"`
}

type stepDTO struct {
	Ref       string          `json:"ref"`
	Kind      string          `json:"kind"`
	Config    json.RawMessage `json:"config"`
	DependsOn []string        `json:"depends_on"`
}

var workflowStepsDecl = model.Nested([]stepDTO(nil), model.ClassObligation,
	model.Leaf("[].ref", stepLeafSlug),
	model.Leaf("[].kind", stepLeafKind),
	model.Leaf("[].config", model.Union("kind", stepConfigs)),
	model.Leaf("[].depends_on[]", stepLeafSlug),
)

var stepLeafKind = model.None("a step kind, refused unless stepConfigs has it: workflow_graph.go:878")

type countedColumn struct {
	name string
	decl *model.ColumnDecl
}

var (
	workflowCountedColumns = []countedColumn{{ColWfSteps, workflowStepsDecl}}
	runCountedColumns      = []countedColumn{
		{ColWrActor, pdeclRunActor}, {ColWrUserIdentity, pdeclRunUserIdentity}, {ColWrSteps, runStepsDecl},
	}
	scheduleCountedColumns = []countedColumn{{ColOwnerActor, pdeclScheduleOwnerActor}, {ColOwnerUserRef, pdeclScheduleOwnerUser}}
)

type scheduleDTO struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	SubjectKind   string `json:"subject_kind"`
	SubjectRef    string `json:"subject_ref"`
	TriggerKind   string `json:"trigger_kind"`
	CadenceSpec   string `json:"cadence_spec,omitempty"`
	ExpectedIvl   int64  `json:"expected_interval_seconds"`
	GraceFactor   int64  `json:"grace_factor"`
	DesiredStatus string `json:"desired_status"`
	OwnerActor    string `json:"owner_actor"`
	LastFiredAt   string `json:"last_fired_at,omitempty"`
	LastObserved  string `json:"last_observed_at,omitempty"`
	MissedAt      string `json:"missed_at,omitempty"`
	Health        string `json:"health"` // active | paused | retired | stalled
	CreatedAt     string `json:"created_at"`
}

const (
	SchedRevisionKind  = model.Kind("orchestration.schedule_revision")
	SchedRevisionTable = "orchestration_schedule_revision"

	ColRevSubject  = "subject_id" // the schedule this revision belongs to
	ColRevOp       = "op"         // create | update | restore
	ColRevSnapshot = "snapshot"   // scheduleDTO JSON
	ColRevActor    = "actor"
	ColRevActorK   = "actor_kind"
)

func schedRevisionDescriptor() model.EntityDescriptor {
	return model.EntityDescriptor{
		Kind:       SchedRevisionKind,
		Table:      SchedRevisionTable,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColRevSubject, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRevisionOf},
			{Name: ColRevOp, Kind: model.KindText, Principal: pdeclNoneRevisionOp},
			{Name: ColRevSnapshot, Kind: model.KindText, Principal: pdeclScheduleSnapshot},
			{Name: ColRevActor, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColRevActorK, Kind: model.KindText, Principal: pdeclNoneActorKind},
		},
	}
}

type runStepState struct {
	Ref       string          `json:"ref"`
	Kind      string          `json:"kind"`
	Config    json.RawMessage `json:"config"`
	DependsOn []string        `json:"depends_on"`
	Status    string          `json:"status"`
	// K4 work lineage is part of the durable step snapshot. It is populated
	// before actuation when the graph carries a literal WorkItem and completed
	// by the executor when work-create produces the root dynamically.
	WorkItemID      string `json:"work_item_id,omitempty"`
	CommandID       string `json:"command_id,omitempty"`
	EventSeq        int64  `json:"event_seq,omitempty"`
	OutputKind      string `json:"output_kind,omitempty"`
	OutputID        string `json:"output_id,omitempty"`
	OwnerEpoch      int64  `json:"owner_epoch,omitempty"`
	LeaseFence      int64  `json:"lease_fence,omitempty"`
	AttemptSemantic string `json:"attempt_semantic,omitempty"`
	// K5 remote-work lineage is the bounded durable projection needed to
	// reconcile after restart. It stores identities, hashes and verdicts only;
	// protocol payloads remain outside the workflow snapshot.
	RemoteOutcome               string `json:"remote_outcome,omitempty"`
	RemoteCode                  string `json:"remote_code,omitempty"`
	RemoteObservedAt            string `json:"remote_observed_at,omitempty"`
	RemotePlanHash              string `json:"remote_plan_hash,omitempty"`
	RemoteApprovalRef           string `json:"remote_approval_ref,omitempty"`
	RemoteBindingID             string `json:"remote_binding_id,omitempty"`
	RemoteBindingSpecID         string `json:"remote_binding_spec_id,omitempty"`
	RemoteBindingSpecGeneration int64  `json:"remote_binding_spec_generation,omitempty"`
	RemoteAttemptID             string `json:"remote_attempt_id,omitempty"`
	RemoteGeneration            int64  `json:"remote_generation,omitempty"`
	RemoteSyntheticSID          string `json:"remote_synthetic_sid,omitempty"`
	RemoteResultKind            string `json:"remote_result_kind,omitempty"`
	RemoteTaskID                string `json:"remote_task_id,omitempty"`
	RemoteContextID             string `json:"remote_context_id,omitempty"`
	RemoteMessageID             string `json:"remote_message_id,omitempty"`
	RemoteState                 string `json:"remote_state,omitempty"`
	RemoteRevision              string `json:"remote_revision,omitempty"`
	RemoteTerminal              bool   `json:"remote_terminal,omitempty"`
	RemoteWireHash              string `json:"remote_wire_hash,omitempty"`
	RemoteDetailHash            string `json:"remote_detail_hash,omitempty"`
	RemoteCommandID             string `json:"remote_command_id,omitempty"`
	RemoteEventID               string `json:"remote_event_id,omitempty"`
	RemoteEventSeq              int64  `json:"remote_event_seq,omitempty"`
	RemoteWorkState             string `json:"remote_work_state,omitempty"`
	// A work-wait-ack step persists its exact resume cursor and target. The
	// worker can therefore reconstruct the wait after restart without an
	// in-memory timer or subscription.
	WaitingTargetKind    string `json:"waiting_target_kind,omitempty"`
	WaitingTargetID      string `json:"waiting_target_id,omitempty"`
	WaitingAfterEventSeq int64  `json:"waiting_after_event_seq,omitempty"`
	WaitingDeadline      string `json:"waiting_deadline,omitempty"`
	Detail               string `json:"detail,omitempty"`
	ApprovalRef          string `json:"approval_ref,omitempty"`
	DispatchRef          string `json:"dispatch_ref,omitempty"`
	NotBefore            string `json:"not_before,omitempty"`
	At                   string `json:"at,omitempty"` // last transition instant
	// D-06: the APPROVED target binding frozen at run creation. Execution
	// recomputes the fingerprint against the CURRENT config and BLOCKS on any
	// change (a re-pointed schedule/route, a rotated secret). An acting step with
	// an empty BindProfile could not be bound (no HMAC key) and is BLOCKED — a
	// target that cannot be verified is never actuated. Opaque only: no URL/
	// command/header/secret is ever stored here.
	BindProfile    string `json:"bind_profile,omitempty"`
	ApprovedTarget string `json:"approved_target,omitempty"`
	MacKeyID       string `json:"mac_key_id,omitempty"`
	Generation     string `json:"generation,omitempty"`
	// RouteFp is the notify route's OWN opaque fingerprint (pre-HMAC) frozen at
	// approval, handed to the atomic notify seam so it can refuse a re-pointed
	// route from a SINGLE read that also delivers (hole c1). Empty for
	// non-notify steps.
	RouteFp string `json:"route_fp,omitempty"`
	// ReauthResume is, for a reauthentication_required step, the status it
	// resumes into once the run is reauthorized: pending for a refused claim,
	// waiting_ack for a refused acknowledgement poll.
	ReauthResume string `json:"reauth_resume,omitempty"`
}

var runStepsDecl = model.Nested([]runStepState(nil), model.ClassObligation,
	model.Leaf("[].ref", stepLeafSlug), model.Leaf("[].kind", stepLeafKind),
	model.Leaf("[].config", model.Union("kind", stepConfigs)), model.Leaf("[].depends_on[]", stepLeafSlug),
	model.Leaf("[].status", runLeafClosed), model.Leaf("[].work_item_id", runLeafLineage),
	model.Leaf("[].command_id", runLeafLineage), model.Leaf("[].output_kind", runLeafClosed),
	model.Leaf("[].output_id", runLeafLineage), model.Leaf("[].attempt_semantic", runLeafClosed),
	model.Leaf("[].remote_outcome", runLeafRemote), model.Leaf("[].remote_code", runLeafRemote),
	model.Leaf("[].remote_observed_at", runLeafRemote), model.Leaf("[].remote_plan_hash", runLeafRemote),
	model.Leaf("[].remote_approval_ref", runLeafRemote), model.Leaf("[].remote_binding_id", runLeafRemote),
	model.Leaf("[].remote_binding_spec_id", runLeafRemote), model.Leaf("[].remote_attempt_id", runLeafRemote),
	model.Leaf("[].remote_synthetic_sid", runLeafRemote), model.Leaf("[].remote_result_kind", runLeafRemote),
	model.Leaf("[].remote_task_id", runLeafRemote), model.Leaf("[].remote_context_id", runLeafRemote),
	model.Leaf("[].remote_message_id", runLeafRemote), model.Leaf("[].remote_state", runLeafRemote),
	model.Leaf("[].remote_revision", runLeafRemote), model.Leaf("[].remote_wire_hash", runLeafRemote),
	model.Leaf("[].remote_detail_hash", runLeafRemote), model.Leaf("[].remote_command_id", runLeafRemote),
	model.Leaf("[].remote_event_id", runLeafRemote), model.Leaf("[].remote_work_state", runLeafRemote),
	model.Leaf("[].waiting_target_kind", stepLeafClosed), model.Leaf("[].waiting_target_id", stepLeafID),
	model.Leaf("[].waiting_deadline", stepLeafTime), model.Leaf("[].detail", runLeafDetail),
	model.Leaf("[].approval_ref", runLeafLineage), model.Leaf("[].dispatch_ref", runLeafLineage),
	model.Leaf("[].not_before", runLeafLineage), model.Leaf("[].at", runLeafLineage),
	model.Leaf("[].bind_profile", runLeafBinding), model.Leaf("[].approved_target", runLeafBinding),
	model.Leaf("[].mac_key_id", runLeafBinding), model.Leaf("[].generation", runLeafBinding),
	model.Leaf("[].route_fp", runLeafBinding), model.Leaf("[].reauth_resume", runLeafClosed),
)

const listCap = 1000

var (
	runLeafClosed  = model.None("a closed status, output or attempt value set by the executor: workflow_run.go:65,754")
	runLeafLineage = model.None("an id, timestamp or ref of the run's own work, recorded by the executor: workflow_run.go:1508-1512,1556-1567")
	runLeafRemote  = model.None("the remote protocol's bounded projection, ids, hashes and verdicts only: workflow_run.go:1515-1537")
	runLeafDetail  = model.None("an operator-facing status line, clamped and rendered only: workflow_run.go:1558")
	runLeafBinding = model.None("an opaque target-binding fingerprint and key id: workflow_run.go:782-783")
)

func eq(col string, value any) model.Filter {
	return model.Filter{Column: col, Op: model.OpEq, Value: value}
}

// WireShapes returns the Go types the principal declarations sample, by what they
// declare: "steps" (a workflow's step graph), "run_steps" (a run's step state),
// "schedule" (a schedule revision's snapshot), "participant" (a work participant) and
// "step:<kind>" for the configuration of each step kind. modules/orchestration decodes
// the stored values into its own types of the same shape, and its tests compare the two.
func WireShapes() map[string]reflect.Type {
	out := map[string]reflect.Type{
		"steps":       reflect.TypeOf(stepDTO{}),
		"run_steps":   reflect.TypeOf(runStepState{}),
		"schedule":    reflect.TypeOf(scheduleDTO{}),
		"participant": reflect.TypeOf(workParticipantConfig{}),
	}
	for kind, decl := range stepConfigs {
		out["step:"+kind] = decl.Type
	}
	return out
}

// Session MCP schedule entity and columns (G5): per-user session timers and recurring
// schedules bound to the launcher's exact credential ceiling and confined workspace.
const (
	SessionScheduleKind  = model.Kind("orchestration.session_sched")
	SessionScheduleTable = "orchestration_session_sched"

	ColSsWorkspaceID  = "workspace_id"
	ColSsFolderRef    = "folder_ref"
	ColSsOwnerUserID  = "owner_user_id"
	ColSsOwnerActor   = "owner_actor"
	ColSsOwnerActorK  = "owner_actor_kind"
	ColSsSessionRun   = "session_run"
	ColSsBindCurrent  = "bind_to_current"
	ColSsFreshSession = "fresh_session"
	ColSsTitle        = "title"
	ColSsPrompt       = "prompt_text"
	ColSsScheduleType = "schedule_type"
	ColSsEveryMs      = "every_ms"
	ColSsTimeOfDay    = "time_of_day"
	ColSsWeekdays     = "weekdays"
	ColSsRunAt        = "run_at"
	ColSsEnabled      = "enabled"
	ColSsPauseReason  = "pause_reason"
	ColSsNextRunAt    = "next_run_at"
	ColSsLastRunAt    = "last_run_at"
	ColSsLastRunRef   = "last_run_ref"
	ColSsRunCount     = "run_count"
	ColSsCredID       = "cred_id"
	ColSsCredKind     = "cred_kind"
	ColSsCredVersion  = "cred_version"
	ColSsCredSeal     = "cred_seal"
	ColSsClientReqID  = "client_request_id"
)

var (
	pdeclSsWorkspace = model.None("the confined core workspace id of the session schedule's authorization lineage: cmd/olivares/sessionmcp_schedules.go:1")
	pdeclSsFolder    = model.None("the session's registered folder ref used to pin fresh scheduled launches: cmd/olivares/sessionmcp_schedules.go:1")
	pdeclSsRunRef    = model.None("an opaque session run reference bound to or produced by the schedule: cmd/olivares/sessionmcp_schedules.go:1")
	pdeclSsTitle     = model.None("bounded schedule title label rendered to the owning user: cmd/olivares/sessionmcp_schedules.go:1")
	pdeclSsPrompt    = model.None("bounded scheduled turn instruction sent to the session tool as written, never resolved to an account: cmd/olivares/sessionmcp_schedules.go:1")
	pdeclSsCadence   = model.None("validated schedule type (once, interval, fixed_time), UTC HH:MM time_of_day, weekday digits, or pause reason enum: cmd/olivares/sessionmcp_schedules.go:1")
	pdeclSsCred      = model.None("server-owned QueuedCredential id, kind, and SHA-256 verifier seal revalidated via RevalidateQueuedCredential: core/auth/queued_credential.go:40")
	pdeclSsClientReq = model.None("caller-supplied idempotency key compared for equality only: cmd/olivares/sessionmcp_schedules.go:1")
	pdeclSsOwnerUser = model.Ref(model.EncodeUserID, model.ClassEvidence)
)

func registerSessionScheduleSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  SessionScheduleKind,
		Table: SessionScheduleTable,
		Fields: []model.FieldSpec{
			{Name: ColSsWorkspaceID, Kind: model.KindText, Indexed: true, Principal: pdeclSsWorkspace},
			{Name: ColSsFolderRef, Kind: model.KindText, Principal: pdeclSsFolder},
			{Name: ColSsOwnerUserID, Kind: model.KindText, Indexed: true, Principal: pdeclSsOwnerUser},
			{Name: ColSsOwnerActor, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColSsOwnerActorK, Kind: model.KindText, Principal: pdeclNoneActorKind},
			{Name: ColSsSessionRun, Kind: model.KindText, Indexed: true, Principal: pdeclSsRunRef},
			{Name: ColSsBindCurrent, Kind: model.KindBool},
			{Name: ColSsFreshSession, Kind: model.KindBool},
			{Name: ColSsTitle, Kind: model.KindText, Principal: pdeclSsTitle},
			{Name: ColSsPrompt, Kind: model.KindText, Principal: pdeclSsPrompt},
			{Name: ColSsScheduleType, Kind: model.KindText, Principal: pdeclSsCadence},
			{Name: ColSsEveryMs, Kind: model.KindInt},
			{Name: ColSsTimeOfDay, Kind: model.KindText, Nullable: true, Principal: pdeclSsCadence},
			{Name: ColSsWeekdays, Kind: model.KindText, Nullable: true, Principal: pdeclSsCadence},
			{Name: ColSsRunAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColSsEnabled, Kind: model.KindBool, Indexed: true},
			{Name: ColSsPauseReason, Kind: model.KindText, Nullable: true, Principal: pdeclSsCadence},
			{Name: ColSsNextRunAt, Kind: model.KindTimestamp, Nullable: true, Indexed: true},
			{Name: ColSsLastRunAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColSsLastRunRef, Kind: model.KindText, Nullable: true, Principal: pdeclSsRunRef},
			{Name: ColSsRunCount, Kind: model.KindInt},
			{Name: ColSsCredID, Kind: model.KindText, Principal: pdeclSsCred},
			{Name: ColSsCredKind, Kind: model.KindText, Principal: pdeclSsCred},
			{Name: ColSsCredVersion, Kind: model.KindInt},
			{Name: ColSsCredSeal, Kind: model.KindText, Principal: pdeclSsCred},
			{Name: ColSsClientReqID, Kind: model.KindText, Nullable: true, Principal: pdeclSsClientReq},
		},
		WorkspaceLineage: model.WorkspaceLineageSpec{
			Column:   ColSsWorkspaceID,
			Encoding: model.WorkspaceLineageID,
			Unset:    model.WorkspaceUnsetHidden,
		},
	})
}
