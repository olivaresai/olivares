// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type stubScheduleBudgetChecker struct {
	dec ScheduleBudgetDecision
	err error
}

func (s stubScheduleBudgetChecker) CheckScheduleBudget(context.Context, ScheduleBudgetCheckRequest) (ScheduleBudgetDecision, error) {
	return s.dec, s.err
}

type stubScheduleSecurityBreaker struct {
	open   bool
	reason string
	err    error
}

func (s stubScheduleSecurityBreaker) IsScheduleCircuitOpen(context.Context, model.TenantID, Schedule, auth.Principal) (bool, string, error) {
	return s.open, s.reason, s.err
}

// UT-02: After reaching MaxFiresPerDay or concurrent cap (or an open security
// breaker), subsequent ticks record skipped_rate_limit /
// skipped_concurrency_limit / skipped_circuit_open, launch 0 sessions, and emit
// sessions.schedule.circuit_tripped.
func TestScheduleWorkerDailyFireCapAndConcurrencyBreaker(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	m, st, tenant, clk, ctrl := setupScheduleWorkerEnv(t, start)
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}
	ownerID := model.ID("user-breaker-ut02")
	actor := "user:" + ownerID.String()

	// Part A: Daily fire cap capped by template MaxFiresPerDay = 2.
	tpl := seedMissionTemplateForTest(t, st, tenant,
		"Mission: Capped Daily Check",
		"Mission capped at 2 fires per rolling 24h.",
		tplBody{
			Policies: &tplPolicies{AllowedTools: []string{"Read"}},
			Settings: &tplSettings{PermissionMode: permModeDontAsk},
			Mission: &tplMission{
				DefaultPrompt:    "Check status",
				SuggestedCron:    "0 * * * *",
				MaxFiresPerDay:   2,
				ReadOnlyEnforced: true,
			},
		},
	)

	rateSched, err := m.createSchedule(ctx, tenant, ownerID, actor, model.ActorUser, CreateScheduleInput{
		Name:            "rate-capped-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		TemplateRef:     tpl.ID,
		Prompt:          "Check status",
		PermissionMode:  permModeDontAsk,
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 600,
	})
	if err != nil {
		t.Fatalf("create rateSched: %v", err)
	}

	worker := m.ScheduleWorker()

	// Fire #1 and #2 succeed (mark previous run inactive between ticks so overlap does not trigger).
	for i := 0; i < 2; i++ {
		clk.Advance(10 * time.Minute)
		if err := worker.RunOnce(ctx); err != nil {
			t.Fatalf("RunOnce #%d: %v", i+1, err)
		}
		ctrl.mu.Lock()
		ctrl.activeRuns = make(map[string]bool)
		ctrl.mu.Unlock()
	}
	ctrl.mu.Lock()
	if len(ctrl.launched) != 2 {
		ctrl.mu.Unlock()
		t.Fatalf("launched = %d, want 2", len(ctrl.launched))
	}
	ctrl.mu.Unlock()

	// Fire #3 within 24h trips skipped_rate_limit and launches 0 additional sessions.
	clk.Advance(10 * time.Minute)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce #3: %v", err)
	}
	ctrl.mu.Lock()
	if len(ctrl.launched) != 2 {
		ctrl.mu.Unlock()
		t.Fatalf("launched after rate cap = %d, want 2 (0 new launches)", len(ctrl.launched))
	}
	ctrl.mu.Unlock()

	runs, _, err := m.listScheduleRuns(ctx, tenant, rateSched.ID, model.Query{})
	if err != nil || len(runs) == 0 || runs[0].Outcome != ScheduleOutcomeSkippedRateLimit {
		t.Fatalf("latest run = %+v (err=%v), want outcome %q", runs, err, ScheduleOutcomeSkippedRateLimit)
	}

	// Pause rateSched so it does not interfere with concurrency test.
	if _, err := m.pauseSchedule(ctx, tenant, rateSched.ID, actor, model.ActorUser); err != nil {
		t.Fatalf("pause rateSched: %v", err)
	}

	// Part B: Concurrency cap per owner = 2; 3rd concurrent schedule trips skipped_concurrency_limit.
	m.ScheduleMaxConcurrentOwner = 2
	var concIDs []model.ID
	for _, name := range []string{"conc-1", "conc-2", "conc-3"} {
		s, err := m.createSchedule(ctx, tenant, ownerID, actor, model.ActorUser, CreateScheduleInput{
			Name:            name,
			WorkspaceRef:    "ws-1",
			Driver:          "claude",
			Prompt:          "Run concurrently",
			ScheduleKind:    ScheduleKindInterval,
			IntervalSeconds: 600,
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		concIDs = append(concIDs, s.ID)
	}

	clk.Advance(10 * time.Minute)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("concurrency RunOnce: %v", err)
	}

	// Exactly 2 of the 3 schedules launched (total launched = 2 + 2 = 4), and 1 skipped_concurrency_limit.
	ctrl.mu.Lock()
	totalLaunched := len(ctrl.launched)
	ctrl.mu.Unlock()
	if totalLaunched != 4 {
		t.Fatalf("total launched = %d, want 4 (2 rate + 2 concurrent)", totalLaunched)
	}
	concSkipped := 0
	for _, id := range concIDs {
		r, _, err := m.listScheduleRuns(ctx, tenant, id, model.Query{})
		if err != nil {
			t.Fatalf("list runs for %s: %v", id, err)
		}
		if len(r) > 0 && r[0].Outcome == ScheduleOutcomeSkippedConcurrencyLimit {
			concSkipped++
		}
	}
	if concSkipped != 1 {
		t.Fatalf("concurrency skipped count = %d, want 1", concSkipped)
	}

	// Part C: Security circuit breaker open refuses launch with skipped_circuit_open.
	ctrl.mu.Lock()
	ctrl.activeRuns = make(map[string]bool)
	ctrl.mu.Unlock()
	m.ScheduleSecurityBreaker = stubScheduleSecurityBreaker{open: true, reason: "repeated DLP findings"}
	secSched, err := m.createSchedule(ctx, tenant, ownerID, actor, model.ActorUser, CreateScheduleInput{
		Name:            "sec-gated-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Inspect repo",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 600,
	})
	if err != nil {
		t.Fatalf("create secSched: %v", err)
	}
	secRun, err := worker.FireNow(ctx, tenant, secSched)
	if err != nil {
		t.Fatalf("secSched FireNow: %v", err)
	}
	if secRun.Outcome != ScheduleOutcomeSkippedCircuitOpen {
		t.Fatalf("secRun outcome = %q, want %q", secRun.Outcome, ScheduleOutcomeSkippedCircuitOpen)
	}

	actions := collectScheduleAuditActions(t, st, tenant)
	if !slices.Contains(actions, auditScheduleCircuitTripped) {
		t.Fatalf("audit actions %v missing %q", actions, auditScheduleCircuitTripped)
	}
}

