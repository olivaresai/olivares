// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// After an UNCLEAN restart (the engine died; no Module.Stop ended its processes), the process
// the session left behind still runs with the session's secret in its environment, and the
// restarted engine holds no handle to it. A person's Stop that comes before the restart's
// recovery has listed the run must end that very process, and report success only once it
// is gone. When this node cannot confirm it gone, the Stop answers 409, the run still never
// resumes, and the recovery of a later start ends the process. When the run recorded no
// identity of its process (a container's or a remote node's run), nothing can confirm it
// gone: the Stop answers 409, and neither that start nor a later one takes it as gone.
func TestAStopAfterAnUncleanRestartEndsTheProcessThatHoldsTheSecret(t *testing.T) {
	t.Run("the stop ends it", func(t *testing.T) { measureStopAfterUncleanRestart(t, stopEndsIt) })
	t.Run("a later restart ends it", func(t *testing.T) { measureStopAfterUncleanRestart(t, laterRestartEndsIt) })
	t.Run("no recorded identity is never taken as gone", func(t *testing.T) { measureStopAfterUncleanRestart(t, noRecordedIdentity) })
}

type uncleanStopCase int

const (
	stopEndsIt uncleanStopCase = iota
	laterRestartEndsIt
	noRecordedIdentity
)

func measureStopAfterUncleanRestart(t *testing.T, c uncleanStopCase) {
	t.Helper()
	unconfirmedAtStop := c != stopEndsIt
	ctx := context.Background()
	// The real process stands for the tree the runner's handle owned (guard, network, tool):
	// its environment holds the session's secret, as the launch spec below does.
	child := exec.Command("sleep", "300")
	child.Env = append(os.Environ(), "GITHUB_TOKEN="+secretCanary)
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
	alive := func() bool {
		select {
		case <-exited:
			return false
		default:
		}
		_, zombie, gone, err := procStart(child.Process.Pid)
		return err != nil || (!gone && !zombie)
	}

	vault := newFakeVault()
	root := t.TempDir()
	options := func(r Runner) []Option {
		return []Option{WithSessionWorkspaceRoot(root), WithRunner(r), WithCredentialSource(staticCred()), WithProviderSecretVault(vault)}
	}
	oldRunner := killedEngineRunner{fakeRunner: &fakeRunner{initSID: "unclean-restart"}, pid: child.Process.Pid}
	if c == noRecordedIdentity {
		oldRunner.pid = 0 // the launch hands back no pid, so the run records no identity
	}
	m, st, tenant, _ := newRuntimeHarness(t, options(oldRunner)...)
	m.QueuedCredentialCapture = sealCredential
	vault.values[tenant.String()+"|env/github"] = secretCanary
	params := secretEnvParams(githubSecretEnv, true)
	params.queuedCredential = launchCredential(model.NewID())
	run, err := createProfiledTestRun(t, m, ctx, tenant, params)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "conversation id", func() bool { d, _ := m.getRun(ctx, tenant, run.RunRef); return d.ClaudeSessionID == "unclean-restart" })
	oldRunner.mu.Lock()
	handed := len(oldRunner.specs) == 1 && specHolds(oldRunner.specs[0], secretCanary)
	oldRunner.mu.Unlock()
	if !handed {
		t.Fatal("the launch did not hand the session its secret: the test would prove nothing")
	}

	// No Module.Stop: the restarted engine finds exactly what a dead engine left.
	successor := &fakeRunner{initSID: "unclean-restart"}
	restarted := restartModule(t, m, st, tenant, options(successor)...)
	restarted.WorkAuthorizer = allowRunAdmin{}
	restarted.stopOrphanedRuns(ctx) // what Start does first, before its background recovery lists any run
	if d, err := restarted.getRun(ctx, tenant, run.RunRef); err != nil || d.State != stateStopped || !endedByTheEngine(d.Reason) {
		t.Fatalf("after the unclean restart: state %q reason %q (%v), want stopped by the engine", d.State, d.Reason, err)
	}
	if !alive() {
		t.Fatal("the left-behind process is not running before the stop: the test would prove nothing")
	}

	if c == laterRestartEndsIt {
		// This node cannot read the process (as when the identity is another node's).
		restarted.rt.environmentRef = "another-node"
	}
	d, err := restarted.stopRun(ctx, tenant, run.RunRef, actorU, actorKindU)
	stillAlive := alive()
	if !unconfirmedAtStop {
		if err != nil || d.State != stateStopped {
			t.Fatalf("the person's stop = state %q (%v), want stopped", d.State, err)
		}
		if stillAlive {
			t.Fatal("the stop reported success while the process holding the session's secret still runs")
		}
	} else {
		var re *runErr
		if err == nil || !errors.As(err, &re) || re.status != http.StatusConflict {
			t.Fatalf("the person's stop with the process unconfirmed = %v, want a 409 and no success", err)
		}
		if !stillAlive {
			t.Fatal("the process this node cannot read was ended: the case is not the one under test")
		}
		r, err := restarted.getRun(ctx, tenant, run.RunRef)
		if err != nil || r.State != stateStopped || endedByTheEngine(r.Reason) {
			t.Fatalf("after the unconfirmed stop: state %q reason %q (%v), want stopped and not to resume", r.State, r.Reason, err)
		}
	}

	// The restart's recovery runs now, after the stop: it starts nothing for the run.
	if err := restarted.Start(ctx); err != nil {
		t.Fatal(err)
	}
	restarted.rt.approvalWG.Wait()
	if n := launchCount(successor); n != 0 {
		t.Fatalf("the restarted engine launched %d process(es) for the session its person stopped", n)
	}

	if c == noRecordedIdentity {
		// Nothing identifies the process: a later restart neither ends it nor settles the run.
		again := restartModule(t, m, st, tenant, options(successor)...)
		if err := again.Start(ctx); err != nil {
			t.Fatal(err)
		}
		again.rt.approvalWG.Wait()
		if !alive() {
			t.Fatal("a later restart ended a process no recorded identity names")
		}
		if n := launchCount(successor); n != 0 {
			t.Fatalf("a later restart launched %d process(es) for the session its person stopped", n)
		}
		r, err := again.getRun(ctx, tenant, run.RunRef)
		if err != nil || r.State != stateStopped || r.Reason != leftProcessUnconfirmedReason {
			t.Fatalf("after the later restart: state %q reason %q (%v), want stopped and still not confirmed ended", r.State, r.Reason, err)
		}
	}
	if c == laterRestartEndsIt {
		// A later restart, on the node that can read the process, ends it.
		again := restartModule(t, m, st, tenant, options(successor)...)
		if err := again.Start(ctx); err != nil {
			t.Fatal(err)
		}
		again.rt.approvalWG.Wait()
		select {
		case <-exited:
		case <-time.After(testHangBound):
			t.Fatal("a later restart left the process holding the session's secret running")
		}
		if n := launchCount(successor); n != 0 {
			t.Fatalf("a later restart launched %d process(es) for the session its person stopped", n)
		}
		r, err := again.getRun(ctx, tenant, run.RunRef)
		if err != nil || r.State != stateStopped || endedByTheEngine(r.Reason) {
			t.Fatalf("after the later restart: state %q reason %q (%v), want stopped and not to resume", r.State, r.Reason, err)
		}
	}
	if d, err := restarted.getRun(ctx, tenant, run.RunRef); err != nil || d.State != stateStopped || d.ProcessState == stateRunning {
		t.Fatalf("the session its person stopped: state %q process %q (%v)", d.State, d.ProcessState, err)
	}
}
