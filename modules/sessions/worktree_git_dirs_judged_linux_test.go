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

	"github.com/olivaresai/olivares/core/model"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A session in a worktree of its own is granted its repository's Git directories, which lie
// inside the registered folder. They are the directories of the folder that was
// judged: once the folder's name leads to another repository, the session is not started
// with that repository's Git directory writable.

// worktreeSessionWrites starts a worktree session's tool stand-in, which writes a file into
// the Git directory its repository's path names, and says whether it wrote. swap puts a link
// to another repository where the registered folder's name is, after the launch was resolved.
func worktreeSessionWrites(t *testing.T, swap bool) (wrote bool, repo, other string) {
	t.Helper()
	confine.RequireLandlock(t, 0)
	h, ctx := newWorktreeHarness(t, WithConfinement([]string{t.TempDir()}, false))
	other = gitRepoFixture(t)
	ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	dir, branch, err := h.m.prepareRunWorktree(ctx, string(model.NewID()), ws, IsolationNative, "", "")
	if err != nil {
		t.Fatal(err)
	}
	spec := h.m.childSpec(CreateRunParams{
		Isolation: IsolationNative, WorkspaceDir: dir, WorktreeBranch: branch,
		ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude},
	}, childDecision{ws: ws})
	spec.Program, spec.Args = "/bin/sh", []string{"-c", `(echo x > ` + h.repo + `/.git/planted-by-the-session) 2>/dev/null && echo WROTE; true`}
	spec.NetworkPolicy = nil // the Git directories are what is asked here, not the tool's network
	if swap {
		if err := os.Rename(h.repo, h.repo+".real"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, h.repo); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = os.Remove(h.repo)
			_ = os.Rename(h.repo+".real", h.repo)
		}()
	}
	proc, err := NewProcRunner().Launch(context.Background(), spec)
	if err != nil {
		t.Logf("the launch was refused: %v", err)
		return false, h.repo, other
	}
	var out strings.Builder
	for f := range proc.Output() {
		out.Write(f.Data)
		out.WriteByte('\n')
	}
	_, _ = proc.Wait()
	t.Logf("the tool said:\n%s", out.String())
	return strings.Contains(out.String(), "WROTE"), h.repo, other
}

func TestAWorktreeSessionIsNotGivenTheGitDirectoryItsFoldersNameLeadsTo(t *testing.T) {
	wrote, _, other := worktreeSessionWrites(t, true)
	if _, err := os.Lstat(filepath.Join(other, ".git", "planted-by-the-session")); err == nil || wrote {
		t.Errorf("a session in a worktree of one repository wrote the Git directory of the repository its folder's name led to (said it wrote: %v)", wrote)
	}
}

// With nothing swapped the session writes its own repository's Git directory, as a commit does.
func TestAWorktreeSessionWritesItsOwnRepositorysGitDirectory(t *testing.T) {
	wrote, repo, _ := worktreeSessionWrites(t, false)
	if _, err := os.Lstat(filepath.Join(repo, ".git", "planted-by-the-session")); err != nil || !wrote {
		t.Errorf("a worktree session could not write its repository's Git directory: %v (said it wrote: %v)", err, wrote)
	}
}

