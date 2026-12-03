// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// killedEngineRunner gives the protocol double a real, independently observable
// process. Losing the engine's handle must not imply that this process has exited.
type killedEngineRunner struct {
	*fakeRunner
	pid int
}

type killedEngineProcess struct {
	Process
	pid int
}

func (p killedEngineProcess) PID() int { return p.pid }

func (r killedEngineRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	p, err := r.fakeRunner.Launch(ctx, spec)
	if err != nil {
		return nil, err
	}
	return killedEngineProcess{Process: p, pid: r.pid}, nil
}

// successorRunner is the restarted engine's runner. At each launch it reads whether the
// old engine's process still runs (it is neither gone nor a zombie), so a test can tell
// that no successor started while the cut turn's command was alive.
type successorRunner struct {
	*fakeRunner
	oldPID int
	mu     *sync.Mutex
	alive  *[]bool
}

func (r successorRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	_, zombie, gone, err := procStart(r.oldPID)
	r.mu.Lock()
	*r.alive = append(*r.alive, err != nil || (!gone && !zombie))
	r.mu.Unlock()
	return r.fakeRunner.Launch(ctx, spec)
}

// killedEngineCase is what the restarted engine finds of the cut turn's command.
type killedEngineCase int

const (
	// commandGone: the command exited before the restart.
	commandGone killedEngineCase = iota
	// commandRunning: the command still runs, and the recorded identity is its own.
	commandRunning
	// reusedPID: the recorded identity names the pid with another start time, as when the
	// pid was reused by another process.
	reusedPID
	// anotherLaunch: the recorded identity is of the process, taken for another launch.
	anotherLaunch
)

func measureKilledEngineRestart(t *testing.T, c killedEngineCase) {
	t.Helper()
	ctx := context.Background()
	child := exec.Command("sleep", "300")
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = child.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = syscall.Kill(-child.Process.Pid, syscall.SIGKILL)
		<-exited
	})
	oldRunner := killedEngineRunner{fakeRunner: &fakeRunner{initSID: "killed-engine-conversation"}, pid: child.Process.Pid}
	root := t.TempDir()
	m, st, tenant, _ := newRuntimeHarness(t, WithSessionWorkspaceRoot(root), WithRunner(oldRunner), WithCredentialSource(staticCred()))
	m.QueuedCredentialCapture = sealCredential
	run, err := createRestartableTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU,
		queuedCredential: launchCredential(model.NewID()),
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "conversation id", func() bool {
		d, _ := m.getRun(ctx, tenant, run.RunRef)
		return d.ClaudeSessionID == "killed-engine-conversation"
	})
	if err := m.sendTextInput(ctx, tenant, run.RunRef, "run the long command"); err != nil {
		t.Fatal(err)
	}
	before := lastTurnOf(t, m, tenant, run.RunRef)
	if before.State != "open" {
		t.Fatalf("before restart: turn=%+v", before)
	}
	if c == commandGone {
		_ = child.Process.Kill()
		<-exited
	}
	// No Module.Stop, result frame, or bridge finalization: the fresh module gets
	// exactly the durable state left by an engine that died during the turn.
	var mu sync.Mutex
	var aliveAtLaunch []bool
	runner := &fakeRunner{initSID: "killed-engine-conversation"}
	restarted := restartModule(t, m, st, tenant, WithSessionWorkspaceRoot(root),
		WithRunner(successorRunner{fakeRunner: runner, oldPID: child.Process.Pid, mu: &mu, alive: &aliveAtLaunch}),
		WithCredentialSource(staticCred()))
	restarted.stopOrphanedRuns(ctx)
	cut := lastTurnOf(t, restarted, tenant, run.RunRef)
	observation := ""
	for _, event := range listRunEvents(t, st, tenant, run.RunRef) {
		if event.TerminalObservation != "" {
			observation = event.TerminalObservation
		}
	}
	if cut.State != "cut" || observation != obsHandleLostUnconfirmed {
		t.Fatalf("recovery: turn=%+v observation=%s", cut, observation)
	}
	switch c {
	case reusedPID:
		rewriteRecordedIdentity(t, st, tenant, run.RunRef, func(id *processIdentity) { id.start++ })
	case anotherLaunch:
		rewriteRecordedIdentity(t, st, tenant, run.RunRef, func(id *processIdentity) { id.launch = model.NewID().String() })
	}
	if err := restarted.Start(ctx); err != nil {
		t.Fatal(err)
	}
	restarted.rt.approvalWG.Wait()

	mu.Lock()
	launches := append([]bool(nil), aliveAtLaunch...)
	mu.Unlock()
	if len(launches) != 1 || runner.lastProc().sentCount() != 1 {
		t.Fatalf("restart launches=%d, want one launch and one continuation", len(launches))
	}
	if launches[0] && c != reusedPID && c != anotherLaunch {
		t.Fatalf("old process %d still ran when the successor launched", child.Process.Pid)
	}
	if frame := sentFrame(runner.lastProc(), 0); !strings.Contains(frame, engineContinuationMessage) {
		t.Fatalf("first frame=%s, want the restart continuation", frame)
	}
	if turn := lastTurnOf(t, restarted, tenant, run.RunRef); turn.Source != "continuation" || turn.State != "open" {
		t.Fatalf("after restart: turn=%+v", turn)
	}
	notFound := false
	for _, event := range listRunEvents(t, st, tenant, run.RunRef) {
		notFound = notFound || event.TerminalObservation == obsProcessNotFound
	}
	switch c {
	case commandRunning:
		if !notFound {
			t.Fatal("the ledger does not record that the cut turn's process was not found before the continuation")
		}
	case reusedPID, anotherLaunch:
		// A process the identity does not name is never ended.
		if _, zombie, gone, err := procStart(child.Process.Pid); err != nil || gone || zombie {
			t.Fatalf("a process the recorded identity does not name was ended: gone=%v zombie=%v err=%v", gone, zombie, err)
		}
	}
}