// UT-03: Injecting a storage/budget-checker error refuses launch
// (skipped_budget), auto-pauses after 3 consecutive trips, and never falls open.
func TestScheduleWorkerBudgetUnreadableFailsClosed(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	m, st, tenant, clk, ctrl := setupScheduleWorkerEnv(t, start)
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}
	ownerID := model.ID("user-budget-ut03")
	actor := "user:" + ownerID.String()

	m.ScheduleBudgetChecker = stubScheduleBudgetChecker{
		err: errors.New("budget store unavailable"),
	}

	sched, err := m.createSchedule(ctx, tenant, ownerID, actor, model.ActorUser, CreateScheduleInput{
		Name:            "budget-guarded-mission",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Run budget-guarded mission",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 600,
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	worker := m.ScheduleWorker()
	for i := 1; i <= 3; i++ {
		clk.Advance(10 * time.Minute)
		if err := worker.RunOnce(ctx); err != nil {
			t.Fatalf("RunOnce #%d: %v", i, err)
		}
	}

	ctrl.mu.Lock()
	launched := len(ctrl.launched)
	ctrl.mu.Unlock()
	if launched != 0 {
		t.Fatalf("launched = %d, want 0 when budget state is unreadable", launched)
	}

	runs, _, err := m.listScheduleRuns(ctx, tenant, sched.ID, model.Query{})
	if err != nil {
		t.Fatalf("listScheduleRuns: %v", err)
	}
	if len(runs) != 3 {
		t.Fatalf("schedule runs = %d, want 3", len(runs))
	}
	for _, r := range runs {
		if r.Outcome != ScheduleOutcomeSkippedBudget {
			t.Fatalf("run outcome = %q, want %q", r.Outcome, ScheduleOutcomeSkippedBudget)
		}
	}

	got, err := m.getSchedule(ctx, tenant, sched.ID)
	if err != nil {
		t.Fatalf("getSchedule: %v", err)
	}
	if got.State != ScheduleStatePaused || got.NextRunAt != "" {
		t.Fatalf("schedule after 3 budget trips: state=%q next_run_at=%q, want paused with empty next_run_at", got.State, got.NextRunAt)
	}

	actions := collectScheduleAuditActions(t, st, tenant)
	if !slices.Contains(actions, auditScheduleCircuitTripped) {
		t.Fatalf("audit actions %v missing %q", actions, auditScheduleCircuitTripped)
	}
	if !slices.Contains(actions, auditScheduleAutoPaused) {
		t.Fatalf("audit actions %v missing %q", actions, auditScheduleAutoPaused)
	}
}

func TestScheduleWorkerDeletedTemplateFailsClosed(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	m, st, tenant, clk, ctrl := setupScheduleWorkerEnv(t, start)
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}
	ownerID := model.ID("user-deleted-tpl")
	actor := "user:" + ownerID.String()

	tpl := seedMissionTemplateForTest(t, st, tenant,
		"Mission: Ephemeral Capped Template",
		"Template deleted after schedule creation.",
		tplBody{
			Policies: &tplPolicies{AllowedTools: []string{"Read"}},
			Settings: &tplSettings{PermissionMode: permModeDontAsk},
			Mission: &tplMission{
				DefaultPrompt:    "Check status",
				SuggestedCron:    "0 * * * *",
				MaxFiresPerDay:   1,
				MaxCostMicroUSD:  100_000,
				ReadOnlyEnforced: true,
			},
		},
	)

	sched, err := m.createSchedule(ctx, tenant, ownerID, actor, model.ActorUser, CreateScheduleInput{
		Name:            "deleted-tpl-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		TemplateRef:     tpl.ID,
		Prompt:          "Check status",
		PermissionMode:  permModeDontAsk,
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 600,
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	// Delete the linked template from the store.
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(templateKind)
		if err != nil {
			return err
		}
		return repo.Delete(ctx, model.ID(tpl.ID))
	}); err != nil {
		t.Fatalf("delete template: %v", err)
	}

	clk.Advance(10 * time.Minute)
	if err := m.ScheduleWorker().RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	ctrl.mu.Lock()
	launched := len(ctrl.launched)
	ctrl.mu.Unlock()
	if launched != 0 {
		t.Fatalf("launched = %d, want 0 when linked template was deleted", launched)
	}

	runs, _, err := m.listScheduleRuns(ctx, tenant, sched.ID, model.Query{})
	if err != nil || len(runs) != 1 || runs[0].Outcome != ScheduleOutcomeSkippedRateLimit {
		t.Fatalf("runs = %+v (err=%v), want 1 %q outcome", runs, err, ScheduleOutcomeSkippedRateLimit)
	}
}

