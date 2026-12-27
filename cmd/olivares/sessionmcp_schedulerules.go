// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	orchestrationschema "github.com/olivaresai/olivares/modules/schema/orchestration"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The recurring schedules a session makes with its tools are held to the same rules as the ones
// a person makes (sessions.ScheduleRules): otherwise asking the agent would be the way around
// them. A one-time timer is not a recurring schedule and no rule applies to it.

func (r sessionScheduleRow) recurring() bool { return r.ScheduleType != "once" }

// asSchedule is the row in the terms the rules judge: its cadence, its owner and its state.
func (r sessionScheduleRow) asSchedule() sessions.Schedule {
	s := sessions.Schedule{ID: r.ID, Name: r.Title, OwnerUserID: r.OwnerUserID, Prompt: r.Prompt, State: sessions.ScheduleStatePaused, Timezone: "UTC"}
	if r.Enabled {
		s.State = sessions.ScheduleStateActive
	}
	if r.ScheduleType == "interval" {
		s.ScheduleKind, s.IntervalSeconds = sessions.ScheduleKindInterval, r.EveryMs/1000
		return s
	}
	days := r.WeekdaysCSV
	if days == "" {
		days = "*"
	}
	// A time that cannot be read leaves a pattern that cannot be read, which the rules refuse.
	hh, mm, _, err := parseTimeOfDayHHMM(r.TimeOfDay)
	s.ScheduleKind, s.CronExpr = sessions.ScheduleKindCron, fmt.Sprintf("%d %d * * %s", mm, hh, days)
	if err != nil {
		s.CronExpr = r.TimeOfDay
	}
	return s
}

func (e *engine) agentScheduleRuling(ctx context.Context, tenant model.TenantID, owner, workspace model.ID) (sessions.ScheduleRuling, error) {
	if e.sessionsMod == nil || e.sessionsMod.Dependencies == nil || e.sessionsMod.ScheduleRules == nil {
		return nil, nil
	}
	return e.sessionsMod.ScheduleRules.RulesFor(ctx, tenant, owner, workspace)
}

// agentScheduleKept judges what row declares and, when it is to be active or to start, whether
// it may be without an approval: a session's schedule has nobody to ask for one.
func agentScheduleKept(ruling sessions.ScheduleRuling, row sessionScheduleRow, toRun bool) error {
	if ruling == nil {
		return nil
	}
	s := row.asSchedule()
	if err := ruling.Keep(s); err != nil || !toRun {
		return err
	}
	err := ruling.Approved(s)
	var refusal *sessions.ScheduleRefusal
	if errors.As(err, &refusal) {
		said := *refusal
		said.Message = "The organization requires an approval before a recurring schedule may run, and a schedule made by a session cannot ask for one. Make it with: olivares session schedule create"
		return &said
	}
	return err
}

// checkAgentScheduleStart judges one start of row on the rules as they are now.
func (e *engine) checkAgentScheduleStart(ctx context.Context, tenant model.TenantID, row sessionScheduleRow, now time.Time, manual bool) error {
	ruling, err := e.agentScheduleRuling(ctx, tenant, row.OwnerUserID, row.WorkspaceID)
	if err != nil || ruling == nil {
		return err
	}
	if err := agentScheduleKept(ruling, row, true); err != nil {
		return err
	}
	if row.Enabled {
		if err := e.store.View(ctx, tenant, func(sc store.Scope) error {
			return ruling.Room(ctx, sc, row.asSchedule(), true)
		}); err != nil {
			return err
		}
	}
	if row.LastRunAt == nil {
		return nil
	}
	slack := sessions.ScheduleStartSlack
	if manual {
		slack = 0
	}
	return ruling.Due(row.LastRunAt.Time(), now, slack)
}

// settleRefusedAgentStart leaves a schedule whose due start was refused as the refusal means:
// one that is only too early waits for its next time, one the rules do not allow is paused with
// the rule as its reason, and one whose rules could not be read stays due.
func (e *engine) settleRefusedAgentStart(ctx context.Context, tenant model.TenantID, row sessionScheduleRow, now time.Time, err error) {
	var refusal *sessions.ScheduleRefusal
	if !errors.As(err, &refusal) || refusal.Status >= http.StatusInternalServerError {
		return
	}
	if refusal.Status != http.StatusTooManyRequests {
		_ = e.pauseSessionScheduleWithReason(ctx, tenant, row, refusal.Code)
		return
	}
	_ = e.mutateScheduleWithRetry(ctx, tenant, func(sc store.Scope) error {
		repo, rerr := sc.Ext(orchestrationschema.SessionScheduleKind)
		if rerr != nil {
			return rerr
		}
		rec, gerr := repo.Get(ctx, row.ID)
		if gerr != nil {
			return gerr
		}
		cur := sessionScheduleFromRecord(rec)
		advanceScheduleNextRun(&cur, now, false)
		_, uerr := repo.Update(ctx, cur.toRecord())
		return uerr
	})
}

// auditAgentScheduleRefusal records a request (verb) or a start the rules refused. Rules that
// could not be read decided nothing, so there is nothing to record.
func (e *engine) auditAgentScheduleRefusal(ctx context.Context, tenant model.TenantID, by auth.Principal, id model.ID, verb string, err error) {
	var refusal *sessions.ScheduleRefusal
	if !errors.As(err, &refusal) || refusal.Status >= http.StatusInternalServerError {
		return
	}
	_ = e.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		_, aerr := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: by.Actor(), ActorKind: by.ActorKind(),
			Action:     "orchestration.session_schedule." + verb + ".routine_policy_denied",
			TargetKind: orchestrationschema.SessionScheduleKind, TargetID: id,
			Meta: map[string]any{"code": refusal.Code, "policy_refs": refusal.PolicyRefs, "policy_digest": refusal.PolicyDigest},
		})
		return aerr
	})
}

// writeAgentScheduleRefusal answers a schedule tool with the rules' refusal, and reports
// whether err was one.
func (e *engine) writeAgentScheduleRefusal(ctx context.Context, w http.ResponseWriter, tenant model.TenantID, by auth.Principal, id model.ID, verb string, err error) bool {
	var refusal *sessions.ScheduleRefusal
	if !errors.As(err, &refusal) {
		return false
	}
	e.auditAgentScheduleRefusal(ctx, tenant, by, id, verb, err)
	writePRWatchJSON(w, refusal.Status, refusal.Body())
	return true
}
