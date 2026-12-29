// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A hook's content inspection can end the run its credential belongs to, with the same
// stop the duration ceiling and the denial budget use.
func TestStopSessionForPolicyEndsTheRunsOwnSession(t *testing.T) {
	f := newDenialFixture(t, false)
	if err := f.h.m.StopSessionForPolicy(f.principal, "a decoy credential in the session home was touched"); err != nil {
		t.Fatalf("StopSessionForPolicy: %v", err)
	}
	waitFor(t, "the run to stop", func() bool {
		d, err := f.h.m.getRun(t.Context(), f.tenant, f.run)
		return err == nil && d.State == stateStopped
	})
}

// Only the run's own current session credential may end it: not a person's token, not an
// older generation of the credential, not another session's.
func TestStopSessionForPolicyRefusesAnyOtherPrincipal(t *testing.T) {
	f := newDenialFixture(t, false)
	human, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(t.Context(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	stale, other := f.principal, f.principal
	stale.SessionFence++
	other.SessionIdentity = "another-session"
	for name, p := range map[string]auth.Principal{"human": human, "stale fence": stale, "other session": other} {
		if err := f.h.m.StopSessionForPolicy(p, "detail"); err == nil {
			t.Fatalf("%s: a run was stopped without its current session authority", name)
		}
	}
	settle()
	d, err := f.h.m.getRun(t.Context(), f.tenant, f.run)
	if err != nil || d.State == stateStopped {
		t.Fatalf("run state = %v err = %v; refused principals must leave the run alone", d.State, err)
	}
}

// A stop that a policy asks for holds also when the server, or its host, is ending the session at that moment and would
// start it again: the session keeps the policy's reason, whoever is told of such stops hears of it, and the next start
// leaves it stopped and continues the others.
func TestAPolicyStopHoldsWhileTheServerEndsTheSession(t *testing.T) {
	const (
		decoy    = "a decoy credential in the session home was touched"
		stopWait = 2 * time.Second
	)
	endByHost := func(m *Module, lr *liveRun, tool *fakeProc) {
		m.rt.hostStopping = func(context.Context) bool { return true }
		tool.finish(sigtermExit)
		<-lr.finalizedCh
	}
	for _, tc := range []struct {
		name, reason string
		cause        SessionRevocationCause
		// stop makes the policy's stop, or arranges it for the moment the server ends the session. It answers when that
		// stop has nothing more to do.
		stop func(t *testing.T, m *Module, lr *liveRun, tool *fakeProc) <-chan bool
	}{
		{"while its program ends", decoy, RevokedByPolicy, func(t *testing.T, m *Module, lr *liveRun, tool *fakeProc) <-chan bool {
			over := make(chan bool, 1)
			tool.onStop = func() {
				go func() { over <- m.stopOwnedRun(lr, decoy, RevokedByPolicy) }()
				waitFor(t, "the policy's stop", func() bool {
					lr.mu.Lock()
					defer lr.mu.Unlock()
					return lr.stopReason == decoy || len(over) > 0
				})
			}
			return over
		}},
		{"after its host has ended its program", decoy, RevokedByPolicy, func(_ *testing.T, m *Module, lr *liveRun, tool *fakeProc) <-chan bool {
			endByHost(m, lr, tool)
			over := make(chan bool, 1)
			over <- m.stopOwnedRun(lr, decoy, RevokedByPolicy)
			return over
		}},
		{"when something else holds the session until the server stops", decoy, RevokedByPolicy, func(t *testing.T, m *Module, lr *liveRun, tool *fakeProc) <-chan bool {
			endByHost(m, lr, tool)
			release, err := m.lockRunControl(t.Context(), lr.tenant, lr.runRef)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			over := make(chan bool, 1)
			over <- m.stopOwnedRun(lr, decoy, RevokedByPolicy) // it waits stopWait for the session, and does not get it
			return over
		}},
		{"just before it, for a secret", revokedSecretStop("deploy-key"), RevokedSecretGrant, func(_ *testing.T, m *Module, lr *liveRun, _ *fakeProc) <-chan bool {
			m.stopForSecret(lr, "deploy-key")
			lr.mu.Lock()
			lr.markEngineStop() // the server's stop comes before the one that stopForSecret has started
			lr.mu.Unlock()
			over := make(chan bool, 1)
			over <- true
			return over
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			runner := &fakeRunner{}
			options := []Option{WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred()), WithStopWaitDelay(stopWait)}
			m, st, tenant, _ := newRuntimeHarness(t, options...)
			m.QueuedCredentialCapture = sealCredential
			told := watchRevocations(m)
			launch := func(sid string) string {
				t.Helper()
				runner.initSID = sid
				run, err := createRestartableTestRun(t, m, ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU, queuedCredential: launchCredential(model.NewID())})
				if err != nil {
					t.Fatal(err)
				}
				waitFor(t, "conversation id", func() bool { d, _ := m.getRun(ctx, tenant, run.RunRef); return d.ClaudeSessionID == sid })
				return run.RunRef
			}
			other, taken := launch("goes-on"), launch("is-taken")
			lr, ok := m.rt.getLive(tenant, taken)
			if !ok {
				t.Fatal("the session has no process")
			}
			over := tc.stop(t, m, lr, runner.lastProc())
			if err := m.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			if !<-over {
				t.Error("the policy's stop was not taken")
			}
			if d, err := m.getRun(ctx, tenant, taken); err != nil || d.State != stateStopped || d.Reason != tc.reason {
				t.Errorf("the session that a policy stopped: state %q reason %q (%v), want %q %q", d.State, d.Reason, err, stateStopped, tc.reason)
			}
			told.want(t, SessionRevocation{Tenant: tenant, SessionRef: lr.claim.SID, Cause: tc.cause})

			before := launchCount(runner)
			runner.initSID = ""
			restarted := restartModule(t, m, st, tenant, options...)
			if err := restarted.Start(ctx); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the other session to go on", func() bool {
				d, err := restarted.getRun(ctx, tenant, other)
				return err == nil && d.ProcessState == stateRunning
			})
			restarted.rt.approvalWG.Wait() // nothing else may start after this
			if got := launchCount(runner) - before; got != 1 {
				t.Errorf("the next start continued %d sessions, want only the one that no policy stopped", got)
			}
		})
	}
}
