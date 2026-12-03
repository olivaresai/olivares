// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A session in its registered folder is granted the Git directories of a linked worktree,
// which lie outside the folder (sessionConfinement). They are the held folder's own: while
// the launch is built the folder's name may lead to another person's linked worktree, and
// the session is then not granted that person's repository.
func TestASessionInItsFolderIsNotGrantedTheGitDirectoriesItsNameLedTo(t *testing.T) {
	confine.RequireLandlock(t, 0)
	h, ctx := newWorktreeHarness(t, WithConfinement([]string{t.TempDir()}, false))
	other := gitRepoFixture(t)
	victim := filepath.Join(realPath(t, t.TempDir()), "their-worktree")
	worktreeGitOut(t, other, "worktree", "add", "-q", "-b", "theirs", victim)
	ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	// The folder's name leads to the other person's worktree while the launch is built, and
	// to the folder again when the launch starts, so the start itself has nothing to refuse.
	if err := os.Rename(h.repo, h.repo+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, h.repo); err != nil {
		t.Fatal(err)
	}
	spec := h.m.childSpec(CreateRunParams{
		Isolation: IsolationNative, WorkspaceDir: ws.rootReal,
		ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude},
	}, childDecision{ws: ws})
	if err := os.Remove(h.repo); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(h.repo+".real", h.repo); err != nil {
		t.Fatal(err)
	}
	planted := filepath.Join(other, ".git", "planted-by-the-session")
	t.Logf("held folder=%v read-write=%q", spec.ConfinementFolder != nil, spec.Confinement.ReadWrite)
	spec.Program, spec.Args = "/bin/sh", []string{"-c", `(echo x > ` + planted + `) 2>/dev/null && echo WROTE; echo RAN`}
	spec.NetworkPolicy = nil // the Git directories are what is asked here, not the tool's network
	said := ""
	if proc, err := NewProcRunner().Launch(context.Background(), spec); err != nil {
		t.Logf("the launch was refused: %v", err)
	} else {
		var out strings.Builder
		for f := range proc.Output() {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		_, _ = proc.Wait()
		said = out.String()
		t.Logf("the tool said:\n%s", said)
	}
	if _, err := os.Lstat(planted); err == nil || strings.Contains(said, "WROTE") {
		t.Errorf("a session in its own folder wrote the Git directory of the repository its folder's name led to while the launch was built")
	}
}
