// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	coreruntime "github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
)

type scheduleTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *scheduleTestClock) Now() model.Timestamp {
	c.mu.Lock()
	defer c.mu.Unlock()
	return model.NewTimestamp(c.now)
}

func (c *scheduleTestClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type fakeScheduleLeader struct {
	active atomic.Bool
	epoch  atomic.Uint64
}

func (l *fakeScheduleLeader) IsLeader() bool                        { return l.active.Load() }
func (l *fakeScheduleLeader) Active() bool                          { return l.active.Load() }
func (l *fakeScheduleLeader) Run(context.Context) error             { return nil }
func (l *fakeScheduleLeader) Resign(context.Context) error          { l.active.Store(false); return nil }
func (l *fakeScheduleLeader) Epoch() uint64                         { return l.epoch.Load() }
func (l *fakeScheduleLeader) OnPromote(func(context.Context) error) {}

type fakeScheduleRunController struct {
	mu                sync.Mutex
	activeRuns        map[string]bool
	canceled          []string
	launched          []Schedule
	launchErr         error
	launchRunRefOnErr string
	nextCounter       int
}

func newFakeScheduleRunController() *fakeScheduleRunController {
	return &fakeScheduleRunController{activeRuns: make(map[string]bool)}
}

func (f *fakeScheduleRunController) IsRunActive(_ context.Context, _ model.TenantID, runRef string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.activeRuns[runRef], nil
}

func (f *fakeScheduleRunController) CancelRun(_ context.Context, _ model.TenantID, runRef string, _ auth.Principal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, runRef)
	delete(f.activeRuns, runRef)
	return nil
}

func (f *fakeScheduleRunController) LaunchScheduledRun(_ context.Context, _ model.TenantID, sched Schedule, _ auth.Principal) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.launchErr != nil {
		return f.launchRunRefOnErr, f.launchErr
	}
	f.nextCounter++
	ref := fmt.Sprintf("run-sched-%d", f.nextCounter)
	f.launched = append(f.launched, sched)
	f.activeRuns[ref] = true
	return ref, nil
}

type staticScheduleStopGate struct {
	stopped bool
	err     error
}

func (g staticScheduleStopGate) Check(context.Context, model.TenantID, StopDims) (StopDecision, error) {
	if g.err != nil {
		return StopDecision{}, g.err
	}
	return StopDecision{Stopped: g.stopped, StopRef: "stop-test"}, nil
}

func setupScheduleWorkerEnv(t *testing.T, startTime time.Time) (*Module, store.Store, model.TenantID, *scheduleTestClock, *fakeScheduleRunController) {
	t.Helper()
	clk := &scheduleTestClock{now: startTime.UTC()}
	ctrl := newFakeScheduleRunController()
	m := New(WithClock(clk))
	ctx := context.Background()
	st, err := openStore(ctx, t, m)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var org model.Org
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		var err error
		org, err = sys.CreateOrg(ctx, model.Org{Name: "acme", Slug: "acme", Status: model.StatusActive})
		return err
	}); err != nil {
		t.Fatalf("seed org: %v", err)
	}
	m.UseData(api.NewModuleData(st))
	m.ScheduleRunController = ctrl
	m.ScheduleEdition = func() string { return license.EditionEngineer }
	m.SchedulePollInterval = 10 * time.Millisecond
	m.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{org.TenantID}, nil
	}
	return m, st, org.TenantID, clk, ctrl
}

func collectScheduleAuditActions(t *testing.T, st store.Store, tenant model.TenantID) []string {
	t.Helper()
	var actions []string
	err := st.View(context.Background(), tenant, func(sc store.Scope) error {
		report, err := sc.Audit().Verify(context.Background(), 1)
		if err != nil {
			return err
		}
		if !report.OK {
			t.Errorf("audit chain verify failed: %+v", report)
		}
		return sc.Audit().Walk(context.Background(), 1, func(ev model.AuditEvent) error {
			actions = append(actions, ev.Action)
			return nil
		})
	})
	if err != nil {
		t.Fatalf("walk audit: %v", err)
	}
	return actions
}

