// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Recurring session schedule entity kinds and tables (Olivares AI Engineer, K3).
// Registered in every build so binary swaps and account retirement observe the
// exact same schema and principal declarations.
const (
	scheduleKind    model.Kind = "sessions.schedule"
	scheduleRunKind model.Kind = "sessions.schedule_run"

	scheduleTable    = "sessions_schedule"
	scheduleRunTable = "sessions_schedule_run"
)

// sessions.schedule columns.
const (
	colSchedName                      = "name"
	colSchedDescription               = "description"
	colSchedOwnerUserID               = "owner_user_id"
	colSchedWorkspaceRef              = "workspace_ref"
	colSchedDriver                    = "driver"
	colSchedProviderRef               = "provider_ref"
	colSchedModel                     = "model"
	colSchedTemplateRef               = "template_ref"
	colSchedPrompt                    = "prompt"
	colSchedPermissionMode            = "permission_mode"
	colSchedKind                      = "schedule_kind"
	colSchedCronExpr                  = "cron_expr"
	colSchedIntervalSeconds           = "interval_seconds"
	colSchedTimezone                  = "timezone"
	colSchedOverlapPolicy             = "overlap_policy"
	colSchedDeliveryChannelID         = "delivery_channel_id"
	colSchedState                     = "state"
	colSchedNextRunAt                 = "next_run_at"
	colSchedClaimedUntil              = "claimed_until"
	colSchedClaimedByNode             = "claimed_by_node"
	colSchedLastRunRef                = "last_run_ref"
	colSchedLastFiredAt               = "last_fired_at"
	colSchedLastOutcome               = "last_outcome"
	colSchedLastDetail                = "last_detail"
	colSchedConsecutiveErrors         = "consecutive_errors"
	colSchedMaxFiresPerDay            = "max_fires_per_day"
	colSchedMaxSessionDurationMinutes = "max_session_duration_minutes"
	colSchedMaxConcurrentRuns         = "max_concurrent_runs"
	colSchedMaxCostMicroUSD           = "max_cost_micro_usd"
	colSchedApprovedPlan              = "approved_plan"
)

// sessions.schedule_run columns.
const (
	colSchedRunScheduleID   = "schedule_id"
	colSchedRunScheduledFor = "scheduled_for"
	colSchedRunRunRef       = "run_ref"
	colSchedRunOutcome      = "outcome"
	colSchedRunDetail       = "detail"
	colSchedRunFiredAt      = "fired_at"
)

// Schedule lifecycle states.
const (
	ScheduleStateActive       = "active"
	ScheduleStatePaused       = "paused"
	ScheduleStateOwnerRetired = "owner_retired"
)

// Schedule cadence kinds.
const (
	ScheduleKindCron     = "cron"
	ScheduleKindInterval = "interval"
)

// Schedule overlap policies.
const (
	ScheduleOverlapSkip           = "skip"
	ScheduleOverlapCancelPrevious = "cancel_previous"
)

// Schedule run history outcomes.
const (
	ScheduleOutcomeLaunched                = "launched"
	ScheduleOutcomeSkippedOverlap          = "skipped_overlap"
	ScheduleOutcomeSkippedKillSwitch       = "skipped_killswitch"
	ScheduleOutcomeSkippedEdition          = "skipped_edition"
	ScheduleOutcomeSkippedRateLimit        = "skipped_rate_limit"
	ScheduleOutcomeSkippedConcurrencyLimit = "skipped_concurrency_limit"
	ScheduleOutcomeSkippedBudget           = "skipped_budget"
	ScheduleOutcomeSkippedCircuitOpen      = "skipped_circuit_open"
	ScheduleOutcomeDenied                  = "denied"
	ScheduleOutcomeError                   = "error"
)

