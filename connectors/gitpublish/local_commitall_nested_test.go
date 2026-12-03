// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

// Publishing commits every change with git add --all, which would stage a nested repository
// as a gitlink no clone can fetch and the Changes list never shows. The publish is refused by
// the repository's name before anything is staged, and the folder is left as it was.
func TestCommitAllRefusesANestedRepositoryAndStagesNothing(t *testing.T) {
	dir := newRepo(t, "main")
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("limits\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nestedRepositoryIn(t, dir, "platform-api")
	nestedRepositoryIn(t, dir, "billing")
	before := gitIn(t, dir, "rev-parse", "HEAD")
	repo := LocalRepository{Run: realGit(t, dir)}
	_, err := repo.CommitAll(context.Background(), "ship it", "Ada", "ada@example.test")
	if !errors.Is(err, ErrLocalInput) || !strings.Contains(err.Error(), "billing/, platform-api/ are Git repositories of their own") {
		t.Fatalf("CommitAll = %v, want a refusal that names both nested repositories", err)
	}
	if after := gitIn(t, dir, "rev-parse", "HEAD"); after != before {
		t.Fatalf("a refused publish committed: HEAD %s -> %s", before, after)
	}
	if staged := gitIn(t, dir, "diff", "--cached", "--name-only"); staged != "" {
		t.Fatalf("a refused publish staged %q", staged)
	}
	if index := gitIn(t, dir, "ls-files", "--stage"); strings.Contains(index, "160000") {
		t.Fatalf("the index holds a gitlink: %q", index)
	}

	// With the nested repositories moved out, the folder publishes as before.
	for _, name := range []string{"platform-api", "billing"} {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	head, err := repo.CommitAll(context.Background(), "ship it", "Ada", "ada@example.test")
	if err != nil || !head.Committed {
		t.Fatalf("CommitAll after the nested repositories left = %+v, %v", head, err)
	}
}

// A submodule the branch already tracks is a gitlink in HEAD, not an untracked folder: it
// does not stop a publish.
func TestCommitAllKeepsATrackedSubmodule(t *testing.T) {
	dir := newRepo(t, "main")
	nestedRepositoryIn(t, dir, "vendor-lib")
	gitIn(t, dir, "add", "vendor-lib")
	gitIn(t, dir, "commit", "-q", "-m", "track vendor-lib")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	head, err := LocalRepository{Run: realGit(t, dir)}.CommitAll(context.Background(), "ship it", "Ada", "ada@example.test")
	if err != nil || !head.Committed {
		t.Fatalf("CommitAll with a tracked submodule = %+v, %v", head, err)
	}
}
