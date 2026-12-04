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

// nestedRepositoryFolder is a session folder whose repository has a new file
// docs/notes.md and, beside it, platform-api/: a Git repository of its own with one
// commit, made in the session's terminal. The runner passes --literal-pathspecs, as
// the session's confined Git does.
func nestedRepositoryFolder(t *testing.T) (string, LocalRepository) {
	t.Helper()
	dir := newRepo(t, "main")
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "notes.md"), []byte("limits\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(dir, "platform-api")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	gitIn(t, nested, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(nested, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, nested, "add", "main.go")
	gitIn(t, nested, "commit", "-q", "-m", "first")
	run := realGit(t, dir)
	literal := func(ctx context.Context, args []string, input string, env []string) (string, error) {
		return run(ctx, append([]string{"--literal-pathspecs"}, args...), input, env)
	}
	return dir, LocalRepository{Run: literal}
}

// A nested repository is listed as «platform-api/». Staging it is refused by its
// name, never as a path outside the session folder, and leaves the index as it was;
// the files beside it stage, and no gitlink is ever written.
func TestStageNamesANestedRepositoryAndStagesTheFilesBesideIt(t *testing.T) {
	dir, repo := nestedRepositoryFolder(t)
	ctx := context.Background()
	status, err := repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var all, files []string
	for _, f := range status.Files {
		all = append(all, f.Path)
		if !strings.HasSuffix(f.Path, "/") {
			files = append(files, f.Path)
		}
	}
	if strings.Join(all, ",") != "docs/notes.md,platform-api/" {
		t.Fatalf("status lists %q, want the file and the nested repository", all)
	}
	err = repo.Stage(ctx, all, false)
	if !errors.Is(err, ErrLocalInput) || !strings.Contains(err.Error(), "platform-api/ is a Git repository of its own") || strings.Contains(err.Error(), "paths must name files") {
		t.Fatalf("staging the nested repository: %v, want a refusal that names it", err)
	}
	if staged := gitIn(t, dir, "diff", "--cached", "--name-only"); staged != "" {
		t.Fatalf("a refused stage staged %q", staged)
	}
	if err := repo.Stage(ctx, files, false); err != nil {
		t.Fatalf("staging the files beside it: %v", err)
	}
	if staged := strings.TrimSpace(gitIn(t, dir, "diff", "--cached", "--name-only")); staged != "docs/notes.md" {
		t.Fatalf("staged %q, want docs/notes.md", staged)
	}
	if index := gitIn(t, dir, "ls-files", "--stage"); strings.Contains(index, "160000") {
		t.Fatalf("the index holds a gitlink: %q", index)
	}
}

// Only a folder entry of a clean path inside the folder is named as a repository;
// every other path keeps the folder refusal.
func TestStageKeepsRefusingPathsOutsideTheFolder(t *testing.T) {
	_, repo := nestedRepositoryFolder(t)
	for _, p := range []string{"/", "../platform-api/", "/etc/", "platform-api//", ".git/", "./platform-api/", "a/../platform-api/"} {
		err := repo.Stage(context.Background(), []string{p}, false)
		if !errors.Is(err, ErrLocalInput) || !strings.Contains(err.Error(), "paths must name files inside the session folder") {
			t.Fatalf("Stage(%q) = %v, want the folder refusal", p, err)
		}
	}
}
