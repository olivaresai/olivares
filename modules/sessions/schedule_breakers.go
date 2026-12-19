// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ScheduleBudgetCheckRequest carries the minimal-data dimensions checked before
// a recurring schedule spawns a session.
type ScheduleBudgetCheckRequest struct {
	TenantID        model.TenantID
	ScheduleID      model.ID
	OwnerUserID     model.ID
	Driver          string
	Model           string
	MaxCostMicroUSD int64
}

// ScheduleBudgetDecision is the pre-fire verdict from a ScheduleBudgetChecker.
type ScheduleBudgetDecision struct {
	Allowed bool
	Reason  string
}

// ScheduleBudgetChecker checks Engineer quota (U3) or Business budget (U5)
// before spawning a scheduled session. Any error fails closed (skipped_budget).
type ScheduleBudgetChecker interface {
	CheckScheduleBudget(ctx context.Context, req ScheduleBudgetCheckRequest) (ScheduleBudgetDecision, error)
}

// ScheduleSecurityBreaker consults the commercial runtime circuit breaker (R27)
// before spawning a scheduled session. Open or unreadable state fails closed
// (skipped_circuit_open).
type ScheduleSecurityBreaker interface {
	IsScheduleCircuitOpen(ctx context.Context, tenant model.TenantID, sched Schedule, owner auth.Principal) (open bool, reason string, err error)
}

func (w *ScheduleWorker) maxFiresPerDay() int {
	if w.m != nil && w.m.Dependencies != nil && w.m.ScheduleMaxFiresPerDay > 0 {
		return w.m.ScheduleMaxFiresPerDay
	}
	return defaultScheduleMaxFiresPerDay
}

func (w *ScheduleWorker) maxConcurrentOwner() int {
	if w.m != nil && w.m.Dependencies != nil && w.m.ScheduleMaxConcurrentOwner > 0 {
		return w.m.ScheduleMaxConcurrentOwner
	}
	return defaultScheduleMaxConcurrentOwner
}

func (w *ScheduleWorker) maxConcurrentTenant() int {
	if w.m != nil && w.m.Dependencies != nil && w.m.ScheduleMaxConcurrentTenant > 0 {
		return w.m.ScheduleMaxConcurrentTenant
	}
	return defaultScheduleMaxConcurrentTenant
}

type resolvedScheduleLimits struct {
	maxFiresPerDay    int
	maxConcurrentRuns int
	maxCostMicroUSD   int64
}

// resolveScheduleTemplateLimits loads template mission ceilings when sched is
// linked to a template and applies any stricter per-schedule narrowed caps.
// Missing, archived, or unreadable linked template state fails closed.
func (w *ScheduleWorker) resolveScheduleTemplateLimits(ctx context.Context, tenant model.TenantID, sched Schedule) (resolvedScheduleLimits, error) {
	lim := resolvedScheduleLimits{
		maxFiresPerDay: w.maxFiresPerDay(),
	}
	if strings.TrimSpace(sched.TemplateRef) != "" {
		if w.m == nil || w.m.Data == nil {
			return resolvedScheduleLimits{}, fmt.Errorf("linked template %s unreadable: store unavailable", sched.TemplateRef)
		}
		tpl, err := w.m.readTemplate(ctx, tenant, sched.TemplateRef)
		if err != nil {
			return resolvedScheduleLimits{}, fmt.Errorf("linked template %s unavailable: %w", sched.TemplateRef, err)
		}
		if tpl.ArchivedAt != "" {
			return resolvedScheduleLimits{}, fmt.Errorf("linked template %s is archived", sched.TemplateRef)
		}
		if tpl.Body.Mission != nil {
			if tpl.Body.Mission.MaxFiresPerDay > 0 && tpl.Body.Mission.MaxFiresPerDay < lim.maxFiresPerDay {
				lim.maxFiresPerDay = tpl.Body.Mission.MaxFiresPerDay
			}
			if tpl.Body.Mission.MaxConcurrentRuns > 0 {
				lim.maxConcurrentRuns = tpl.Body.Mission.MaxConcurrentRuns
			}
			if tpl.Body.Mission.MaxCostMicroUSD > 0 {
				lim.maxCostMicroUSD = tpl.Body.Mission.MaxCostMicroUSD
			}
		}
	}
	// Apply caller-narrowed stricter per-schedule caps (never widening).
	if sched.MaxFiresPerDay > 0 && sched.MaxFiresPerDay < lim.maxFiresPerDay {
		lim.maxFiresPerDay = sched.MaxFiresPerDay
	}
	if sched.MaxConcurrentRuns > 0 && (lim.maxConcurrentRuns == 0 || sched.MaxConcurrentRuns < lim.maxConcurrentRuns) {
		lim.maxConcurrentRuns = sched.MaxConcurrentRuns
	}
	if sched.MaxCostMicroUSD > 0 && (lim.maxCostMicroUSD == 0 || sched.MaxCostMicroUSD < lim.maxCostMicroUSD) {
		lim.maxCostMicroUSD = sched.MaxCostMicroUSD
	}
	return lim, nil
}

