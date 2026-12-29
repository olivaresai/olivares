// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type wakeApprovalGate struct {
	mu          sync.Mutex
	approvalRef string
	require     bool
	status      string
}

func (g *wakeApprovalGate) Authorize(_ context.Context, _ model.TenantID, _ LaunchIntent) (LaunchDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.require {
		return LaunchDecision{Allowed: false, DeniedStatus: http.StatusAccepted, ApprovalRef: g.approvalRef, Reason: "human approval required"}, nil
	}
	return LaunchDecision{Allowed: true}, nil
}

func (g *wakeApprovalGate) ApprovalStatus(_ context.Context, _ model.TenantID, _ LaunchIntent, ref string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ref != g.approvalRef {
		return "not_found", nil
	}
	if g.status != "" {
		return g.status, nil
	}
	if !g.require {
		return "approved", nil
	}
	return "pending", nil
}

func (g *wakeApprovalGate) setState(require bool, status string) {
	g.mu.Lock()
	g.require = require
	g.status = status
	g.mu.Unlock()
}

// TestIdleHibernationAdditiveFlagAndScheduleLock verifies:
//   - An eligible idle finished session hibernates after idle_stop_minutes, keeping
//     state == "stopped" for backwards compatibility and setting additive hibernated: true.
//   - A session with an active scheduled resume lock (resume_at) is NOT hibernated.
func TestIdleHibernationAdditiveFlagAndScheduleLock(t *testing.T) {
	f, clk, _ := idlePolicyFixture(t)
	// Active schedule lock prevents hibernation.
	setRunColumn(t, f, colRunResumeAt, model.NewTimestamp(clk.get().Add(time.Hour)).String())
	f.m.sweepIdleAutoStop(t.Context())
	if cur, _ := f.m.getRun(t.Context(), f.tenant, f.runRef); cur.State == stateStopped || cur.Hibernated {
		t.Fatalf("scheduled session was hibernated: state=%q hibernated=%v", cur.State, cur.Hibernated)
	}

	// Clearing the schedule lock and advancing past recheck allows clean hibernation.
	setRunColumn(t, f, colRunResumeAt, nil)
	clk.advance(idlePolicyRecheck + time.Second)
	f.m.sweepIdleAutoStop(t.Context())

	after, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != stateStopped || !after.Hibernated || after.Reason != idlePolicyReason {
		t.Fatalf("hibernated run DTO = state=%q hibernated=%v reason=%q, want stopped/true/idle_policy",
			after.State, after.Hibernated, after.Reason)
	}
}

