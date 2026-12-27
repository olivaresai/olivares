// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

// A session whose worktree setup outlasts the request's wait starts its tool only in the
// folder judged at that start: a folder disabled, removed from the registered
// folders, or whose root was replaced while the setup ran ends the session with the
// folder's own sentence, the tool never starts, and nothing is written under a replaced root.
func TestWorktreeSetupAfterPendingJudgesTheFolderAgainBeforeTheToolStarts(t *testing.T) {
	cases := []struct {
		name     string
		change   func(t *testing.T, h *worktreeHarness)
		sentence string
	}{
		{
			name: "disabled",
			change: func(t *testing.T, h *worktreeHarness) {
				setSnapshotRegistration(t, h.m, h.tenant, h.ws, colWsState, wsDisabled)
			},
			sentence: "workspace is disabled",
		},
		{
			name: "removed",
			change: func(t *testing.T, h *worktreeHarness) {
				if err := h.m.deleteWorkspace(t.Context(), h.tenant, h.ws, "user:u1", "user"); err != nil {
					t.Fatalf("remove the folder's registration: %v", err)
				}
			},
			sentence: "workspace_ref is not a registered workspace",
		},
		{
			name: "root replaced",
			change: func(t *testing.T, h *worktreeHarness) {
				if err := os.Rename(h.repo, h.repo+".real"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(h.repo, 0o700); err != nil {
					t.Fatal(err)
				}
			},
			sentence: folderRootChanged.msg,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			shortInlineWait(t)
			runner := &setupRunner{startRunning: true}
			h, ctx := newSetupHarness(t, runner)
			h.approveSetup("npm ci")
			dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.params(true))
			if err != nil || dto.State != statePending {
				t.Fatalf("create = state %q, error %v; want pending", dto.State, err)
			}
			setup := runner.setupProc(t)
			c.change(t, h)
			setup.finish(0)
			stored := h.waitState(ctx, dto.RunRef, stateFailed)
			if !strings.Contains(stored.Reason, c.sentence) {
				t.Fatalf("failed run reason = %q, want the folder's own sentence %q", stored.Reason, c.sentence)
			}
			if len(h.fr.specs) != 0 {
				t.Fatalf("the tool started in a folder that was not judged at its start: %d launch(es)", len(h.fr.specs))
			}
			if n := len(runner.setupLaunches()); n != 1 {
				t.Fatalf("setup launches = %d, want 1", n)
			}
			if c.name == "root replaced" {
				entries, err := os.ReadDir(h.repo)
				if err != nil || len(entries) != 0 {
					t.Fatalf("the replaced root holds %d entries (%v); nothing may be written under it", len(entries), err)
				}
			}
		})
	}
}

// folderAnswer is what the folder question of a session answers: held until it is lost.
type folderAnswer struct{ lost atomic.Pointer[error] }

func (a *folderAnswer) lose(err error) { a.lost.Store(&err) }

func (a *folderAnswer) held(context.Context, string, bool) error {
	if err := a.lost.Load(); err != nil {
		return *err
	}
	return nil
}

// pendingSetup is a session whose worktree setup still runs, asking answer about its folder.
func pendingSetup(t *testing.T, runner *setupRunner, opts ...Option) (*worktreeHarness, *folderAnswer, runDTO) {
	t.Helper()
	shortInlineWait(t)
	h, ctx := newSetupHarness(t, runner, opts...)
	h.approveSetup("npm ci")
	answer, p := &folderAnswer{}, h.params(true)
	p.asks.folderHeld = answer.held
	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, p)
	if err != nil || dto.State != statePending {
		t.Fatalf("create = state %q, error %v; want pending", dto.State, err)
	}
	runner.setupProc(t)
	return h, answer, dto
}

// A folder lost while the worktree setup runs ends the setup at once, and the session fails
// with the folder's own sentence. A change that leaves the folder to its person ends nothing.
func TestAFolderLostDuringTheWorktreeSetupEndsTheSetupAndTheStart(t *testing.T) {
	for _, c := range []struct {
		name string
		lose func(t *testing.T, h *worktreeHarness, answer *folderAnswer)
		want error
	}{
		{"right lost", func(t *testing.T, h *worktreeHarness, answer *folderAnswer) {
			answer.lose(errFolderReadOnly)
			h.m.StopForLostFolders(t.Context(), h.tenant)
		}, errFolderReadOnly},
		{"right not readable", func(t *testing.T, h *worktreeHarness, answer *folderAnswer) {
			answer.lose(errors.New("the store is down"))
			h.m.StopForLostFolders(t.Context(), h.tenant)
		}, errFolderUndecided},
		{"folder removed", func(t *testing.T, h *worktreeHarness, _ *folderAnswer) {
			if err := h.m.deleteWorkspace(t.Context(), h.tenant, h.ws, "user:u1", "user"); err != nil {
				t.Fatal(err)
			}
		}, errFolderRefUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The setup ends only when it is told to.
			runner := &setupRunner{waitForContext: true}
			h, answer, dto := pendingSetup(t, runner)
			if n := h.m.StopForLostFolders(t.Context(), h.tenant); n != 0 || runner.setupProc(t).finished() {
				t.Fatalf("a change that left the folder to its person ended %d session(s), its setup ended: %v", n, runner.setupProc(t).finished())
			}

			c.lose(t, h, answer)
			stored := h.waitState(t.Context(), dto.RunRef, stateFailed)
			if !strings.Contains(stored.Reason, c.want.Error()) {
				t.Errorf("failed run reason = %q, want the folder's own sentence %q", stored.Reason, c.want)
			}
			if events := setupEvents(t, h, dto.RunRef); len(events) != 1 || !strings.Contains(events[0], "canceled") {
				t.Errorf("setup ledger = %q, want one canceled event", events)
			}
			if len(h.fr.specs) != 0 {
				t.Errorf("the tool started in a folder its person lost: %d launch(es)", len(h.fr.specs))
			}
		})
	}
}

// changeAtTool runs change while the tool is being started, after the setup.
type changeAtTool struct {
	*setupRunner
	change func()
}

func (r *changeAtTool) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	if spec.Program != worktreeSetupShell {
		r.change()
	}
	return r.setupRunner.Launch(ctx, spec)
}

// A folder lost while the tool starts, when there is no process to stop yet, stops the process
// that start brings.
func TestAFolderLostWhileTheToolStartsAfterASetupStopsTheTool(t *testing.T) {
	setup := &setupRunner{startRunning: true}
	runner := &changeAtTool{setupRunner: setup}
	h, answer, dto := pendingSetup(t, setup, WithRunner(runner))
	runner.change = func() {
		answer.lose(errFolderReadOnly)
		if n := h.m.StopForLostFolders(context.Background(), h.tenant); n != 1 {
			t.Errorf("fixture: the change found %d live sessions, want the one that is starting", n)
		}
	}
	setup.setupProc(t).finish(0)

	stored := h.waitState(t.Context(), dto.RunRef, stateFailed)
	if !strings.Contains(stored.Reason, errFolderReadOnly.Error()) {
		t.Errorf("failed run reason = %q, want %q", stored.Reason, errFolderReadOnly)
	}
	if proc := h.fr.lastProc(); proc == nil || !proc.finished() {
		t.Errorf("the tool still runs in a folder its person lost as it started")
	}
}
