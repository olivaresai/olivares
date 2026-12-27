// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Each entry exists only while the registered process waits on the existing
// governance queue. The pointer identifies this wait, including during cleanup.
type runApprovalWait struct {
	ref       string
	expiresAt time.Time
}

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
	rec, err := m.loadRun(ctx, tenant, lr.runRef)
	if err != nil {
		return nil, err
	}
	if err := guardRuntimeLaunch(lr.launchID)(rec); err != nil {
		return nil, err
	}
	if rec.String(colState) != stateRunning || rec.String(colRunClaimSID) != principal.SessionIdentity || rec.Int(colClaimFence) != principal.SessionFence || rec.String(colRunAuthzWorkspaceID) != principal.SessionWorkspaceID.String() {
		return nil, auth.ErrUnauthenticated
	}
	wait := &runApprovalWait{ref: ref, expiresAt: expiresAt}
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
	m.pushAttention(tenant, rec, pushApproval)
	m.agentAwaitsApproval(tenant, rec)
	m.publishRunChanged(ctx, tenant, lr.runRef)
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
