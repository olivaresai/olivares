// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	coreruntime "github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
)

const defaultSchedulePollInterval = 15 * time.Second

// ScheduleRunController abstracts checking, canceling, and launching runs for
// recurring session schedules. Production uses the module's standard managed-run
// path; tests can substitute a deterministic controller.
type ScheduleRunController interface {
	IsRunActive(ctx context.Context, tenant model.TenantID, runRef string) (bool, error)
	CancelRun(ctx context.Context, tenant model.TenantID, runRef string, owner auth.Principal) error
	LaunchScheduledRun(ctx context.Context, tenant model.TenantID, sched Schedule, owner auth.Principal) (string, error)
}

type trackedScheduledRun struct {
	scheduleID model.ID
	ownerID    model.ID
}

// ScheduleWorker runs recurring session schedules on the active cluster leader.
// It implements core/runtime.Pausable with per-generation exit channels serialized
// under lifecycleMu so Pause and Resume are race-free and never reuse a WaitGroup.
type ScheduleWorker struct {
	m            *Module
	pollInterval time.Duration
	nodeID       string

	lifecycleMu sync.Mutex
	running     bool
	stopped     bool
	cancel      context.CancelFunc
	done        chan struct{}

	editionMu     sync.Mutex
	editionPaused map[model.TenantID]bool

	execMu      sync.Mutex
	tenantLocks map[model.TenantID]*sync.Mutex

	trackedMu   sync.Mutex
	trackedRuns map[model.TenantID]map[string]trackedScheduledRun

	manualSeq atomic.Uint64
}

var (
	_ coreruntime.Pausable = (*ScheduleWorker)(nil)
	_ coreruntime.Pausable = (*Module)(nil)
)

// NewScheduleWorker builds a recurring-schedule worker bound to m.
func NewScheduleWorker(m *Module) *ScheduleWorker {
	interval := defaultSchedulePollInterval
	nodeID := "local"
	if m != nil && m.Dependencies != nil {
		if m.SchedulePollInterval > 0 {
			interval = m.SchedulePollInterval
		}
		if strings.TrimSpace(m.ScheduleNodeID) != "" {
			nodeID = strings.TrimSpace(m.ScheduleNodeID)
		}
	}
	return &ScheduleWorker{
		m:             m,
		pollInterval:  interval,
		nodeID:        nodeID,
		editionPaused: make(map[model.TenantID]bool),
		tenantLocks:   make(map[model.TenantID]*sync.Mutex),
		trackedRuns:   make(map[model.TenantID]map[string]trackedScheduledRun),
	}
}

func (w *ScheduleWorker) lockTenant(tenant model.TenantID) func() {
	w.execMu.Lock()
	if w.tenantLocks == nil {
		w.tenantLocks = make(map[model.TenantID]*sync.Mutex)
	}
	mu, ok := w.tenantLocks[tenant]
	if !ok {
		mu = &sync.Mutex{}
		w.tenantLocks[tenant] = mu
	}
	w.execMu.Unlock()

	mu.Lock()
	return mu.Unlock
}

func (w *ScheduleWorker) trackLaunchedRun(tenant model.TenantID, runRef string, schedID, ownerID model.ID) {
	ref := strings.TrimSpace(runRef)
	if ref == "" {
		return
	}
	w.trackedMu.Lock()
	defer w.trackedMu.Unlock()
	if w.trackedRuns == nil {
		w.trackedRuns = make(map[model.TenantID]map[string]trackedScheduledRun)
	}
	byTenant, ok := w.trackedRuns[tenant]
	if !ok {
		byTenant = make(map[string]trackedScheduledRun)
		w.trackedRuns[tenant] = byTenant
	}
	byTenant[ref] = trackedScheduledRun{
		scheduleID: schedID,
		ownerID:    ownerID,
	}
}

func (w *ScheduleWorker) untrackRun(tenant model.TenantID, runRef string) {
	w.trackedMu.Lock()
	defer w.trackedMu.Unlock()
	if byTenant, ok := w.trackedRuns[tenant]; ok {
		delete(byTenant, runRef)
	}
}