type slowCompletedController struct {
	mu       sync.Mutex
	delay    time.Duration
	launched []string
}

func (c *slowCompletedController) IsRunActive(context.Context, model.TenantID, string) (bool, error) {
	return false, nil
}

func (c *slowCompletedController) CancelRun(context.Context, model.TenantID, string, auth.Principal) error {
	return nil
}

func (c *slowCompletedController) LaunchScheduledRun(context.Context, model.TenantID, Schedule, auth.Principal) (string, error) {
	if c.delay > 0 {
		time.Sleep(c.delay)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ref := fmt.Sprintf("run-concurrent-%d", len(c.launched)+1)
	c.launched = append(c.launched, ref)
	return ref, nil
}

func TestScheduleWorkerConcurrentFireNowSerializesBreakers(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	m, _, tenant, _, _ := setupScheduleWorkerEnv(t, start)
	ctrl := &slowCompletedController{delay: 5 * time.Millisecond}
	m.ScheduleRunController = ctrl
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}
	ownerID := model.ID("user-concurrent-firenow")
	actor := "user:" + ownerID.String()

	sched, err := m.createSchedule(ctx, tenant, ownerID, actor, model.ActorUser, CreateScheduleInput{
		Name:            "concurrent-capped-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Run capped job",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 600,
		MaxFiresPerDay:  2,
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	worker := m.ScheduleWorker()
	const callers = 8
	var (
		wg       sync.WaitGroup
		resMu    sync.Mutex
		outcomes = make(map[string]int)
	)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			run, ferr := worker.FireNow(ctx, tenant, sched)
			if ferr != nil {
				t.Errorf("FireNow error: %v", ferr)
				return
			}
			resMu.Lock()
			outcomes[run.Outcome]++
			resMu.Unlock()
		}()
	}
	wg.Wait()

	ctrl.mu.Lock()
	launched := len(ctrl.launched)
	ctrl.mu.Unlock()
	if launched != 2 {
		t.Fatalf("concurrent FireNow launched = %d, want exactly 2 (outcomes=%v)", launched, outcomes)
	}
	if outcomes[ScheduleOutcomeLaunched] != 2 || outcomes[ScheduleOutcomeSkippedRateLimit] != callers-2 {
		t.Fatalf("outcomes = %v, want 2 launched and %d skipped_rate_limit", outcomes, callers-2)
	}
}

