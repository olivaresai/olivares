// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// twoHunkRepo is a repository whose f.txt (lines 1 to 20) changed on line 2 and on
// line 18: two hunks of three lines of context, apart.
func twoHunkRepo(t *testing.T) (string, LocalRepository) {
	t.Helper()
	dir := newRepo(t, "main")
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = "line " + strconv.Itoa(i+1)
	}
	write := func(body []string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte(strings.Join(body, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(lines)
	gitIn(t, dir, "add", "f.txt")
	gitIn(t, dir, "commit", "-q", "-m", "twenty lines")
	lines[1], lines[17] = "second changed", "eighteenth changed"
	write(lines)
	return dir, LocalRepository{Run: realGit(t, dir)}
}

func TestHunksStageOneHunkOfATwoHunkFileAndUnstageIt(t *testing.T) {
	dir, repo := twoHunkRepo(t)
	ctx := context.Background()
	before, err := os.ReadFile(filepath.Join(dir, "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	hunks, err := repo.Hunks(ctx, "f.txt")
	if err != nil {
		t.Fatal(err)
	}
	if hunks.Path != "f.txt" || len(hunks.Unstaged) != 2 || len(hunks.Staged) != 0 || hunks.Truncated {
		t.Fatalf("hunks = %+v, want two unstaged", hunks)
	}
	first := hunks.Unstaged[0]
	if !strings.HasPrefix(first.Header, "@@ -1,") || !strings.Contains(strings.Join(first.Lines, "\n"), "+second changed") || len(first.ID) != 64 {
		t.Fatalf("first hunk = %+v", first)
	}
	if err := repo.StageHunk(ctx, "f.txt", first.ID, false); err != nil {
		t.Fatal(err)
	}
	staged := gitIn(t, dir, "diff", "--cached")
	if !strings.Contains(staged, "+second changed") || strings.Contains(staged, "eighteenth") {
		t.Fatalf("staged diff = %q, want only the first hunk", staged)
	}
	if left := gitIn(t, dir, "diff"); !strings.Contains(left, "+eighteenth changed") || strings.Contains(left, "second changed") {
		t.Fatalf("unstaged diff = %q, want only the second hunk", left)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "f.txt")); string(after) != string(before) {
		t.Fatalf("staging a hunk changed the work tree: %q", after)
	}
	hunks, err = repo.Hunks(ctx, "f.txt")
	if err != nil || len(hunks.Staged) != 1 || len(hunks.Unstaged) != 1 {
		t.Fatalf("after staging: %+v %v", hunks, err)
	}
	if err := repo.StageHunk(ctx, "f.txt", hunks.Staged[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if staged := gitIn(t, dir, "diff", "--cached"); staged != "" {
		t.Fatalf("after unstaging: %q, want nothing staged", staged)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "f.txt")); string(after) != string(before) {
		t.Fatalf("unstaging a hunk changed the work tree: %q", after)
	}
}

// A hunk is named by what the caller read: once the file or the index changed, the id
// names nothing and nothing is staged.
func TestStageHunkRefusesAHunkThatChanged(t *testing.T) {
	dir, repo := twoHunkRepo(t)
	ctx := context.Background()
	hunks, err := repo.Hunks(ctx, "f.txt")
	if err != nil || len(hunks.Unstaged) != 2 {
		t.Fatalf("hunks = %+v %v", hunks, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "f.txt"))
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte(strings.Replace(string(raw), "second changed", "second edited again", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := repo.StageHunk(ctx, "f.txt", hunks.Unstaged[0].ID, false); !errors.Is(err, ErrHunkChanged) {
		t.Fatalf("stale hunk = %v, want ErrHunkChanged", err)
	}
	if err := repo.StageHunk(ctx, "f.txt", hunks.Unstaged[1].ID, true); !errors.Is(err, ErrHunkChanged) {
		t.Fatalf("unstage of an unstaged hunk = %v, want ErrHunkChanged", err)
	}
	if staged := gitIn(t, dir, "diff", "--cached"); staged != "" {
		t.Fatalf("a refused hunk staged %q", staged)
	}
}

func TestHunksRefuseAPathOutsideOrAnIDThatIsNotOne(t *testing.T) {
	dir, repo := twoHunkRepo(t)
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "g.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "sub/g.txt")
	gitIn(t, dir, "commit", "-q", "-m", "sub")
	if err := os.WriteFile(filepath.Join(dir, "sub", "g.txt"), []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 64)
	for _, p := range []string{"", "/etc/passwd", "../f.txt", "./f.txt", ".git/config", ".git", "a//b", "f.txt\x00", "sub"} {
		if _, err := repo.Hunks(ctx, p); !errors.Is(err, ErrLocalInput) {
			t.Errorf("Hunks(%q) = %v, want ErrLocalInput", p, err)
		}
		if err := repo.StageHunk(ctx, p, id, false); !errors.Is(err, ErrLocalInput) {
			t.Errorf("StageHunk(%q) = %v, want ErrLocalInput", p, err)
		}
	}
	for _, bad := range []string{"", "--cached", strings.Repeat("A", 64), strings.Repeat("a", 63), strings.Repeat("a", 65)} {
		if err := repo.StageHunk(ctx, "f.txt", bad, false); !errors.Is(err, ErrLocalInput) {
			t.Errorf("StageHunk id %q = %v, want ErrLocalInput", bad, err)
		}
	}
	if staged := gitIn(t, dir, "diff", "--cached"); staged != "" {
		t.Fatalf("a refused request staged %q", staged)
	}
}

// Only a change of lines in a file both sides hold is split: an untracked file, a new
// or deleted file and a binary file are staged whole, so they list no hunk.
func TestHunksOfAWholeFileChangeAreNone(t *testing.T) {
	dir, repo := twoHunkRepo(t)
	ctx := context.Background()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("untracked.txt", "new\n")
	write("added.txt", "added\n")
	gitIn(t, dir, "add", "added.txt")
	write("blob.bin", "a\x00b\n")
	gitIn(t, dir, "add", "blob.bin")
	gitIn(t, dir, "commit", "-q", "-m", "binary")
	write("blob.bin", "c\x00d\n")
	gitIn(t, dir, "rm", "-q", "a.txt")
	for _, p := range []string{"untracked.txt", "added.txt", "blob.bin", "a.txt", "absent.txt"} {
		hunks, err := repo.Hunks(ctx, p)
		if err != nil || len(hunks.Staged) != 0 || len(hunks.Unstaged) != 0 || hunks.Staged == nil || hunks.Unstaged == nil {
			t.Errorf("Hunks(%q) = %+v %v, want two empty lists", p, hunks, err)
		}
	}
}

// The repository's own configuration cannot change what is staged: no prefix-free or
// blank-suppressed diff, and no whitespace fix or ignored whitespace when applying.
func TestStageHunkIgnoresTheRepositorysDiffAndApplySettings(t *testing.T) {
	dir, repo := twoHunkRepo(t)
	ctx := context.Background()
	for _, kv := range [][2]string{{"diff.noprefix", "true"}, {"diff.mnemonicPrefix", "true"}, {"diff.suppressBlankEmpty", "true"}, {"diff.context", "0"}, {"apply.whitespace", "fix"}, {"apply.ignoreWhitespace", "change"}, {"color.diff", "always"}, {"core.quotePath", "true"}} {
		gitIn(t, dir, "config", kv[0], kv[1])
	}
	// h.txt's first hunk has a blank line of context.
	if err := os.WriteFile(filepath.Join(dir, "h.txt"), []byte("1\n\n3\n4\n5\n6\n7\n8\n9\n10\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "h.txt")
	gitIn(t, dir, "commit", "-q", "-m", "blank context")
	if err := os.WriteFile(filepath.Join(dir, "h.txt"), []byte("one  \n\n3\n4\n5\n6\n7\n8\n9\nten\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hunks, err := repo.Hunks(ctx, "h.txt")
	if err != nil || len(hunks.Unstaged) != 2 {
		t.Fatalf("hunks = %+v %v", hunks, err)
	}
	if err := repo.StageHunk(ctx, "h.txt", hunks.Unstaged[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if index := gitIn(t, dir, "show", ":h.txt"); index != "one  \n\n3\n4\n5\n6\n7\n8\n9\n10" {
		t.Fatalf("index = %q, want the first hunk with its trailing spaces, and only it", index)
	}
}
