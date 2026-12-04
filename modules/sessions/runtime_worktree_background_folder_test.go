// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"os"
	"strings"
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
