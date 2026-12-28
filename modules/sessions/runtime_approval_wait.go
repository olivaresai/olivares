// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type waitingApprovalError struct{ ref string }

func (e *waitingApprovalError) Error() string { return "waiting for approval: " + e.ref }

type resumeWaitingApprovalErr struct {
	*codedRunErr
	waiting *waitingApprovalError
	intent  LaunchIntent
}

// Unwrap preserves *codedRunErr ahead of *runErr in the error chain because the
// promoted (*codedRunErr).Unwrap would skip directly to *runErr.
func (e *resumeWaitingApprovalErr) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.codedRunErr
}

func waitingApprovalFrom(err error) (*waitingApprovalError, LaunchIntent, bool) {
	var wrapped *resumeWaitingApprovalErr
	if errors.As(err, &wrapped) && wrapped.waiting != nil {
		return wrapped.waiting, wrapped.intent, true
	}
	var waiting *waitingApprovalError
	if errors.As(err, &waiting) {
		return waiting, LaunchIntent{}, true
	}
	return nil, LaunchIntent{}, false
}

func approvalURL(ref string) string {
	if ref == "" {
		return ""
	}
	return "/v1/m/governance/approvals/" + ref
}

// RecoverWaitingLaunches re-arms readable waiting runs. An unreadable question
// stays waiting for repair and is logged without blocking the tenant's other runs.
func (m *Module) RecoverWaitingLaunches(ctx context.Context, tenant model.TenantID) error {
	q := model.Query{Limit: 200, Filters: []model.Filter{eq(colState, stateWaitingApproval)}}
	for {
		var rows []model.Record
		var page model.Page
		err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			rows, page, err = repo.List(ctx, q)
			return err
		})
		if err != nil {
			return err
		}
		for _, row := range rows {
			var intent LaunchIntent
			if err := json.Unmarshal([]byte(row.String(colRunQueuedIntent)), &intent); err != nil {
				m.warnf("waiting launch question is unreadable; leaving this launch waiting",
					"tenant", tenant.String(), "run_ref", row.String(colRunRef))
				continue
			}
			intent.Actor = row.String(colRunQueuedActor)
			intent.ActorKind = row.String(colRunQueuedActorKind)
			intent.AgentRef = row.String(colRunAgentRef)
			m.watchApproval(tenant, row.String(colRunRef), intent)
		}
		if !page.HasMore || page.Cursor == "" {
			return nil
		}
		if q.Cursor == page.Cursor {
			return errors.New("waiting launch recovery cursor did not advance")
		}
		q.Cursor = page.Cursor
	}
}