// Schedule audit action verbs.
const (
	auditScheduleCreate         = "sessions.schedule.create"
	auditScheduleUpdate         = "sessions.schedule.update"
	auditScheduleDelete         = "sessions.schedule.delete"
	auditSchedulePause          = "sessions.schedule.pause"
	auditScheduleResume         = "sessions.schedule.resume"
	auditScheduleFire           = "sessions.schedule.fire"
	auditScheduleSkip           = "sessions.schedule.skip"
	auditScheduleAutoPaused     = "sessions.schedule.auto_paused"
	auditScheduleOwnerRetired   = "sessions.schedule.owner_retired"
	auditScheduleEditionPaused  = "sessions.schedule.edition_paused"
	auditScheduleCircuitTripped = "sessions.schedule.circuit_tripped"
	auditScheduleDelivered      = "sessions.schedule.delivered"
)

// Schedule bounds.
const (
	minScheduleIntervalSeconds         = 300       // 5-minute cadence floor
	maxSchedulePromptBytes             = 16 * 1024 // 16 KiB prompt cap
	maxScheduleNameBytes               = 128
	maxScheduleDescBytes               = 1024
	scheduleAutoPauseThreshold         = 5 // consecutive denied/error runs before auto-pause
	scheduleBudgetAutoPauseThreshold   = 3 // consecutive budget trips before auto-pause
	defaultScheduleMaxFiresPerDay      = 24
	defaultScheduleMaxConcurrentOwner  = 3
	defaultScheduleMaxConcurrentTenant = 16
	scheduleClaimBatchLimit            = 16
	scheduleDefaultLease               = 2 * 60 // 2 minutes in seconds
)

