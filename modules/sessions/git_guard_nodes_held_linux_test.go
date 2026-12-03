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

// The Git guard makes the nodes Git would read and the session could create (hooks/,
// commondir, config.worktree) before it mounts them read-only (, row 15). The engine
// makes them in the directory that was judged: once the folder's name leads to another
// repository, nothing is made there, and the session is not started.
func TestTheGitGuardMakesItsNodesOnlyInTheFolderThatWasJudged(t *testing.T) {
	confine.RequireLandlock(t, 0)
	h, ctx := newWorktreeHarness(t, WithConfinement([]string{t.TempDir()}, false))
	ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	spec := h.m.childSpec(CreateRunParams{
		Isolation: IsolationNative, WorkspaceDir: ws.rootReal,
		ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude},
	}, childDecision{ws: ws})
	spec.Program, spec.Args = "/bin/true", nil
	spec.NetworkPolicy = nil
	var made []string
	for _, n := range spec.ConfinementMounts.Create {
		made = append(made, n.Path)
	}
	if len(made) == 0 {
		t.Fatalf("the guard makes no node in a fresh repository; the test asks nothing (read-only %q)", spec.ConfinementMounts.ReadOnly)
	}
	// The other repository is a copy, without the nodes the guard would make.
	other := filepath.Join(filepath.Dir(h.repo), filepath.Base(h.repo)+".other")
	if out, err := exec.Command("cp", "-a", h.repo, other).CombinedOutput(); err != nil {
		t.Fatalf("copy the repository: %v\n%s", err, out)
	}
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
	_, _, state, release, err := NewProcRunner().(*procRunner).command(context.Background(), &spec)
	if err == nil {
		release()
		if strings.Contains(state.Reason, "stay writable") {
			t.Skip("SKIPPED, not passed: this host cannot place the Git guard: " + state.Reason)
		}
	}
	t.Logf("the launch: %v (confinement %s)", err, state)
	for _, path := range made {
		rel, _ := filepath.Rel(h.repo, path)
		if _, statErr := os.Lstat(filepath.Join(other, rel)); statErr == nil {
			t.Errorf("the guard made %s in the repository the folder's name led to", rel)
		}
	}
	if err == nil {
		t.Error("a launch whose folder's name led elsewhere when the guard made its nodes was built; want it refused")
	}
}
