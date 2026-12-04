// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A registered folder that is a linked worktree of a repository elsewhere is granted that
// repository's Git directories: its own entry (<repo>/.git/worktrees/<name>) and the common
// directory (<repo>/.git), which lie outside the folder (, row 16). They are the
// directories that were judged when the launch was built: once the repository's name leads to
// another repository, the child is not started with that repository's Git directory writable.

// linkedWorktreeChildWrites registers a linked worktree of one repository as the folder, builds
// the launch of a child in it with build, and starts a stand-in that writes into the Git
// directory the repository's path names. swap puts a link to a copy of the repository where
// the repository's name is, after the launch was built.
func linkedWorktreeChildWrites(t *testing.T, swap bool, build func(*Module, *resolvedWorkspace) LaunchSpec) (wrote bool, repo, other string) {
	t.Helper()
	confine.RequireLandlock(t, 0)
	h, ctx := newWorktreeHarness(t, WithConfinement([]string{t.TempDir()}, false))
	repo = h.repo
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(base, "linked")
	worktreeGitOut(t, repo, "worktree", "add", "-q", "-b", "linked", folder)
	// The other repository has every name the launch holds: a copy, worktree entry included.
	other = filepath.Join(base, "other")
	if out, err := exec.Command("cp", "-a", repo, other).CombinedOutput(); err != nil {
		t.Fatalf("copy the repository: %v\n%s", err, out)
	}
	ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, registerTestWorkspace(t, h.m, h.tenant, folder))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	spec := build(h.m, ws)
	spec.Program, spec.Args = "/bin/sh", []string{"-c", `(echo x > ` + repo + `/.git/planted-by-the-child) 2>/dev/null && echo WROTE; true`}
	spec.NetworkPolicy = nil
	t.Logf("held folder=%v judged=%v", spec.ConfinementFolder != nil, spec.ConfinementJudgedDirs)
	if swap {
		if err := os.Rename(repo, repo+".real"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, repo); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = os.Remove(repo)
			_ = os.Rename(repo+".real", repo)
		}()
	}
	proc, err := NewProcRunner().Launch(context.Background(), spec)
	if err != nil {
		t.Logf("the launch was refused: %v", err)
		return false, repo, other
	}
	var out strings.Builder
	for f := range proc.Output() {
		out.Write(f.Data)
		out.WriteByte('\n')
	}
	_, _ = proc.Wait()
	t.Logf("the child said:\n%s", out.String())
	return strings.Contains(out.String(), "WROTE"), repo, other
}

var linkedWorktreeLaunches = map[string]func(*Module, *resolvedWorkspace) LaunchSpec{
	"a terminal or an SFTP session": func(m *Module, ws *resolvedWorkspace) LaunchSpec { return m.folderChildSpec(ws, false) },
	"a session": func(m *Module, ws *resolvedWorkspace) LaunchSpec {
		return m.childSpec(CreateRunParams{
			Isolation: IsolationNative, WorkspaceDir: ws.rootReal,
			ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude},
		}, childDecision{ws: ws})
	},
}

func TestALinkedWorktreeFolderIsNotGivenTheGitDirectoryItsRepositorysNameLeadsTo(t *testing.T) {
	for name, build := range linkedWorktreeLaunches {
		t.Run(name, func(t *testing.T) {
			wrote, _, other := linkedWorktreeChildWrites(t, true, build)
			if _, err := os.Lstat(filepath.Join(other, ".git", "planted-by-the-child")); err == nil || wrote {
				t.Errorf("a child in a linked worktree wrote the Git directory of the repository the name led to (said it wrote: %v)", wrote)
			}
		})
	}
}

// With nothing swapped the child writes its own repository's Git directory, as a commit does:
// a session too, whose Git guard's mounts in the common directory are now checked from the
// judged directory.
func TestALinkedWorktreeFolderWritesItsOwnRepositorysGitDirectory(t *testing.T) {
	for name, build := range linkedWorktreeLaunches {
		t.Run(name, func(t *testing.T) {
			wrote, repo, _ := linkedWorktreeChildWrites(t, false, build)
			if _, err := os.Lstat(filepath.Join(repo, ".git", "planted-by-the-child")); err != nil || !wrote {
				t.Errorf("a child in a linked worktree could not write its repository's Git directory: %v (said it wrote: %v)", err, wrote)
			}
		})
	}
}
