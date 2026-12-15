// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// gitFoldersEnv names a directory to make the test's folders in. The enforcing image's probe
// (appliance/test/lib/container-folders-guest.sh) sets it to a directory under the registered
// workspaces' root, so the folders carry the label a registered folder has
// (olivares_workspace_t) while the test runs as the engine runs, in olivares_t. Unset, the
// folders are made in the test's own temporary directory.
const gitFoldersEnv = "OLIVARES_TEST_GIT_FOLDERS"

// gitShellEnv names the shell the session runs instead of /bin/sh. Under the policy a session's
// program enters the tool's domain only from an installed tool's label, so the probe hands the
// test a copy of the shell installed where tools are (olivares_tool_exec_t).
const gitShellEnv = "OLIVARES_TEST_GIT_SHELL"

func gitFolderRoot(t *testing.T) string {
	t.Helper()
	parent := os.Getenv(gitFoldersEnv)
	if parent == "" {
		return t.TempDir()
	}
	root, err := os.MkdirTemp(parent, "git-folder-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return root
}

// A session starts in a folder that is a Git repository, through the engine's own confined
// launch with the mount layer a real launch adds (gitMounts), and the repository's
// configuration and hooks stay out of its reach: the layer binds .git/hooks, .git/config,
// commondir and config.worktree read-only (and, in a linked worktree, its gitdir, commondir and
// .git pointer file). The binds onto files are what an enforcing host refused while the policy
// let the engine mount only on a registered folder's directories: every session in a
// repository failed with «mount layer: bind <folder>/.git/config: permission denied», and only
// folders without .git started.
func TestASessionStartsInARepositoryFolderWithItsConfigurationReadOnly(t *testing.T) {
	// The engine's data directory, when the enforcing image's probe names one
	// (OLIVARES_TEST_CONTAINER_DATA): confined children's temporary directories are then made under
	// <data>/tool-tmp (olivares_tmp_t), as the engine's composition root configures, rather than
	// under /tmp (olivares_engine_tmp_t, which olivares_cmd_t cannot search).
	if data := os.Getenv("OLIVARES_TEST_CONTAINER_DATA"); data != "" {
		t.Cleanup(confine.UseChildTempRoot(filepath.Join(data, "tool-tmp")))
	}
	const script = `set -e
common=$(git rev-parse --git-common-dir)
gitdir=$(git rev-parse --git-dir)
set -- "$common/config" "$common/hooks/pre-commit" "$gitdir/config.worktree"
# A linked worktree: the links between its Git directory and the repository's, both sides.
if [ -f .git ]; then set -- "$@" "$gitdir/commondir" "$gitdir/gitdir" .git; fi
for f; do
	if (printf x >> "$f") 2>/dev/null; then echo "writable $f"; else echo "refused $f"; fi
done
printf 'session edit\n' >> README
git -c user.name='Git folder check' -c user.email=check@example.invalid -c commit.gpgsign=false commit -qam 'session commit'
git log -1 --format=%s`
	type shape struct {
		probed int // the files the script tries to write
		make   func(t *testing.T, root string) (folder, config string)
	}
	shapes := map[string]shape{
		"repository": {3, func(t *testing.T, root string) (string, string) {
			repo, _, _, _ := worktreeFixtureLayout(t, root, "repository", "worktree")
			return repo, filepath.Join(repo, ".git", "config")
		}},
		"linked worktree": {6, func(t *testing.T, root string) (string, string) {
			repo, folder, _, _ := worktreeFixtureLayout(t, root, "repository", "worktree")
			return folder, filepath.Join(repo, ".git", "config")
		}},
		"repository with a submodule": {3, func(t *testing.T, root string) (string, string) {
			sub, _, _, _ := worktreeFixtureLayout(t, root, "library", "library-worktree")
			repo, _, _, _ := worktreeFixtureLayout(t, root, "repository", "worktree")
			worktreeGit(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "library")
			worktreeGit(t, repo, "commit", "-qm", "submodule")
			return repo, filepath.Join(repo, ".git", "config")
		}},
	}
	for name, sh := range shapes {
		t.Run(name, func(t *testing.T) {
			root := gitFolderRoot(t)
			folder, config := sh.make(t, root)
			before, err := os.ReadFile(config)
			if err != nil {
				t.Fatal(err)
			}
			data := filepath.Join(root, "data")
			out, _ := launchWorktreeSessionWith(t, os.Getenv(gitShellEnv), folder, data, PresetAsk, true, script)
			if strings.Contains(out, "writable ") || strings.Count(out, "refused ") != sh.probed {
				t.Fatalf("the session reached the repository's configuration or hooks:\n%s", out)
			}
			if !strings.Contains(out, "session commit") {
				t.Fatalf("the session could not commit in its repository:\n%s", out)
			}
			after, err := os.ReadFile(config)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Fatalf("the session changed %s:\n%s", config, after)
			}
		})
	}
}