func TestScheduleCadenceValidation(t *testing.T) {
	t.Run("valid cron and timezone", func(t *testing.T) {
		loc, expr, err := ValidateScheduleCadence(ScheduleKindCron, "0 8 * * 1,2,3,4,5", 0, "Europe/Madrid")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if loc.String() != "Europe/Madrid" || expr != "0 8 * * 1,2,3,4,5" {
			t.Fatalf("got (%s, %q)", loc, expr)
		}
		preview, err := PreviewNextScheduleRuns(ScheduleKindCron, expr, 0, "Europe/Madrid", time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC), 5)
		if err != nil || len(preview) != 5 {
			t.Fatalf("preview = %v, err = %v", preview, err)
		}
	})

	cases := []struct {
		name     string
		kind     string
		cronExpr string
		interval int64
		tz       string
	}{
		{"invalid cron fields", ScheduleKindCron, "0 8 * *", 0, "UTC"},
		{"cron below 5m floor every minute", ScheduleKindCron, "* * * * *", 0, "UTC"},
		{"cron below 5m floor every 2m", ScheduleKindCron, "*/2 * * * *", 0, "UTC"},
		{"cron with interval set", ScheduleKindCron, "*/5 * * * *", 300, "UTC"},
		{"interval below 5m floor", ScheduleKindInterval, "", 60, "UTC"},
		{"interval with cron set", ScheduleKindInterval, "*/5 * * * *", 300, "UTC"},
		{"invalid timezone", ScheduleKindInterval, "", 300, "Mars/Olympus"},
		{"local timezone rejected", ScheduleKindInterval, "", 300, "Local"},
		{"unknown kind", "once", "", 300, "UTC"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := ValidateScheduleCadence(tc.kind, tc.cronExpr, tc.interval, tc.tz); err == nil {
				t.Errorf("ValidateScheduleCadence(%q, %q, %d, %q) = nil, want error", tc.kind, tc.cronExpr, tc.interval, tc.tz)
			}
		})
	}
}

func TestScheduleWorkerOverlapSkipAndCancelPrevious(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	m, st, tenant, clk, ctrl := setupScheduleWorkerEnv(t, start)
	ownerID := model.NewID()
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	ctx := context.Background()
	skipSched, err := m.createSchedule(ctx, tenant, ownerID, "user:"+ownerID.String(), model.ActorUser, CreateScheduleInput{
		Name:            "skip-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Check status",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 300,
		OverlapPolicy:   ScheduleOverlapSkip,
	})
	if err != nil {
		t.Fatalf("create skip schedule: %v", err)
	}
	cancelSched, err := m.createSchedule(ctx, tenant, ownerID, "user:"+ownerID.String(), model.ActorUser, CreateScheduleInput{
		Name:            "cancel-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Rebuild digest",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 300,
		OverlapPolicy:   ScheduleOverlapCancelPrevious,
	})
	if err != nil {
		t.Fatalf("create cancel schedule: %v", err)
	}

	worker := m.ScheduleWorker()

	// Advance past first due slot: both schedules fire and remain active in ctrl.
	clk.Advance(6 * time.Minute)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	if len(ctrl.launched) != 2 {
		t.Fatalf("first tick launched %d runs, want 2", len(ctrl.launched))
	}

	// Advance past second due slot while both previous runs are still active.
	clk.Advance(6 * time.Minute)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// skip-job should NOT have launched a 2nd time; cancel-job should have canceled its previous run and launched again.
	if len(ctrl.launched) != 3 {
		t.Fatalf("second tick total launched = %d, want 3 (skip skipped, cancel relaunched)", len(ctrl.launched))
	}
	if len(ctrl.canceled) != 1 {
		t.Fatalf("canceled runs = %v, want 1 canceled previous run", ctrl.canceled)
	}

	skipRuns, _, err := m.listScheduleRuns(ctx, tenant, skipSched.ID, model.Query{Limit: 10})
	if err != nil || len(skipRuns) != 2 {
		t.Fatalf("skip runs = %d (err=%v), want 2", len(skipRuns), err)
	}
	if skipRuns[0].Outcome != ScheduleOutcomeSkippedOverlap {
		t.Fatalf("latest skip-job outcome = %q, want %q", skipRuns[0].Outcome, ScheduleOutcomeSkippedOverlap)
	}

	cancelRuns, _, err := m.listScheduleRuns(ctx, tenant, cancelSched.ID, model.Query{Limit: 10})
	if err != nil || len(cancelRuns) != 2 {
		t.Fatalf("cancel runs = %d (err=%v), want 2", len(cancelRuns), err)
	}
	if cancelRuns[0].Outcome != ScheduleOutcomeLaunched || cancelRuns[0].Detail == "" {
		t.Fatalf("latest cancel-job run = %+v, want launched with cancel detail", cancelRuns[0])
	}

	actions := collectScheduleAuditActions(t, st, tenant)
	hasFire, hasSkip := false, false
	for _, a := range actions {
		if a == auditScheduleFire {
			hasFire = true
		}
		if a == auditScheduleSkip {
			hasSkip = true
		}
	}
	if !hasFire || !hasSkip {
		t.Fatalf("audit actions = %v; want both %s and %s", actions, auditScheduleFire, auditScheduleSkip)
	}
}

