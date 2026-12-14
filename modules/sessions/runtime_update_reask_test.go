// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// reaskTestRunner drives real createRun and resumeRun failure modes through the runtime,
// including procRunner's proc!=nil waitReady() failure path (helper exit 126) and proc==nil
// launch refusals.
type reaskTestRunner struct {
	*fakeRunner
	modeMu     sync.Mutex
	failErr    error
	returnProc bool
	procExit   int
}

func (r *reaskTestRunner) setSucceed() {
	r.modeMu.Lock()
	r.failErr = nil
	r.returnProc = false
	r.procExit = 0
	r.modeMu.Unlock()
}

func (r *reaskTestRunner) setFailNoProc(err error) {
	r.modeMu.Lock()
	r.failErr = err
	r.returnProc = false
	r.procExit = 0
	r.modeMu.Unlock()
}

func (r *reaskTestRunner) setFailWithExitedProc(exitCode int, err error) {
	r.modeMu.Lock()
	r.failErr = err
	r.returnProc = true
	r.procExit = exitCode
	r.modeMu.Unlock()
}

func (r *reaskTestRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	r.modeMu.Lock()
	failErr, returnProc, procExit := r.failErr, r.returnProc, r.procExit
	r.modeMu.Unlock()
	if failErr == nil {
		return r.fakeRunner.Launch(ctx, spec)
	}
	r.mu.Lock()
	r.specs = append(r.specs, spec)
	r.mu.Unlock()
	if !returnProc {
		return nil, failErr
	}
	// Mirror procRunner.Launch's waitReady() failure: the helper process already exited
	// (e.g. exit 126) and Stop is called before returning (p, errors.Join(err, stopErr)).
	p := &fakeProc{out: make(chan OutputFrame, 4), stopped: make(chan struct{})}
	p.finish(procExit)
	r.mu.Lock()
	r.procs = append(r.procs, p)
	r.mu.Unlock()
	return p, errors.Join(failErr, p.Stop(ctx))
}

func knownRunRefs(t *testing.T, m *Module, ctx context.Context, tenant model.TenantID) map[string]bool {
	t.Helper()
	rows, err := m.runsWhere(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]bool, len(rows))
	for _, row := range rows {
		out[row.String(colRunRef)] = true
	}
	return out
}

func newRunRefSince(t *testing.T, m *Module, ctx context.Context, tenant model.TenantID, before map[string]bool) string {
	t.Helper()
	rows, err := m.runsWhere(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		ref := row.String(colRunRef)
		if !before[ref] {
			return ref
		}
	}
	t.Fatal("expected a newly persisted run row after failed createRun")
	return ""
}

