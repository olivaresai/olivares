// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// hostStopRun launches one run and sends it a turn. The returned options start the next engine.
func hostStopRun(t *testing.T) (*Module, *fakeRunner, model.TenantID, string, store.Store, []Option) {
	t.Helper()
	ctx := context.Background()
	runner := &fakeRunner{initSID: "host-stop"}
	options := []Option{WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred())}
	m, st, tenant, _ := newRuntimeHarness(t, options...)
	m.QueuedCredentialCapture = sealCredential
	run, err := createRestartableTestRun(t, m, ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU, queuedCredential: launchCredential(model.NewID())})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "conversation id", func() bool { d, _ := m.getRun(ctx, tenant, run.RunRef); return d.ClaudeSessionID == "host-stop" })
	if err := m.sendTextInput(ctx, tenant, run.RunRef, "run the long command"); err != nil {
		t.Fatal(err)
	}
	return m, runner, tenant, run.RunRef, st, options
}

// wantResumed starts the next engine and waits for the run to go on in it.
func wantResumed(t *testing.T, m *Module, st store.Store, tenant model.TenantID, ref string, options []Option) {
	t.Helper()
	if d, err := m.getRun(t.Context(), tenant, ref); err != nil || d.State != stateStopped || !stoppedByTheEngine(d.Reason) {
		t.Fatalf("the run a reboot ended: state %q reason %q (%v), want stopped by the engine", d.State, d.Reason, err)
	}
	if turn := lastTurnOf(t, m, tenant, ref); turn.State != "cut" {
		t.Fatalf("the turn a reboot ended = %+v, want cut", turn)
	}
	restarted := restartModule(t, m, st, tenant, options...)
	if err := restarted.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the run to go on after the reboot", func() bool {
		d, err := restarted.getRun(t.Context(), tenant, ref)
		return err == nil && d.ProcessState == stateRunning
	})
	restarted.rt.approvalWG.Wait()
}

func finalizedRun(t *testing.T, m *Module, tenant model.TenantID, ref string) <-chan struct{} {
	t.Helper()
	lr, ok := m.rt.getLive(tenant, ref)
	if !ok {
		t.Fatal("the run is not live")
	}
	return lr.finalizedCh
}

// At a reboot systemd stops the sessions' scopes and the engine's service together, in no
// order. A session that is ended first is ended by the reboot, and goes on after it.
func TestASessionTheHostEndsJustBeforeTheEngineGoesOnAfterTheReboot(t *testing.T) {
	m, runner, tenant, ref, st, options := hostStopRun(t)
	done := finalizedRun(t, m, tenant, ref)
	runner.lastProc().finish(143)
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-done
	wantResumed(t, m, st, tenant, ref, options)
}

// The engine's own stop may come long after the session's: the host is asked, and one that
// goes down has ended the session, whatever the engine's stop takes to arrive and whatever
// code the tool ends with.
func TestASessionAStoppingHostEndsGoesOnAfterTheReboot(t *testing.T) {
	for _, tc := range []struct {
		name string
		exit int
	}{
		{"Claude Code ends itself on SIGTERM", 143},
		{"Codex ends with 0 on SIGTERM", 0},
		{"SIGTERM ends the tool", -1},
		{"the tool fails as the host goes down", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, runner, tenant, ref, st, options := hostStopRun(t)
			m.rt.stopGrace = 0
			m.rt.hostStopping = func(context.Context) bool { return true }
			done := finalizedRun(t, m, tenant, ref)
			runner.lastProc().finish(tc.exit)
			select {
			case <-done:
			case <-time.After(testHangBound):
				t.Fatal("the run did not settle")
			}
			wantResumed(t, m, st, tenant, ref, options)
		})
	}
}