func TestScheduleWorkerOwnerRemovalAutoRetires(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	m, st, tenant, clk, ctrl := setupScheduleWorkerEnv(t, start)
	ownerID := model.NewID()
	var ownerActive atomic.Bool
	ownerActive.Store(true)
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		if !ownerActive.Load() {
			return auth.Principal{}, false, nil
		}
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	ctx := context.Background()
	sched, err := m.createSchedule(ctx, tenant, ownerID, "user:"+ownerID.String(), model.ActorUser, CreateScheduleInput{
		Name:            "leaver-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Run audit",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 300,
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	// Simulate owner disabled/removed before the schedule fires.
	ownerActive.Store(false)
	clk.Advance(6 * time.Minute)
	if err := m.ScheduleWorker().RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if len(ctrl.launched) != 0 {
		t.Fatalf("launched %d runs after owner removed, want 0", len(ctrl.launched))
	}

	reloaded, err := m.getSchedule(ctx, tenant, sched.ID)
	if err != nil {
		t.Fatalf("get schedule: %v", err)
	}
	if reloaded.State != ScheduleStateOwnerRetired || reloaded.NextRunAt != "" {
		t.Fatalf("reloaded schedule = (state=%q, next=%q), want (%q, empty)", reloaded.State, reloaded.NextRunAt, ScheduleStateOwnerRetired)
	}

	actions := collectScheduleAuditActions(t, st, tenant)
	foundRetired := false
	for _, a := range actions {
		if a == auditScheduleOwnerRetired {
			foundRetired = true
		}
	}
	if !foundRetired {
		t.Fatalf("audit actions = %v; want %s", actions, auditScheduleOwnerRetired)
	}
}

func TestScheduleWorkerLeaderAndEditionGating(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	m, st, tenant, clk, ctrl := setupScheduleWorkerEnv(t, start)
	leader := &fakeScheduleLeader{}
	leader.active.Store(false) // start as standby
	m.ScheduleLeader = leader

	edition := license.EditionEngineer
	m.ScheduleEdition = func() string { return edition }
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	ctx := context.Background()
	ownerID := model.NewID()
	if _, err := m.createSchedule(ctx, tenant, ownerID, "user:"+ownerID.String(), model.ActorUser, CreateScheduleInput{
		Name:            "leader-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Check cluster",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 300,
	}); err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	clk.Advance(6 * time.Minute)
	worker := m.ScheduleWorker()

	// Standby leader must not fire.
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("standby RunOnce: %v", err)
	}
	if len(ctrl.launched) != 0 {
		t.Fatalf("standby launched %d runs, want 0", len(ctrl.launched))
	}

	// Promote leader, but downgrade license below Engineer: must not fire and must deduplicate edition_paused audit.
	leader.active.Store(true)
	edition = license.EditionCommunity
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("community RunOnce #1: %v", err)
	}
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("community RunOnce #2: %v", err)
	}
	if len(ctrl.launched) != 0 {
		t.Fatalf("below-engineer launched %d runs, want 0", len(ctrl.launched))
	}
	editionPausedCount := 0
	for _, a := range collectScheduleAuditActions(t, st, tenant) {
		if a == auditScheduleEditionPaused {
			editionPausedCount++
		}
	}
	if editionPausedCount != 1 {
		t.Fatalf("edition_paused audit events = %d, want 1 (deduplicated)", editionPausedCount)
	}

	// Upgrade back to Engineer: due schedule now fires.
	edition = license.EditionEngineer
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("engineer RunOnce: %v", err)
	}
	if len(ctrl.launched) != 1 {
		t.Fatalf("engineer leader launched %d runs, want 1", len(ctrl.launched))
	}
}