func (w *ScheduleWorker) snapshotTrackedRuns(tenant model.TenantID) map[string]trackedScheduledRun {
	w.trackedMu.Lock()
	defer w.trackedMu.Unlock()
	byTenant, ok := w.trackedRuns[tenant]
	if !ok || len(byTenant) == 0 {
		return nil
	}
	out := make(map[string]trackedScheduledRun, len(byTenant))
	for k, v := range byTenant {
		out[k] = v
	}
	return out
}

// Start launches the recurring-schedule tick loop unless already running or stopped.
func (w *ScheduleWorker) Start(_ context.Context) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if w.stopped || w.running {
		return nil
	}
	w.startLocked()
	return nil
}

func (w *ScheduleWorker) startLocked() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	w.running = true
	w.cancel = cancel
	w.done = done
	go w.loop(ctx, done)
}

// Pause stops the recurring-schedule loop and waits until the active generation
// exits (or ctx expires) so no tick runs while the module is dormant.
func (w *ScheduleWorker) Pause(ctx context.Context) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if !w.running {
		return nil
	}
	if w.cancel != nil {
		w.cancel()
		w.cancel = nil
	}
	done := w.done
	if done == nil {
		w.running = false
		return nil
	}
	select {
	case <-done:
		w.running = false
		w.done = nil
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Resume restarts the recurring-schedule loop when the module is active again.
// If a prior Pause returned early on context cancellation, Resume waits for that
// generation's channel to close before launching the next generation.
func (w *ScheduleWorker) Resume(ctx context.Context) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if w.stopped {
		return nil
	}
	if w.running {
		if w.cancel != nil {
			// Already running cleanly.
			return nil
		}
		// Previous Pause canceled the loop but returned before it drained.
		if w.done != nil {
			select {
			case <-w.done:
				w.done = nil
				w.running = false
			case <-ctx.Done():
				return ctx.Err()
			}
		} else {
			w.running = false
		}
	}
	w.startLocked()
	return nil
}

// Stop permanently shuts down the scheduler worker and waits for the active
// generation to exit.
func (w *ScheduleWorker) Stop(ctx context.Context) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	w.stopped = true
	if w.cancel != nil {
		w.cancel()
		w.cancel = nil
	}
	done := w.done
	if done == nil {
		w.running = false
		return nil
	}
	select {
	case <-done:
		w.running = false
		w.done = nil
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Running reports whether a worker generation is currently active.
func (w *ScheduleWorker) Running() bool {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	return w.running && w.cancel != nil
}

func (w *ScheduleWorker) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := w.RunOnce(ctx); err != nil && ctx.Err() == nil && w.m != nil {
				w.m.warnf("sessions: recurring schedule tick failed", "err", redactErr(err))
			}
		}
	}
}

// RunOnce executes one leader-gated, edition-gated scheduling pass across all
// configured tenants.
func (w *ScheduleWorker) RunOnce(ctx context.Context) error {
	if w == nil || w.m == nil || w.m.Data == nil {
		return nil
	}
	if !w.isLeaderActive(ctx) {
		return nil
	}
	tenants, err := w.tenants(ctx)
	if err != nil || len(tenants) == 0 {
		return err
	}
	if !license.EditionCovers(w.liveEdition(), license.EditionEngineer) {
		w.recordEditionPaused(ctx, tenants)
		return nil
	}
	w.clearEditionPaused()

	for _, tenant := range tenants {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		claimed, err := w.m.claimDueSchedules(ctx, tenant, w.m.now(), w.nodeID, scheduleDefaultLease*time.Second, scheduleClaimBatchLimit)
		if err != nil {
			w.m.warnf("sessions: due schedules could not be claimed", "tenant", tenant.String(), "err", redactErr(err))
			continue
		}
		for _, item := range claimed {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, err := w.executeClaimed(ctx, tenant, item.Schedule, item.ScheduledFor); err != nil {
				w.m.warnf("sessions: scheduled run execution failed", "tenant", tenant.String(), "schedule_id", item.Schedule.ID, "err", redactErr(err))
			}
		}
	}
	return nil
}