// rewriteRecordedIdentity changes the process identity the run recorded.
func rewriteRecordedIdentity(t *testing.T, st store.Store, tenant model.TenantID, runRef string, change func(*processIdentity)) {
	t.Helper()
	ctx := context.Background()
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rows, _, err := runs.List(ctx, model.Query{Filters: []model.Filter{eq(colRunRef, runRef)}, Limit: 2})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return errors.New("no single run " + runRef)
		}
		id, ok := parseProcessIdentity(rows[0].String(colRunProcessIdentity))
		if !ok {
			return errors.New("the run recorded no process identity: " + strconv.Quote(rows[0].String(colRunProcessIdentity)))
		}
		change(&id)
		rows[0][colRunProcessIdentity] = id.String()
		_, err = runs.Update(ctx, rows[0])
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestATurnCutByAKilledEngineContinuesAfterTheRestart(t *testing.T) {
	measureKilledEngineRestart(t, commandGone)
}

// TestAKilledEnginesCutTurnIsNotContinuedWhileItsCommandStillRuns: the restarted
// engine launches no successor while the process the run recorded still runs. It ends that
// process first, under the rules a person's removal uses, and then continues the turn.
func TestAKilledEnginesCutTurnIsNotContinuedWhileItsCommandStillRuns(t *testing.T) {
	measureKilledEngineRestart(t, commandRunning)
}

// TestAKilledEnginesRestartNeverEndsAProcessItsIdentityDoesNotName: a recorded
// identity whose start time differs (a reused pid) or that was taken for another launch is
// never ended, as the removal holds.
func TestAKilledEnginesRestartNeverEndsAProcessItsIdentityDoesNotName(t *testing.T) {
	t.Run("reused pid", func(t *testing.T) { measureKilledEngineRestart(t, reusedPID) })
	t.Run("another launch", func(t *testing.T) { measureKilledEngineRestart(t, anotherLaunch) })
}

// cutApprovalQueue stands in for the governed approval queue: the requests each session
// still waits on, and the ones the restarted engine withdrew.
type cutApprovalQueue struct {
	mu        sync.Mutex
	pending   map[string][]string
	withdrawn []string
}

func (q *cutApprovalQueue) cut(_ context.Context, _ model.TenantID, sessionRefs []string, _, _ string) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for _, ref := range sessionRefs {
		n += len(q.pending[ref])
		q.withdrawn = append(q.withdrawn, q.pending[ref]...)
		delete(q.pending, ref)
	}
	return n, nil
}

func (q *cutApprovalQueue) withdrawnCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.withdrawn)
}

// launchObserver calls at before each launch of the restarted engine.
type launchObserver struct {
	*fakeRunner
	at func()
}

func (r launchObserver) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	r.at()
	return r.fakeRunner.Launch(ctx, spec)
}