func TestScheduleWorkerKillSwitchAndAutoPauseCircuitBreaker(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	m, st, tenant, clk, ctrl := setupScheduleWorkerEnv(t, start)
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	ctx := context.Background()
	ownerID := model.NewID()
	sched, err := m.createSchedule(ctx, tenant, ownerID, "user:"+ownerID.String(), model.ActorUser, CreateScheduleInput{
		Name:            "breaker-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Check breaker",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 300,
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	worker := m.ScheduleWorker()

	// Kill switch skips cleanly without counting toward failure auto-pause.
	m.rt.StopGate = staticScheduleStopGate{stopped: true}
	clk.Advance(6 * time.Minute)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("kill-switch RunOnce: %v", err)
	}
	runs, _, err := m.listScheduleRuns(ctx, tenant, sched.ID, model.Query{Limit: 10})
	if err != nil || len(runs) != 1 || runs[0].Outcome != ScheduleOutcomeSkippedKillSwitch {
		t.Fatalf("kill-switch runs = %+v (err=%v), want 1 skipped_killswitch", runs, err)
	}

	// Lift kill switch and fail 5 consecutive launches -> schedule auto-pauses.
	m.rt.StopGate = allowStopGate{}
	ctrl.launchErr = errors.New("boom")
	for i := 0; i < scheduleAutoPauseThreshold; i++ {
		clk.Advance(6 * time.Minute)
		if err := worker.RunOnce(ctx); err != nil {
			t.Fatalf("failure tick %d: %v", i, err)
		}
	}
	after, err := m.getSchedule(ctx, tenant, sched.ID)
	if err != nil {
		t.Fatalf("get schedule: %v", err)
	}
	if after.State != ScheduleStatePaused || after.ConsecutiveErrors != scheduleAutoPauseThreshold {
		t.Fatalf("after 5 errors: state=%q consecutive=%d, want paused and %d", after.State, after.ConsecutiveErrors, scheduleAutoPauseThreshold)
	}
	foundAutoPaused := false
	for _, a := range collectScheduleAuditActions(t, st, tenant) {
		if a == auditScheduleAutoPaused {
			foundAutoPaused = true
		}
	}
	if !foundAutoPaused {
		t.Fatalf("expected %s audit event after consecutive failures", auditScheduleAutoPaused)
	}
}

func TestScheduleWorkerPauseResumeConcurrencySafety(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	m, _, _, _, _ := setupScheduleWorkerEnv(t, start)
	worker := m.ScheduleWorker()

	// Compile-time and runtime verification of core/runtime.Pausable.
	var p coreruntime.Pausable = worker
	ctx := context.Background()
	if err := worker.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !worker.Running() {
		t.Fatal("worker should report running after Start")
	}

	// Hammer Pause and Resume concurrently across many goroutines to prove
	// race-freedom and zero WaitGroup reuse panics under -race.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				if (id+i)%2 == 0 {
					_ = p.Pause(ctx)
				} else {
					_ = p.Resume(ctx)
				}
			}
		}(g)
	}
	wg.Wait()

	if err := p.Pause(ctx); err != nil {
		t.Fatalf("final Pause: %v", err)
	}
	if worker.Running() {
		t.Fatal("worker must not be running after Pause returns")
	}
	if err := p.Resume(ctx); err != nil {
		t.Fatalf("final Resume: %v", err)
	}
	if !worker.Running() {
		t.Fatal("worker should be running after Resume")
	}
	if err := worker.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if worker.Running() {
		t.Fatal("worker must not be running after Stop")
	}
}

