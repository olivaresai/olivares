// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// runtime_killswitch.go is the ACTIVE half of the estate kill-switch over
// operated sessions: the "para" the prompt asks for. Every other actuation surface in
// the product is block-on-next-action only (the StopGate denies a NEW fire/open/apply),
// because those modules do not own a long-running handle to in-flight work. Sessions is
// different — it OWNS the supervised `claude` process (Process.Stop) — so an emergency
// stop can TERMINATE a running session, not merely block the next launch.
//
// Mechanism: a periodic sweep re-reads the live registry and consults the SAME StopGate
// the launch pre-flight uses (the governance kill-switch state). A run that is now
// under a stop (estate, or its agent graduation) is terminated; a StopGate read error is
// treated as STOPPED (deny-closed, the StopGate contract). It composes with the inline
// PEP, which already denies every tool-call a still-running session attempts under a stop
// — so a stopped session is neutralized at the tool boundary IMMEDIATELY and its process
// is reclaimed within one sweep interval (the documented, bounded latency). Recovery is
// the governed dual-control re-enable; the sweep never resurrects a run that a stop ended.
// A run it ended only because the stop could not be read is another case: nobody stopped it,
// so it goes on once the stop is read again and none covers it (continueUnreadStops).

// startStopSweep launches the shared active lifecycle sweep when kill-switch
// checking, owner-standing checks or optional idle reclamation are bound. It
// runs under a background context (NOT Start's ctx) so it outlives the boot call, and is
// canceled by Stop. Idempotent: a second call without a Stop is a no-op.
func (m *Module) startStopSweep() {
	if m.rt == nil {
		return
	}
	m.mu.Lock()
	if m.rt.sweepCancel != nil || (m.rt.stopSweepInterval <= 0 && m.rt.SessionAccessCheck == nil && m.rt.idleAutoStopPolicy == nil) {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.rt.sweepCancel = cancel
	interval := m.rt.stopSweepInterval
	// Owner passes are scheduled every five seconds even when emergency-stop
	// sweeping is disabled. Keep one timer and preserve the kill-switch cadence.
	if m.rt.SessionAccessCheck != nil && (interval <= 0 || interval > 5*time.Second) {
		interval = 5 * time.Second
	}
	if every := m.rt.idleSweepEvery(); m.rt.idleAutoStopPolicy != nil && (interval <= 0 || interval > every) {
		interval = every
	}
	m.mu.Unlock()
	go m.runStopSweep(ctx, interval)
	if m.log != nil {
		m.log.Info("sessions: active access and emergency-stop sweep started", "interval", interval.String())
	}
}

// SetSessionAccessCheck binds the owner-access check under the module lock the
// sweep reads it with. Bind before Start: a rebind after Start replaces a bound
// check from the next owner pass, but does not start owner passes that were off.
func (m *Module) SetSessionAccessCheck(check func(context.Context, model.TenantID, string) (auth.SessionScope, string, error)) {
	m.mu.Lock()
	m.SessionAccessCheck = check
	m.mu.Unlock()
}

// SetLaunchCredentialRelease binds the withdrawal of a run's own launch credential, under
// the module lock a run's end reads it with.
func (m *Module) SetLaunchCredentialRelease(release func(context.Context, model.TenantID, string) error) {
	m.mu.Lock()
	m.LaunchCredentialRelease = release
	m.mu.Unlock()
}

func (m *Module) launchCredentialRelease() func(context.Context, model.TenantID, string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.LaunchCredentialRelease
}

func (m *Module) sessionAccessCheck() func(context.Context, model.TenantID, string) (auth.SessionScope, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.SessionAccessCheck
}

// stopStopSweep cancels the sweep loop (called from Stop).
func (m *Module) stopStopSweep() {
	m.mu.Lock()
	cancel := m.rt.sweepCancel
	m.rt.sweepCancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// runStopSweep uses one timer for the lifecycle checks. It schedules their exact due
// times, so the owner cadence never rounds or delays a configured emergency check.
func (m *Module) runStopSweep(ctx context.Context, interval time.Duration) {
	now := time.Now()
	var nextAccess, nextKill, nextIdle time.Time
	if m.idleAutoStopPolicy() != nil {
		nextIdle = now.Add(m.rt.idleSweepEvery())
	}
	if m.sessionAccessCheck() != nil {
		nextAccess = now.Add(interval)
	}
	if m.rt.stopSweepInterval > 0 {
		nextKill = now.Add(m.rt.stopSweepInterval)
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	var ownerDone, idleDone <-chan struct{}
	for {
		next := nextAccess
		if next.IsZero() || (!nextKill.IsZero() && nextKill.Before(next)) {
			next = nextKill
		}
		if next.IsZero() || (!nextIdle.IsZero() && nextIdle.Before(next)) {
			next = nextIdle
		}
		timer.Reset(time.Until(next))
		select {
		case <-ctx.Done():
			return
		case <-idleDone:
			idleDone = nil
		case <-ownerDone:
			ownerDone = nil
		case now = <-timer.C:
			if !nextIdle.IsZero() && !now.Before(nextIdle) {
				if idleDone == nil {
					done := make(chan struct{})
					idleDone = done
					go func() { defer close(done); m.sweepIdleAutoStop(ctx) }()
				}
				nextIdle = advanceStopSweep(nextIdle, m.rt.idleSweepEvery())
			}
			if !nextKill.IsZero() && !now.Before(nextKill) {
				m.sweepKillSwitch(ctx)
				m.continueUnreadStops(ctx)
				nextKill = advanceStopSweep(nextKill, m.rt.stopSweepInterval)
			}
			if !nextAccess.IsZero() && !now.Before(nextAccess) {
				// A slow owner read must not block an emergency deadline. At most
				// one pass runs; missed owner ticks never accumulate queued work.
				if ownerDone == nil {
					done := make(chan struct{})
					ownerDone = done
					go func() {
						defer close(done)
						m.sweepSessionAccess(ctx)
					}()
				}
				nextAccess = advanceStopSweep(nextAccess, interval)
			}
		}
	}
}

// Skip missed deadlines without replacing either check's configured cadence.
func advanceStopSweep(next time.Time, interval time.Duration) time.Time {
	now := time.Now()
	if !next.After(now) {
		next = next.Add((now.Sub(next)/interval + 1) * interval)
	}
	return next
}

const ownerAccessReadGrace = 5 * time.Minute

// ownerAccessReadBudget is the time one owner read has once it holds the store's connection;
// ownerAccessWaitCeiling bounds the whole check, the wait for that connection included.
const (
	ownerAccessReadBudget  = 5 * time.Second
	ownerAccessWaitCeiling = time.Minute
)

// stopForEndedAccess is the one stop of a live run whose owner's access ended: the owner
// pass of this sweep and the removal of a person (endRemovedPerson) both call it. A proven
// offboard is already a terminal cause: the exact generation gets bounded graceful teardown
// (StopForAccessEnded, recorded as stopped with "Access ended for …"), and when that scoped
// admission is unavailable the fallback keeps the same cause on the captured process. It
// starts the stop and returns; it touches no worktree or file of the run.
func (m *Module) stopForEndedAccess(ctx context.Context, lr *liveRun, scope auth.SessionScope, user string) {
	stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	err := m.StopForAccessEnded(stopCtx, scope, user)
	stopCancel()
	if err != nil {
		m.terminateForRuntimeAccessFailure(lr, "Access ended for "+accessLossUser(user), accessStopOwnerEnded)
	}
}

// sweepSessionAccess checks idle as well as active runs without holding registry
// locks over store reads. A proven withdrawal stops immediately; read failures
// retry with backoff for a bounded grace. Admission still requires a valid read.
func (m *Module) sweepSessionAccess(ctx context.Context) {
	check := m.sessionAccessCheck()
	if check == nil {
		return
	}
	for _, lr := range m.rt.snapshotLive() {
		startedAt := m.now()
		lr.mu.Lock()
		skip := lr.stopRequested || lr.finalized || startedAt.Before(lr.ownerAccessRetryAt)
		lr.mu.Unlock()
		if skip {
			continue
		}
		// The read has five seconds of its own once it has the store (store.WithReadBudget):
		// the wait for the store's connection behind the engine's own writes is not the
		// owner's standing failing to answer. The minute bounds a store that never answers.
		checkCtx, cancel := context.WithTimeout(ctx, ownerAccessWaitCeiling)
		checkCtx = store.WithReadBudget(checkCtx, ownerAccessReadBudget)
		scope, user, err := check(checkCtx, lr.tenant, lr.runRef)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, auth.ErrSessionAccessEnded) {
			m.stopForEndedAccess(ctx, lr, scope, user)
			continue
		}
		if errors.Is(err, auth.ErrSessionCredentialExpired) {
			stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			err = m.StopForCredentialExpiry(stopCtx, scope)
			stopCancel()
			if err != nil {
				m.terminateForRuntimeAccessFailure(lr, auth.SessionCredentialExpiryReason, accessStopCredentialExpired)
			}
			continue
		}
		lr.mu.Lock()
		if lr.stopRequested || lr.finalized {
			lr.mu.Unlock()
			continue
		}
		// An external PEP or a legacy run may have no owner scope in this
		// issuer. That is neither an unavailable standing read nor withdrawal.
		// Credential admission still refuses this unauthenticated result.
		if err == nil || errors.Is(err, auth.ErrSessionOwnerUnbound) {
			lr.ownerAccessFailureSince = time.Time{}
			lr.ownerAccessRetryAt = time.Time{}
			lr.ownerAccessAttempts = 0
			lr.mu.Unlock()
			// The owner still stands; what a grant gave the session is asked too: a person
			// who left the group the grant was made to, or a grant past its end date, stops
			// the session that holds it (session_secret_leave.go). So is the folder the
			// session works in (session_folder_hold.go).
			if !m.stopForLostSecret(ctx, lr) {
				m.sweepLostFolder(ctx, lr)
			}
			continue
		}
		now := m.now()
		if lr.ownerAccessFailureSince.IsZero() {
			lr.ownerAccessFailureSince = now
		}
		lr.ownerAccessAttempts++
		attempt := lr.ownerAccessAttempts
		graceEnd := lr.ownerAccessFailureSince.Add(ownerAccessReadGrace)
		expired := !now.Before(graceEnd)
		backoff := 5 * time.Second
		for n := 1; n < attempt && backoff < 30*time.Second; n++ {
			backoff *= 2
		}
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
		lr.ownerAccessRetryAt = now.Add(backoff)
		if lr.ownerAccessRetryAt.After(graceEnd) {
			lr.ownerAccessRetryAt = graceEnd
		}
		lr.mu.Unlock()
		m.warnf("sessions: owner access check failed", "run_ref", lr.runRef, "attempt", attempt, "cause", errorCause(err, "read_failed"))
		if expired {
			m.terminateForRuntimeAccessFailure(lr, "owner access could not be checked for 5 minutes", accessStopNone)
		}
	}
}

// sweepKillSwitch terminates every live run now frozen by an emergency stop. It snapshots
// the registry (the StopGate read + Process.Stop must not run under the registry lock),
// skips runs already stopping/finalized, and treats a StopGate error as stopped.
func (m *Module) sweepKillSwitch(ctx context.Context) {
	for _, lr := range m.rt.snapshotLive() {
		lr.mu.Lock()
		skip := lr.stopRequested || lr.finalized
		lr.mu.Unlock()
		if skip {
			continue
		}
		dims := lr.stopDims
		dims.RunRef, dims.AgentRef = lr.runRef, lr.agentRef
		dec, err := m.rt.StopGate.Check(ctx, lr.tenant, dims)
		if err == nil && !dec.Stopped {
			continue
		}
		stopRef := dec.StopRef
		if err != nil {
			// Deny-closed: an unreadable stop state never means "keep running".
			stopRef = stopStateUnreadable
		}
		m.terminateForKillSwitch(ctx, lr, stopRef)
	}
}

// stopStateUnreadable is the stop reference of a run that ended because the emergency stop could not
// be read, for example while the database was away.
const stopStateUnreadable = "state-unreadable"

// stopUnreadReason is the reason of such a run. It is one of the engine's own (endedByTheEngine), so
// the run goes on by itself as after a restart: this server continues it (continueUnreadStops), or the
// next start does.
const stopUnreadReason = "the server could not read the emergency stop and stopped the session; resume the session to continue"

// stopCoversReason is the reason of such a run that a stop covers when the stops can be read again: it
// stays stopped as if that stop had ended it.
const stopCoversReason = "an emergency stop covers the session; resume the session when it is lifted"

// unreadStop is a run that ended because the emergency stop could not be read, and what the stop is
// asked about it.
type unreadStop struct {
	tenant   model.TenantID
	runRef   string
	launchID model.ID
	dims     StopDims
	tries    int // how often the engine's resume was asked for it (unreadStopTries)
}

// unreadStopTries is how many emergency checks ask the engine's resume for a run while the database
// fails it: five minutes of them. The next start of the server asks again.
const unreadStopTries = 20

// continueUnreadStops continues the runs that sweepKillSwitch ended because it could not read the
// emergency stop, once it can be read again and none covers them. The engine's own resume does it, with
// its gates, its launcher and its memory budget. A run that a stop covers by then stays stopped. One
// whose row does not say yet that it ended is asked again at the next sweep, and so is one that the
// resume could not read or write because the database failed it once more (unreadStopTries).
func (m *Module) continueUnreadStops(ctx context.Context) {
	m.rt.mu.Lock()
	waiting := slices.Collect(maps.Values(m.rt.unreadStops))
	m.rt.mu.Unlock()
	if len(waiting) == 0 || m.rt.leads.refusal() != nil {
		return
	}
	ready := map[model.TenantID][]unreadStop{}
asking:
	for _, run := range waiting {
		row, err := m.loadRun(ctx, run.tenant, run.runRef)
		if runMissing(err) {
			m.forgetUnreadStop(run)
			continue
		}
		if err != nil {
			break asking // the database is away again: the next emergency check does not wait for the others
		}
		state := row.String(colState)
		if (state == statePending || state == stateRunning) && row.String(colRuntimeLaunchID) == run.launchID.String() {
			continue
		}
		if state != stateStopped || !endedByTheEngine(row.String(colReason)) {
			m.forgetUnreadStop(run) // a person continued it, stopped it or removed it
			continue
		}
		dec, err := m.rt.StopGate.Check(ctx, run.tenant, run.dims)
		switch {
		case err != nil:
			break asking
		case dec.Stopped:
			if m.holdUnderEmergencyStop(ctx, run.tenant, run.runRef) {
				m.forgetUnreadStop(run)
			}
		default:
			ready[run.tenant] = append(ready[run.tenant], run)
		}
	}
	// Only for them: another session that the engine stopped was asked for at the start, and a gate that
	// refused it then is not asked again at every emergency check.
	only := map[string]bool{}
	for tenant, runs := range ready {
		for _, run := range runs {
			only[liveKey(tenant, run.runRef)] = true
		}
	}
	if len(ready) == 0 || !m.resumeEngineStoppedRuns(slices.Collect(maps.Keys(ready)), only) {
		return
	}
	for _, runs := range ready {
		for _, run := range runs {
			m.triedUnreadStop(run)
		}
	}
}

// triedUnreadStop counts one more try of the engine's resume for run, which forgets the run by itself
// once it has an answer for it, and drops the run after the last one.
func (m *Module) triedUnreadStop(run unreadStop) {
	m.rt.mu.Lock()
	defer m.rt.mu.Unlock()
	key := liveKey(run.tenant, run.runRef)
	waits, ok := m.rt.unreadStops[key]
	if !ok || waits.launchID != run.launchID {
		return
	}
	if waits.tries++; waits.tries >= unreadStopTries {
		delete(m.rt.unreadStops, key)
		return
	}
	m.rt.unreadStops[key] = waits
}

// unreadStopOf is the entry of a run that waits for continueUnreadStops, and the zero value for any other.
func (m *Module) unreadStopOf(tenant model.TenantID, runRef string) unreadStop {
	m.rt.mu.Lock()
	defer m.rt.mu.Unlock()
	return m.rt.unreadStops[liveKey(tenant, runRef)]
}

// holdUnderEmergencyStop keeps a run that waits for the engine's resume stopped under the emergency stop
// that covers it now, as a person's stop of it does.
func (m *Module) holdUnderEmergencyStop(ctx context.Context, tenant model.TenantID, runRef string) bool {
	release, err := m.lockRunControl(ctx, tenant, runRef)
	if err != nil {
		return false
	}
	defer release()
	row, err := m.loadRun(ctx, tenant, runRef)
	if err == nil {
		err = m.cancelEngineResume(withRevocation(ctx, RevokedEmergencyStop), tenant, runRef, model.ActorSystem, model.ActorSystem, stopCoversReason, row)
	}
	if err != nil && ctx.Err() == nil {
		m.warnf("sessions: could not record that an emergency stop covers a stopped session", "run_ref", runRef, "err", redactErr(err))
	}
	return err == nil
}

// forgetUnreadStop drops run, unless a later launch of it waits in its place.
func (m *Module) forgetUnreadStop(run unreadStop) {
	m.rt.mu.Lock()
	defer m.rt.mu.Unlock()
	if key := liveKey(run.tenant, run.runRef); m.rt.unreadStops[key].launchID == run.launchID {
		delete(m.rt.unreadStops, key)
	}
}

// snapshotLive returns a point-in-time copy of the live handles so the caller can act on
// each without holding the registry lock across a blocking Process.Stop.
func (rt *runtimeState) snapshotLive() []*liveRun {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := make([]*liveRun, 0, len(rt.live))
	for _, lr := range rt.live {
		out = append(out, lr)
	}
	return out
}

// terminateForKillSwitch stops one run under an emergency stop. It serializes with
// operator stop/resume/cleanup on this run (the per-run op lock), re-checks the run is
// still fresh inside the lock (no double-stop), records a system-attributed 'stopping'
// transition naming the kill-switch (the evidence leg), then signals the process group.
// It does NOT wait for finalize — the bridge records the terminal 'stopped' transition
// asynchronously, like an operator stop.
func (m *Module) terminateForKillSwitch(ctx context.Context, lr *liveRun, stopRef string) {
	lr.checkpoints.controlWaits() // a message's running snapshot does not hold the stop (lockRunControl)
	release := m.rt.lockRun(liveKey(lr.tenant, lr.runRef))
	lr.checkpoints.controlHolds()
	defer release()
	lr.mu.Lock()
	if lr.stopRequested || lr.finalized {
		lr.mu.Unlock()
		return
	}
	lr.stopRequested = true // finalize will record 'stopped' (intentional), not 'failed'
	lr.revoked = RevokedEmergencyStop
	unread := unreadStop{tenant: lr.tenant, runRef: lr.runRef, launchID: lr.launchID, dims: lr.stopDims}
	unread.dims.RunRef, unread.dims.AgentRef = lr.runRef, lr.agentRef
	// A limit that the session has just reached, or a secret that its launcher has just lost, writes its
	// reason before it asks for the stop (stopPipelineRun, stopForReason). That reason stays, and nothing
	// continues the session.
	continues := stopRef == stopStateUnreadable && lr.stopReason == ""
	if continues {
		lr.stopReason = stopUnreadReason
	}
	lr.mu.Unlock()
	if continues {
		m.rt.mu.Lock()
		m.rt.unreadStops[liveKey(lr.tenant, lr.runRef)] = unread
		m.rt.mu.Unlock()
	}
	if _, err := m.transition(ctx, lr.tenant, lr.runRef, transitionInput{
		event: "stopping", actor: model.ActorSystem, actorKind: model.ActorSystem,
		detail: "emergency stop (kill switch " + stopRef + ")",
		guard:  guardRuntimeLaunch(lr.launchID),
	}); err != nil {
		m.warnf("kill-switch sweep: could not record stopping transition (stopping anyway)", "run_ref", lr.runRef, "err", redactErr(err))
	}
	if err := secretSafeCredentialError("session process kill-switch stop", lr.stopProcess(ctx)); err != nil {
		m.warnf("kill-switch sweep: process stop failed", "run_ref", lr.runRef)
	}
	if err := m.revokeLiveRuntimeCredentials(ctx, lr); err != nil {
		m.warnf("kill-switch sweep: runtime credential revocation incomplete", "run_ref", lr.runRef)
	}
	m.warnf("session terminated by kill-switch", "run_ref", lr.runRef, "stop", stopRef)
}

// errorCause is err's class for a log line. A store or authority error may carry
// paths or credentials in its text, so only its class is logged; otherwise names
// any other failure.
func errorCause(err error, otherwise string) string {
	switch {
	case errors.Is(err, auth.ErrSessionAccessEnded):
		return "access_ended"
	case errors.Is(err, auth.ErrSessionCredentialExpired):
		return "credential_expired"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return otherwise
}

// LiveStopDims is the stop subject of a running session: who launched it, their groups,
// its provider references and its node. The per-call credential check asks it so a
// scoped stop (A9 row 9.2) refuses the session's next tool call at once, before the
// sweep reclaims the process. ok is false for a run this engine does not hold.
func (m *Module) LiveStopDims(tenant model.TenantID, runRef string) (StopDims, bool) {
	if m.rt == nil {
		return StopDims{}, false
	}
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		return StopDims{}, false
	}
	lr.mu.Lock()
	defer lr.mu.Unlock()
	dims := lr.stopDims
	dims.RunRef, dims.AgentRef = lr.runRef, lr.agentRef
	return dims, true
}

// LiveRunTempDir returns the private TMPDIR currently mounted inside a live confined
// session's mount namespace (empty when the run is not live or not confined).
func (m *Module) LiveRunTempDir(tenant model.TenantID, runRef string) string {
	if m == nil || m.rt == nil {
		return ""
	}
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok || lr == nil {
		return ""
	}
	if td, ok := lr.proc.(interface{ TempDir() string }); ok {
		return td.TempDir()
	}
	return ""
}