// A start or a resume that the engine an update outlived could not finish during the update
// window (including a proc!=nil confinement helper exiting 126 during waitReady and a proc==nil
// boundary refusal in createRun or resumeRunLocked) is asked again by the new engine at its
// start, with the ledger saying why. Running sessions killed by a signal (exit -1), running
// sessions that exited non-zero, non-upgrade launch failures (missing binary, bad dir/config,
// chdir error), and failures before the window are left failed. The next start, which follows
// no update, asks nothing again.
func TestALaunchTheUpdateMadeFailIsAskedAgainByTheNewEngine(t *testing.T) {
	ctx := context.Background()
	runner := &reaskTestRunner{fakeRunner: &fakeRunner{}}
	options := []Option{WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred())}
	m, st, tenant, _ := newRuntimeHarness(t, options...)
	m.QueuedCredentialCapture = sealCredential
	launcher := model.NewID()
	newParams := func() CreateRunParams {
		return CreateRunParams{
			Transport: TransportStreamJSON, Isolation: IsolationNative,
			Actor: actorU, ActorKind: actorKindU,
			queuedCredential: launchCredential(launcher),
		}
	}
	launchRunning := func(sid string) (string, *fakeProc) {
		t.Helper()
		runner.setSucceed()
		runner.initSID = sid
		run, err := createRestartableTestRun(t, m, ctx, tenant, newParams())
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "conversation id "+sid, func() bool {
			d, _ := m.getRun(ctx, tenant, run.RunRef)
			return d.ClaudeSessionID == sid && d.State == stateRunning
		})
		return run.RunRef, runner.lastProc()
	}
	launchStopped := func(sid string) string {
		t.Helper()
		ref, _ := launchRunning(sid)
		if _, err := m.stopRun(ctx, tenant, ref, actorU, actorKindU); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "stopped "+sid, func() bool {
			d, err := m.getRun(ctx, tenant, ref)
			return err == nil && d.State == stateStopped
		})
		return ref
	}
	createFailing := func() string {
		t.Helper()
		before := knownRunRefs(t, m, ctx, tenant)
		if _, err := createRestartableTestRun(t, m, ctx, tenant, newParams()); err == nil {
			t.Fatal("expected createRun to fail")
		}
		return newRunRefSince(t, m, ctx, tenant, before)
	}
	assertFailedRow := func(ref string, wantExit int64, wantReasonSubstr string) {
		t.Helper()
		rec, err := m.loadRun(ctx, tenant, ref)
		if err != nil {
			t.Fatalf("load run %s: %v", ref, err)
		}
		if rec.String(colState) != stateFailed {
			t.Fatalf("run %s: state=%q, want %q", ref, rec.String(colState), stateFailed)
		}
		if rec.Int(colExitCode) != wantExit {
			t.Fatalf("run %s: exit_code=%d, want %d (reason=%q)", ref, rec.Int(colExitCode), wantExit, rec.String(colReason))
		}
		if wantReasonSubstr != "" && !strings.Contains(rec.String(colReason), wantReasonSubstr) {
			t.Fatalf("run %s: reason=%q, want substring %q", ref, rec.String(colReason), wantReasonSubstr)
		}
	}

	// Prepare two stopped runs (to drive real failing resumes in the window) and two running
	// runs (to kill with SIGKILL / exit 1 in the window), plus one launch failure BEFORE the window.
	resumeExit126 := launchStopped("resume-exit-126")
	resumeNoProc := launchStopped("resume-no-proc")
	sigkillRunning, sigkillProc := launchRunning("sigkill-in-window")
	exitedNonZero, exitedProc := launchRunning("exited-nonzero-in-window")

	runner.setFailWithExitedProc(126, networkBoundaryErr(errors.New("helper exited with code 126: unexpected confinement argument")))
	startBefore := createFailing()
	assertFailedRow(startBefore, -1, networkBoundaryErrPrefix)

	time.Sleep(20 * time.Millisecond)
	from := time.Now()
	time.Sleep(20 * time.Millisecond)

	// 1. Start failing with helper exit 126 (proc != nil, waitReady failure) in the window.
	runner.setFailWithExitedProc(126, networkBoundaryErr(errors.New("helper exited with code 126: unexpected confinement argument")))
	startExit126 := createFailing()
	assertFailedRow(startExit126, -1, networkBoundaryErrPrefix)

	// 2. Resume failing with helper exit 126 (proc != nil, waitReady failure) in the window.
	runner.setFailWithExitedProc(126, networkBoundaryErr(errors.New("helper exited with code 126: unexpected confinement argument")))
	if _, err := m.resumeRun(ctx, tenant, resumeExit126, actorU, actorKindU, ""); err == nil {
		t.Fatal("expected resumeRun (exit 126) to fail")
	}
	assertFailedRow(resumeExit126, -1, networkBoundaryErrPrefix)

	// 3. Resume failing before process start (proc == nil, network boundary error) in the window.
	runner.setFailNoProc(networkBoundaryErr(errors.New("mount layer: no valid descriptor")))
	if _, err := m.resumeRun(ctx, tenant, resumeNoProc, actorU, actorKindU, ""); err == nil {
		t.Fatal("expected resumeRun (proc == nil) to fail")
	}
	assertFailedRow(resumeNoProc, -1, networkBoundaryErrPrefix)

	// 4. Running session killed by a signal (exit -1, e.g. SIGKILL/OOM/scope kill) in the window.
	sigkillProc.finish(-1)
	waitFor(t, "sigkill finalized", func() bool {
		d, err := m.getRun(ctx, tenant, sigkillRunning)
		return err == nil && d.State == stateFailed
	})
	assertFailedRow(sigkillRunning, -1, "exit -1")

	// 5. Running session that exited non-zero in the window.
	exitedProc.finish(1)
	waitFor(t, "exited non-zero finalized", func() bool {
		d, err := m.getRun(ctx, tenant, exitedNonZero)
		return err == nil && d.State == stateFailed
	})
	assertFailedRow(exitedNonZero, 1, "exit 1")

	// 6. Non-upgrade launch failure: missing tool binary (exec.ErrNotFound) in the window.
	runner.setFailNoProc(exec.ErrNotFound)
	missingBinary := createFailing()
	assertFailedRow(missingBinary, -1, "the tool is not installed")

	// 7. Non-upgrade launch failure: bad dir/config error in the window.
	runner.setFailNoProc(errors.New("sessions: start: not a directory"))
	badDirConfig := createFailing()
	assertFailedRow(badDirConfig, -1, "tool process launch failed; the session was not started")

	// 8. Non-upgrade launch failure: chdir error wrapped by networkBoundaryErr in the window.
	runner.setFailNoProc(networkBoundaryErr(errors.New("sessions: start \"/proc/self/exe\": chdir /missing/workspace: no such file or directory")))
	boundaryChdir := createFailing()
	assertFailedRow(boundaryChdir, -1, ": chdir ")

	time.Sleep(20 * time.Millisecond)
	to := time.Now()

	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	runner.setSucceed()
	runner.initSID = ""
	launches := launchCount(runner.fakeRunner)

	restarted := restartModule(t, m, st, tenant, append(options, WithUpdateWindow(from, to))...)
	var revalidated int // read after the pass ends (approvalWG.Wait)
	restarted.QueuedLaunchAuthorization = func(_ context.Context, _ model.TenantID, c auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		revalidated++
		return auth.Principal{Kind: auth.KindUser, UserID: c.UserID}, nil
	}
	if err := restarted.Start(ctx); err != nil {
		t.Fatal(err)
	}
	reasked := []string{startExit126, resumeExit126, resumeNoProc}
	for _, ref := range reasked {
		waitFor(t, "reasked run "+ref+" running", func() bool {
			d, err := restarted.getRun(ctx, tenant, ref)
			return err == nil && d.ProcessState == stateRunning
		})
	}
	restarted.rt.approvalWG.Wait()
	if got := launchCount(runner.fakeRunner) - launches; got != len(reasked) || revalidated != len(reasked) {
		t.Fatalf("launches at the new engine's start = %d, credentials revalidated = %d, want %d and %d", got, revalidated, len(reasked), len(reasked))
	}
	for _, ref := range reasked {
		lines := 0
		for _, e := range listRunEvents(t, st, tenant, ref) {
			if e.Event == "resumed" && e.Detail == updateReaskDetail {
				lines++
				if e.Actor != "user:"+launcher.String() {
					t.Fatalf("run %s: actor %q, want user:%s", ref, e.Actor, launcher)
				}
			}
		}
		if lines != 1 {
			t.Fatalf("run %s: update reask ledger lines = %d, want 1", ref, lines)
		}
	}
	stayFailed := []string{startBefore, sigkillRunning, exitedNonZero, missingBinary, badDirConfig, boundaryChdir}
	for _, ref := range stayFailed {
		if d, err := restarted.getRun(ctx, tenant, ref); err != nil || d.State != stateFailed {
			t.Fatalf("run %s: state %q (%v), want it left failed", ref, d.State, err)
		}
	}

	// The next start follows no update: even a fresh helper-126 resume failure is not asked again.
	if _, err := restarted.stopRun(ctx, tenant, resumeExit126, actorU, actorKindU); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "stopped before no-update restart", func() bool {
		d, err := restarted.getRun(ctx, tenant, resumeExit126)
		return err == nil && d.State == stateStopped
	})
	runner.setFailWithExitedProc(126, networkBoundaryErr(errors.New("helper exited with code 126: unexpected confinement argument")))
	restarted.rt.LaunchGate = m.rt.LaunchGate
	if _, err := restarted.resumeRun(ctx, tenant, resumeExit126, actorU, actorKindU, ""); err == nil {
		t.Fatal("expected resumeRun before no-update restart to fail")
	}
	if rec, err := restarted.loadRun(ctx, tenant, resumeExit126); err != nil || rec.String(colState) != stateFailed || rec.Int(colExitCode) != -1 {
		t.Fatalf("resumeExit126 before no-update restart: state=%q exit=%d (%v), want failed / -1", rec.String(colState), rec.Int(colExitCode), err)
	}
	if err := restarted.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	runner.setSucceed()
	launches = launchCount(runner.fakeRunner)
	again := restartModule(t, restarted, st, tenant, options...)
	if err := again.Start(ctx); err != nil {
		t.Fatal(err)
	}
	again.rt.approvalWG.Wait()
	if d, err := again.getRun(ctx, tenant, resumeExit126); err != nil || d.State != stateFailed {
		t.Fatalf("run %s after a start with no update: state %q (%v), want failed", resumeExit126, d.State, err)
	}
	// Only the two runs that were running when restarted.Stop ran (startExit126, resumeNoProc) may resume.
	if got := launchCount(runner.fakeRunner) - launches; got != 2 {
		t.Fatalf("launches at a start that follows no update = %d, want 2 (only engine-stopped runs, not the failed resume)", got)
	}
}