// TestAtomicWakeOnMessageApprovalGrantIdempotencyAndFullQueue verifies:
//   - Sending POST /runs/{ref}/input to a hibernated session atomically executes resumeRunLocked
//     under lockRunContext, preserves provider_conversation_id, and delivers the message.
//   - When launch approval is required to wake a hibernated session:
//     1. Returns 202 Accepted with accepted=false, waking=true, stashed=true, resume_approval_ref,
//     while preserving hibernated=true on the stopped run.
//     2. Retrying the exact same command_id returns the same stashed receipt without duplicating
//     the queued message, while reusing command_id for different text returns 409.
//     3. Granting the approval automatically wakes the hibernated session via watchResumeApproval
//     and dispatches the stashed input under bound CommunicationAuthority (verifying
//     rememberQueuedPrincipal).
//     4. Rejecting a wake approval clears resume_approval_ref while keeping hibernated=true so
//     subsequent input re-evaluates cleanly instead of getting stuck.
//     5. When the queue is full, waking returns an honest 409 Conflict instead of 202 stashed=false.
func TestAtomicWakeOnMessageApprovalGrantIdempotencyAndFullQueue(t *testing.T) {
	f, _, _ := idlePolicyFixture(t)
	issuer := auth.NewAuthenticator(f.h.st, nil)
	f.m.QueuedCredentialCapture = issuer.BindQueuedCredential
	f.m.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, cred auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		return issuer.RevalidateQueuedCredential(ctx, cred)
	}

	f.m.sweepIdleAutoStop(t.Context())
	hib, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if err != nil || !hib.Hibernated {
		t.Fatalf("expected hibernated run, got %+v (%v)", hib, err)
	}

	// 1. Direct wake-on-message delivers directly and clears hibernated.
	woke := f.post(t, "input", map[string]any{"text": "Wake up and continue"})
	if woke.code != http.StatusAccepted || woke.body["woke"] != true {
		t.Fatalf("wake-on-message = %d %s, want 202 with woke=true", woke.code, woke.raw)
	}
	if sid, ok := resumeFlagValue(f.fr.lastSpec()); !ok || sid != moveTestSID {
		t.Fatalf("wake-on-message resume conversation = %q (ok=%v), want %q", sid, ok, moveTestSID)
	}
	liveDTO, _ := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if liveDTO.State != stateRunning || liveDTO.Hibernated {
		t.Fatalf("after wake: state=%q hibernated=%v, want running/false", liveDTO.State, liveDTO.Hibernated)
	}
	if f.fr.lastProc().sentCount() == 0 {
		t.Fatal("woken process did not receive the submitted message")
	}

	// 2. Hibernate again and enable LaunchGate approval requirement.
	f.stop(t)
	setRunColumn(t, f, colReason, idlePolicyReason)
	gate := &wakeApprovalGate{approvalRef: "apr-wake-42", require: true, status: "pending"}
	f.m.rt.LaunchGate = gate

	cmdID := model.NewID().String()
	aprResp := f.post(t, "input", map[string]any{
		"text":       "Stashed while waiting for wake approval",
		"command_id": cmdID,
	})
	if aprResp.code != http.StatusAccepted ||
		aprResp.body["accepted"] != false ||
		aprResp.body["resume_approval_ref"] != "apr-wake-42" ||
		aprResp.body["stashed"] != true ||
		aprResp.body["waking"] != true {
		t.Fatalf("wake requiring approval = %d %s, want 202 accepted=false waking=true stashed=true", aprResp.code, aprResp.raw)
	}
	// Hibernated state must remain true while waiting for approval.
	waitingDTO, _ := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if !waitingDTO.Hibernated || waitingDTO.ResumeApprovalRef != "apr-wake-42" {
		t.Fatalf("while waiting for wake approval: hibernated=%v ref=%q, want true / apr-wake-42", waitingDTO.Hibernated, waitingDTO.ResumeApprovalRef)
	}

	// Retrying the exact same command_id must NOT stash a duplicate row.
	retryResp := f.post(t, "input", map[string]any{
		"text":       "Stashed while waiting for wake approval",
		"command_id": cmdID,
	})
	if retryResp.code != http.StatusAccepted || retryResp.body["stashed"] != true || retryResp.body["accepted"] != false {
		t.Fatalf("command_id retry while waiting = %d %s, want 202 stashed=true", retryResp.code, retryResp.raw)
	}
	snap := f.m.queueSnapshot(t.Context(), f.tenant, f.runRef)
	if len(snap) != 1 || snap[0].Text != "Stashed while waiting for wake approval" {
		t.Fatalf("after command_id retry, queue = %+v, want exactly 1 stashed message", snap)
	}

	// Reusing the same command_id for different text must return 409.
	reusedResp := f.post(t, "input", map[string]any{
		"text":       "Different payload reusing command_id",
		"command_id": cmdID,
	})
	if reusedResp.code != http.StatusConflict {
		t.Fatalf("reused command_id with different text = %d %s, want 409", reusedResp.code, reusedResp.raw)
	}

	// 3. Grant the wake approval -> watcher MUST wake the hibernated run and dispatch the
	// stashed message through authorizeQueuedDispatch (bound CommunicationAuthority!).
	procsBeforeGrant := launchCount(f.fr)
	gate.setState(false, "approved")
	waitFor(t, "granted wake approval resumes hibernated session and dispatches stashed message", func() bool {
		if launchCount(f.fr) <= procsBeforeGrant {
			return false
		}
		d, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
		if err != nil || d.State != stateRunning || d.ResumeApprovalRef != "" {
			return false
		}
		if len(f.m.queueSnapshot(t.Context(), f.tenant, f.runRef)) != 0 {
			return false
		}
		proc := f.fr.lastProc()
		proc.mu.Lock()
		defer proc.mu.Unlock()
		for _, line := range proc.sent {
			if strings.Contains(string(line), "Stashed while waiting for wake approval") {
				return true
			}
		}
		return false
	})

	// 4. Rejecting a wake approval clears resume_approval_ref while keeping hibernated=true,
	// and a subsequent message re-evaluates cleanly.
	f.stop(t)
	setRunColumn(t, f, colReason, idlePolicyReason)
	gate2 := &wakeApprovalGate{approvalRef: "apr-wake-reject", require: true, status: "pending"}
	f.m.rt.LaunchGate = gate2
	if r := f.post(t, "input", map[string]any{"text": "Will be rejected"}); r.code != http.StatusAccepted {
		t.Fatalf("second wake approval = %d %s", r.code, r.raw)
	}
	gate2.setState(false, "rejected")
	waitFor(t, "rejected wake approval clears ref and preserves hibernated", func() bool {
		d, err := f.m.getRun(t.Context(), f.tenant, f.runRef)
		return err == nil && d.State == stateStopped && d.Hibernated && d.ResumeApprovalRef == ""
	})
	// Next message now wakes cleanly instead of being stuck on a stale ref.
	nextWoke := f.post(t, "input", map[string]any{"text": "After rejection policy allows"})
	if nextWoke.code != http.StatusAccepted || nextWoke.body["woke"] != true {
		t.Fatalf("message after rejected approval = %d %s, want 202 woke=true", nextWoke.code, nextWoke.raw)
	}

	// 5. Full queue refuses with honest 409 Conflict instead of 202 {"accepted": true, "stashed": false}.
	f.stop(t)
	setRunColumn(t, f, colReason, idlePolicyReason)
	if err := f.h.st.Mutate(t.Context(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runQueueKind)
		if err != nil {
			return err
		}
		existing, _ := queueRows(t.Context(), sc, f.runRef)
		pos := int64(len(existing))
		for i := len(existing); i < maxQueuedMessages; i++ {
			pos++
			if _, err := repo.Create(t.Context(), model.Record{
				colRunQueueRun:  f.runRef,
				colRunQueueBy:   "user:test",
				colRunQueueText: "filler",
				colRunQueuePos:  pos,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.m.rt.LaunchGate = &wakeApprovalGate{approvalRef: "apr-wake-full", require: true, status: "pending"}
	fullResp := f.post(t, "input", map[string]any{"text": "Cannot fit in full queue"})
	if fullResp.code != http.StatusConflict {
		t.Fatalf("wake with full queue = %d %s, want honest 409 Conflict", fullResp.code, fullResp.raw)
	}
}

// At a start that may not wake every session, one with a message in its queue goes before one that was
// only used later.
func TestAtAStartASessionWithAQueuedMessageGoesFirst(t *testing.T) {
	m := New(
		WithSessionWorkspaceRoot(t.TempDir()),
		WithRunner(&fakeRunner{initSID: "boot-sid"}),
		WithCredentialSource(staticCred()),
		WithMaxBootResumes(1),
	)
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "queued-boot")
	p, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	m.rt.QueuedLaunchAuthorization = func(context.Context, model.TenantID, auth.QueuedCredential, string, model.ID) (auth.Principal, error) {
		return p, nil
	}
	stopped := func(used time.Time) string {
		ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json"})
		if s := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/stop", admin, nil, tenantHdr(tenant)); s.code != http.StatusOK {
			t.Fatalf("stop = %d %s", s.code, s.raw)
		}
		setRunColumns(t, m, tenant, ref, model.Record{
			colReason: engineStoppedReason, colLastActivityAt: model.NewTimestamp(used).String(),
			colRunLauncherUserID: p.UserID.String(), colRunResumeCredentialID: p.CredID.String(),
			colRunResumeCredentialKind: string(p.Kind), colRunResumeCredentialVersion: int64(1), colRunResumeCredentialSeal: "test-seal",
		})
		return ref
	}
	now := time.Now()
	queued, usedLast := stopped(now.Add(-time.Minute)), stopped(now)
	if err := h.st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runQueueKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(t.Context(), model.Record{colRunQueueRun: queued, colRunQueueBy: p.Actor(), colRunQueueText: "waits", colRunQueuePos: int64(1)})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	m.resumeTenantsEngineStoppedRuns(t.Context(), []model.TenantID{tenant})

	first, _ := m.getRun(t.Context(), tenant, queued)
	last, _ := m.getRun(t.Context(), tenant, usedLast)
	if first.State != stateRunning && first.State != stateIdle || !last.Hibernated {
		t.Fatalf("the session with a queued message is %q (asleep: %v), the one used last is %q (asleep: %v); want the first one awake and the other asleep",
			first.State, first.Hibernated, last.State, last.Hibernated)
	}
}

// TestBoundedRestartRecoveryCapsOOMBudgetAndPrioritizesCutTurns verifies:
//   - Hibernated sessions are skipped on engine boot.
//   - Non-resumable runs (no kept credential) are filtered BEFORE consuming boot budget slots.
//   - Boot memory budget is enforced globally across tenants (not multiplied per tenant).
//   - Cut-turn / restart-approval sessions resume first, and overflow cut-approval sessions
//     preserve restart_cut_approval=true alongside hibernated=true.
func TestBoundedRestartRecoveryCapsOOMBudgetAndPrioritizesCutTurns(t *testing.T) {
	fr := &fakeRunner{initSID: "boot-sid"}
	m := New(
		WithSessionWorkspaceRoot(t.TempDir()),
		WithRunner(fr),
		WithCredentialSource(staticCred()),
		WithMaxBootResumes(2),
		WithBootResumeConcurrency(2),
	)
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenantA := h.createOrg(admin, "oom-boot-org-a")
	tenantB := h.createOrg(admin, "oom-boot-org-b")

	adminP, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	m.rt.QueuedLaunchAuthorization = func(_ context.Context, _ model.TenantID, _ auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		return adminP, nil
	}

	mkStopped := func(tenant model.TenantID, count int) []string {
		hdr := tenantHdr(tenant)
		var refs []string
		for i := 0; i < count; i++ {
			ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json"})
			refs = append(refs, ref)
			if s := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/stop", admin, nil, hdr); s.code != http.StatusOK {
				t.Fatalf("stop run %d = %d %s", i, s.code, s.raw)
			}
		}
		return refs
	}

	// Tenant A: 0=hibernated, 1=no credential (non-resumable), 2-4=approval-cut (3 of them -> 1 overflows!).
	refsA := mkStopped(tenantA, 5)
	// Tenant B: 0-1=normal engine-stopped.
	refsB := mkStopped(tenantB, 2)

	if err := h.st.Mutate(t.Context(), tenantA, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		for i, ref := range refsA {
			rec, err := findRunRec(t.Context(), repo, ref)
			if err != nil {
				return err
			}
			if i != 1 {
				rec[colRunResumeCredentialID] = model.NewID().String()
				rec[colRunResumeCredentialKind] = string(auth.KindUser)
				rec[colRunResumeCredentialSeal] = "test-seal"
			} else {
				rec[colRunResumeCredentialID] = nil
				rec[colRunResumeCredentialSeal] = nil
			}
			switch i {
			case 0:
				rec[colReason] = idlePolicyReason
			case 2, 3, 4:
				rec[colReason] = engineStoppedApprovalCutReason
			default:
				rec[colReason] = engineStoppedReason
			}
			if _, err := repo.Update(t.Context(), rec); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.st.Mutate(t.Context(), tenantB, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		for _, ref := range refsB {
			rec, err := findRunRec(t.Context(), repo, ref)
			if err != nil {
				return err
			}
			rec[colRunResumeCredentialID] = model.NewID().String()
			rec[colRunResumeCredentialKind] = string(auth.KindUser)
			rec[colRunResumeCredentialSeal] = "test-seal"
			rec[colReason] = engineStoppedReason
			if _, err := repo.Update(t.Context(), rec); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Run global multi-tenant boot recovery with global budget=2.
	m.resumeTenantsEngineStoppedRuns(t.Context(), []model.TenantID{tenantA, tenantB})

	// Run A[0] stayed hibernated; A[1] had no credential and stayed non-hibernated stopped.
	d0, _ := m.getRun(t.Context(), tenantA, refsA[0])
	if !d0.Hibernated || d0.State != stateStopped {
		t.Fatalf("hibernated run A[0] was unexpectedly resumed: state=%q hibernated=%v", d0.State, d0.Hibernated)
	}
	d1, _ := m.getRun(t.Context(), tenantA, refsA[1])
	if d1.State != stateStopped || d1.Hibernated {
		t.Fatalf("non-resumable run A[1] should stay plain stopped without consuming budget: state=%q hibernated=%v", d1.State, d1.Hibernated)
	}

	// Across BOTH tenants combined, at most 2 runs resumed (global cap, NOT 2 per tenant!).
	resumedTotal, overflowApprovalCut := 0, 0
	for _, ref := range refsA[2:] {
		d, _ := m.getRun(t.Context(), tenantA, ref)
		if d.State == stateRunning || d.State == stateIdle {
			resumedTotal++
		} else if d.Hibernated && d.RestartCutApproval {
			overflowApprovalCut++
		}
	}
	for _, ref := range refsB {
		d, _ := m.getRun(t.Context(), tenantB, ref)
		if d.State == stateRunning || d.State == stateIdle {
			resumedTotal++
		} else if !d.Hibernated {
			t.Fatalf("tenant B overflow run %s was not hibernated: state=%q reason=%q", ref, d.State, d.Reason)
		}
	}
	if resumedTotal != 2 {
		t.Fatalf("global multi-tenant boot budget=2 resumed %d total runs, want exactly 2", resumedTotal)
	}
	if overflowApprovalCut != 1 {
		t.Fatalf("overflow approval-cut runs preserving RestartCutApproval+Hibernated = %d, want 1", overflowApprovalCut)
	}
}

// TestBootResumeCancellationDoesNotDeadlock verifies that canceling the boot resume
// context while worker slots are saturated returns cleanly without deadlocking on <-sem
// or holding engineResumeWorkerKey forever.
func TestBootResumeCancellationDoesNotDeadlock(t *testing.T) {
	fr := &fakeRunner{initSID: "cancel-sid"}
	m := New(
		WithSessionWorkspaceRoot(t.TempDir()),
		WithRunner(fr),
		WithCredentialSource(staticCred()),
		WithMaxBootResumes(10),
		WithBootResumeConcurrency(1),
	)
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "cancel-boot-org")
	hdr := tenantHdr(tenant)

	adminP, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 1)
	releaseWorker := make(chan struct{})
	var calls atomic.Int32
	m.rt.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, _ auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		if calls.Add(1) == 1 {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-releaseWorker:
			case <-ctx.Done():
				return auth.Principal{}, ctx.Err()
			}
		}
		return adminP, nil
	}

	for i := 0; i < 3; i++ {
		ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json"})
		if s := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/stop", admin, nil, hdr); s.code != http.StatusOK {
			t.Fatalf("stop run %d = %d %s", i, s.code, s.raw)
		}
		if err := h.st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			rec, err := findRunRec(t.Context(), repo, ref)
			if err != nil {
				return err
			}
			rec[colRunResumeCredentialID] = model.NewID().String()
			rec[colRunResumeCredentialKind] = string(auth.KindUser)
			rec[colRunResumeCredentialSeal] = "test-seal"
			rec[colReason] = engineStoppedReason
			_, err = repo.Update(t.Context(), rec)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.resumeTenantsEngineStoppedRuns(ctx, []model.TenantID{tenant})
		close(done)
	}()

	// Wait until worker 1 holds the sole semaphore slot and the loop is blocked on slot 2.
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("worker 1 never started")
	}
	time.Sleep(25 * time.Millisecond)
	cancel()
	close(releaseWorker)

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("resumeTenantsEngineStoppedRuns deadlocked after context cancellation")
	}
}