// FireNow triggers an immediate out-of-band launch for one schedule through the
// exact same authority, kill-switch, overlap, breaker, launch, and audit path
// as the worker.
func (w *ScheduleWorker) FireNow(ctx context.Context, tenant model.TenantID, sched Schedule) (ScheduleRun, error) {
	if sched.State == ScheduleStateOwnerRetired {
		return ScheduleRun{}, conflictErr("schedule cannot run because its owner account was retired")
	}
	scheduledFor := fmt.Sprintf("manual:%s:%d", model.NewTimestamp(w.m.now().UTC()).String(), w.manualSeq.Add(1))
	return w.execute(ctx, tenant, sched, scheduledFor, true)
}

func (w *ScheduleWorker) executeClaimed(ctx context.Context, tenant model.TenantID, sched Schedule, scheduledFor string) (ScheduleRun, error) {
	return w.execute(ctx, tenant, sched, scheduledFor, false)
}

// execute runs one start of sched. manual is the owner's run-now, which starts on their own
// sign-in: it runs a paused schedule, as it always did. The worker's start (manual false)
// starts only a schedule that is active as it reads it now, so a schedule paused, retired or
// deleted after its claim starts nothing and has nothing minted for it.
func (w *ScheduleWorker) execute(ctx context.Context, tenant model.TenantID, sched Schedule, scheduledFor string, manual bool) (ScheduleRun, error) {
	ctx = withScheduleWorkerNode(ctx, w.nodeID)
	// Only the launch runs as its caller (run-now, on the owner's own sign-in). The checks and
	// the record of a start read the organization's templates, its other schedules' runs and
	// this one's history, which the Scope of a person placed in a department does not hold:
	// they use the engine's authority, which is all the worker's own start has.
	asCaller := ctx
	ctx = launchConfig(ctx)
	unlock := w.lockTenant(tenant)
	defer unlock()

	if w.m != nil && w.m.Data != nil {
		fresh, gerr := w.m.getSchedule(ctx, tenant, sched.ID)
		if gerr != nil {
			return ScheduleRun{}, gerr
		}
		if fresh.State == ScheduleStateOwnerRetired {
			return ScheduleRun{}, conflictErr("schedule cannot run because its owner account was retired")
		}
		if !manual && fresh.State != ScheduleStateActive {
			return ScheduleRun{}, conflictErr("schedule is paused")
		}
		sched = fresh
	}

	now := w.m.now().UTC()
	owner, active, err := w.resolveOwner(ctx, tenant, sched.OwnerUserID)
	if err != nil {
		run, _, rerr := w.m.recordScheduleRunOutcome(ctx, tenant, sched.ID, scheduledFor, "", ScheduleOutcomeError, "owner authority check failed", now)
		if rerr != nil {
			return ScheduleRun{}, rerr
		}
		return run, err
	}
	if !active {
		if rerr := w.m.retireScheduleOwner(ctx, tenant, sched.ID, scheduledFor, now); rerr != nil {
			return ScheduleRun{}, rerr
		}
		return ScheduleRun{
			ScheduleID:   sched.ID,
			ScheduledFor: scheduledFor,
			Outcome:      ScheduleOutcomeDenied,
			Detail:       "owner account removed or disabled",
			FiredAt:      model.NewTimestamp(now).String(),
		}, nil
	}

	// Kill-switch pre-flight (deny-closed on StopGate error).
	if w.m.rt != nil && w.m.rt.StopGate != nil {
		dims := StopDims{
			OwnerRef:  sched.OwnerUserID.String(),
			GroupRefs: owner.GroupsIn(tenant),
		}
		if sched.Driver != "" {
			dims.ProviderRefs = append(dims.ProviderRefs, sched.Driver)
		}
		if sched.ProviderRef != "" {
			dims.ProviderRefs = append(dims.ProviderRefs, sched.ProviderRef)
		}
		dec, serr := w.m.rt.StopGate.Check(ctx, tenant, dims)
		if serr != nil || dec.Stopped {
			detail := "emergency stop active"
			if serr != nil {
				detail = "emergency stop state unreadable"
			}
			run, _, rerr := w.m.recordScheduleRunOutcome(ctx, tenant, sched.ID, scheduledFor, "", ScheduleOutcomeSkippedKillSwitch, detail, now)
			return run, rerr
		}
	}

	// The organization's rules for schedules, as they are now: a schedule saved before a rule
	// was set is held to it too.
	if err := w.checkScheduleRules(ctx, tenant, sched, manual, now); err != nil {
		return w.recordRuleRefusal(ctx, tenant, sched, scheduledFor, now, err)
	}

	ctrl := w.controller()

	// Evaluate overlap-skip BEFORE proactive breakers so an expected overlap-skip
	// never trips budget/concurrency counters or falsely auto-pauses the schedule.
	previousLive := false
	if sched.LastRunRef != "" {
		live, lerr := ctrl.IsRunActive(ctx, tenant, sched.LastRunRef)
		if lerr != nil {
			run, _, rerr := w.m.recordScheduleRunOutcome(ctx, tenant, sched.ID, scheduledFor, "", ScheduleOutcomeError, "failed to inspect previous run state", now)
			if rerr != nil {
				return ScheduleRun{}, rerr
			}
			return run, lerr
		}
		previousLive = live
		if previousLive && sched.OverlapPolicy == ScheduleOverlapSkip {
			run, _, rerr := w.m.recordScheduleRunOutcome(ctx, tenant, sched.ID, scheduledFor, "", ScheduleOutcomeSkippedOverlap, "previous run still active", now)
			return run, rerr
		}
	}

	// Proactive daily rate, concurrency, budget, and security circuit breakers (fail-closed).
	if bOutcome, bDetail, tripped := w.checkProactiveBreakers(ctx, tenant, sched, owner, ctrl, now); tripped {
		run, _, rerr := w.m.recordScheduleRunOutcome(ctx, tenant, sched.ID, scheduledFor, "", bOutcome, bDetail, now)
		return run, rerr
	}

	detail := ""
	if previousLive {
		if cerr := ctrl.CancelRun(ctx, tenant, sched.LastRunRef, owner); cerr != nil {
			run, _, rerr := w.m.recordScheduleRunOutcome(ctx, tenant, sched.ID, scheduledFor, "", ScheduleOutcomeError, "failed to cancel overlapping previous run", now)
			if rerr != nil {
				return ScheduleRun{}, rerr
			}
			return run, cerr
		}
		detail = "canceled overlapping previous run"
	}

	runRef, lerr := ctrl.LaunchScheduledRun(asCaller, tenant, sched, owner)
	if lerr != nil {
		outcome, reason := scheduleLaunchRefusal(lerr, runRef)
		run, _, rerr := w.m.recordScheduleRunOutcome(ctx, tenant, sched.ID, scheduledFor, runRef, outcome, reason, now)
		if rerr != nil {
			return ScheduleRun{}, rerr
		}
		return run, lerr
	}
	w.trackLaunchedRun(tenant, runRef, sched.ID, sched.OwnerUserID)
	run, _, rerr := w.m.recordScheduleRunOutcome(ctx, tenant, sched.ID, scheduledFor, runRef, ScheduleOutcomeLaunched, detail, now)
	return run, rerr
}