// A real OS process that was already running and killed with SIGKILL inside the update window
// settles with ProcessState.ExitCode() == -1 ("exit -1") and must never be re-launched by
// WithUpdateWindow.
func TestASignalKilledRunningProcessIsNeverRelaunchedByUpdateWindow(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("real SIGKILL process test runs on Linux")
	}
	script := filepath.Join(t.TempDir(), "sigkill-agent.sh")
	body := "#!/bin/sh\nprintf '{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"real-sigkill\"}\\n'\nexec sleep 60\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	realRunner := NewProcRunner()
	options := []Option{
		WithSessionWorkspaceRoot(t.TempDir()),
		WithRunner(realRunner),
		WithProgram(script),
		WithCredentialSource(staticCred()),
	}
	m, st, tenant, _ := newRuntimeHarness(t, options...)
	m.QueuedCredentialCapture = sealCredential
	launcher := model.NewID()

	run, err := createRestartableTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: actorU, ActorKind: actorKindU,
		queuedCredential: launchCredential(launcher),
	})
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	waitFor(t, "real process running", func() bool {
		rec, err := m.loadRun(ctx, tenant, run.RunRef)
		if err != nil || rec.String(colState) != stateRunning || rec.String(colClaudeSessionID) != "real-sigkill" {
			return false
		}
		pid = int(rec.Int(colPID))
		return pid > 0
	})

	time.Sleep(20 * time.Millisecond)
	from := time.Now()
	time.Sleep(20 * time.Millisecond)

	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatalf("SIGKILL pid %d: %v", pid, err)
	}
	waitFor(t, "SIGKILL finalized", func() bool {
		d, err := m.getRun(ctx, tenant, run.RunRef)
		return err == nil && d.State == stateFailed
	})
	rec, err := m.loadRun(ctx, tenant, run.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Int(colExitCode) != -1 || rec.String(colReason) != "exit -1" {
		t.Fatalf("SIGKILL row: exit_code=%d reason=%q, want -1 and %q", rec.Int(colExitCode), rec.String(colReason), "exit -1")
	}

	time.Sleep(20 * time.Millisecond)
	to := time.Now()
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}

	spy := &fakeRunner{}
	restarted := restartModule(t, m, st, tenant, WithSessionWorkspaceRoot(t.TempDir()), WithRunner(spy), WithCredentialSource(staticCred()), WithUpdateWindow(from, to))
	if err := restarted.Start(ctx); err != nil {
		t.Fatal(err)
	}
	restarted.rt.approvalWG.Wait()
	if got := launchCount(spy); got != 0 {
		t.Fatalf("SIGKILLed running session was re-launched (%d launches), want 0", got)
	}
	if d, err := restarted.getRun(ctx, tenant, run.RunRef); err != nil || d.State != stateFailed {
		t.Fatalf("SIGKILLed session state=%q (%v), want failed", d.State, err)
	}
}