// Every worker owns a durable run, never a request context. Reading approval
// status conveys no authority; the approved continuation re-enters admission.
func (m *Module) watchApproval(tenant model.TenantID, runRef string, intent LaunchIntent) {
	reader, ok := m.rt.LaunchGate.(LaunchApprovalReader)
	if !ok {
		m.warnf("waiting launch has no approval status reader", "run_ref", runRef)
		return
	}
	key := liveKey(tenant, runRef)
	m.rt.mu.Lock()
	if m.rt.approvalWorkersStopped {
		m.rt.mu.Unlock()
		return
	}
	if m.rt.approvalWorkers == nil {
		m.rt.approvalWorkers = map[string]context.CancelFunc{}
	}
	if _, ok := m.rt.approvalWorkers[key]; ok {
		m.rt.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.rt.approvalWorkers[key] = cancel
	m.rt.approvalWG.Add(1)
	m.rt.mu.Unlock()
	go func() {
		defer func() {
			cancel()
			m.rt.mu.Lock()
			delete(m.rt.approvalWorkers, key)
			m.rt.mu.Unlock()
			m.rt.approvalWG.Done()
		}()
		timer := time.NewTicker(250 * time.Millisecond)
		defer timer.Stop()
		warned := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			row, err := m.loadRun(ctx, tenant, runRef)
			if err != nil {
				if !warned {
					m.warnf("waiting launch cannot be read", "run_ref", runRef)
					warned = true
				}
				continue
			}
			if row.String(colState) != stateWaitingApproval {
				return
			}
			ref := row.String(colApprovalRef)
			status, err := reader.ApprovalStatus(ctx, tenant, intent, ref)
			if err != nil {
				if !warned {
					m.warnf("waiting launch approval temporarily unavailable", "run_ref", runRef)
					warned = true
				}
				continue
			}
			warned = false
			switch status {
			case "approved", "break_glass":
				_, err := m.resumeRunInternal(ctx, tenant, runRef, "", "", "", true, callerAsks{})
				if err == nil {
					return
				}
				if retryableApprovalWait(err) {
					continue
				}
				if ctx.Err() != nil {
					return
				} // shutdown preserves the waiting run for recovery
				// A fresh gate refusal ends the queued attempt; it cannot silently open a
				// different approval or execute a changed plan under the original grant.
				reason := "approved launch refused by current launch gates"
				var refusal *runErr
				if errors.As(err, &refusal) && refusal.status < http.StatusInternalServerError {
					// The engine's own sentence says why and what to do (no secret value).
					reason = "approved launch refused: " + refusal.msg
				}
				if m.finishWaitingLaunch(ctx, tenant, runRef, stateDeclined, reason) {
					return
				}
			case "rejected", "canceled":
				if m.finishWaitingLaunch(ctx, tenant, runRef, stateDeclined, "human review "+status) {
					return
				}
			case "expired":
				if m.finishWaitingLaunch(ctx, tenant, runRef, stateExpired, "approval expired") {
					return
				}
			case "pending":
			default:
				if m.finishWaitingLaunch(ctx, tenant, runRef, stateDeclined, "approval is no longer valid") {
					return
				}
			}
		}
	}()
}

func (m *Module) finishWaitingLaunch(ctx context.Context, tenant model.TenantID, ref, state, reason string) bool {
	_, err := m.transition(ctx, tenant, ref, transitionInput{event: state, toState: state, actor: "engine:approval-waiter", actorKind: model.ActorSystem, detail: reason, mutate: func(r model.Record) { r[colReason] = reason; r[colStoppedAt] = model.NewTimestamp(m.now()).String() }})
	if err != nil && !isRunConflict(err) {
		m.warnf("waiting launch terminal transition failed", "run_ref", ref)
	}
	return err == nil || isRunConflict(err)
}

