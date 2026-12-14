// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// specHolds reports whether a launch handed value to its process: in its environment or
// its arguments.
func specHolds(spec LaunchSpec, value string) bool {
	for _, e := range spec.Env {
		if strings.Contains(e.Value, value) {
			return true
		}
	}
	return slices.ContainsFunc(spec.Args, func(a string) bool { return strings.Contains(a, value) })
}

// A person's Stop that lands right after an engine restart, while the engine's own
// resume is under way and has not reached the session yet, holds: the resume leaves
// the session stopped, starts no process for it, and no process left alive holds the
// secret the session was given. Each fake process stands for the tree the runner's
// handle owns (the guard, its network child and the tool), and its launch spec is that
// tree's environment. Another session the engine stopped, which nobody stopped, comes
// back with its own secret: the resume held back here is the real one.
func TestAStopRightAfterARestartHoldsAndNoProcessKeepsTheSecret(t *testing.T) {
	ctx := context.Background()
	const otherSecret = "ghp_LEAKCANARY_other_session_9876543210"
	vault := newFakeVault()
	runner := &fakeRunner{}
	options := []Option{WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred()), WithProviderSecretVault(vault)}
	m, st, tenant, _ := newRuntimeHarness(t, options...)
	m.QueuedCredentialCapture = sealCredential
	vault.values[tenant.String()+"|env/github"] = secretCanary
	vault.values[tenant.String()+"|env/other"] = otherSecret
	launcher := model.NewID()
	// Each session is handed another secret, so each runs on a profile of its own.
	launch := func(sid string, secrets []SecretEnvRef) string {
		t.Helper()
		runner.initSID = sid
		params := secretEnvParams(secrets, true)
		params.ProviderProfileRef = ownRuntimeTestProfileRef(t, m, tenant)
		params.queuedCredential = launchCredential(launcher)
		run, err := createRestartableTestRun(t, m, ctx, tenant, params)
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "conversation id", func() bool { d, _ := m.getRun(ctx, tenant, run.RunRef); return d.ClaudeSessionID == sid })
		return run.RunRef
	}
	stopped := launch("stop-after-restart", githubSecretEnv)
	other := launch("resumed-after-restart", []SecretEnvRef{{Env: "OTHER_TOKEN", Secret: "env/other"}})
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{stopped, other} {
		if d, err := m.getRun(ctx, tenant, ref); err != nil || d.State != stateStopped || d.Reason != engineStoppedReason {
			t.Fatalf("run %s after the engine stopped: state %q reason %q (%v)", ref, d.State, d.Reason, err)
		}
	}
	runner.initSID = ""
	before := launchCount(runner)

	restarted := restartModule(t, m, st, tenant, options...)
	restarted.WorkAuthorizer = allowRunAdmin{} // the launcher may still give its sessions their secrets
	reached, release := make(chan struct{}), make(chan struct{})
	var first sync.Once
	restarted.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, c auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		first.Do(func() {
			close(reached)
			select {
			case <-release:
			case <-ctx.Done():
			}
		})
		return auth.Principal{Kind: auth.KindUser, UserID: c.UserID}, nil
	}
	if err := restarted.Start(ctx); err != nil {
		t.Fatalf("restart = %v", err)
	}
	select {
	case <-reached:
	case <-time.After(testHangBound):
		t.Fatal("the engine's resume never began")
	}
	stopCtx, cancel := context.WithTimeout(ctx, testHangBound)
	d, err := restarted.stopRun(stopCtx, tenant, stopped, actorU, actorKindU)
	cancel()
	if err != nil || d.State != stateStopped {
		t.Fatalf("the person's stop right after the restart = state %q (%v), want stopped", d.State, err)
	}
	close(release)
	restarted.rt.approvalWG.Wait() // the engine's resume is over: nothing else starts after this

	d, err = restarted.getRun(ctx, tenant, stopped)
	if err != nil {
		t.Fatal(err)
	}
	if d.State != stateStopped || d.ProcessState == stateRunning || endedByTheEngine(d.Reason) {
		t.Fatalf("the session its person stopped, after the engine's resume: state %q, process %q, reason %q; want it stopped by its person with no process",
			d.State, d.ProcessState, d.Reason)
	}
	if o, err := restarted.getRun(ctx, tenant, other); err != nil || o.ProcessState != stateRunning {
		t.Fatalf("the session nobody stopped, after the engine's resume: process %q (%v), want it running again", o.ProcessState, err)
	}

	runner.mu.Lock()
	specs, procs := slices.Clone(runner.specs), slices.Clone(runner.procs)
	runner.mu.Unlock()
	if len(specs) != len(procs) {
		t.Fatalf("the runner recorded %d launches and %d processes, want one process per launch", len(specs), len(procs))
	}
	otherBack := false
	for i, p := range procs {
		if i >= before && specHolds(specs[i], secretCanary) {
			t.Errorf("the engine started process %d for the session its person stopped (alive %t)", i, !p.isDone())
		}
		if p.isDone() {
			continue
		}
		if specHolds(specs[i], secretCanary) {
			t.Errorf("process %d is still alive and its environment holds the stopped session's secret", i)
		}
		otherBack = otherBack || (i >= before && specHolds(specs[i], otherSecret))
	}
	if !otherBack {
		t.Fatal("no live process of the session nobody stopped holds its secret: the engine's resume did not run")
	}
}