// measureApprovalCutByAKill kills the engine while the run's turn waits on a tool call's
// human approval (waiting) or while it waits on nothing (not waiting), then restarts it.
func measureApprovalCutByAKill(t *testing.T, waiting bool) {
	t.Helper()
	ctx := context.Background()
	child := exec.Command("sleep", "300")
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = child.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = syscall.Kill(-child.Process.Pid, syscall.SIGKILL)
		<-exited
	})
	oldRunner := killedEngineRunner{fakeRunner: &fakeRunner{initSID: "approval-cut-conversation"}, pid: child.Process.Pid}
	root := t.TempDir()
	m, st, tenant, _ := newRuntimeHarness(t, WithSessionWorkspaceRoot(root), WithRunner(oldRunner), WithCredentialSource(staticCred()))
	m.QueuedCredentialCapture = sealCredential
	run, err := createRestartableTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU,
		queuedCredential: launchCredential(model.NewID()),
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "conversation id", func() bool {
		d, _ := m.getRun(ctx, tenant, run.RunRef)
		return d.ClaudeSessionID == "approval-cut-conversation"
	})
	if err := m.sendTextInput(ctx, tenant, run.RunRef, "run the command that needs approval"); err != nil {
		t.Fatal(err)
	}
	if turn := lastTurnOf(t, m, tenant, run.RunRef); turn.State != "open" {
		t.Fatalf("before the kill: turn=%+v", turn)
	}
	// The tool call asked for a person's approval: the governed queue holds its request,
	// bound to the session's identity, and the call waits on it.
	rec, err := m.loadRun(ctx, tenant, run.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	sid := rec.String(colRunClaimSID)
	if sid == "" {
		t.Fatal("the run records no session identity")
	}
	queue := &cutApprovalQueue{pending: map[string][]string{}}
	if waiting {
		queue.pending[sid] = []string{"tool-call-approval"}
	}
	// The engine is killed: no Module.Stop, no result frame, no withdrawal by the waiting
	// call. Its command is gone before the restart.
	_ = child.Process.Kill()
	<-exited
	var mu sync.Mutex
	var withdrawnAtLaunch []int
	runner := &fakeRunner{initSID: "approval-cut-conversation"}
	restarted := restartModule(t, m, st, tenant, WithSessionWorkspaceRoot(root),
		WithRunner(launchObserver{fakeRunner: runner, at: func() {
			mu.Lock()
			withdrawnAtLaunch = append(withdrawnAtLaunch, queue.withdrawnCount())
			mu.Unlock()
		}}),
		WithCredentialSource(staticCred()))
	restarted.CutSessionApprovals = queue.cut
	restarted.stopOrphanedRuns(ctx)

	// The turn whose approval was cut counts as cut like any other.
	if turn := lastTurnOf(t, restarted, tenant, run.RunRef); turn.State != "cut" {
		t.Fatalf("recovery: turn=%+v, want cut", turn)
	}
	stopped, err := restarted.getRun(ctx, tenant, run.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.PendingApprovalRef != "" {
		t.Fatalf("recovery: the run still shows a pending approval %q", stopped.PendingApprovalRef)
	}
	saysCut := strings.Contains(stopped.Reason, "waiting for human approval")
	if waiting {
		// The request is closed, not left answerable for a call that no longer waits.
		if got := queue.withdrawnCount(); got != 1 {
			t.Fatalf("recovery withdrew %d requests, want the cut call's one", got)
		}
		if !saysCut {
			t.Fatalf("recovery: reason=%q, want it to say the request waiting for human approval was cut", stopped.Reason)
		}
	} else if saysCut {
		t.Fatalf("recovery: reason=%q names an approval no call waited on", stopped.Reason)
	}

	if err := restarted.Start(ctx); err != nil {
		t.Fatal(err)
	}
	restarted.rt.approvalWG.Wait()
	mu.Lock()
	launches := append([]int(nil), withdrawnAtLaunch...)
	mu.Unlock()
	if len(launches) != 1 || runner.lastProc().sentCount() != 1 {
		t.Fatalf("restart launches=%d, want one launch and one continuation", len(launches))
	}
	frame := sentFrame(runner.lastProc(), 0)
	if !waiting {
		if !strings.Contains(frame, engineContinuationMessage) {
			t.Fatalf("first frame=%s, want the restart continuation", frame)
		}
	} else {
		// No successor could spend the cut request: it was withdrawn before the launch,
		// and the only input the restarted tool got is the continuation.
		if launches[0] != 1 {
			t.Fatalf("the successor launched with %d requests withdrawn, want the cut one withdrawn first", launches[0])
		}
		// The agent is told the approval was cut and must not assume it was granted.
		for _, want := range []string{"[Engine restart]", "waiting for human approval", "not approved", "did not run", "Do not assume it was granted"} {
			if !strings.Contains(frame, want) {
				t.Fatalf("first frame=%s, want it to say %q", frame, want)
			}
		}
	}
	if turn := lastTurnOf(t, restarted, tenant, run.RunRef); turn.Source != "continuation" || turn.State != "open" {
		t.Fatalf("after restart: turn=%+v", turn)
	}
	if after, err := restarted.getRun(ctx, tenant, run.RunRef); err != nil || after.PendingApprovalRef != "" {
		t.Fatalf("after restart: pending approval %q err=%v", after.PendingApprovalRef, err)
	}
}

// TestAnApprovalCutByAKilledEngineIsWithdrawnAndTheAgentIsTold: the engine is
// killed while a turn waits on a tool call's human approval. At the restart the turn
// counts as cut, its request is withdrawn before any successor launches (so nothing can
// spend it), the run's reason says the request was cut, and the continuation tells the
// agent that the approval was cut, was not granted and the call did not run. A kill with
// no approval waiting keeps the ordinary continuation.
func TestAnApprovalCutByAKilledEngineIsWithdrawnAndTheAgentIsTold(t *testing.T) {
	t.Run("an approval waiting", func(t *testing.T) { measureApprovalCutByAKill(t, true) })
	t.Run("no approval waiting", func(t *testing.T) { measureApprovalCutByAKill(t, false) })
}
