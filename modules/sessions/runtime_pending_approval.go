// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Each entry exists only while the registered process waits on the existing
// governance queue. The pointer identifies this wait, including during cleanup.
type runApprovalWait struct {
	ref         string
	requestedAt time.Time
	expiresAt   time.Time
}

// beforeApprovalWaitRecorded, when a test sets it, runs after BeginApprovalWait reads
// the run row and before it records the wait on the live run: the window in which
// captureRegisteredProfiledSessionID can write live_ref concurrently.
var beforeApprovalWaitRecorded atomic.Pointer[func(runRef string)]

// BeginApprovalWait projects one engine-requested human wait onto its supervised
// run. It accepts the resolved session principal; user and stale generations
// cannot attach an approval to another run. The caller ends this wait on every
// terminal return from the shared approval service. No queue or grant lives here.
func (m *Module) BeginApprovalWait(ctx context.Context, principal auth.Principal, ref string, expiresAt time.Time) (func(), error) {
	tenant := principal.SessionScope()
	if tenant.IsZero() || tenant.IsSystem() || !principal.IsMember(tenant) || principal.SessionIdentity == "" || principal.SessionRunRef == "" || principal.SessionFence < 1 || ref == "" || !m.now().Before(expiresAt) {
		return nil, auth.ErrUnauthenticated
	}
	lr, ok := m.rt.getLive(tenant, principal.SessionRunRef)
	if !ok {
		return nil, auth.ErrUnauthenticated
	}
	lr.authorityMu.RLock()
	defer lr.authorityMu.RUnlock()
	if current, ok := m.rt.getLive(tenant, lr.runRef); !ok || current != lr || lr.proc == nil || lr.claim.SID != principal.SessionIdentity || lr.claim.Fence != principal.SessionFence || lr.launchID.IsZero() {
		return nil, auth.ErrUnauthenticated
	}
	if err := m.Authority(ctx, tenant, lr.claim.SID, lr.claim.Holder, lr.claim.Fence); err != nil {
		return nil, err
	}
	var (
		rec         model.Record
		liveRec     model.Record
		liveReadErr bool
	)
	if err := m.runtimeData(ctx).View(ctx, tenant, func(sc store.Scope) error {
		liveRec = nil
		liveReadErr = false
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err = findRunRec(ctx, runs, lr.runRef)
		if err != nil {
			return err
		}
		if id, ok := parseLiveRef(rec.String(colRunLiveRef)); ok {
			live, err := findLiveByID(ctx, sc, id)
			if err != nil {
				liveReadErr = true
				return err
			}
			liveRec = live
		}
		return nil
	}); err != nil && !liveReadErr {
		return nil, err
	}
	if err := guardRuntimeLaunch(lr.launchID)(rec); err != nil {
		return nil, err
	}
	if rec.String(colState) != stateRunning || rec.String(colRunClaimSID) != principal.SessionIdentity || rec.Int(colClaimFence) != principal.SessionFence || rec.String(colRunAuthzWorkspaceID) != principal.SessionWorkspaceID.String() {
		return nil, auth.ErrUnauthenticated
	}
	if hook := beforeApprovalWaitRecorded.Load(); hook != nil {
		(*hook)(lr.runRef)
	}
	wait := &runApprovalWait{ref: ref, requestedAt: m.now(), expiresAt: expiresAt}
	lr.mu.Lock()
	if lr.finalized || lr.stopRequested || lr.launchFailed {
		lr.mu.Unlock()
		return nil, auth.ErrUnauthenticated
	}
	if m.engineStopping() {
		// Nobody can answer it before the engine is gone: the caller withdraws it.
		lr.mu.Unlock()
		m.cutApproval(context.WithoutCancel(ctx), lr, ref)
		return nil, errEngineStopping
	}
	lr.pendingApprovals = append(lr.pendingApprovals, wait)
	lr.mu.Unlock()
	// Announce the wait on the live stream before starting asynchronous
	// notifications that also read the store.
	if liveRec != nil {
		m.broker.publish(m.snapshot(liveRec, tenant))
	} else {
		// Not proven when read, or not readable: read it again now that the wait is recorded.
		m.publishRunChanged(ctx, tenant, lr.runRef)
	}
	m.pushAttention(tenant, rec, pushApproval)
	m.agentAwaitsApproval(tenant, rec)
	var once sync.Once
	return func() {
		once.Do(func() {
			lr.mu.Lock()
			lr.pendingApprovals = slices.DeleteFunc(lr.pendingApprovals, func(candidate *runApprovalWait) bool { return candidate == wait })
			if errors.Is(ctx.Err(), context.Canceled) {
				at := m.now()
				lr.droppedApprovals = append(slices.DeleteFunc(lr.droppedApprovals, func(d droppedApproval) bool {
					return at.Sub(d.at) > droppedApprovalWindow
				}), droppedApproval{ref: ref, at: at})
			}
			lr.mu.Unlock()
			// The wait may end after its request's context was canceled.
			m.publishRunChanged(context.WithoutCancel(ctx), tenant, lr.runRef)
		})
	}, nil
}

// publishRunChanged puts the run's managed live row on the live stream, so a console
// watching it reads the run again now instead of on its next poll. The row is the one the
// run names when the frame is sent: a wait can begin before the session-start path writes
// it and end after. A run with no proven row has none to announce; the frame that proves
// it (captureRegisteredProfiledSessionID) makes the console read the run, wait included.
func (m *Module) publishRunChanged(ctx context.Context, tenant model.TenantID, runRef string) {
	var snap *liveSnapshot
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		run, err := findRunRec(ctx, runs, runRef)
		if err != nil {
			return err
		}
		id, ok := parseLiveRef(run.String(colRunLiveRef))
		if !ok {
			return nil
		}
		live, err := findLiveByID(ctx, sc, id)
		if err != nil {
			return err
		}
		s := m.snapshot(live, tenant)
		snap = &s
		return nil
	}); err != nil {
		m.warnf("sessions: the run's approval wait could not be announced on the live stream; the console reads it on its next poll", "run_ref", runRef, "cause", redactErr(err))
		return
	}
	if snap != nil {
		m.broker.publish(*snap)
	}
}