// scheduleWorkerNodeKey carries, on the context of one start, the node whose schedule
// worker makes it: the audit of the start names it.
type scheduleWorkerNodeKey struct{}

func withScheduleWorkerNode(ctx context.Context, node string) context.Context {
	return context.WithValue(ctx, scheduleWorkerNodeKey{}, node)
}

func scheduleWorkerNode(ctx context.Context) string {
	node, _ := ctx.Value(scheduleWorkerNodeKey{}).(string)
	return node
}

// scheduledStartDetail is the session ledger's line for a start a schedule made.
func scheduledStartDetail(s *OwnerScheduledLaunch) string {
	if s == nil {
		return ""
	}
	name := s.ScheduleName
	if strings.TrimSpace(name) == "" {
		name = s.ScheduleRef
	}
	return "started by schedule " + name
}

// scheduleLaunchRefusal is the record of a start that did not happen: its outcome and the
// reason the schedule's owner reads. A refusal is named in the words POST /runs gives the
// person for the same start (the owner's lost right, the folder, the profile, the model, a
// limit, an emergency stop, an approval the start needs), never one reason for all of them.
// A spending limit reached (402) is a budget skip, which pauses the schedule after three in a
// row; any other refusal (4xx) is a denial. A launch that failed for another cause keeps that
// cause in the log, and a session that started without its prompt says so.
func scheduleLaunchRefusal(err error, runRef string) (outcome, detail string) {
	var re *runErr
	switch {
	case runRef != "":
		return ScheduleOutcomeError, "scheduled prompt delivery failed"
	case !errors.As(err, &re) || strings.TrimSpace(re.msg) == "":
		return ScheduleOutcomeError, "scheduled launch failed"
	case re.status == http.StatusPaymentRequired:
		return ScheduleOutcomeSkippedBudget, re.msg
	case re.status >= 400 && re.status < 500:
		return ScheduleOutcomeDenied, re.msg
	default:
		return ScheduleOutcomeError, "scheduled launch failed: " + re.msg
	}
}