func TestScheduleWorkerNilEditionFailsClosedToCommunity(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	m, st, tenant, clk, ctrl := setupScheduleWorkerEnv(t, start)
	m.ScheduleEdition = nil
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	ctx := context.Background()
	ownerID := model.NewID()
	if _, err := m.createSchedule(ctx, tenant, ownerID, "user:"+ownerID.String(), model.ActorUser, CreateScheduleInput{
		Name:            "unbound-edition-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Should not fire when edition func is nil",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 300,
	}); err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	worker := m.ScheduleWorker()
	if got := worker.liveEdition(); got != license.EditionCommunity {
		t.Fatalf("liveEdition() with nil ScheduleEdition = %q, want %q", got, license.EditionCommunity)
	}

	clk.Advance(6 * time.Minute)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce with nil ScheduleEdition: %v", err)
	}
	if len(ctrl.launched) != 0 {
		t.Fatalf("launched %d runs with nil ScheduleEdition, want 0", len(ctrl.launched))
	}
	foundPaused := false
	for _, a := range collectScheduleAuditActions(t, st, tenant) {
		if a == auditScheduleEditionPaused {
			foundPaused = true
		}
	}
	if !foundPaused {
		t.Fatalf("expected %s audit event when ScheduleEdition is nil", auditScheduleEditionPaused)
	}
}