func (m *Module) stopApprovalWorkers(ctx context.Context) {
	m.rt.mu.Lock()
	m.rt.approvalWorkersStopped = true
	for _, cancel := range m.rt.approvalWorkers {
		cancel()
	}
	m.rt.mu.Unlock()
	done := make(chan struct{})
	go func() { m.rt.approvalWG.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// clearQueuedLaunchAuthority clears what a queued launch kept to be run on its approval. The names
// of the variables it forwards stay: they are the record of what the session was forwarded
// (tool_files_forwarded.go), and only the approval path reads them back as launch terms.
func clearQueuedLaunchAuthority(row model.Record) {
	for _, column := range []string{colRunQueuedUserID, colRunQueuedActor, colRunQueuedActorKind, colRunQueuedCredentialID, colRunQueuedCredentialKind, colRunQueuedCredentialVersion, colRunQueuedCredentialSeal, colRunQueuedIntent} {
		row[column] = nil
	}
}

type queuedLaunchUserKey struct{}

func withQueuedLaunchUser(ctx context.Context, user model.ID) context.Context {
	return context.WithValue(ctx, queuedLaunchUserKey{}, user)
}
func (m *Module) queuedLaunchMutate(ctx context.Context, tenant model.TenantID, write func(store.Scope) error) error {
	user, _ := ctx.Value(queuedLaunchUserKey{}).(model.ID)
	if user.IsZero() {
		return m.runtimeData(ctx).Mutate(ctx, tenant, write)
	}
	return auth.FencedWrite(ctx, m.standingFor(ctx), tenant, []model.ID{user}, auth.FenceDirectory, func(fn func(store.Scope) error) error { return m.runtimeData(ctx).Mutate(ctx, tenant, fn) }, func(sc store.Scope, _ bool) error { return write(sc) })
}

func retryableApprovalWait(err error) bool {
	var refusal *runErr
	if errors.As(err, &refusal) {
		return refusal.status >= http.StatusInternalServerError
	}
	return !errors.Is(err, store.ErrNotFound) && !errors.Is(err, ErrLeaseLost) && !errors.Is(err, ErrNoClaim)
}

type pendingResumeIntent struct {
	ref    string
	intent LaunchIntent
}

func (m *Module) rememberPendingResumeIntent(tenant model.TenantID, runRef, ref string, intent LaunchIntent) {
	if ref == "" {
		return
	}
	key := liveKey(tenant, runRef)
	m.rt.mu.Lock()
	if m.rt.pendingResumeIntents == nil {
		m.rt.pendingResumeIntents = map[string]pendingResumeIntent{}
	}
	m.rt.pendingResumeIntents[key] = pendingResumeIntent{ref: ref, intent: intent}
	m.rt.mu.Unlock()
}

func (m *Module) lookupPendingResumeIntent(tenant model.TenantID, runRef, ref string) (LaunchIntent, bool) {
	if ref == "" {
		return LaunchIntent{}, false
	}
	key := liveKey(tenant, runRef)
	m.rt.mu.Lock()
	entry, ok := m.rt.pendingResumeIntents[key]
	m.rt.mu.Unlock()
	if !ok || entry.ref != ref {
		return LaunchIntent{}, false
	}
	return entry.intent, true
}

func (m *Module) forgetPendingResumeIntent(tenant model.TenantID, runRef string) {
	key := liveKey(tenant, runRef)
	m.rt.mu.Lock()
	delete(m.rt.pendingResumeIntents, key)
	m.rt.mu.Unlock()
}

type resumeApprovalWatcher struct {
	gen        uint64
	ref        string
	engineOnly bool
}

func resumeApprovalWaitableState(state string, engineOnly bool) bool {
	if state == stateStopped {
		return true
	}
	return !engineOnly && state == stateFailed
}

func (m *Module) updateResumeApprovalWatcherRef(key string, gen uint64, ref string) {
	m.rt.mu.Lock()
	if cur, ok := m.rt.resumeApprovalWatchers[key]; ok && cur.gen == gen {
		cur.ref = ref
		m.rt.resumeApprovalWatchers[key] = cur
	}
	m.rt.mu.Unlock()
}

func resumeApprovalWorkerKey(tenant model.TenantID, runRef string) string {
	return "resume:" + liveKey(tenant, runRef)
}

func (m *Module) stopResumeApprovalWatcher(tenant model.TenantID, runRef string) {
	key := resumeApprovalWorkerKey(tenant, runRef)
	m.rt.mu.Lock()
	cancel := m.rt.approvalWorkers[key]
	delete(m.rt.approvalWorkers, key)
	delete(m.rt.resumeApprovalWatchers, key)
	m.rt.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.forgetPendingResumeIntent(tenant, runRef)
}

// watchResumeApproval polls a launch gate approval opened for a stopped or failed run
// (either an engine-stopped run on boot when engineOnly is true, or a hibernated,
// person-stopped, or failed run awaiting wake-on-input or switch approval when engineOnly
// is false), resumes the run and drains stashed queue messages automatically once granted,
// or clears the pending resume approval (and any pending switch) when rejected, canceled,
// or expired.
func (m *Module) watchResumeApproval(tenant model.TenantID, runRef, waitingRef string, intent LaunchIntent, credential auth.QueuedCredential, rowID string, authzWorkspaceID model.ID, engineOnly bool) {
	reader, ok := m.rt.LaunchGate.(LaunchApprovalReader)
	if !ok || waitingRef == "" || m.rt.QueuedLaunchAuthorization == nil {
		return
	}
	key := resumeApprovalWorkerKey(tenant, runRef)
	m.rt.mu.Lock()
	if m.rt.approvalWorkersStopped {
		m.rt.mu.Unlock()
		return
	}
	if m.rt.approvalWorkers == nil {
		m.rt.approvalWorkers = map[string]context.CancelFunc{}
	}
	if m.rt.resumeApprovalWatchers == nil {
		m.rt.resumeApprovalWatchers = map[string]resumeApprovalWatcher{}
	}
	var prevCancel context.CancelFunc
	if existing, exists := m.rt.approvalWorkers[key]; exists {
		cur, tracked := m.rt.resumeApprovalWatchers[key]
		if tracked && cur.ref == waitingRef && cur.engineOnly == engineOnly {
			m.rt.mu.Unlock()
			return
		}
		prevCancel = existing
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.rt.resumeApprovalSeq++
	myGen := m.rt.resumeApprovalSeq
	m.rt.approvalWorkers[key] = cancel
	m.rt.resumeApprovalWatchers[key] = resumeApprovalWatcher{gen: myGen, ref: waitingRef, engineOnly: engineOnly}
	m.rt.approvalWG.Add(1)
	m.rt.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	go func() {
		defer func() {
			cancel()
			m.rt.mu.Lock()
			if cur, ok := m.rt.resumeApprovalWatchers[key]; ok && cur.gen == myGen {
				delete(m.rt.approvalWorkers, key)
				delete(m.rt.resumeApprovalWatchers, key)
			}
			m.rt.mu.Unlock()
			m.rt.approvalWG.Done()
		}()
		timer := time.NewTicker(250 * time.Millisecond)
		defer timer.Stop()
		warned := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			row, err := m.loadRun(ctx, tenant, runRef)
			if err != nil {
				if !warned {
					m.warnf("sessions: stopped run awaiting resume approval cannot be read", "run_ref", runRef)
					warned = true
				}
				continue
			}
			if !resumeApprovalWaitableState(row.String(colState), engineOnly) {
				return
			}
			if engineOnly && !endedByTheEngine(row.String(colReason)) {
				return
			}
			currentRef := row.String(colRunResumeApprovalRef)
			if currentRef == "" {
				return
			}
			if currentRef != waitingRef {
				if engineOnly {
					return
				}
				nextIntent, hasIntent := m.lookupPendingResumeIntent(tenant, runRef, currentRef)
				if !hasIntent {
					return
				}
				waitingRef = currentRef
				intent = nextIntent
				m.updateResumeApprovalWatcherRef(key, myGen, waitingRef)
			}
			status, err := reader.ApprovalStatus(ctx, tenant, intent, waitingRef)
			if err != nil {
				if !warned {
					m.warnf("sessions: resume approval status temporarily unavailable", "run_ref", runRef)
					warned = true
				}
				continue
			}
			warned = false
			switch status {
			case "approved", "break_glass":
				principal, err := m.rt.QueuedLaunchAuthorization(ctx, tenant, credential, rowID, authzWorkspaceID)
				if errors.Is(err, auth.ErrUnauthenticated) || errors.Is(err, store.ErrNotFound) {
					m.cancelPendingResumeApproval(ctx, tenant, runRef, waitingRef, "engine:approval-waiter", model.ActorSystem,
						"launcher credential no longer authorizes automatic resume", engineOnly)
					return
				}
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					continue
				}
				gone, err := m.lostProcessGone(ctx, tenant, runRef, principal.Actor(), principal.ActorKind())
				if err != nil || !gone {
					if ctx.Err() != nil {
						return
					}
					continue
				}
				if engineOnly {
					resumeCtx := withApprovalCut(withQueuedLaunchUser(withEngineResume(ctx, principal), principal.UserID), row.String(colReason))
					_, err = m.resumeRun(resumeCtx, tenant, runRef, principal.Actor(), principal.ActorKind(), "")
				} else {
					resumeCtx := withWakeApprovedPrincipal(withQueuedLaunchUser(ctx, principal.UserID), principal)
					if m.hasQueuedMessages(ctx, tenant, runRef) {
						resumeCtx = withSkipAutoContinueCutTurn(resumeCtx)
					}
					asks := m.principalAsks(resumeCtx, tenant, principal)
					_, err = m.resumeRunAsCaller(resumeCtx, tenant, runRef, principal.Actor(), principal.ActorKind(), principal.AgentIdentity, asks)
					if err == nil {
						m.forgetPendingResumeIntent(tenant, runRef)
						m.drainRunQueue(ctx, tenant, runRef)
					}
				}
				if err == nil {
					return
				}
				if nextWaiting, nextIntent, ok := waitingApprovalFrom(err); ok && nextWaiting.ref != "" && nextWaiting.ref != waitingRef {
					waitingRef = nextWaiting.ref
					if nextIntent.Actor != "" {
						intent = nextIntent
					}
					m.rememberPendingResumeIntent(tenant, runRef, waitingRef, intent)
					m.updateResumeApprovalWatcherRef(key, myGen, waitingRef)
					continue
				}
				if retryableApprovalWait(err) {
					continue
				}
				if ctx.Err() != nil {
					return
				}
				reason := "approved resume refused by current launch gates"
				var refusal *runErr
				if errors.As(err, &refusal) && refusal.status < http.StatusInternalServerError {
					reason = "approved resume refused: " + refusal.msg
				}
				m.cancelPendingResumeApproval(ctx, tenant, runRef, waitingRef, "engine:approval-waiter", model.ActorSystem, reason, engineOnly)
				return
			case "rejected", "canceled":
				m.cancelPendingResumeApproval(ctx, tenant, runRef, waitingRef, "engine:approval-waiter", model.ActorSystem, "human review "+status, engineOnly)
				return
			case "expired":
				m.cancelPendingResumeApproval(ctx, tenant, runRef, waitingRef, "engine:approval-waiter", model.ActorSystem, "approval expired", engineOnly)
				return
			case "pending":
			default:
				m.cancelPendingResumeApproval(ctx, tenant, runRef, waitingRef, "engine:approval-waiter", model.ActorSystem, "approval is no longer valid", engineOnly)
				return
			}
		}
	}()
}

func (m *Module) cancelPendingResumeApproval(ctx context.Context, tenant model.TenantID, runRef, waitingRef, actor, actorKind, reason string, engineOnly bool) {
	release, err := m.lockRunControl(ctx, tenant, runRef)
	if err != nil {
		return
	}
	defer release()
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil || !resumeApprovalWaitableState(rec.String(colState), engineOnly) || rec.String(colRunResumeApprovalRef) != waitingRef {
		return
	}
	detail := reason
	if endedByTheEngine(detail) || detail == "" {
		detail = "engine stopped before restart; resume approval was not granted"
	}
	preserveHibernated := !engineOnly && isHibernatedReason(rec.String(colReason))
	_, _ = m.transition(context.WithoutCancel(ctx), tenant, runRef, transitionInput{
		event:      "resume_cancelled", //nolint:misspell // stored value, kept for compatibility
		actor:      actor,
		actorKind:  actorKind,
		detail:     detail,
		keepReason: preserveHibernated || rec.String(colState) == stateFailed,
		mutate: func(record model.Record) {
			record[colRunResumeApprovalRef] = nil
			record[colRunPendingSwitch] = nil
		},
	})
	m.forgetPendingResumeIntent(tenant, runRef)
}
