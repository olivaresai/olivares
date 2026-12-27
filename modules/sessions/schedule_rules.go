// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ScheduleRules reads the rules an organization sets for its recurring schedules: how often
// one may start, how many may be active at once, and whether a person approves one before it
// is active. The licensed composition answers it; without it no rule applies.
type ScheduleRules interface {
	// RulesFor returns the rules in force for the schedules of owner, or nil when there is
	// none. workspace is the workspace the schedule itself records; empty is the owner's own
	// placement, as it is now. An error means the rules cannot be read: nothing is saved,
	// activated or started. It reads the store, so it is never called inside a transaction.
	RulesFor(ctx context.Context, tenant model.TenantID, owner, workspace model.ID) (ScheduleRuling, error)
}

// ScheduleRuling is the rules in force for one owner's schedules. A check answers nil, a
// *ScheduleRefusal, or another error when it could not decide, which refuses too.
type ScheduleRuling interface {
	// Keep judges what s declares, whatever its state.
	Keep(s Schedule) error
	// Room judges the place of s among the active schedules. It runs in the transaction that
	// activates s, so that two activations cannot both take the last place; when starting, s
	// is already active and only the schedules made before it count.
	Room(ctx context.Context, sc store.Scope, s Schedule, starting bool) error
	// Approved refuses s while the rules require an approval it does not hold
	// (Schedule.ApprovedPlan is not SchedulePlan(s)).
	Approved(s Schedule) error
	// Approve asks for the approval of s as it is, or spends the one already given. It is
	// never called inside a transaction.
	Approve(ctx context.Context, s Schedule, requestedBy string) (ScheduleApproval, error)
	// Due judges a start at now, when the previous one was at last. early is how much sooner
	// than the rules allow a start may come: the worker's own clock is not exact.
	Due(last, now time.Time, early time.Duration) error
}

// ScheduleRefusal is a schedule, or one of its starts, refused by the organization's rules.
// It names the rule and the policies it comes from, never their values: the caller may not
// be allowed to read them. Rules that cannot be read are a refusal too (503), which does not
// carry what failed: whoever makes it logs that.
type ScheduleRefusal struct {
	Status       int
	Code         string
	Message      string
	PolicyRefs   []string
	PolicyDigest string
	RetryAfter   time.Duration
}

func (r *ScheduleRefusal) Error() string { return r.Message }

// HTTPStatusCode lets composed interfaces preserve the refusal's status.
func (r *ScheduleRefusal) HTTPStatusCode() int { return r.Status }

// Body is the refusal's answer.
func (r *ScheduleRefusal) Body() map[string]any {
	body := api.ErrorBody(r.Code, r.Message)
	body["code"] = r.Code
	if len(r.PolicyRefs) > 0 {
		body["policy_refs"] = r.PolicyRefs
	}
	if r.PolicyDigest != "" {
		body["policy_digest"] = r.PolicyDigest
	}
	if s := r.retryAfterSeconds(); s > 0 {
		body["retry_after_seconds"] = s
	}
	return body
}

// Write answers a request with the refusal.
func (r *ScheduleRefusal) Write(w http.ResponseWriter) {
	if s := r.retryAfterSeconds(); s > 0 {
		w.Header().Set("Retry-After", fmt.Sprint(s))
	}
	writeJSON(w, r.Status, r.Body())
}

func (r *ScheduleRefusal) retryAfterSeconds() int64 {
	return int64((r.RetryAfter + time.Second - 1) / time.Second)
}

// StartRefusal is err as the answer to a start. What a schedule declares is refused with 422
// when it is saved, for the caller to correct; its start is not theirs to correct, it is not
// allowed.
func StartRefusal(err error) error {
	var refusal *ScheduleRefusal
	if !errors.As(err, &refusal) || refusal.Status != http.StatusUnprocessableEntity {
		return err
	}
	start := *refusal
	start.Status = http.StatusForbidden
	return &start
}

// Approval states of a schedule that is saved paused until a person approves it.
const (
	ScheduleApprovalPending     = "pending"
	ScheduleApprovalApproved    = "approved"
	ScheduleApprovalUnavailable = "unavailable"
)

