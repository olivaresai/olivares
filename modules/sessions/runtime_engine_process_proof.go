// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// engineResumeHeldDetail is the run ledger's line, and the log's, when the engine's own
// resume cannot establish that the process the run left behind is gone.
const engineResumeHeldDetail = "the cut turn was not continued: the process the stopped engine left running could not be confirmed ended; it is tried again at the next start, or a person can resume the session"

// lostProcessEndWait bounds how long the engine's resume waits for an ended process to go.
const lostProcessEndWait = 5 * time.Second

// lostProcessGone establishes, before the engine's own resume launches a successor, that the
// process a run left behind is gone. It reads the run as a person's removal does
// (removalProcessOf): only a run whose exit was never observed, with a recorded identity of
// the launch that observation retired, has a process to prove gone. When that very process
// still runs on this node it is ended (endProcessTree, which checks the identity again, so a
// reused pid is never signaled) and the resume waits for it to go. Once it is gone the
// run's ledger records process_not_found, as the removal records it. ok is false when the
// process still runs or this node cannot read it: the run then stays stopped by the engine,
// and the ledger and the log say why in one sentence.
//
// A run with no identity of its launch (a container's or a remote node's run, a platform
// that cannot read processes, a row older than the identity) resumes as before: this node
// has nothing to prove its absence with, and an identity of another launch is never ended.
func (m *Module) lostProcessGone(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind string) (bool, error) {
	gone, err := m.endLeftProcess(ctx, tenant, runRef, false)
	if err != nil || gone {
		return gone, err
	}
	m.warnf("sessions: "+engineResumeHeldDetail, "tenant", tenant.String(), "run_ref", runRef)
	if _, err := m.transition(ctx, tenant, runRef, transitionInput{event: "continuation_held", actor: actor, actorKind: actorKind, keepReason: true, detail: engineResumeHeldDetail}); err != nil {
		m.warnf("sessions: the held continuation could not be recorded", "run_ref", runRef, "err", redactErr(err))
	}
	return false, nil
}

// endLeftProcess ends the process the run left behind and establishes that it is gone, as
// lostProcessGone describes, without deciding anything about a resume: the engine's resume
// and a person's stop of a run the engine stopped both call it. gone is false when that
// process still runs or this node cannot read it.
//
// strict is a stop's proof: a run whose exit was never observed and that has no recorded
// identity of the retired launch (a container's or a remote node's run, a failed capture)
// has a process this node can neither find nor end, so it is not gone. Without strict
// (the engine's own resume) such a run reads as gone, as lostProcessGone describes.
func (m *Module) endLeftProcess(ctx context.Context, tenant model.TenantID, runRef string, strict bool) (bool, error) {
	id, launch, presence, err := m.lostProcessOf(ctx, tenant, runRef, nil, strict)
	if err != nil || presence == processGone {
		return err == nil, err
	}
	if presence == processPresent {
		if err := endProcessTree(id); err != nil {
			m.warnf("sessions: could not end the process a stopped engine left running", "run_ref", runRef, "err", redactErr(err))
		}
		presence = m.awaitProcessGone(ctx, id)
		if presence == processGone {
			_, _, presence, err = m.lostProcessOf(ctx, tenant, runRef, &launch, strict)
			if err != nil {
				return false, err
			}
			if presence == processGone {
				return true, nil
			}
		}
	}
	return false, ctx.Err()
}

// endUnconfirmedStops is the part of every start's recovery that does not depend on a run
// resuming: for each run a person stopped while the process a crashed engine left behind
// could not be confirmed ended (leftProcessUnconfirmedReason), it ends that process again,
// under the run's lock, and once it is gone the run reads as stopped on request. A run whose
// process still cannot be confirmed keeps its reason and is tried at the next start.
func (m *Module) endUnconfirmedStops(ctx context.Context, tenant model.TenantID) {
	rows, err := m.stoppedRunsWhere(ctx, tenant, eq(colReason, leftProcessUnconfirmedReason))
	if err != nil && ctx.Err() == nil {
		m.warnf("sessions: cannot list the stopped runs whose left-behind process is not confirmed ended; they are tried at the next start",
			"tenant", tenant.String(), "err", redactErr(err))
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		runRef := row.String(colRunRef)
		release, err := m.lockRunControl(ctx, tenant, runRef)
		if err != nil {
			continue
		}
		if err := m.endUnconfirmedStop(ctx, tenant, runRef); err != nil && ctx.Err() == nil {
			m.warnf("sessions: a stopped run's left-behind process is not confirmed ended; it is tried again at the next start",
				"tenant", tenant.String(), "run_ref", runRef, "err", redactErr(err))
		}
		release()
	}
}

// endUnconfirmedStop is endUnconfirmedStops for one run, under its lock.
func (m *Module) endUnconfirmedStop(ctx context.Context, tenant model.TenantID, runRef string) error {
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil || rec.String(colState) != stateStopped || rec.String(colReason) != leftProcessUnconfirmedReason {
		return err
	}
	gone, err := m.endLeftProcess(ctx, tenant, runRef, true)
	if err != nil || !gone {
		return err
	}
	_, err = m.transition(ctx, tenant, runRef, transitionInput{event: "resume_cancelled", actor: model.ActorSystem, actorKind: model.ActorSystem, detail: stopReasonOf("", "")}) //nolint:misspell // stored value, kept for compatibility
	return err
}

// lostProcessOf reads, in one transaction, the run's process as lostProcessGone describes,
// and records process_not_found when that process is gone. A run with no process to prove
// gone reads as processGone with nothing recorded, except under strict (see endLeftProcess),
// where an unobserved exit without a recorded identity of its launch reads as processUnknown.
// ended is the launch whose process this resume ended: its reading must be of that same
// launch, or it reads as processUnknown.
func (m *Module) lostProcessOf(ctx context.Context, tenant model.TenantID, runRef string, ended *model.ID, strict bool) (processIdentity, model.ID, processPresence, error) {
	var (
		id       processIdentity
		launch   model.ID
		presence = processGone
	)
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		id, launch, presence = processIdentity{}, "", processGone
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		events, err := sc.Ext(runEventKind)
		if err != nil {
			return err
		}
		row, err := findRunRec(ctx, runs, runRef)
		if err != nil {
			return err
		}
		process, retired, err := m.runProcessAndLaunchOf(ctx, events, tenant, row)
		if err != nil || process != runProcessExitUnconfirmed {
			return err
		}
		recorded, ok := parseProcessIdentity(row.String(colRunProcessIdentity))
		if !ok || !recorded.names(retired) {
			if strict {
				presence = processUnknown
			}
			return nil
		}
		id, launch = recorded, retired
		if ended != nil && *ended != launch {
			presence = processUnknown
			return nil
		}
		if presence = m.presenceOf(id); presence != processGone {
			return nil
		}
		return m.recordProcessNotFound(ctx, sc, row, launch)
	})
	return id, launch, presence, err
}

// awaitProcessGone waits, up to lostProcessEndWait, until no process has the identity id.
func (m *Module) awaitProcessGone(ctx context.Context, id processIdentity) processPresence {
	deadline := time.NewTimer(lostProcessEndWait)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if presence := m.presenceOf(id); presence != processPresent {
			return presence
		}
		select {
		case <-ctx.Done():
			return processPresent
		case <-deadline.C:
			return processPresent
		case <-tick.C:
		}
	}
}