func (w *ScheduleWorker) isLeaderActive(ctx context.Context) bool {
	if w.m == nil {
		return true
	}
	if w.m.rt != nil && w.m.rt.leads.refusal() != nil {
		return false // no session may start here now
	}
	elector := w.m.elector()
	if elector == nil {
		return true
	}
	if !elector.Active() {
		return false
	}
	if fencer, ok := elector.(store.EpochFencer); ok {
		if _, err := fencer.FencedEpoch(ctx); err != nil {
			return false
		}
	}
	return true
}

func (w *ScheduleWorker) liveEdition() string {
	if w.m != nil && w.m.Dependencies != nil && w.m.ScheduleEdition != nil {
		return w.m.ScheduleEdition()
	}
	return license.EditionCommunity
}

func (w *ScheduleWorker) tenants(ctx context.Context) ([]model.TenantID, error) {
	if w.m != nil && w.m.Dependencies != nil && w.m.ApprovalRecoveryTenants != nil {
		return w.m.ApprovalRecoveryTenants(ctx)
	}
	return nil, nil
}

func (w *ScheduleWorker) recordEditionPaused(ctx context.Context, tenants []model.TenantID) {
	w.editionMu.Lock()
	defer w.editionMu.Unlock()
	for _, tenant := range tenants {
		if w.editionPaused[tenant] {
			continue
		}
		w.editionPaused[tenant] = true
		_ = w.m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			return appendScheduleAudit(ctx, sc, model.ActorSystem, model.ActorSystem, auditScheduleEditionPaused, "", map[string]any{
				"edition": w.liveEdition(),
				"reason":  "edition_below_engineer",
			})
		})
	}
}

func (w *ScheduleWorker) clearEditionPaused() {
	w.editionMu.Lock()
	defer w.editionMu.Unlock()
	if len(w.editionPaused) > 0 {
		w.editionPaused = make(map[model.TenantID]bool)
	}
}