// ScheduleApproval is the approval a schedule waits for before it is active.
type ScheduleApproval struct {
	Ref    string `json:"ref,omitempty"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// scheduleApprovalAsked is the ApprovedPlan of a schedule that waits for its approval: no plan.
const scheduleApprovalAsked = "asked"

// auditScheduleRuleDenied ends the action of a request or a start the rules refused.
const auditScheduleRuleDenied = ".routine_policy_denied"

// ScheduleStartSlack is how much sooner than the rules allow the server may start a schedule
// whose cadence they do allow: the time between a due moment and its start varies by this much.
const ScheduleStartSlack = scheduleDefaultLease * time.Second

// SchedulePlan identifies what a person approves in a schedule: everything that decides what
// its sessions do and when. Its name and description are not part of it.
func SchedulePlan(s Schedule) string {
	raw, _ := json.Marshal([]any{
		"sessions.schedule.v1", s.OwnerUserID, s.WorkspaceRef, s.Driver, s.ProviderRef, s.Model, s.TemplateRef,
		s.Prompt, s.PermissionMode, s.ScheduleKind, s.CronExpr, s.IntervalSeconds, s.Timezone, s.OverlapPolicy,
		s.DeliveryChannelID, s.MaxFiresPerDay, s.MaxSessionDurationMinutes, s.MaxConcurrentRuns, s.MaxCostMicroUSD,
	})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ActiveSchedules is every active recurring session schedule of the tenant of sc.
func ActiveSchedules(ctx context.Context, sc store.Scope) ([]Schedule, error) {
	repo, err := sc.Ext(scheduleKind)
	if err != nil {
		return nil, err
	}
	var out []Schedule
	q := model.Query{Limit: 200, Filters: []model.Filter{eq(colSchedState, ScheduleStateActive)}}
	for {
		recs, page, err := repo.List(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, rec := range recs {
			out = append(out, scheduleFromRecord(rec))
		}
		if !page.HasMore || page.Cursor == "" {
			return out, nil
		}
		q.Cursor = page.Cursor
	}
}

// scheduleRuling is the rules in force for owner's session schedules, nil when there is none.
func (m *Module) scheduleRuling(ctx context.Context, tenant model.TenantID, owner model.ID) (ScheduleRuling, error) {
	if m == nil || m.Dependencies == nil || m.ScheduleRules == nil {
		return nil, nil
	}
	return m.ScheduleRules.RulesFor(ctx, tenant, owner, "")
}

// scheduleWithRuling reads a schedule and the rules in force for its owner. Without rules it
// reads nothing: the caller's own transaction does.
func (m *Module) scheduleWithRuling(ctx context.Context, tenant model.TenantID, id model.ID) (Schedule, ScheduleRuling, error) {
	if m.Dependencies == nil || m.ScheduleRules == nil {
		return Schedule{}, nil, nil
	}
	s, err := m.getSchedule(ctx, tenant, id)
	if err != nil {
		return Schedule{}, nil, err
	}
	ruling, err := m.scheduleRuling(ctx, tenant, s.OwnerUserID)
	return s, ruling, err
}

// refusedBySchedule records a request the rules refused, and gives err back. The refusal
// stands whether or not the record could be written.
func (m *Module) refusedBySchedule(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind, action string, err error) error {
	var refusal *ScheduleRefusal
	if !errors.As(err, &refusal) {
		return err
	}
	if aerr := m.auditScheduleRefusal(ctx, tenant, id, actor, actorKind, action, refusal, nil); aerr != nil {
		m.warnf("sessions: a refused schedule request could not be recorded", "action", action, "code", refusal.Code, "err", redactErr(aerr))
	}
	return err
}

func (m *Module) auditScheduleRefusal(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind, action string, refusal *ScheduleRefusal, meta map[string]any) error {
	if meta == nil {
		meta = map[string]any{}
	}
	meta["code"], meta["policy_refs"], meta["policy_digest"] = refusal.Code, refusal.PolicyRefs, refusal.PolicyDigest
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		return appendScheduleAudit(ctx, sc, actor, actorKind, action+auditScheduleRuleDenied, id, meta)
	})
}

// awaitScheduleApproval turns s into a schedule that is kept but not active.
func awaitScheduleApproval(s *Schedule) {
	s.State, s.NextRunAt, s.ClaimedUntil, s.ClaimedByNode = ScheduleStatePaused, "", "", ""
	s.ApprovedPlan, s.AwaitsApproval = scheduleApprovalAsked, true
}

// settleScheduleApproval asks for the approval s waits for, and activates s when a person has
// already given it.
func (m *Module) settleScheduleApproval(ctx context.Context, tenant model.TenantID, ruling ScheduleRuling, s Schedule, actor, actorKind string) (Schedule, error) {
	approval, err := ruling.Approve(ctx, s, actor)
	if err != nil {
		return s, err
	}
	if approval.Status == ScheduleApprovalApproved {
		return m.activateSchedule(ctx, tenant, s.ID, actor, actorKind, ruling, SchedulePlan(s))
	}
	s.Approval = &approval
	return s, nil
}

// askScheduleApproval is settleScheduleApproval for a schedule that was just saved: it stays
// saved, and says so, when the approval could not be asked for.
func (m *Module) askScheduleApproval(ctx context.Context, tenant model.TenantID, ruling ScheduleRuling, s Schedule, actor, actorKind string) Schedule {
	settled, err := m.settleScheduleApproval(ctx, tenant, ruling, s, actor, actorKind)
	if err != nil {
		m.warnf("sessions: the approval of a schedule could not be requested", "schedule_id", s.ID.String(), "err", redactErr(err))
		s.Approval = &ScheduleApproval{Status: ScheduleApprovalUnavailable, Detail: "The approval could not be requested. Resume the schedule to ask for it again."}
		return s
	}
	return settled
}

// checkScheduleRules judges one start of sched on the rules as they are now. manual is the
// owner's run-now, which also starts a paused schedule: that one takes no active place.
func (w *ScheduleWorker) checkScheduleRules(ctx context.Context, tenant model.TenantID, sched Schedule, manual bool, now time.Time) error {
	ruling, err := w.m.scheduleRuling(ctx, tenant, sched.OwnerUserID)
	if err != nil || ruling == nil {
		return err
	}
	if err := ruling.Keep(sched); err != nil {
		return err
	}
	if err := ruling.Approved(sched); err != nil {
		return err
	}
	var last time.Time
	if err := w.m.Data.View(ctx, tenant, func(sc store.Scope) error {
		if sched.State == ScheduleStateActive {
			if err := ruling.Room(ctx, sc, sched, true); err != nil {
				return err
			}
		}
		last, err = lastScheduleStart(ctx, sc, sched.ID)
		return err
	}); err != nil {
		return err
	}
	slack := ScheduleStartSlack
	if manual {
		slack = 0
	}
	return ruling.Due(last, now, slack)
}

// lastScheduleStart is when schedule id last started a session, zero when it never did.
func lastScheduleStart(ctx context.Context, sc store.Scope, id model.ID) (time.Time, error) {
	repo, err := sc.Ext(scheduleRunKind)
	if err != nil {
		return time.Time{}, err
	}
	recs, _, err := repo.List(ctx, model.Query{
		Limit:   1,
		Filters: []model.Filter{eq(colSchedRunScheduleID, id.String()), {Column: colSchedRunRunRef, Op: model.OpNe, Value: ""}},
		Sort:    []model.Sort{{Column: colSchedRunFiredAt, Desc: true}},
	})
	if err != nil || len(recs) == 0 {
		return time.Time{}, err
	}
	at, err := model.ParseTimestamp(recs[0].String(colSchedRunFiredAt))
	return at.Time(), err
}

// recordRuleRefusal records a start the rules refused, in the schedule's history and in the
// audit ledger, and answers the refusal for the person who asked for the start.
func (w *ScheduleWorker) recordRuleRefusal(ctx context.Context, tenant model.TenantID, sched Schedule, scheduledFor string, now time.Time, err error) (ScheduleRun, error) {
	outcome, detail := ScheduleOutcomeError, "the organization's rules for schedules could not be read"
	var refusal *ScheduleRefusal
	if err = StartRefusal(err); errors.As(err, &refusal) {
		detail = refusal.Message
		switch {
		case refusal.Status == http.StatusTooManyRequests:
			outcome = ScheduleOutcomeSkippedRateLimit
		case refusal.Status < http.StatusInternalServerError:
			outcome = ScheduleOutcomeDenied
		}
	}
	run, _, rerr := w.m.recordScheduleRunOutcome(ctx, tenant, sched.ID, scheduledFor, "", outcome, detail, now)
	if rerr != nil {
		return ScheduleRun{}, rerr
	}
	if refusal != nil {
		if aerr := w.m.auditScheduleRefusal(ctx, tenant, sched.ID, model.ActorSystem, model.ActorSystem, auditScheduleFire, refusal, map[string]any{
			"owner_user_id": sched.OwnerUserID.String(), "scheduled_for": scheduledFor,
		}); aerr != nil {
			return run, aerr
		}
	}
	return run, err
}