// currentLiveOf is the supervised handle of a running row: the same launch, session and
// fence the row records. A row this runtime does not supervise has none.
func (m *Module) currentLiveOf(rec model.Record) (*liveRun, bool) {
	if rec.String(colState) != stateRunning {
		return nil, false
	}
	lr, ok := m.rt.getLive(model.TenantID(rec.String(model.ColTenantID)), rec.String(colRunRef))
	if !ok || lr.launchID.String() != rec.String(colRuntimeLaunchID) || lr.claim.SID != rec.String(colRunClaimSID) || lr.claim.Fence != rec.Int(colClaimFence) {
		return nil, false
	}
	return lr, true
}

func (m *Module) pendingRunApproval(rec model.Record) string {
	refs := m.pendingRunApprovals(rec)
	if len(refs) == 0 {
		return ""
	}
	return refs[0]
}

// pendingRunApprovals is every human request the run currently awaits, oldest first.
func (m *Module) pendingRunApprovals(rec model.Record) []string {
	lr, ok := m.currentLiveOf(rec)
	if !ok {
		return nil
	}
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if lr.finalized || lr.stopRequested || lr.launchFailed {
		return nil
	}
	now := m.now()
	lr.pendingApprovals = slices.DeleteFunc(lr.pendingApprovals, func(wait *runApprovalWait) bool { return !now.Before(wait.expiresAt) })
	refs := make([]string, 0, len(lr.pendingApprovals))
	for _, wait := range lr.pendingApprovals {
		refs = append(refs, wait.ref)
	}
	return refs
}

// pendingApprovalRequestedAt returns when the live run began waiting on ref, or the zero
// time when no live wait holds ref.
func (m *Module) pendingApprovalRequestedAt(rec model.Record, ref string) time.Time {
	if ref == "" {
		return time.Time{}
	}
	lr, ok := m.currentLiveOf(rec)
	if !ok {
		return time.Time{}
	}
	lr.mu.Lock()
	defer lr.mu.Unlock()
	for _, wait := range lr.pendingApprovals {
		if wait.ref == ref {
			return wait.requestedAt
		}
	}
	return time.Time{}
}

// continueRestartCutApproval provides 1-click recovery for a session whose pending human
// approval was closed by a server restart: if the session is stopped or hibernated it
// resumes cleanly under all launch gates, clears the stale restart-cut approval notice,
// and sends the governed continuation instruction once so the agent re-issues the
// interrupted tool call for fresh human approval without ever auto-approving it.
func (m *Module) continueRestartCutApproval(ctx context.Context, mc api.ModuleContext, runRef string) (runDTO, error) {
	tenant := mc.Tenant
	release, err := m.lockRunControl(ctx, tenant, runRef)
	if err != nil {
		return runDTO{}, err
	}
	defer release()

	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return runDTO{}, err
	}
	if err := m.refuseUnfencedActiveWork(ctx, tenant, rec); err != nil {
		return runDTO{}, err
	}
	reason := rec.String(colReason)
	if !restartCutApprovalPending(reason) {
		return runDTO{}, conflictErr("this session has no restart-interrupted approval to re-request")
	}

	asks := m.callerQuestions(ctx, mc)
	actor, actorKind := controlActor(ctx, mc.Principal)
	switch rec.String(colState) {
	case stateStopped, stateFailed:
		if needsRunAdministration(rec.String(colPermissionMode)) {
			if err := refuseUnrestrictedFor(rec.String(colPermissionMode), asks.runUnrestricted != nil && asks.runUnrestricted()); err != nil {
				return runDTO{}, err
			}
		}
		// Skip automatic continueCutTurn inside resumeRunLocked so this handler sends the
		// governed continuation instruction exactly once (avoiding double-sends and ACP 409s).
		if _, err := m.resumeRunLocked(withSkipAutoContinueCutTurn(ctx), tenant, runRef, actor, actorKind, mc.Principal.AgentIdentity, false, asks, ""); err != nil {
			return runDTO{}, err
		}
		rec, err = m.loadRun(ctx, tenant, runRef)
		if err != nil {
			return runDTO{}, err
		}
	case stateRunning:
	default:
		return runDTO{}, conflictErr("session cannot re-request a cut approval in state " + rec.String(colState))
	}

	// Send the cut-approval continuation instruction BEFORE clearing the marker so a
	// refused or failed send never loses the recovery banner.
	if _, err := m.sendTextInputLoaded(ctx, tenant, runRef, engineApprovalCutContinuationMessage, nil, rec); err != nil {
		return runDTO{}, err
	}
	if _, err := m.transition(context.WithoutCancel(ctx), tenant, runRef, transitionInput{
		event:      "approval_rerequested",
		actor:      actor,
		actorKind:  actorKind,
		detail:     "operator requested continuation after restart-closed approval",
		keepReason: true,
		mutate: func(r model.Record) {
			setOrNull(r, colReason, stripApprovalCutDetail(r.String(colReason)))
		},
	}); err != nil {
		return runDTO{}, err
	}
	return m.getRun(context.WithoutCancel(ctx), tenant, runRef)
}

func stripApprovalCutDetail(reason string) string {
	parts := strings.Split(reason, ";")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || trimmed == approvalCutDetail || trimmed == approvalCutRecoveredDetail {
			continue
		}
		kept = append(kept, trimmed)
	}
	return strings.Join(kept, "; ")
}