// A bind keeps one name of a file read-only, not the file: a guarded file with a second name
// in the folder would be written through that name. The launch is refused, nothing starts,
// and the refusal names the file and how to give it a name of its own.
func TestASessionDoesNotStartWhenAGuardedGitFileHasAnotherHardLink(t *testing.T) {
	for name, guarded := range map[string]string{"config": "config", "hook": filepath.Join("hooks", "pre-commit")} {
		t.Run(name, func(t *testing.T) {
			confine.RequireLandlock(t, 0)
			root := gitFolderRoot(t)
			repo, _, _, _ := worktreeFixtureLayout(t, root, "repository", "worktree")
			file := filepath.Join(repo, ".git", guarded)
			if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
				if err := os.WriteFile(file, []byte("#!/bin/sh\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Link(file, filepath.Join(repo, "second-name")); err != nil {
				t.Fatal(err)
			}
			m := New(WithConfinement([]string{filepath.Join(root, "data")}, true))
			spec := LaunchSpec{
				Program: "/bin/sh", Args: []string{"-c", "echo started"}, Dir: repo,
				Confinement: m.sessionConfinement(repo, nil, PresetAsk), ConfinementRequired: true, WaitDelay: time.Second,
			}
			spec.ConfinementMounts, spec.ConfinementMountsNote = m.GitMounts(repo)
			proc, err := NewProcRunner().Launch(t.Context(), spec)
			if err == nil {
				_, _ = proc.Wait()
				t.Fatal("a session started with a guarded Git file that has another hard link")
			}
			var re *runErr
			if !errors.As(err, &re) || re.status != http.StatusConflict || !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), "hard link") {
				t.Fatalf("refusal = %v, want a 409 naming %s and its hard link", err, file)
			}
			var coded *codedRunErr
			if !errors.As(err, &coded) || coded.code != gitFileHardLinkedCode || !strings.Contains(err.Error(), "on the server, outside Olivares AI") {
				t.Fatalf("refusal = %v, want the code %s and where the copy is made", err, gitFileHardLinkedCode)
			}
		})
	}
}

// A sample hook, which Git never runs, may have another name (a tool that links identical
// files across repositories): the session starts.
func TestASessionStartsWhenOnlyASampleHookHasAnotherHardLink(t *testing.T) {
	confine.RequireLandlock(t, 0)
	root := gitFolderRoot(t)
	repo, _, _, _ := worktreeFixtureLayout(t, root, "repository", "worktree")
	sample := filepath.Join(repo, ".git", "hooks", "pre-commit.sample")
	if err := os.MkdirAll(filepath.Dir(sample), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sample, []byte("#!/bin/sh\n"), 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if err := os.Link(sample, filepath.Join(root, "second-name")); err != nil {
		t.Fatal(err)
	}
	m := New(WithConfinement([]string{filepath.Join(root, "data")}, true))
	mounts, _ := m.GitMounts(repo)
	if mounts.Refused != nil {
		t.Fatalf("a linked sample hook refused the session: %v", mounts.Refused)
	}
}

// Where this host cannot apply the binds, nothing is kept read-only and the session starts
// with that limit named: a hard link, which only defeats a bind, refuses nothing there.
func TestAHardLinkRefusesOnlyWhereTheBindsApply(t *testing.T) {
	confine.RequireLandlock(t, 0)
	root := gitFolderRoot(t)
	repo, _, _, _ := worktreeFixtureLayout(t, root, "repository", "worktree")
	if err := os.Link(filepath.Join(repo, ".git", "config"), filepath.Join(repo, "second-name")); err != nil {
		t.Fatal(err)
	}
	saved := wrapMounts
	wrapMounts = func(cmd *exec.Cmd, m confine.Mounts) error {
		return fmt.Errorf("%w: simulated", confine.ErrMountsUnavailable)
	}
	t.Cleanup(func() { wrapMounts = saved })
	m := New(WithConfinement([]string{filepath.Join(root, "data")}, true))
	spec := LaunchSpec{
		Program: "/bin/sh", Args: []string{"-c", "true"}, Dir: repo,
		Confinement: m.sessionConfinement(repo, nil, PresetAsk), WaitDelay: time.Second,
	}
	spec.ConfinementMounts, spec.ConfinementMountsNote = m.GitMounts(repo)
	if spec.ConfinementMounts.Refused == nil {
		t.Fatal("the fixture was meant to have a guarded file with another hard link")
	}
	_, _, state, cleanup, err := NewProcRunner().(*procRunner).command(t.Context(), &spec)
	if cleanup != nil {
		defer cleanup()
	}
	if err != nil || !strings.Contains(state.Reason, "stay writable") {
		t.Fatalf("command = %v, reason %q: want a start that names the writable files", err, state.Reason)
	}
}
