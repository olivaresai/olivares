// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// Journey 1 on a clean machine: a person's session was open when IT backed the server up, and the restored server
// resumed it by itself. A restore never resumes a session on its own. At the first start after it, a session that was
// open where the backup was taken comes back stopped, and so does one the engine there had stopped, which an ordinary
// restart would have resumed. Each says it was restored from a backup, nothing is launched, and the owner resumes it.
func TestARestoredEstateBringsItsSessionsBackStopped(t *testing.T) {
	ctx := context.Background()
	runner := &fakeRunner{}
	options := []Option{WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred())}
	m, st, tenant, _ := newRuntimeHarness(t, options...)
	m.QueuedCredentialCapture = sealCredential
	launcher := model.NewID()
	launch := func(i int) string {
		t.Helper()
		sid := fmt.Sprintf("restored-conversation-%d", i)
		runner.initSID = sid
		run, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU, queuedCredential: launchCredential(launcher)})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "conversation id", func() bool { d, _ := m.getRun(ctx, tenant, run.RunRef); return d.ClaudeSessionID == sid })
		return run.RunRef
	}
	open := launch(0)          // still running in the store the backup carried
	engineStopped := launch(1) // ended by the engine's own stop there
	m.rt.dropLive(tenant, open)
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	mutateRunForCredentialTest(t, m.Data, tenant, open, func(r model.Record) { r[colState] = stateRunning; r[colReason] = "" })
	if d, err := m.getRun(ctx, tenant, engineStopped); err != nil || d.Reason != engineStoppedReason {
		t.Fatalf("the engine's own stop: reason %q (%v), want %q", d.Reason, err, engineStoppedReason)
	}
	before := launchCount(runner)
	runner.initSID = ""

	restarted := restartModule(t, m, st, tenant, options...)
	marked := 0
	restarted.RestoredFromBackup = func() bool { return true }
	restarted.RestoredRunsStopped = func() { marked++ }
	if err := restarted.Start(ctx); err != nil {
		t.Fatalf("the first start after the restore = %v", err)
	}
	restarted.rt.approvalWG.Wait() // the engine's own resume pass is over
	for _, ref := range []string{open, engineStopped} {
		d, err := restarted.getRun(ctx, tenant, ref)
		if err != nil || d.State != stateStopped || d.Reason != restoredReason {
			t.Errorf("run %s after the restore: state %q reason %q (%v), want stopped, %q", ref, d.State, d.Reason, err, restoredReason)
		}
	}
	if got := launchCount(runner) - before; got != 0 {
		t.Fatalf("the first start after the restore launched %d sessions, want none: a restore resumes nothing by itself", got)
	}
	if marked != 1 {
		t.Fatalf("the restore's marker was let go %d times, want once, after every run it brought back is stopped", marked)
	}
}
