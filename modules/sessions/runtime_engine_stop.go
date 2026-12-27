// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

const (
	// sigtermExit is the exit code of a tool that ends itself on SIGTERM (128 + 15), and
	// signaledExit the one of a tool that a signal ended.
	sigtermExit  = 143
	signaledExit = -1
	// engineStopGrace is how long the end of a tool that a signal ended, and that nobody here
	// asked to stop, waits for the engine's own stop on a host that says it stays up.
	engineStopGrace = 2 * time.Second
	// hostStoppingTimeout bounds the question to the host.
	hostStoppingTimeout = 10 * time.Second
	// droppedApprovalWindow is how long before its session's end a waiting call can have gone
	// away and still be one that end took with it.
	droppedApprovalWindow = 10 * time.Second
)

// droppedApproval is a request whose waiting call went away before anybody answered it.
type droppedApproval struct {
	ref string
	at  time.Time
}

// BeginStop says the engine is stopping. Serve calls it on the stop signal, before any
// listener drains; Stop calls it for an engine nobody drained. From here on a session that
// ends was ended by this stop (engineEnded), and the requests of the tool calls that wait on
// a person's approval are closed while the calls still wait, so that the run, its next
// continuation and the request itself say that the restart closed it. A request that already
// has its answer keeps it.
func (m *Module) BeginStop(ctx context.Context) {
	if m == nil || m.rt == nil {
		return
	}
	m.rt.stoppingOnce.Do(func() {
		close(m.rt.stopping)
		for _, lr := range m.rt.snapshotLive() {
			m.cutWaitingApprovals(ctx, lr)
		}
	})
}

// engineStopping reports whether BeginStop ran.
func (m *Module) engineStopping() bool {
	select {
	case <-m.rt.stopping:
		return true
	default:
		return false
	}
}

// cutWaitingApprovals closes the requests a live run waits on. The turn is recorded cut with
// them: the tool is still told that its call was refused and could end the turn as if it
// were complete, and then nobody would take the call up again.
func (m *Module) cutWaitingApprovals(ctx context.Context, lr *liveRun) {
	lr.mu.Lock()
	waits := len(lr.pendingApprovals) > 0 && !lr.finalized && !lr.stopRequested && !lr.launchFailed
	lr.mu.Unlock()
	if !waits {
		return
	}
	rec, err := m.loadRun(ctx, lr.tenant, lr.runRef)
	if err != nil {
		m.warnf("sessions: the approval requests of a run the engine stops could not be read", "run_ref", lr.runRef, "err", redactErr(err))
		return
	}
	if m.cutRunApprovals(ctx, lr.tenant, rec, model.ActorSystem, model.ActorSystem) {
		m.recordApprovalCut(ctx, lr)
	}
}

// recordApprovalCut notes that the engine's stop closed a request lr waited on.
func (m *Module) recordApprovalCut(ctx context.Context, lr *liveRun) {
	lr.mu.Lock()
	lr.approvalCut = true
	lr.mu.Unlock()
	if err := m.settleRunTurns(ctx, lr, "cut", "", true); err != nil {
		m.warnf("sessions: the turn of a run the engine stops could not be recorded as cut yet", "run_ref", lr.runRef, "err", redactErr(err))
	}
}

// cutDroppedApprovals is cutWaitingApprovals for a session the host ended before the engine
// began to stop: its waiting calls die with it and withdraw their requests by themselves, the
// ones that have done so and the ones about to.
func (m *Module) cutDroppedApprovals(ctx context.Context, lr *liveRun, endedAt time.Time) {
	lr.mu.Lock()
	dropped := lr.droppedApprovals
	lr.droppedApprovals = nil
	for _, wait := range lr.pendingApprovals {
		dropped = append(dropped, droppedApproval{ref: wait.ref, at: endedAt})
	}
	lr.mu.Unlock()
	for _, d := range dropped {
		if endedAt.Sub(d.at) <= droppedApprovalWindow {
			m.cutApproval(ctx, lr, d.ref)
		}
	}
}

// cutApproval closes one request of lr that the engine's stop leaves without its call.
func (m *Module) cutApproval(ctx context.Context, lr *liveRun, ref string) {
	if m.rt.CutApproval == nil {
		return
	}
	cut, err := m.rt.CutApproval(ctx, lr.tenant, ref, model.ActorSystem, model.ActorSystem)
	if err != nil {
		m.warnf("sessions: an approval request the engine's stop cut could not be closed", "run_ref", lr.runRef, "err", redactErr(err))
	}
	if cut {
		m.recordApprovalCut(ctx, lr)
	}
}

// engineEnded reports whether the end of lr's process is the engine's own stop. Every end is,
// once the engine is stopping. A tool that ended before that, and that nobody here asked to
// stop, may be the first the host ends as it goes down: systemd stops the user manager that
// holds the session's scope and the engine's service at the same time, in no order. Its exit
// code does not say so: on SIGTERM Claude Code ends with 143 and Codex with 0. So the host is
// asked whether it is going down; when it is not and a signal ended the tool, the engine's own
// stop has engineStopGrace to arrive. The run stays running meanwhile, and an engine that is
// killed first finds it at its next start as a run it left behind.
func (m *Module) engineEnded(lr *liveRun, exit int) bool {
	lr.mu.Lock()
	asked, reason := lr.finalized || lr.stopRequested, lr.stopReason
	lr.mu.Unlock()
	if asked {
		return stoppedByTheEngine(reason)
	}
	if m.engineStopping() {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostStoppingTimeout)
	defer cancel()
	host := make(chan bool, 1)
	go func() { host <- m.rt.hostStopping(ctx) }()
	grace := time.NewTimer(m.rt.stopGrace)
	defer grace.Stop()
	for answered, waited := false, exit != sigtermExit && exit != signaledExit; !answered || !waited; {
		select {
		case <-m.rt.stopping:
			return true
		case down := <-host:
			if down {
				return true
			}
			answered = true
		case <-grace.C:
			waited = true
		}
	}
	return false
}

// markEngineStop marks lr as stopped by the engine, unless a stop somebody asked for came
// first. The caller holds lr.mu.
func (lr *liveRun) markEngineStop() {
	if lr.finalized || lr.stopRequested && !stoppedByTheEngine(lr.stopReason) {
		return
	}
	lr.stopRequested, lr.stopReason = true, engineStoppedReason
	if lr.approvalCut {
		lr.stopReason = engineStoppedApprovalCutReason
	}
}