func (w *ScheduleWorker) resolveOwner(ctx context.Context, tenant model.TenantID, ownerUserID model.ID) (auth.Principal, bool, error) {
	if w.m != nil && w.m.Dependencies != nil && w.m.ScheduleOwnerResolver != nil {
		return w.m.ScheduleOwnerResolver(ctx, tenant, ownerUserID)
	}
	if w.m != nil && w.m.Standing != nil {
		standings, err := w.m.Standing.Standing(ctx, tenant, []model.ID{ownerUserID})
		if err != nil {
			return auth.Principal{}, false, err
		}
		st, ok := standings[ownerUserID]
		if !ok || !st.Exists || !st.Member || st.Refusal() != nil || st.Retirement == model.RetirementRetired {
			return auth.Principal{}, false, nil
		}
	}
	if w.m != nil && w.m.TenantPeople != nil {
		people, err := w.m.TenantPeople(ctx, tenant)
		if err != nil {
			return auth.Principal{}, false, err
		}
		for _, p := range people {
			if p.Principal.UserID == ownerUserID {
				return p.Principal, true, nil
			}
		}
		return auth.Principal{}, false, nil
	}
	return auth.Principal{}, false, errors.New("schedule owner resolver is not configured")
}

func (w *ScheduleWorker) controller() ScheduleRunController {
	if w.m != nil && w.m.Dependencies != nil && w.m.ScheduleRunController != nil {
		return w.m.ScheduleRunController
	}
	return moduleScheduleRunController{m: w.m}
}

type moduleScheduleRunController struct {
	m          *Module
	sendPrompt func(ctx context.Context, tenant model.TenantID, runRef, text string) error
}

func (c moduleScheduleRunController) IsRunActive(ctx context.Context, tenant model.TenantID, runRef string) (bool, error) {
	rec, err := c.m.loadRun(ctx, tenant, runRef)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	state := rec.String(colState)
	return state == stateRunning || state == statePending || state == stateWaitingApproval, nil
}

func (c moduleScheduleRunController) CancelRun(ctx context.Context, tenant model.TenantID, runRef string, owner auth.Principal) error {
	_, err := c.m.stopRun(ctx, tenant, runRef, owner.Actor(), owner.ActorKind())
	return err
}

// errScheduleWithoutTemplateSecrets refuses the secrets of a template the schedule does not name.
var errScheduleWithoutTemplateSecrets = forbiddenErr(
	"this schedule gives its sessions no secret because it names no session template; set the template that names the secrets on the schedule")

