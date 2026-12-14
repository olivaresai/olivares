// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// realGit runs the real git in dir, as the confined runner does minus the OS
// boundary: no hooks, no inherited configuration.
func realGit(t *testing.T, dir string) LocalGitRunner {
	t.Helper()
	return func(ctx context.Context, args []string, input string, env []string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}, env...)
		cmd.Stdin = strings.NewReader(input)
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		if err := cmd.Run(); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				return "", &LocalCommandExit{Code: exit.ExitCode(), Err: errors.New(strings.TrimSpace(stderr.String()))}
			}
			return "", err
		}
		return out.String(), nil
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := realGit(t, dir)(context.Background(), args, "", []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test"})
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(out)
}

func newRepo(t *testing.T, branch string) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", branch)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "a.txt")
	gitIn(t, dir, "commit", "-q", "-m", "first")
	return dir
}

// nestedRepositoryIn makes dir/name a Git repository of its own with one commit, as a
// person does in the session's terminal.
func nestedRepositoryIn(t *testing.T, dir, name string) {
	t.Helper()
	nested := filepath.Join(dir, name)
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	gitIn(t, nested, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(nested, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, nested, "add", "main.go")
	gitIn(t, nested, "commit", "-q", "-m", "first")
}

// realStream is realGit for a command that streams its input and its answer.
func realStream(t *testing.T, dir string) LocalGitStream {
	t.Helper()
	return func(ctx context.Context, args []string, in io.Reader, out io.Writer, env []string) error {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}, env...)
		var stderr bytes.Buffer
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, &stderr
		if err := cmd.Run(); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				return &LocalCommandExit{Code: exit.ExitCode(), Err: errors.New(strings.TrimSpace(stderr.String()))}
			}
			return err
		}
		return nil
	}
}

// localRepo is the folder dir's repository with both real runners.
func localRepo(t *testing.T, dir string) LocalRepository {
	t.Helper()
	return LocalRepository{Run: realGit(t, dir), Stream: realStream(t, dir)}
}
