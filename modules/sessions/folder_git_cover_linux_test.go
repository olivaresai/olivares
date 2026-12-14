// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// THE SERVER'S GIT IN A FOLDER DOES NOT FIND ANOTHER PERSON'S HOME.
//
// The engine runs its own git in a registered folder (a session's worktree, its compare) as a
// confined child built outside the runner (folderGit.start). Like every confined child it sees, in
// each root of people's homes the process names, no home but what its grants lie in: a program
// started as that git does not find Ana's own-key home by its path. Without the cover it does
// (Landlock denies reading it, not stat by path).
func TestTheServersGitInAFolderDoesNotFindAnotherPersonsHome(t *testing.T) {
	requireIsolationHost(t)
	requireSessionMounts(t)
	h, ctx := newWorktreeHarness(t, WithConfinement([]string{t.TempDir()}, false))
	homes := filepath.Join(realPath(t, t.TempDir()), ProfileHomesDirName)
	ana := filepath.Join(homes, "ppf_ana")
	if err := os.MkdirAll(filepath.Join(ana, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	roots, err := NewPersonsRoots(homeEntryDepth, homes)
	if err != nil {
		t.Fatal(err)
	}
	prev := processPersonsRoots.Load()
	t.Cleanup(func() { processPersonsRoots.Store(prev) })
	UsePersonsRoots(roots) // as boot.go names the engine's
	ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	g, err := ws.heldGit(false)
	if err != nil {
		t.Fatal(err)
	}
	cmd, release, err := g.start(ctx, "/bin/sh", []string{"-c", `if [ -e "$1" ]; then echo reached; else echo absent; fi`, "probe", ana})
	if err != nil {
		t.Fatalf("the server's git: %v", err)
	}
	defer release()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the server's git ran: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "absent" {
		t.Errorf("the server's git in a folder finds Ana's own-key home by its path: %s, want absent", got)
	}
}