func TestScheduleWorkerPendingPromptDeliveryAndErrorOutcome(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	m, _, tenant, clk, ctrl := setupScheduleWorkerEnv(t, start)
	ownerID := model.NewID()
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	// Verify deliverInitialPrompt delivers for both statePending and stateRunning,
	// and propagates delivery failures as errors.
	var delivered []string
	mc := moduleScheduleRunController{
		m: m,
		sendPrompt: func(_ context.Context, _ model.TenantID, runRef, text string) error {
			delivered = append(delivered, runRef+":"+text)
			return nil
		},
	}
	ctx := context.Background()
	sched := Schedule{ID: model.NewID(), Prompt: "Run nightly check"}
	if err := mc.deliverInitialPrompt(ctx, tenant, sched, runDTO{RunRef: "run-pending", State: statePending}); err != nil {
		t.Fatalf("deliverInitialPrompt(pending): %v", err)
	}
	if err := mc.deliverInitialPrompt(ctx, tenant, sched, runDTO{RunRef: "run-running", State: stateRunning}); err != nil {
		t.Fatalf("deliverInitialPrompt(running): %v", err)
	}
	if len(delivered) != 2 || delivered[0] != "run-pending:Run nightly check" || delivered[1] != "run-running:Run nightly check" {
		t.Fatalf("delivered = %v, want pending and running deliveries", delivered)
	}

	failingMC := moduleScheduleRunController{
		m: m,
		sendPrompt: func(context.Context, model.TenantID, string, string) error {
			return errors.New("engine stream closed")
		},
	}
	if err := failingMC.deliverInitialPrompt(ctx, tenant, sched, runDTO{RunRef: "run-fail", State: statePending}); err == nil {
		t.Fatal("deliverInitialPrompt(failing) = nil, want error")
	}

	// Verify worker records an error outcome when prompt delivery fails after run creation.
	created, err := m.createSchedule(ctx, tenant, ownerID, "user:"+ownerID.String(), model.ActorUser, CreateScheduleInput{
		Name:            "prompt-fail-job",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		Prompt:          "Run nightly check",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 300,
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	ctrl.launchRunRefOnErr = "run-created-then-failed"
	ctrl.launchErr = errors.New("scheduled run initial prompt delivery failed: engine stream closed")
	clk.Advance(6 * time.Minute)
	if err := m.ScheduleWorker().RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	runs, _, err := m.listScheduleRuns(ctx, tenant, created.ID, model.Query{Limit: 10})
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v (err=%v), want 1 error run", runs, err)
	}
	if runs[0].Outcome != ScheduleOutcomeError || runs[0].RunRef != "run-created-then-failed" || runs[0].Detail != "scheduled prompt delivery failed" {
		t.Fatalf("run = %+v, want outcome=error run_ref=run-created-then-failed detail='scheduled prompt delivery failed'", runs[0])
	}
}

// A start the launch refuses is recorded with the reason POST /runs gives the owner for the same
// start, and a spending limit reached is a budget skip; before, every 401 and 403 read «owner
// authority denied launch» and every other refusal «scheduled launch failed».
func TestScheduleWorkerRecordsTheTrueReasonOfARefusedStart(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	m, _, tenant, clk, ctrl := setupScheduleWorkerEnv(t, start)
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}
	ctx := context.Background()
	ownerID := model.NewID()
	sched, err := m.createSchedule(ctx, tenant, ownerID, "user:"+ownerID.String(), model.ActorUser, CreateScheduleInput{
		Name: "reasons", WorkspaceRef: "ws-1", Driver: "claude", Prompt: "check",
		ScheduleKind: ScheduleKindInterval, IntervalSeconds: 300,
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	for _, tc := range []struct {
		err     error
		outcome string
		detail  string
	}{
		{forbiddenErr("owner no longer holds permission to launch sessions"), ScheduleOutcomeDenied, "owner no longer holds permission to launch sessions"},
		{&runErr{http.StatusForbidden, "launch denied: emergency stop engaged"}, ScheduleOutcomeDenied, "launch denied: emergency stop engaged"},
		{&runErr{http.StatusTooManyRequests, "you have 2 sessions running, the most this server allows one person; stop one to start another"}, ScheduleOutcomeDenied, "you have 2 sessions running, the most this server allows one person; stop one to start another"},
		{ErrProfileNotFound, ScheduleOutcomeDenied, "provider profile not found"},
		{&runErr{http.StatusPaymentRequired, "launch denied: spend limit reached"}, ScheduleOutcomeSkippedBudget, "launch denied: spend limit reached"},
		{&runErr{http.StatusServiceUnavailable, "launch denied: session budget control unavailable (deny-closed)"}, ScheduleOutcomeError, "scheduled launch failed: launch denied: session budget control unavailable (deny-closed)"},
		{errors.New("dial unix /run/secret.sock: connection refused"), ScheduleOutcomeError, "scheduled launch failed"},
	} {
		ctrl.launchErr = tc.err
		clk.Advance(6 * time.Minute)
		run, ferr := m.ScheduleWorker().FireNow(ctx, tenant, sched)
		if ferr == nil {
			t.Fatalf("%v: FireNow = nil error, want the launch's refusal", tc.err)
		}
		if run.Outcome != tc.outcome || run.Detail != tc.detail {
			t.Errorf("%v: recorded %q %q, want %q %q", tc.err, run.Outcome, run.Detail, tc.outcome, tc.detail)
		}
		// Reset the consecutive count so the schedule is not auto-paused between cases.
		ctrl.launchErr = nil
		if _, err := m.ScheduleWorker().FireNow(ctx, tenant, sched); err != nil {
			t.Fatalf("clean start: %v", err)
		}
		ctrl.mu.Lock()
		ctrl.activeRuns = make(map[string]bool)
		ctrl.mu.Unlock()
	}
}

// A schedule paused (or retired) after the worker claimed it starts nothing: the worker
// reads it again and leaves it, so nothing is launched or minted for it. The owner's run-now
// still runs a paused schedule on their own sign-in, as it always did.
func TestScheduleWorkerStartsNothingForAScheduleNoLongerActive(t *testing.T) {
	start := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	m, _, tenant, _, ctrl := setupScheduleWorkerEnv(t, start)
	m.ScheduleOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}
	ctx := context.Background()
	ownerID := model.NewID()
	sched, err := m.createSchedule(ctx, tenant, ownerID, "user:"+ownerID.String(), model.ActorUser, CreateScheduleInput{
		Name: "paused after claim", WorkspaceRef: "ws-1", Driver: "claude", Prompt: "check",
		ScheduleKind: ScheduleKindInterval, IntervalSeconds: 300,
	})
	if err != nil {
		t.Fatal(err)
	}
	claimed := sched // as the worker's claim read it: active
	if _, err := m.pauseSchedule(ctx, tenant, sched.ID, "user:"+ownerID.String(), model.ActorUser); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ScheduleWorker().executeClaimed(ctx, tenant, claimed, "2026-12-20T10:05:00Z"); err == nil {
		t.Fatal("the worker started a schedule paused after its claim")
	}
	ctrl.mu.Lock()
	launched := ctrl.nextCounter
	ctrl.mu.Unlock()
	if launched != 0 {
		t.Fatalf("%d launches for a paused schedule", launched)
	}
	if run, err := m.ScheduleWorker().FireNow(ctx, tenant, claimed); err != nil || run.Outcome != ScheduleOutcomeLaunched {
		t.Fatalf("owner's run-now of a paused schedule = %+v, %v; want launched as before", run, err)
	}
}