// countScheduleLaunchedSince counts launched runs for one schedule since cutoff,
// stopping early once stopAt is reached.
func (m *Module) countScheduleLaunchedSince(ctx context.Context, tenant model.TenantID, schedID model.ID, cutoff time.Time, stopAt int) (int, error) {
	if m == nil || m.Data == nil {
		return 0, nil
	}
	cutoffStr := model.NewTimestamp(cutoff.UTC()).String()
	total := 0
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(scheduleRunKind)
		if err != nil {
			return err
		}
		cursor := ""
		for {
			recs, page, err := repo.List(ctx, model.Query{
				Limit:  100,
				Cursor: cursor,
				Filters: []model.Filter{
					eq(colSchedRunScheduleID, schedID.String()),
					eq(colSchedRunOutcome, ScheduleOutcomeLaunched),
					{Column: colSchedRunFiredAt, Op: model.OpGte, Value: cutoffStr},
				},
			})
			if err != nil {
				return err
			}
			total += len(recs)
			if stopAt > 0 && total >= stopAt {
				return nil
			}
			if !page.HasMore || page.Cursor == "" {
				return nil
			}
			cursor = page.Cursor
		}
	})
	return total, err
}

const scheduleActiveRunScanLimit = 500

// countActiveScheduledRuns counts currently active runs launched by schedules
// for schedID, ownerID, and across tenant. It merges the worker's in-flight
// active run tracker, schedule last_run_ref values, and recent launched
// schedule_run history rows so multiple active runs from the same schedule are
// all counted. excludeRunRef may name a previous run that overlap
// cancel_previous is about to cancel.
func (w *ScheduleWorker) countActiveScheduledRuns(
	ctx context.Context,
	tenant model.TenantID,
	schedID model.ID,
	ownerID model.ID,
	excludeRunRef string,
	ctrl ScheduleRunController,
) (schedActive int, ownerActive int, tenantActive int, err error) {
	if w.m == nil || w.m.Data == nil {
		return 0, 0, 0, nil
	}
	type candidate struct {
		runRef     string
		scheduleID model.ID
		ownerID    model.ID
	}
	candidates := make(map[string]candidate)
	schedOwners := make(map[model.ID]model.ID)

	for ref, tr := range w.snapshotTrackedRuns(tenant) {
		if ref == "" || ref == excludeRunRef {
			continue
		}
		candidates[ref] = candidate{
			runRef:     ref,
			scheduleID: tr.scheduleID,
			ownerID:    tr.ownerID,
		}
	}

	err = w.m.Data.View(ctx, tenant, func(sc store.Scope) error {
		schedRepo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		cursor := ""
		for {
			recs, page, err := schedRepo.List(ctx, model.Query{
				Limit:  100,
				Cursor: cursor,
			})
			if err != nil {
				return err
			}
			for _, rec := range recs {
				sid := model.ID(rec.String(model.ColID))
				oid := model.ID(rec.String(colSchedOwnerUserID))
				schedOwners[sid] = oid
				ref := strings.TrimSpace(rec.String(colSchedLastRunRef))
				if ref == "" || ref == excludeRunRef {
					continue
				}
				candidates[ref] = candidate{
					runRef:     ref,
					scheduleID: sid,
					ownerID:    oid,
				}
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			cursor = page.Cursor
		}

		runRepo, err := sc.Ext(scheduleRunKind)
		if err != nil {
			return err
		}
		scanned := 0
		cursor = ""
		for scanned < scheduleActiveRunScanLimit {
			pageSize := 100
			if rem := scheduleActiveRunScanLimit - scanned; rem < pageSize {
				pageSize = rem
			}
			recs, page, err := runRepo.List(ctx, model.Query{
				Limit:  pageSize,
				Cursor: cursor,
				Filters: []model.Filter{
					eq(colSchedRunOutcome, ScheduleOutcomeLaunched),
				},
				Sort: []model.Sort{{Column: colSchedRunFiredAt, Desc: true}},
			})
			if err != nil {
				return err
			}
			scanned += len(recs)
			for _, rec := range recs {
				ref := strings.TrimSpace(rec.String(colSchedRunRunRef))
				if ref == "" || ref == excludeRunRef {
					continue
				}
				if _, exists := candidates[ref]; exists {
					continue
				}
				sid := model.ID(rec.String(colSchedRunScheduleID))
				candidates[ref] = candidate{
					runRef:     ref,
					scheduleID: sid,
					ownerID:    schedOwners[sid],
				}
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			cursor = page.Cursor
		}
		return nil
	})
	if err != nil {
		return 0, 0, 0, err
	}
	for _, c := range candidates {
		active, aerr := ctrl.IsRunActive(ctx, tenant, c.runRef)
		if aerr != nil {
			return 0, 0, 0, aerr
		}
		if !active {
			w.untrackRun(tenant, c.runRef)
			continue
		}
		tenantActive++
		if c.ownerID == ownerID {
			ownerActive++
		}
		if c.scheduleID == schedID {
			schedActive++
		}
	}
	return schedActive, ownerActive, tenantActive, nil
}

// checkProactiveBreakers evaluates the daily fire-rate cap, schedule/owner/tenant
// concurrency caps, pre-fire budget gate, and optional commercial security
// circuit breaker before a scheduled session is launched. Every check fails
// closed on unreadable or error state.
func (w *ScheduleWorker) checkProactiveBreakers(
	ctx context.Context,
	tenant model.TenantID,
	sched Schedule,
	owner auth.Principal,
	ctrl ScheduleRunController,
	now time.Time,
) (outcome string, detail string, tripped bool) {
	// 1. Daily fire-rate cap (rolling 24h window, capped by template & schedule limits).
	lim, err := w.resolveScheduleTemplateLimits(ctx, tenant, sched)
	if err != nil {
		return ScheduleOutcomeSkippedRateLimit, "template limit state unreadable", true
	}
	fired24h, err := w.m.countScheduleLaunchedSince(ctx, tenant, sched.ID, now.Add(-24*time.Hour), lim.maxFiresPerDay)
	if err != nil {
		return ScheduleOutcomeSkippedRateLimit, "daily fire history unreadable", true
	}
	if fired24h >= lim.maxFiresPerDay {
		return ScheduleOutcomeSkippedRateLimit, fmt.Sprintf("daily fire cap reached (%d/%d in rolling 24h)", fired24h, lim.maxFiresPerDay), true
	}

	// 2. Concurrent scheduled runs cap (per-schedule, per-owner, and per-tenant).
	excludeRef := ""
	if sched.OverlapPolicy == ScheduleOverlapCancelPrevious {
		excludeRef = strings.TrimSpace(sched.LastRunRef)
	}
	schedActive, ownerActive, tenantActive, err := w.countActiveScheduledRuns(ctx, tenant, sched.ID, sched.OwnerUserID, excludeRef, ctrl)
	if err != nil {
		return ScheduleOutcomeSkippedConcurrencyLimit, "active scheduled run state unreadable", true
	}
	if lim.maxConcurrentRuns > 0 && schedActive >= lim.maxConcurrentRuns {
		return ScheduleOutcomeSkippedConcurrencyLimit, fmt.Sprintf("schedule concurrent runs cap reached (%d/%d)", schedActive, lim.maxConcurrentRuns), true
	}
	maxOwner := w.maxConcurrentOwner()
	if ownerActive >= maxOwner {
		return ScheduleOutcomeSkippedConcurrencyLimit, fmt.Sprintf("owner concurrent scheduled runs cap reached (%d/%d)", ownerActive, maxOwner), true
	}
	maxTenant := w.maxConcurrentTenant()
	if tenantActive >= maxTenant {
		return ScheduleOutcomeSkippedConcurrencyLimit, fmt.Sprintf("tenant concurrent scheduled runs cap reached (%d/%d)", tenantActive, maxTenant), true
	}

	// 3. Pre-fire quota / budget gate (U3 / U5) — fails closed on error or denial.
	if w.m != nil && w.m.Dependencies != nil && w.m.ScheduleBudgetChecker != nil {
		dec, berr := w.m.ScheduleBudgetChecker.CheckScheduleBudget(ctx, ScheduleBudgetCheckRequest{
			TenantID:        tenant,
			ScheduleID:      sched.ID,
			OwnerUserID:     sched.OwnerUserID,
			Driver:          sched.Driver,
			Model:           sched.Model,
			MaxCostMicroUSD: lim.maxCostMicroUSD,
		})
		if berr != nil {
			return ScheduleOutcomeSkippedBudget, "budget state unreadable", true
		}
		if !dec.Allowed {
			reason := strings.TrimSpace(dec.Reason)
			if reason == "" {
				reason = "budget or quota exhausted"
			}
			return ScheduleOutcomeSkippedBudget, reason, true
		}
	}

	// 4. Optional Business runtime security circuit breaker (R27) — fails closed on error or open state.
	if w.m != nil && w.m.Dependencies != nil && w.m.ScheduleSecurityBreaker != nil {
		open, reason, serr := w.m.ScheduleSecurityBreaker.IsScheduleCircuitOpen(ctx, tenant, sched, owner)
		if serr != nil {
			return ScheduleOutcomeSkippedCircuitOpen, "security circuit breaker state unreadable", true
		}
		if open {
			reason = strings.TrimSpace(reason)
			if reason == "" {
				reason = "security circuit breaker open"
			}
			return ScheduleOutcomeSkippedCircuitOpen, reason, true
		}
	}

	return "", "", false
}