func TestScheduleWorkerOverlapSkipEvaluatedBeforeBudgetBreakerAndCountsAllActiveRuns(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	m, st, tenant, clk, ctrl := setupScheduleWorkerEnv(t, start)
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}
	ownerID := model.ID("user-overlap-and-multi-active")
	actor := "user:" + ownerID.String()

	// Part A: ScheduleOverlapSkip runs BEFORE budget breaker so a failing budget
	// check never increments consecutive_errors or auto-pauses on overlap-skip.
	skipSched, err := m.createSchedule(ctx, tenant, ownerID, actor, model.ActorUser, CreateScheduleInput{
		Name:            "overlap-before-budget",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Check status",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 600,
		OverlapPolicy:   ScheduleOverlapSkip,
	})
	if err != nil {
		t.Fatalf("create skipSched: %v", err)
	}

	worker := m.ScheduleWorker()
	clk.Advance(10 * time.Minute)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("initial RunOnce: %v", err)
	}

	// Inject failing budget checker while first run is still active.
	m.ScheduleBudgetChecker = stubScheduleBudgetChecker{
		err: errors.New("temporary budget outage"),
	}
	for i := 0; i < 4; i++ {
		clk.Advance(10 * time.Minute)
		if err := worker.RunOnce(ctx); err != nil {
			t.Fatalf("overlap RunOnce #%d: %v", i+1, err)
		}
	}

	got, err := m.getSchedule(ctx, tenant, skipSched.ID)
	if err != nil {
		t.Fatalf("getSchedule: %v", err)
	}
	if got.State != ScheduleStateActive || got.ConsecutiveErrors != 0 {
		t.Fatalf("skipSched after overlap skips = (state=%q consecutive=%d), want active and 0", got.State, got.ConsecutiveErrors)
	}
	runs, _, err := m.listScheduleRuns(ctx, tenant, skipSched.ID, model.Query{Limit: 10})
	if err != nil || len(runs) == 0 || runs[0].Outcome != ScheduleOutcomeSkippedOverlap {
		t.Fatalf("latest skipSched run = %+v (err=%v), want %q", runs, err, ScheduleOutcomeSkippedOverlap)
	}

	// Part B: Multiple active runs from a schedule (beyond last_run_ref) are all
	// counted against concurrency limits.
	m.ScheduleBudgetChecker = nil
	m.ScheduleMaxConcurrentOwner = 2
	// Inject a second active historical run for skipSched (distinct from its last_run_ref).
	ctrl.mu.Lock()
	ctrl.activeRuns["run-older-still-active"] = true
	ctrl.mu.Unlock()
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		runRepo, err := sc.Ext(scheduleRunKind)
		if err != nil {
			return err
		}
		_, err = runRepo.Create(ctx, model.Record{
			colSchedRunScheduleID:   skipSched.ID.String(),
			colSchedRunScheduledFor: "historical-active-slot",
			colSchedRunRunRef:       "run-older-still-active",
			colSchedRunOutcome:      ScheduleOutcomeLaunched,
			colSchedRunDetail:       "",
			colSchedRunFiredAt:      model.NewTimestamp(clk.Now().Time()).String(),
		})
		return err
	}); err != nil {
		t.Fatalf("seed older active schedule_run: %v", err)
	}

	// Now owner has 2 active runs (skipSched's last_run_ref + run-older-still-active).
	// A second schedule for the same owner must trip skipped_concurrency_limit.
	secondSched, err := m.createSchedule(ctx, tenant, ownerID, actor, model.ActorUser, CreateScheduleInput{
		Name:            "second-owner-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Second job",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 600,
	})
	if err != nil {
		t.Fatalf("create secondSched: %v", err)
	}
	secondRun, err := worker.FireNow(ctx, tenant, secondSched)
	if err != nil {
		t.Fatalf("secondSched FireNow: %v", err)
	}
	if secondRun.Outcome != ScheduleOutcomeSkippedConcurrencyLimit {
		t.Fatalf("secondRun outcome = %q, want %q", secondRun.Outcome, ScheduleOutcomeSkippedConcurrencyLimit)
	}
}