// A tool that ends on a host that stays up, under an engine that stays up, ended by itself:
// only the host's yes, or the engine's own stop, says otherwise. The engine's stop is waited
// for only when a signal ended the tool.
func TestASessionThatEndsOnAHostThatStaysUpStillFails(t *testing.T) {
	for _, tc := range []struct {
		name  string
		exit  int
		grace time.Duration
	}{
		{"SIGTERM", 143, 10 * time.Millisecond},
		{"a signal", -1, 10 * time.Millisecond},
		{"its own error", 1, 2 * testHangBound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, runner, tenant, ref, _, _ := hostStopRun(t)
			m.rt.stopGrace = tc.grace
			m.rt.hostStopping = func(context.Context) bool { return false }
			done := finalizedRun(t, m, tenant, ref)
			runner.lastProc().finish(tc.exit)
			select {
			case <-done:
			case <-time.After(testHangBound):
				t.Fatal("the run did not settle")
			}
			if d, err := m.getRun(t.Context(), tenant, ref); err != nil || d.State != stateFailed || endedByTheEngine(d.Reason) {
				t.Fatalf("the run = %q %q (%v), want failed", d.State, d.Reason, err)
			}
		})
	}
}

// A person's stop that lands while the host is asked stays that person's stop.
func TestAPersonsStopWhileTheHostIsAskedStaysTheirs(t *testing.T) {
	m, runner, tenant, ref, _, _ := hostStopRun(t)
	asked, answer := make(chan struct{}), make(chan bool, 1)
	m.rt.stopGrace = 0
	m.rt.hostStopping = func(context.Context) bool { close(asked); return <-answer }
	lr, _ := m.rt.getLive(tenant, ref)
	runner.lastProc().finish(143)
	<-asked
	lr.mu.Lock()
	lr.stopRequested, lr.stopReason = true, "stopped by user"
	lr.mu.Unlock()
	answer <- true
	select {
	case <-lr.finalizedCh:
	case <-time.After(testHangBound):
		t.Fatal("the run did not settle")
	}
	if d, err := m.getRun(t.Context(), tenant, ref); err != nil || d.State != stateStopped || endedByTheEngine(d.Reason) {
		t.Fatalf("the run = %q %q (%v), want stopped by the person", d.State, d.Reason, err)
	}
}

// A session the host ended takes its waiting call with it, and the call withdraws its request
// by itself: the request and the run still say that the restart closed it.
func TestAnApprovalWhoseSessionTheHostEndedIsClosedByTheRestart(t *testing.T) {
	fr := &fakeRunner{initSID: dupID}
	clk := &testClock{now: baseTime}
	h, admin, tenant, profile, _ := profiledHTTP(t, fr, clk)
	run, _ := launchProfiledHTTP(t, h, admin, tenant, profile)
	h.m.rt.stopGrace = 0
	h.m.rt.hostStopping = func(context.Context) bool { return true }
	var cut []string
	h.m.rt.CutApproval = func(_ context.Context, _ model.TenantID, ref, _, _ string) (bool, error) {
		cut = append(cut, ref)
		return true, nil
	}
	p := currentSessionPrincipal(t, h, admin, tenant, run)
	wait := func(ref string) (context.CancelFunc, func()) {
		ctx, cancel := context.WithCancel(t.Context())
		end, err := h.m.BeginApprovalWait(ctx, p, ref, clk.get().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return cancel, end
	}
	// One the tool gave up on long before, one that a person answered, one the host cut.
	giveUp, endOld := wait("given-up")
	giveUp()
	endOld()
	clk.advance(time.Minute)
	release, endAnswered := wait("answered")
	endAnswered()
	release()
	die, endCut := wait("cut-by-the-host")
	die()
	endCut()
	_, endWaiting := wait("still-waiting") // its call has not gone away yet
	defer endWaiting()
	done := finalizedRun(t, h.m, tenant, run)
	fr.lastProc().finish(143)
	select {
	case <-done:
	case <-time.After(testHangBound):
		t.Fatal("the run did not settle")
	}
	if !slices.Equal(cut, []string{"cut-by-the-host", "still-waiting"}) {
		t.Fatalf("requests closed by the restart = %q, want the two the host cut", cut)
	}
	if d, err := h.m.getRun(t.Context(), tenant, run); err != nil || d.Reason != engineStoppedApprovalCutReason {
		t.Fatalf("the run's reason = %q (%v), want %q", d.Reason, err, engineStoppedApprovalCutReason)
	}
}