// worktreeSessionGuard builds a worktree session's launch as the runner builds it, with a
// stand-in for the tool that tries to write a hook, the configuration and a file of its own
// in its repository's Git directory, runs it, and returns what the stand-in said. elsewhere
// stands in for the registered folder's name having led to another repository while the
// mount layer worked: the layer's own paths name that repository, and nothing else of the
// launch changes.
func worktreeSessionGuard(t *testing.T, elsewhere bool) (said, repo string, launchErr error) {
	t.Helper()
	confine.RequireLandlock(t, 0)
	h, ctx := newWorktreeHarness(t, WithConfinement([]string{t.TempDir()}, false))
	other := gitRepoFixture(t)
	ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	dir, branch, err := h.m.prepareRunWorktree(ctx, string(model.NewID()), ws, IsolationNative, "", "")
	if err != nil {
		t.Fatal(err)
	}
	spec := h.m.childSpec(CreateRunParams{
		Isolation: IsolationNative, WorkspaceDir: dir, WorktreeBranch: branch,
		ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude},
	}, childDecision{ws: ws})
	git := filepath.Join(ws.rootReal, ".git")
	spec.Program, spec.Args = "/bin/sh", []string{"-c", `(echo x > ` + git + `/hooks/planted-by-the-session) 2>/dev/null && echo HOOK-WRITTEN; (echo "# s" >> ` + git + `/config) 2>/dev/null && echo CONFIG-WRITTEN; (echo x > ` + git + `/own) 2>/dev/null && echo OWN-WRITTEN; echo RAN`}
	spec.NetworkPolicy = nil // the Git guard is what is asked here, not the tool's network
	t.Logf("held folder=%v judged=%v read-only=%q pin=%q", spec.ConfinementFolder != nil, spec.ConfinementJudgedDirs, spec.ConfinementMounts.ReadOnly, spec.ConfinementMounts.Pin)
	cmd, _, state, release, err := NewProcRunner().(*procRunner).command(context.Background(), &spec)
	if err != nil {
		t.Fatalf("the launch was not built: %v", err)
	}
	defer release()
	if strings.Contains(state.Reason, "stay writable") {
		t.Skip("SKIPPED, not passed: this host cannot place the Git guard: " + state.Reason)
	}
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if elsewhere {
		// The other repository's Git directory is a copy of the session's as the launch left it
		// (its worktree records, and the files the guard made), so every path of the layer
		// names something there and the layer itself has nothing to refuse.
		if err := os.RemoveAll(filepath.Join(other, ".git")); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("cp", "-a", git, filepath.Join(other, ".git")).CombinedOutput(); err != nil {
			t.Fatalf("copy the Git directory: %v\n%s", err, out)
		}
		layer, ok := coreconfine.CommandMounts(cmd)
		moved := false
		for i, path := range layer.ReadOnly {
			if strings.HasPrefix(path, ws.rootReal+"/") {
				layer.ReadOnly[i], moved = other+"/"+strings.TrimPrefix(path, ws.rootReal+"/"), true
			}
		}
		if !ok || !moved {
			t.Fatalf("the launch carries no mount layer for the repository: %+v", layer)
		}
		if err := coreconfine.ReplaceCommandMounts(cmd, layer); err != nil {
			t.Fatal(err)
		}
	}
	out, launchErr := cmd.CombinedOutput()
	t.Logf("the launch said (%v):\n%s", launchErr, out)
	return string(out), ws.rootReal, launchErr
}

// A worktree session writes its repository's Git directory, and not its hooks or its
// configuration.
func TestAWorktreeSessionKeepsItsRepositorysGitGuard(t *testing.T) {
	said, _, _ := worktreeSessionGuard(t, false)
	if !strings.Contains(said, "RAN") || !strings.Contains(said, "OWN-WRITTEN") || strings.Contains(said, "HOOK-WRITTEN") || strings.Contains(said, "CONFIG-WRITTEN") {
		t.Errorf("want the session to run with its repository's hooks and configuration read-only:\n%s", said)
	}
}

// The mounts lie on another repository (the folder's name led there while they were made):
// the session is not started with the hooks and the configuration of the repository it is
// granted writable.
func TestAWorktreeSessionWithoutItsGitGuardIsNotStarted(t *testing.T) {
	said, repo, err := worktreeSessionGuard(t, true)
	if err == nil || strings.Contains(said, "RAN") {
		t.Errorf("a worktree session ran with its repository's Git hooks and configuration writable (%v):\n%s", err, said)
	} else if !strings.Contains(said, "in the directory that was checked") {
		t.Errorf("the session was not started, but not because its guard is missing where it is granted (%v):\n%s", err, said)
	}
	if _, err := os.Lstat(filepath.Join(repo, ".git", "hooks", "planted-by-the-session")); err == nil {
		t.Error("the session wrote a hook into its repository")
	}
}