func (c moduleScheduleRunController) LaunchScheduledRun(ctx context.Context, tenant model.TenantID, sched Schedule, owner auth.Principal) (string, error) {
	if c.m.WorkAuthorizer != nil {
		// An owner placed in a department starts the session in it, as POST /runs asks.
		resource := auth.ResourceFor(permRunWrite)
		resource.WorkspaceID, _ = owner.ConfinedWorkspaceIn(tenant)
		dec := c.m.WorkAuthorizer.Authorize(ctx, auth.Request{
			Principal:  owner,
			Tenant:     tenant,
			Permission: permRunWrite,
			Resource:   resource,
		})
		if !dec.Allow {
			return "", forbiddenErr("owner no longer holds permission to launch sessions")
		}
	}
	launchCtx := withEngineResume(ctx, owner)
	providerProfileRef := sched.ProviderRef
	if providerProfileRef == "" && sched.Driver != "" {
		driver, _, err := resolveDriver(sched.Driver)
		if err != nil {
			return "", err
		}
		mode := launchOwnKey
		if c.m.WorkAuthorizer != nil && c.m.WorkAuthorizer.Authorize(launchCtx, auth.Request{
			Principal:  owner,
			Tenant:     tenant,
			Permission: permProfileWrite,
			Resource:   auth.ResourceFor(permProfileWrite),
		}).Allow {
			mode = launchResolve
		}
		got, err := c.m.decideLaunch(launchCtx, api.ModuleContext{Tenant: tenant, Principal: owner}, driver, mode)
		if err != nil {
			return "", err
		}
		providerProfileRef = got.Profile.Ref
	}
	runName, err := c.m.freeDerivedRunName(launchCtx, tenant, runNameOwner{launcher: idText(owner.UserID), claim: owner.Actor()}, sched.Name)
	if err != nil {
		return "", err
	}
	permMode := strings.TrimSpace(sched.PermissionMode)
	if canon, ok := canonicalSchedulePermissionMode(permMode); ok && canon != "" {
		permMode = canon
	}
	params := CreateRunParams{
		queuedCredential:   auth.QueuedCredential{UserID: owner.UserID},
		Name:               runName,
		WorkspaceRef:       sched.WorkspaceRef,
		PermissionMode:     permMode,
		Model:              sched.Model,
		TemplateID:         sched.TemplateRef,
		ProviderProfileRef: providerProfileRef,
		CostCapMicroUSD:    sched.MaxCostMicroUSD,
		Actor:              owner.Actor(),
		ActorKind:          owner.ActorKind(),
		AgentRef:           owner.AgentIdentity,
		// No ScheduledLaunch: that provenance marks a launch no person makes (a governed
		// cron period of orchestration, started as its owner agent on a second
		// administrator's approval). A session schedule's start is its owner's: the
		// launch gate takes the owner as the launcher (withEngineResume above), every
		// check a person's start passes runs for them at each start, on their rights as
		// they are now, and only then does the credential issuer mint, for this one run,
		// the owner's schedule-launch credential (OwnerScheduledLaunch).
		ownerSchedule: &OwnerScheduledLaunch{
			ScheduleRef: sched.ID.String(), ScheduleName: sched.Name,
			OwnerUserID: owner.UserID, Node: scheduleWorkerNode(ctx),
		},
		asks: c.m.principalAsks(launchCtx, tenant, owner),
	}
	if sched.MaxSessionDurationMinutes > 0 {
		params.TimeoutSeconds = float64(sched.MaxSessionDurationMinutes * 60)
	}
	if sched.TemplateRef == "" {
		// The template the owner's department adds may name secrets, and nobody was asked about
		// them when the schedule was made (CreateScheduleInput.secretStepUp).
		params.asks.secretStepUp = func() error { return errScheduleWithoutTemplateSecrets }
	}
	dto, err := c.m.createRun(launchCtx, tenant, params)
	if err != nil {
		return "", err
	}
	if err := c.deliverInitialPrompt(launchCtx, tenant, sched, dto); err != nil {
		return dto.RunRef, err
	}
	return dto.RunRef, nil
}

func (c moduleScheduleRunController) deliverInitialPrompt(ctx context.Context, tenant model.TenantID, sched Schedule, dto runDTO) error {
	if (dto.State != stateRunning && dto.State != statePending) || strings.TrimSpace(sched.Prompt) == "" {
		return nil
	}
	send := c.sendPrompt
	if send == nil {
		send = c.m.sendTextInput
	}
	if perr := send(ctx, tenant, dto.RunRef, sched.Prompt); perr != nil {
		c.m.warnf("sessions: scheduled run initial prompt delivery failed",
			"schedule_id", sched.ID.String(), "run_ref", dto.RunRef, "err", redactErr(perr))
		return fmt.Errorf("scheduled run initial prompt delivery failed: %w", perr)
	}
	return nil
}

// ScheduleWorker returns this module's recurring-schedule worker, initializing it on first access.
func (m *Module) ScheduleWorker() *ScheduleWorker {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.scheduler == nil {
		m.scheduler = NewScheduleWorker(m)
	}
	return m.scheduler
}

// Pause implements core/runtime.Pausable for the sessions module, pausing background
// recurring-schedule ticks cleanly while the module is dormant.
func (m *Module) Pause(ctx context.Context) error {
	m.mu.Lock()
	w := m.scheduler
	m.mu.Unlock()
	if w != nil {
		return w.Pause(ctx)
	}
	return nil
}

// Resume implements core/runtime.Pausable for the sessions module, resuming
// background recurring-schedule ticks when the module is active again.
func (m *Module) Resume(ctx context.Context) error {
	m.mu.Lock()
	w := m.scheduler
	m.mu.Unlock()
	if w != nil {
		return w.Resume(ctx)
	}
	return nil
}