// TestContinueRestartCutApprovalOneClick verifies 1-click recovery of restart-closed
// pending approvals via POST /runs/{ref}/resume {"continue_cut_approval": true},
// including when the run has an active cut turn row (ensuring the continuation instruction
// is sent EXACTLY ONCE rather than double-sent).
func TestContinueRestartCutApprovalOneClick(t *testing.T) {
	f := newMoveFixture(t)
	f.stop(t)
	setRunColumn(t, f, colReason, engineStoppedApprovalCutReason)
	// Seed a cut turn row so resumeRunLocked would auto-continue if not coordinated.
	if err := f.h.st.Mutate(t.Context(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runTurnKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(t.Context(), model.Record{
			"run_ref":    f.runRef,
			"launch_id":  model.NewID().String(),
			"ordinal":    int64(1),
			"state":      "cut",
			"source":     "stream-json",
			"started_at": model.NewTimestamp(time.Now().UTC()).String(),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	before, _ := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if !before.RestartCutApproval {
		t.Fatalf("expected restart_cut_approval=true before 1-click recovery, got %+v", before)
	}

	res := f.post(t, "resume", map[string]any{"continue_cut_approval": true})
	if res.code != http.StatusOK {
		t.Fatalf("continue_cut_approval = %d %s, want 200", res.code, res.raw)
	}
	after, _ := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if after.State != stateRunning || after.RestartCutApproval || strings.Contains(after.Reason, approvalCutDetail) {
		t.Fatalf("after continue_cut_approval: state=%q restart_cut_approval=%v reason=%q", after.State, after.RestartCutApproval, after.Reason)
	}
	proc := f.fr.lastProc()
	proc.mu.Lock()
	sentCount := len(proc.sent)
	proc.mu.Unlock()
	if sentCount != 1 {
		t.Fatalf("expected engineApprovalCutContinuationMessage to be sent exactly ONCE, got %d", sentCount)
	}
}

// TestRestartCutApprovalAutoRecoveryClearsBannerAndRefusedSendKeepsIt verifies R1:
//   - When automatic engine boot resume resumes a run and dispatches the cut-approval
//     continuation, Reason preserves approvalCutDetail while RestartCutApproval clears to
//     false and a subsequent 1-click continue_cut_approval refuses 409 without double-sending.
//   - On manual 1-click continue_cut_approval, if sending the instruction is refused (e.g.
//     by TurnBudget), the marker is NOT cleared so the recovery banner stays visible for retry.
func TestRestartCutApprovalAutoRecoveryClearsBannerAndRefusedSendKeepsIt(t *testing.T) {
	// 1. Automatic boot resume clears RestartCutApproval after sending the continuation.
	f := newMoveFixture(t)
	f.stop(t)
	setRunColumn(t, f, colReason, engineStoppedApprovalCutReason)
	if err := f.h.st.Mutate(t.Context(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runTurnKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(t.Context(), model.Record{
			"run_ref":    f.runRef,
			"launch_id":  model.NewID().String(),
			"ordinal":    int64(1),
			"state":      "cut",
			"source":     "stream-json",
			"started_at": model.NewTimestamp(time.Now().UTC()).String(),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	adminP, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(t.Context(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	resumeCtx := withApprovalCut(withEngineResume(t.Context(), adminP), engineStoppedApprovalCutReason)
	dto, err := f.m.resumeRun(resumeCtx, f.tenant, f.runRef, adminP.Actor(), adminP.ActorKind(), "")
	if err != nil {
		t.Fatalf("automatic engine resume = %v", err)
	}
	if !strings.Contains(dto.Reason, approvalCutDetail) {
		t.Fatalf("expected Reason to preserve historical approvalCutDetail, got %q", dto.Reason)
	}
	if dto.RestartCutApproval {
		t.Fatalf("expected RestartCutApproval=false after automatic continuation succeeded, got true (reason=%q)", dto.Reason)
	}
	sentBefore := f.fr.lastProc().sentCount()
	if sentBefore != 1 {
		t.Fatalf("expected automatic boot resume to send 1 continuation, got %d", sentBefore)
	}
	// Clicking 1-click recovery afterwards must refuse 409 and MUST NOT double-send.
	dup := f.post(t, "resume", map[string]any{"continue_cut_approval": true})
	if dup.code != http.StatusConflict {
		t.Fatalf("continue_cut_approval after auto recovery = %d %s, want 409", dup.code, dup.raw)
	}
	if got := f.fr.lastProc().sentCount(); got != sentBefore {
		t.Fatalf("continue_cut_approval double-sent instruction: count=%d, want %d", got, sentBefore)
	}

	// 2. Manual 1-click recovery whose send is refused keeps RestartCutApproval=true.
	f2 := newMoveFixture(t)
	setRunColumn(t, f2, colReason, "resumed; "+approvalCutDetail)
	f2.m.rt.TurnBudget = func(context.Context, model.TenantID, TurnIntent) (LaunchDecision, error) {
		return LaunchDecision{Allowed: false, DeniedStatus: http.StatusPaymentRequired, Reason: "budget reached"}, nil
	}
	refused := f2.post(t, "resume", map[string]any{"continue_cut_approval": true})
	if refused.code != http.StatusPaymentRequired {
		t.Fatalf("refused continue_cut_approval = %d %s, want 402", refused.code, refused.raw)
	}
	stillPending, _ := f2.m.getRun(t.Context(), f2.tenant, f2.runRef)
	if !stillPending.RestartCutApproval {
		t.Fatalf("refused send cleared RestartCutApproval banner: reason=%q", stillPending.Reason)
	}
	// Once budget allows, retry succeeds and clears RestartCutApproval.
	f2.m.rt.TurnBudget = nil
	okResp := f2.post(t, "resume", map[string]any{"continue_cut_approval": true})
	if okResp.code != http.StatusOK {
		t.Fatalf("retried continue_cut_approval = %d %s, want 200", okResp.code, okResp.raw)
	}
	cleared, _ := f2.m.getRun(t.Context(), f2.tenant, f2.runRef)
	if cleared.RestartCutApproval || strings.Contains(cleared.Reason, approvalCutDetail) {
		t.Fatalf("after accepted continue_cut_approval: restart_cut_approval=%v reason=%q", cleared.RestartCutApproval, cleared.Reason)
	}
}

// TestBootOverflowHibernationChecksLeftoverProcess verifies R4:
//   - hibernateBootOverflowRun calls lostProcessGone before marking a crashed-engine overflow
//     run hibernated, refusing to hibernate while a leftover process cannot be confirmed gone.
//   - Once the leftover process is confirmed gone, hibernateBootOverflowRun hibernates cleanly.
func TestBootOverflowHibernationChecksLeftoverProcess(t *testing.T) {
	f := newMoveFixture(t)
	f.m.UseExecutionEnvironmentRef("boot-overflow-node")
	f.stop(t)
	launchID := model.NewID()
	unknownProcID := (processIdentity{
		env:    "other-node-unconfirmed",
		boot:   "boot-prev",
		pid:    99999,
		start:  42,
		launch: launchID.String(),
	}).String()
	setRunColumn(t, f, colReason, engineDiedReason)
	if err := f.h.st.Mutate(t.Context(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err := findRunRec(t.Context(), repo, f.runRef)
		if err != nil {
			return err
		}
		seq, err := appendRunEvent(t.Context(), sc, runEventInput{
			runID:            model.ID(rec.String(model.ColID)),
			runRef:           f.runRef,
			event:            "stopped",
			fromState:        stateRunning,
			toState:          stateStopped,
			detail:           engineDiedReason,
			actor:            model.ActorSystem,
			actorKind:        model.ActorSystem,
			at:               f.m.now(),
			terminalEvidence: &runtimeTerminalEvidence{observation: obsHandleLostUnconfirmed, launchID: launchID},
		})
		if err != nil {
			return err
		}
		rec[colLastEventSeq] = seq
		rec[colRunProcessIdentity] = unknownProcID
		_, err = repo.Update(t.Context(), rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	row, err := f.m.loadRun(t.Context(), f.tenant, f.runRef)
	if err != nil {
		t.Fatal(err)
	}
	if hibernated := f.m.hibernateBootOverflowRun(t.Context(), f.tenant, row, false, false); hibernated {
		t.Fatal("hibernateBootOverflowRun hibernated a crashed-engine run whose leftover process was not confirmed gone")
	}
	stillStopped, _ := f.m.getRun(t.Context(), f.tenant, f.runRef)
	if stillStopped.Hibernated || stillStopped.Reason != engineDiedReason {
		t.Fatalf("overflow run with unconfirmed process = hibernated=%v reason=%q, want false / %q",
			stillStopped.Hibernated, stillStopped.Reason, engineDiedReason)
	}

	if runtime.GOOS == "linux" {
		// A process identity from a prior kernel boot on this node is guaranteed gone.
		goneProcID := (processIdentity{
			env:    "boot-overflow-node",
			boot:   "00000000-0000-0000-0000-000000000000",
			pid:    99999,
			start:  42,
			launch: launchID.String(),
		}).String()
		setRunColumn(t, f, colRunProcessIdentity, goneProcID)
		row, err = f.m.loadRun(t.Context(), f.tenant, f.runRef)
		if err != nil {
			t.Fatal(err)
		}
		if hibernated := f.m.hibernateBootOverflowRun(t.Context(), f.tenant, row, false, false); !hibernated {
			t.Fatal("hibernateBootOverflowRun failed to hibernate once leftover process was confirmed gone")
		}
		after, _ := f.m.getRun(t.Context(), f.tenant, f.runRef)
		if !after.Hibernated || after.Reason != bootHibernatedReason {
			t.Fatalf("after confirmed-gone overflow hibernation: hibernated=%v reason=%q, want true / %q",
				after.Hibernated, after.Reason, bootHibernatedReason)
		}
	}
}