// registerScheduleSchema declares sessions.schedule and sessions.schedule_run.
func (m *Module) registerScheduleSchema(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  scheduleKind,
		Table: scheduleTable,
		// A schedule is its owner's and names no department: a person placed in one reads
		// their own through their Scope and no other row answers there.
		OwnerLineage: model.OwnerLineageSpec{Column: colSchedOwnerUserID, Encoding: model.OwnerLineageUserID},
		Fields: []model.FieldSpec{
			{Name: colSchedName, Kind: model.KindText, Principal: model.None("an owner-chosen recurring schedule name, natural key within owner, shown only: schedule_store.go:364")},
			{Name: colSchedDescription, Kind: model.KindText, Principal: model.None("bounded schedule description prose, shown only: schedule_store.go:365")},
			{Name: colSchedOwnerUserID, Kind: model.KindText, Indexed: true, Principal: model.Ref(model.EncodeUserID, model.ClassAuthority)},
			{Name: colSchedWorkspaceRef, Kind: model.KindText, Principal: model.None("the opaque workspace registry ref targeted by the schedule, re-verified at fire: schedule_store.go:367, schedule_worker.go:507")},
			{Name: colSchedDriver, Kind: model.KindText, Principal: pdeclNoneDriverKey},
			{Name: colSchedProviderRef, Kind: model.KindText, Principal: pdeclNoneProviderRecordRef},
			{Name: colSchedModel, Kind: model.KindText, Principal: model.None("a model identifier passed to the launched tool: schedule_store.go:370, schedule_worker.go:509")},
			{Name: colSchedTemplateRef, Kind: model.KindText, Principal: model.None("an optional session template id: schedule_store.go:371, schedule_worker.go:510")},
			{Name: colSchedPrompt, Kind: model.KindText, Principal: model.None("initial turn instruction sent to the scheduled session, never resolved to an account: schedule_store.go:372, schedule_worker.go:536")},
			{Name: colSchedPermissionMode, Kind: model.KindText, Principal: pdeclNonePermissionMode},
			{Name: colSchedKind, Kind: model.KindText, Principal: model.None("schedule cadence kind, a closed set of cron or interval: schedule_store.go:374")},
			{Name: colSchedCronExpr, Kind: model.KindText, Principal: model.None("a validated 5-field POSIX cron expression: schedule_store.go:375")},
			{Name: colSchedIntervalSeconds, Kind: model.KindInt},
			{Name: colSchedTimezone, Kind: model.KindText, Principal: model.None("an IANA timezone identifier validated by time.LoadLocation: schedule_store.go:377")},
			{Name: colSchedOverlapPolicy, Kind: model.KindText, Principal: model.None("overlap policy, a closed set of skip or cancel_previous: schedule_store.go:378")},
			{Name: colSchedDeliveryChannelID, Kind: model.KindText, Principal: model.None("an optional channel id to link completion output, never an account: schedule_store.go:379")},
			{Name: colSchedState, Kind: model.KindText, Indexed: true, Principal: model.None("schedule lifecycle state, a closed set of active, paused or owner_retired: schedule_store.go:380")},
			{Name: colSchedNextRunAt, Kind: model.KindText, Indexed: true, Principal: model.None("RFC3339Nano UTC timestamp of the next scheduled firing, empty when paused: schedule_store.go:381")},
			{Name: colSchedClaimedUntil, Kind: model.KindText, Principal: model.None("RFC3339Nano UTC HA lease expiry timestamp: schedule_store.go:382")},
			{Name: colSchedClaimedByNode, Kind: model.KindText, Principal: model.None("opaque cluster node label holding the claim lease: schedule_store.go:383")},
			{Name: colSchedLastRunRef, Kind: model.KindText, Principal: pdeclNoneRunRef},
			{Name: colSchedLastFiredAt, Kind: model.KindText, Principal: model.None("RFC3339Nano UTC timestamp of the latest firing attempt: schedule_store.go:385")},
			{Name: colSchedLastOutcome, Kind: model.KindText, Principal: model.None("latest schedule firing outcome token, a closed set: schedule_store.go:386")},
			// The reason of that outcome, as the run history records it. Nullable: an existing
			// sessions_schedule gains it on the next boot (expand-contract), and a schedule
			// that has not fired since has none.
			{Name: colSchedLastDetail, Kind: model.KindText, Nullable: true, Principal: model.None("redacted non-sensitive reason of the latest firing, the run history's detail: schedule_store.go:451")},
			{Name: colSchedConsecutiveErrors, Kind: model.KindInt},
			{Name: colSchedMaxFiresPerDay, Kind: model.KindInt},
			{Name: colSchedMaxSessionDurationMinutes, Kind: model.KindInt},
			{Name: colSchedMaxConcurrentRuns, Kind: model.KindInt},
			{Name: colSchedMaxCostMicroUSD, Kind: model.KindInt},
			// What a person approved when the organization's rules require it (SchedulePlan), or that
			// one is asked to (scheduleApprovalAsked).
			// Nullable: an existing sessions_schedule gains it on the next boot, and a schedule
			// that was never approved has none.
			{Name: colSchedApprovedPlan, Kind: model.KindText, Nullable: true, Principal: model.None("digest of the schedule a person approved, compared with the schedule's own at each start, never resolved to an account: schedule_store.go:458")},
		},
		Indexes: []model.IndexSpec{
			{
				Name:    "sessions_schedule_owner_name_uniq",
				Columns: []string{model.ColTenantID, colSchedOwnerUserID, colSchedName},
				Unique:  true,
			},
		},
	}); err != nil {
		return err
	}
	return reg.Register(model.EntityDescriptor{
		Kind:  scheduleRunKind,
		Table: scheduleRunTable,
		Fields: []model.FieldSpec{
			{Name: colSchedRunScheduleID, Kind: model.KindText, Indexed: true, Principal: model.None("parent sessions_schedule row id: schedule_store.go:397")},
			{Name: colSchedRunScheduledFor, Kind: model.KindText, Principal: model.None("RFC3339Nano UTC nominal firing slot used as an idempotency key: schedule_store.go:398")},
			{Name: colSchedRunRunRef, Kind: model.KindText, Principal: pdeclNoneRunRef},
			{Name: colSchedRunOutcome, Kind: model.KindText, Principal: model.None("schedule firing outcome token, a closed set: schedule_store.go:400")},
			{Name: colSchedRunDetail, Kind: model.KindText, Principal: model.None("redacted non-sensitive firing reason: schedule_store.go:401")},
			{Name: colSchedRunFiredAt, Kind: model.KindText, Indexed: true, Principal: model.None("RFC3339Nano UTC timestamp when the firing was recorded: schedule_store.go:402")},
		},
		Indexes: []model.IndexSpec{
			{
				Name:    "sessions_schedule_run_slot_uniq",
				Columns: []string{model.ColTenantID, colSchedRunScheduleID, colSchedRunScheduledFor},
				Unique:  true,
			},
		},
	})
}
