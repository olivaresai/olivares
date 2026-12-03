// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The engine's git on a registered folder that is a linked worktree is granted the folder's
// Git directories, which lie outside it (folderGit.policy). They are the held folder's own:
// a folder whose own .git names another person's worktree entry, and whose name leads to
// that person's worktree while the policy is made, gets nothing of their repository.
func TestTheEnginesGitIsNotGrantedTheGitDirectoriesTheFoldersNameLedTo(t *testing.T) {
	h, ctx := newWorktreeHarness(t, WithConfinement([]string{t.TempDir()}, false))
	other := gitRepoFixture(t)
	victim := filepath.Join(realPath(t, t.TempDir()), "their-worktree")
	worktreeGitOut(t, other, "worktree", "add", "-q", "-b", "theirs", victim)
	entry := filepath.Join(other, ".git", "worktrees", filepath.Base(victim))
	// The folder's own .git names the other person's entry, as their worktree's does.
	if err := os.RemoveAll(filepath.Join(h.repo, ".git")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(h.repo, ".git"), "gitdir: "+entry+"\n")
	ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	if err := os.Rename(h.repo, h.repo+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, h.repo); err != nil {
		t.Fatal(err)
	}
	p := folderGit{folder: ws, write: true}.policy()
	if err := os.Remove(h.repo); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(h.repo+".real", h.repo); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{entry, filepath.Join(other, ".git")} {
		if slices.Contains(p.ReadWrite, dir) || slices.Contains(p.ReadOnly, dir) {
			t.Errorf("the engine's git on one folder is granted %s, of the repository the folder's name led to (read-write %q, read-only %q)", dir, p.ReadWrite, p.ReadOnly)
		}
	}
}

// A registered folder that is a linked worktree of its own repository keeps its Git
// directories for the engine's git.
func TestTheEnginesGitOnALinkedFolderIsGrantedItsOwnGitDirectories(t *testing.T) {
	h, ctx := newWorktreeHarness(t, WithConfinement([]string{t.TempDir()}, false))
	linked := filepath.Join(realPath(t, t.TempDir()), "linked")
	worktreeGitOut(t, h.repo, "worktree", "add", "-q", "-b", "linked", linked)
	ref := registerTestWorkspace(t, h.m, h.tenant, linked)
	ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	p := folderGit{folder: ws, write: true}.policy()
	for _, dir := range []string{filepath.Join(h.repo, ".git", "worktrees", "linked"), filepath.Join(h.repo, ".git")} {
		if !slices.Contains(p.ReadWrite, dir) {
			t.Errorf("the engine's git on a linked worktree folder is not granted its own %s (read-write %q)", dir, p.ReadWrite)
		}
	}
}
