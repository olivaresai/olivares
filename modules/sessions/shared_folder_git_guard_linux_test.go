// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// In a folder other people may write, the Git hooks and
// configuration someone planted do not run in another person's terminal, which holds that
// person's own vendor logins (withOwnLogins), and a terminal or an SFTP session cannot plant
// them for the next person.

// gitRepository makes a repository with one commit at root, with the host's git.
func gitRepository(t *testing.T, root string) func(args ...string) string {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal("this test runs git: " + err.Error())
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(gitPath, append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	run("init", "-q")
	run("-c", "user.name=a", "-c", "user.email=a@example.test", "commit", "-q", "--allow-empty", "-m", "first")
	return run
}

// In a folder other people may write, a terminal and an SFTP session see the folder's Git hooks
// and configuration read-only, as a session in the folder does, and the terminal's git runs no
// hook and no fsmonitor command. A person's own "My files", a session's own folder and a
// read-only child keep them as they are.
func TestFolderChildSpecGuardsGitInASharedFolderOnly(t *testing.T) {
	m := New(WithConfinement([]string{t.TempDir()}, false))
	root := t.TempDir()
	gitRepository(t, root)
	hooks, config := filepath.Join(root, ".git", "hooks"), filepath.Join(root, ".git", "config")
	gitEnv := []string{"GIT_CONFIG_COUNT=3", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/dev/null", "GIT_CONFIG_KEY_1=core.fsmonitor", "GIT_CONFIG_VALUE_1=false",
		"GIT_CONFIG_KEY_2=safe.bareRepository", "GIT_CONFIG_VALUE_2=explicit"}
	envOf := func(spec LaunchSpec) []string {
		var out []string
		for _, e := range spec.Env {
			if strings.HasPrefix(e.Name, "GIT_CONFIG_") {
				out = append(out, e.Name+"="+e.Value)
			}
		}
		return out
	}
	for _, tc := range []struct {
		name     string
		ws       *resolvedWorkspace
		readOnly bool
		guarded  bool
	}{
		{"a shared folder", &resolvedWorkspace{rootReal: root}, false, true},
		{"a shared folder, read-only child", &resolvedWorkspace{rootReal: root}, true, false},
		{"a person's own My files", &resolvedWorkspace{rootReal: root, personal: true}, false, false},
		{"a session's own folder", &resolvedWorkspace{rootReal: root, ownRun: "run-own"}, false, false},
	} {
		sftp := m.folderChildSpec(tc.ws, tc.readOnly)
		ro := sftp.ConfinementMounts.ReadOnly
		if guarded := slices.Contains(ro, hooks) && slices.Contains(ro, config); guarded != tc.guarded {
			t.Errorf("%s: hooks and config read-only %t (mounts %v), want %t", tc.name, guarded, ro, tc.guarded)
		}
		if tc.readOnly {
			continue
		}
		term := m.terminalSpec(tc.ws, t.TempDir())
		if got := slices.Equal(term.ConfinementMounts.ReadOnly, ro); !got {
			t.Errorf("%s: the terminal's Git guard %v is not the folder's %v", tc.name, term.ConfinementMounts.ReadOnly, ro)
		}
		want := []string(nil)
		if tc.guarded {
			want = gitEnv
		}
		if got := envOf(term); !slices.Equal(got, want) {
			t.Errorf("%s: the terminal's git configuration %v, want %v", tc.name, got, want)
		}
	}
	// A folder that is not a Git repository has nothing to guard, and its shell starts as before.
	plain := m.folderChildSpec(&resolvedWorkspace{rootReal: t.TempDir()}, false)
	if len(plain.ConfinementMounts.ReadOnly) != 0 || plain.ConfinementMountsNote != "" {
		t.Errorf("a folder with no repository got a Git guard: %+v %q", plain.ConfinementMounts, plain.ConfinementMountsNote)
	}
}

// Person A planted a post-checkout hook and an fsmonitor command in a folder everyone works in
// (as A's own terminal, SFTP or session could before), and put together a bare repository there.
// Person B's terminal, which holds B's own vendor logins, runs git there: neither runs, git does
// not take up the bare repository it finds where B stands (its configuration is A's), and B's
// terminal cannot plant a hook or change the repository's configuration for the next person.
func TestATerminalInASharedFolderRunsNoGitHookAnotherPersonPlanted(t *testing.T) {
	if s := confine.Probe(); s.Mode != confine.ModeLandlock {
		t.Fatal("this security reproducer requires Landlock: " + s.Reason)
	}
	requireSessionMounts(t)
	m, tenant, _, _ := terminalHarness(t)
	root := t.TempDir()
	run := gitRepository(t, root)
	// Each leaves a line in the folder when it runs: the folder is what B's shell may write.
	ran := filepath.Join(root, "planted-ran")
	hook := filepath.Join(root, ".git", "hooks", "post-checkout")
	fsmonitor := filepath.Join(root, ".git", "planted-fsmonitor")
	for path, what := range map[string]string{hook: "hook", fsmonitor: "fsmonitor"} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+what+" >> '"+ran+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Control 1: the host's own git, with no guard, runs the planted hook.
	run("checkout", "-q", "-b", "control")
	if marks, _ := os.ReadFile(ran); !strings.Contains(string(marks), "hook") {
		t.Fatalf("the planted hook did not run on this host (%q): this test measures nothing", marks)
	}
	if err := os.Remove(ran); err != nil {
		t.Fatal(err)
	}
	// A bare repository in the folder, which git on this host takes up by walking into it.
	run("init", "-q", "--bare", filepath.Join(root, "crafted.git"))
	if out := run("-C", filepath.Join(root, "crafted.git"), "rev-parse", "--is-bare-repository"); strings.TrimSpace(out) != "true" {
		t.Fatalf("the bare repository is not one git uses here (%q): this test measures nothing", out)
	}

	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{RootPath: root})
	term := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	if err := term.send(context.Background(), "git status >/dev/null 2>&1; git checkout -q -b person-b 2>/dev/null; "+
		"(printf '#!/bin/sh\\n' > .git/hooks/pre-commit) 2>/dev/null && echo hookwrite=al\"\"lowed || echo hookwrite=de\"\"nied; "+
		"git config core.pager cat 2>/dev/null && echo cfgwrite=al\"\"lowed || echo cfgwrite=de\"\"nied; "+
		"(cd crafted.git && git rev-parse --is-bare-repository >/dev/null 2>&1) && echo bare=us\"\"ed || echo bare=re\"\"fused; "+
		"echo count=$GIT_CONFIG_COUNT; echo branch=$(git rev-parse --abbrev-ref HEAD); echo done=fin\"\"ished\r"); err != nil {
		t.Fatal(err)
	}
	got := readUntil(t, term, "done=finished")
	if !strings.Contains(got, "branch=person-b") {
		t.Fatalf("B's git did not work in the folder:\n%s", got)
	}
	if marks, err := os.ReadFile(ran); err == nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("what A planted ran in B's terminal (%q):\n%s", marks, got)
	}
	if !strings.Contains(got, "hookwrite=denied") || !strings.Contains(got, "cfgwrite=denied") {
		t.Fatalf("B's terminal could plant a hook or change the repository's configuration:\n%s", got)
	}
	if !strings.Contains(got, "count=3") {
		t.Fatalf("B's terminal's git is not told to run no hook and no fsmonitor:\n%s", got)
	}
	if !strings.Contains(got, "bare=refused") {
		t.Fatalf("B's terminal's git took up a bare repository it found in the folder:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(root, ".git", "hooks", "pre-commit")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a hook B's terminal wrote is in the folder: %v", err)
	}

	// Control 2: planting core.fsmonitor runs it under raw git, and the Git guard refuses
	// the repository whole in B's terminal without running it.
	run("config", "core.fsmonitor", fsmonitor)
	status := exec.Command("git", "-C", root, "status")
	status.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	_ = status.Run() // an fsmonitor that answers nothing makes git complain, after it ran
	if marks, _ := os.ReadFile(ran); !strings.Contains(string(marks), "fsmonitor") {
		t.Fatalf("the planted fsmonitor did not run on this host (%q): this test measures nothing", marks)
	}
	if err := os.Remove(ran); err != nil {
		t.Fatal(err)
	}
	term2 := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	if err := term2.send(context.Background(), "git status 2>&1; echo rc=$?; echo done=fin\"\"ished\r"); err != nil {
		t.Fatal(err)
	}
	got2 := readUntil(t, term2, "done=finished")
	if !strings.Contains(got2, "is not accepted on this server") || !strings.Contains(got2, "core.fsmonitor") || !strings.Contains(got2, "rc=128") {
		t.Fatalf("B's terminal did not refuse the planted core.fsmonitor repository:\n%s", got2)
	}
	if marks, err := os.ReadFile(ran); err == nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("planted fsmonitor ran in B's terminal (%q):\n%s", marks, got2)
	}
}