// failedByTheUpdate matches upgrade/confinement launch failures (including rows written by
// 1.0.0/1.0.1 engines where resumeRunLocked left exit_code=0 or finalize wrote "launch_error"
// with exit_code=126) and rejects signal-killed running sessions and non-upgrade refusals.
func TestFailedByTheUpdatePredicate(t *testing.T) {
	from := time.Now().Add(-time.Minute)
	to := time.Now().Add(time.Minute)
	inWindow := model.NewTimestamp(time.Now()).String()
	m := New(WithUpdateWindow(from, to))

	cases := []struct {
		name     string
		exitCode int64
		reason   string
		want     bool
	}{
		{
			name:     "1.0.2 network boundary failure on start/resume",
			exitCode: -1,
			reason:   networkBoundaryErrPrefix + "helper exited with code 126: unexpected confinement argument",
			want:     true,
		},
		{
			name:     "1.0.0/1.0.1 resumeRunLocked missing exit_code -1",
			exitCode: 0,
			reason:   networkBoundaryErrPrefix + "mount layer: no valid descriptor",
			want:     true,
		},
		{
			name:     "1.0.0/1.0.1 proc!=nil finalize launch_error with exit 126",
			exitCode: 126,
			reason:   "launch_error",
			want:     true,
		},
		{
			name:     "1.0.0/1.0.1 proc!=nil finalize launch_error with incomplete output",
			exitCode: 126,
			reason:   "launch_error; output incomplete",
			want:     true,
		},
		{
			name:     "explicit engine replaced refusal",
			exitCode: -1,
			reason:   "tool process launch refused: " + coreconfine.EngineReplaced,
			want:     true,
		},
		{
			name:     "SIGKILL/OOM running session",
			exitCode: -1,
			reason:   "exit -1",
			want:     false,
		},
		{
			name:     "running session that printed confinement words before SIGKILL",
			exitCode: -1,
			reason:   "exit -1: unexpected confinement argument",
			want:     false,
		},
		{
			name:     "work launch bind failed",
			exitCode: -1,
			reason:   "work launch bind failed",
			want:     false,
		},
		{
			name:     "driver_resume_refused",
			exitCode: -1,
			reason:   "driver_resume_refused",
			want:     false,
		},
		{
			name:     "driver_handshake_failed",
			exitCode: -1,
			reason:   "driver_handshake_failed",
			want:     false,
		},
		{
			name:     "missing tool binary",
			exitCode: -1,
			reason:   "tool process launch: the tool is not installed on this server; install it from AI tools, then start the session again",
			want:     false,
		},
		{
			name:     "tool binary permission denied",
			exitCode: -1,
			reason:   "tool process launch: this server cannot run the tool's program (permission denied); reinstall it from AI tools",
			want:     false,
		},
		{
			name:     "generic bad dir or config launch failure",
			exitCode: -1,
			reason:   "tool process launch failed; the session was not started",
			want:     false,
		},
		{
			name:     "networkBoundaryErr wrapping chdir failure",
			exitCode: -1,
			reason:   networkBoundaryErrPrefix + `sessions: start "/proc/self/exe": chdir /missing: no such file or directory`,
			want:     false,
		},
		{
			name:     "worktree setup script failed",
			exitCode: -1,
			reason:   "worktree setup failed with exit code 1",
			want:     false,
		},
		{
			name:     "empty reason",
			exitCode: -1,
			reason:   "",
			want:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := model.Record{
				colState:           stateFailed,
				colExitCode:        tc.exitCode,
				colReason:          tc.reason,
				model.ColUpdatedAt: inWindow,
			}
			if got := m.failedByTheUpdate(rec); got != tc.want {
				t.Fatalf("failedByTheUpdate(exit=%d, reason=%q) = %v, want %v", tc.exitCode, tc.reason, got, tc.want)
			}
		})
	}
}

// The window is given only as a span: a zero start, or an end not after it, gives none.
func TestAnEmptyUpdateWindowAsksNothingAgain(t *testing.T) {
	now := time.Now()
	for name, w := range map[string][2]time.Time{
		"zero":     {{}, now},
		"reversed": {now, now.Add(-time.Second)},
		"empty":    {now, now},
	} {
		m := New(WithUpdateWindow(w[0], w[1]))
		if !m.rt.updateFrom.IsZero() || !m.rt.updateTo.IsZero() {
			t.Fatalf("%s window kept: [%v, %v)", name, m.rt.updateFrom, m.rt.updateTo)
		}
	}
}
