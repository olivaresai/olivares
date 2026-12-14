// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// blobs is a Source of fixed contents, by id.
type blobs map[string]string

func (b blobs) source(id string) (int64, io.Reader, error) {
	content, ok := b[id]
	if !ok {
		return 0, nil, fmt.Errorf("no object %s", id)
	}
	return int64(len(content)), strings.NewReader(content), nil
}

func writeEntryFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// headEntry is what HEAD holds at p in dir.
func headEntry(t *testing.T, dir, p string) TreeEntry {
	t.Helper()
	out := gitIn(t, dir, "ls-tree", "HEAD", "--", p)
	if out == "" {
		return TreeEntry{}
	}
	f := strings.Fields(out)
	return TreeEntry{Mode: f[0], ID: f[2]}
}

func spec(parent string, entries ...CommitEntry) CommitSpec {
	return CommitSpec{Message: "ship it\n\n\nbody  \n", Name: "Ada", Email: "ada@example.test", Parent: parent, Entries: entries}
}

// The commit holds the bytes it was given, whatever the work tree holds by then; the work
// tree is not touched, and the index takes the commit's entry where it held HEAD's.
func TestCommitEntriesCommitsTheGivenBytesNotTheWorkTree(t *testing.T) {
	dir := newRepo(t, "olivares/feature")
	before := gitIn(t, dir, "rev-parse", "HEAD")
	writeEntryFile(t, dir, "a.txt", "written after the judgment\n")
	s := spec(before, CommitEntry{Path: "a.txt", Was: headEntry(t, dir, "a.txt"), Now: TreeEntry{Mode: "100644", ID: "judged"}, Inline: "j"},
		CommitEntry{Path: "dir/new file.txt", Now: TreeEntry{Mode: "100755", ID: "x"}, Inline: "n"})
	s.Source = blobs{"j": "the judged bytes\n", "n": "#!/bin/sh\n"}.source
	head, err := localRepo(t, dir).CommitEntries(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	if !head.Committed || head.Branch != "olivares/feature" || head.Commit != gitIn(t, dir, "rev-parse", "HEAD") || head.Tree != gitIn(t, dir, "rev-parse", "HEAD^{tree}") {
		t.Fatalf("head = %+v", head)
	}
	if got := strings.Join(head.Paths, ","); got != "a.txt,dir/new file.txt" {
		t.Fatalf("paths = %q", got)
	}
	if got := gitIn(t, dir, "show", "HEAD:a.txt"); got != "the judged bytes" {
		t.Fatalf("HEAD:a.txt = %q", got)
	}
	if got := gitIn(t, dir, "ls-tree", "HEAD", "--", "dir/new file.txt"); !strings.HasPrefix(got, "100755 ") {
		t.Fatalf("mode not kept: %q", got)
	}
	if got := gitIn(t, dir, "log", "-1", "--format=%an <%ae>|%cn <%ce>|%P|%B"); got != "Ada <ada@example.test>|Ada <ada@example.test>|"+before+"|ship it\n\nbody" {
		t.Fatalf("commit = %q", got)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(raw) != "written after the judgment\n" {
		t.Fatalf("the work tree was touched: %q", raw)
	}
	// The later write shows as a change; the new file, never written in the work tree,
	// shows as deleted there.
	if got := gitIn(t, dir, "status", "--porcelain"); got != "M a.txt\n D \"dir/new file.txt\"" && got != "M a.txt\n D dir/new file.txt" {
		t.Fatalf("status = %q", got)
	}
	if got := gitIn(t, dir, "for-each-ref", "refs/olivares/"); got != "" {
		t.Fatalf("a temporary ref is left: %q", got)
	}
}

// An entry somebody else staged stays in the index; only HEAD's entries are replaced.
func TestCommitEntriesKeepsAnIndexEntryItDidNotMake(t *testing.T) {
	dir := newRepo(t, "main")
	writeEntryFile(t, dir, "b.txt", "b\n")
	gitIn(t, dir, "add", "b.txt")
	gitIn(t, dir, "commit", "-q", "-m", "b")
	writeEntryFile(t, dir, "b.txt", "staged by somebody else\n")
	gitIn(t, dir, "add", "b.txt")
	staged := gitIn(t, dir, "rev-parse", ":b.txt")
	parent := gitIn(t, dir, "rev-parse", "HEAD")
	s := spec(parent, CommitEntry{Path: "a.txt", Was: headEntry(t, dir, "a.txt"), Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "a"},
		CommitEntry{Path: "b.txt", Was: TreeEntry{Mode: "100644", ID: "not what HEAD holds"}, Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "b"})
	s.Source = blobs{"a": "two\n", "b": "mine\n"}.source
	if _, err := localRepo(t, dir).CommitEntries(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, dir, "rev-parse", ":b.txt"); got != staged {
		t.Fatalf("the staged entry of b.txt was replaced: %s, want %s", got, staged)
	}
	if got, want := gitIn(t, dir, "rev-parse", ":a.txt"), gitIn(t, dir, "rev-parse", "HEAD:a.txt"); got != want {
		t.Fatalf("the index did not take the commit's a.txt: %s, want %s", got, want)
	}
}

// A file that became a directory, and a directory that became a file, are committed.
func TestCommitEntriesReplacesAFileByADirectory(t *testing.T) {
	dir := newRepo(t, "main")
	writeEntryFile(t, dir, "build", "a file\n")
	writeEntryFile(t, dir, "out/x", "x\n")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "two")
	parent := gitIn(t, dir, "rev-parse", "HEAD")
	s := spec(parent,
		CommitEntry{Path: "build", Was: headEntry(t, dir, "build")},
		CommitEntry{Path: "build/app", Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "app"},
		CommitEntry{Path: "out/x", Was: headEntry(t, dir, "out/x")},
		CommitEntry{Path: "out", Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "out"})
	s.Source = blobs{"app": "app\n", "out": "now a file\n"}.source
	if _, err := localRepo(t, dir).CommitEntries(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, dir, "ls-tree", "-r", "--name-only", "HEAD"); got != "a.txt\nbuild/app\nout" {
		t.Fatalf("tree = %q", got)
	}
	if got := gitIn(t, dir, "ls-files"); got != "a.txt\nbuild/app\nout" {
		t.Fatalf("index = %q", got)
	}
}

// HEAD moves only if it still names the commit the entries were judged against.
func TestCommitEntriesRefusesWhenTheBranchMoved(t *testing.T) {
	dir := newRepo(t, "main")
	parent := gitIn(t, dir, "rev-parse", "HEAD")
	writeEntryFile(t, dir, "c.txt", "c\n")
	gitIn(t, dir, "add", "c.txt")
	gitIn(t, dir, "commit", "-q", "-m", "somebody else's")
	moved := gitIn(t, dir, "rev-parse", "HEAD")
	s := spec(parent, CommitEntry{Path: "a.txt", Was: headEntry(t, dir, "a.txt"), Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "a"})
	s.Source = blobs{"a": "two\n"}.source
	_, err := localRepo(t, dir).CommitEntries(context.Background(), s)
	var refusal *CommitRefusal
	if !errors.As(err, &refusal) || !errors.Is(err, ErrBranchMoved) {
		t.Fatalf("err = %v, want ErrBranchMoved", err)
	}
	if got := gitIn(t, dir, "rev-parse", "HEAD"); got != moved {
		t.Fatalf("HEAD = %s, want %s", got, moved)
	}
	if got := gitIn(t, dir, "for-each-ref", "refs/olivares/"); got != "" {
		t.Fatalf("a temporary ref is left: %q", got)
	}
}

// The first commit of a branch, and paths no command line could hold.
func TestCommitEntriesOnAnUnbornBranchWithManyFiles(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	const n = 20000
	entries := make([]CommitEntry, 0, n+1)
	for i := range n {
		entries = append(entries, CommitEntry{Path: fmt.Sprintf("generated/a-rather-long-directory-name/file-%05d.txt", i), Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "same"})
	}
	odd := "odd \"name\"\twith\\tab\x01.txt"
	entries = append(entries, CommitEntry{Path: odd, Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "same"})
	s := spec("", entries...)
	s.Source = blobs{"same": "same\n"}.source
	head, err := localRepo(t, dir).CommitEntries(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	if len(head.Paths) != n+1 {
		t.Fatalf("committed %d paths, want %d", len(head.Paths), n+1)
	}
	if got := gitIn(t, dir, "ls-files", "-z", "--", odd); got != odd+"\x00" {
		t.Fatalf("index = %q", got)
	}
	if got := gitIn(t, dir, "status", "--porcelain", "--untracked-files=no", "--", "generated/a-rather-long-directory-name/file-00000.txt"); got != "D generated/a-rather-long-directory-name/file-00000.txt" {
		t.Fatalf("status = %q", got)
	}
}

// A repository whose attributes convert line endings commits the bytes Git would store:
// WriteObject converts, the commit names the object written.
func TestCommitEntriesInARepositoryThatConvertsLineEndings(t *testing.T) {
	dir := newRepo(t, "main")
	writeEntryFile(t, dir, ".gitattributes", "*.txt text eol=crlf\n*.bin -text\n")
	gitIn(t, dir, "add", ".gitattributes")
	gitIn(t, dir, "commit", "-q", "-m", "attributes")
	repo := localRepo(t, dir)
	ctx := context.Background()
	conv, err := repo.Conversions(ctx, []string{"a.txt", "b.bin", "c.md"})
	if err != nil {
		t.Fatal(err)
	}
	if !conv["a.txt"].Text || conv["b.bin"].Any() || conv["c.md"].Any() {
		t.Fatalf("conversions = %+v", conv)
	}
	content := []byte("one\r\ntwo\r\n")
	if !conv["a.txt"].Converts(content) || conv["a.txt"].Converts([]byte("lf only\n")) {
		t.Fatal("Converts is wrong")
	}
	id, err := repo.WriteObject(ctx, "a.txt", strings.NewReader(string(content)), true)
	if err != nil {
		t.Fatal(err)
	}
	s := spec(gitIn(t, dir, "rev-parse", "HEAD"), CommitEntry{Path: "a.txt", Was: headEntry(t, dir, "a.txt"), Now: TreeEntry{Mode: "100644", ID: id}})
	if _, err := repo.CommitEntries(ctx, s); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, dir, "cat-file", "-p", "HEAD:a.txt"); got != "one\ntwo" {
		t.Fatalf("HEAD:a.txt = %q, want Git's conversion", got)
	}
	// The work tree holds what the commit holds, converted back: nothing shows as changed.
	writeEntryFile(t, dir, "a.txt", string(content))
	if got := gitIn(t, dir, "status", "--porcelain"); got != "" {
		t.Fatalf("status = %q", got)
	}
}

// A nested repository the branch does not track is never committed; one it tracks is.
func TestCommitEntriesNestedRepositories(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t, "main")
	nestedRepositoryIn(t, dir, "vendor-lib")
	gitIn(t, dir, "add", "vendor-lib")
	gitIn(t, dir, "commit", "-q", "-m", "track vendor-lib")
	nestedRepositoryIn(t, dir, "platform-api")
	parent := gitIn(t, dir, "rev-parse", "HEAD")
	commit := gitIn(t, dir, "-C", filepath.Join(dir, "platform-api"), "rev-parse", "HEAD")
	s := spec(parent, CommitEntry{Path: "platform-api", Now: TreeEntry{Mode: gitlinkMode, ID: commit}})
	_, err := localRepo(t, dir).CommitEntries(ctx, s)
	var refusal *CommitRefusal
	if !errors.As(err, &refusal) || refusal.Reason != CommitRefusedNestedRepository || !strings.Contains(err.Error(), "platform-api is a Git repository of its own") {
		t.Fatalf("err = %v, want nested_repository naming platform-api", err)
	}
	if got := gitIn(t, dir, "rev-parse", "HEAD"); got != parent {
		t.Fatal("a refused ship committed")
	}
	// Another file ships while the untracked repository is in the folder.
	s = spec(parent, CommitEntry{Path: "a.txt", Was: headEntry(t, dir, "a.txt"), Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "a"})
	s.Source = blobs{"a": "two\n"}.source
	if head, err := localRepo(t, dir).CommitEntries(ctx, s); err != nil || !head.Committed {
		t.Fatalf("a ship beside a nested repository = %+v, %v", head, err)
	}
}

func TestCommitEntriesRefusals(t *testing.T) {
	ctx := context.Background()
	t.Run("detached HEAD has no branch to publish", func(t *testing.T) {
		dir := newRepo(t, "main")
		gitIn(t, dir, "checkout", "-q", "--detach")
		if _, err := localRepo(t, dir).CommitEntries(ctx, spec("")); !errors.Is(err, ErrNoBranch) {
			t.Fatalf("err = %v, want ErrNoBranch", err)
		}
	})
	t.Run("nothing to commit on a branch without a commit", func(t *testing.T) {
		dir := t.TempDir()
		gitIn(t, dir, "init", "-q", "-b", "main")
		if _, err := localRepo(t, dir).CommitEntries(ctx, spec("")); !errors.Is(err, ErrNoCommit) {
			t.Fatalf("err = %v, want ErrNoCommit", err)
		}
	})
	t.Run("nothing to commit names HEAD and needs no message", func(t *testing.T) {
		dir := newRepo(t, "main")
		head, err := localRepo(t, dir).CommitEntries(ctx, CommitSpec{})
		if err != nil || head.Committed || head.Commit != gitIn(t, dir, "rev-parse", "HEAD") {
			t.Fatalf("head = %+v, %v", head, err)
		}
	})
	t.Run("a message and an identity are needed, and nothing is written without them", func(t *testing.T) {
		dir := newRepo(t, "main")
		parent := gitIn(t, dir, "rev-parse", "HEAD")
		e := CommitEntry{Path: "a.txt", Was: headEntry(t, dir, "a.txt"), Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "a"}
		for _, s := range []CommitSpec{{Message: " ", Name: "Ada", Email: "ada@example.test", Parent: parent, Entries: []CommitEntry{e}},
			{Message: "m", Parent: parent, Entries: []CommitEntry{e}}} {
			if _, err := localRepo(t, dir).CommitEntries(ctx, s); !errors.Is(err, ErrLocalInput) {
				t.Fatalf("err = %v, want ErrLocalInput", err)
			}
		}
		if got := gitIn(t, dir, "rev-parse", "HEAD"); got != parent {
			t.Fatal("a refused ship committed")
		}
	})
	t.Run("a path Git cannot take is refused", func(t *testing.T) {
		dir := newRepo(t, "main")
		s := spec(gitIn(t, dir, "rev-parse", "HEAD"), CommitEntry{Path: "../out.txt", Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "a"})
		s.Source = blobs{"a": "x\n"}.source
		if _, err := localRepo(t, dir).CommitEntries(ctx, s); !errors.Is(err, ErrLocalInput) {
			t.Fatalf("err = %v, want ErrLocalInput", err)
		}
	})
}

// The reads that grow with the folder put nothing on the command line.
func TestHeadAndIndexEntries(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t, "main")
	writeEntryFile(t, dir, "b.txt", "b\n")
	gitIn(t, dir, "add", "b.txt")
	gitIn(t, dir, "commit", "-q", "-m", "b")
	repo := localRepo(t, dir)
	head, err := repo.HeadEntries(ctx, func(p string) bool { return p == "b.txt" })
	if err != nil || len(head) != 1 || head["b.txt"] != headEntry(t, dir, "b.txt") {
		t.Fatalf("HeadEntries = %+v, %v", head, err)
	}
	writeEntryFile(t, dir, "b.txt", "staged\n")
	gitIn(t, dir, "add", "b.txt")
	gitIn(t, dir, "rm", "-q", "--cached", "a.txt")
	index, err := repo.IndexEntries(ctx, gitIn(t, dir, "rev-parse", "HEAD"), func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if index["b.txt"].ID != gitIn(t, dir, "rev-parse", ":b.txt") || index["a.txt"] != (IndexEntry{}) || len(index) != 2 {
		t.Fatalf("IndexEntries = %+v", index)
	}
	if _, listed := index["a.txt"]; !listed {
		t.Fatal("a path the index lacks is not listed")
	}
}

func TestIgnoredAndAheadCommits(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t, "main")
	writeEntryFile(t, dir, ".gitignore", "*.log\n")
	gitIn(t, dir, "add", ".gitignore")
	gitIn(t, dir, "commit", "-q", "-m", "ignore")
	repo := localRepo(t, dir)
	ign, err := repo.Ignored(ctx, []string{"debug.log", "keep.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !ign["debug.log"] || ign["keep.txt"] {
		t.Fatalf("Ignored = %+v", ign)
	}
	ignNone, err := repo.Ignored(ctx, []string{"keep.txt"})
	if err != nil || len(ignNone) != 0 {
		t.Fatalf("Ignored(none) = %+v, %v", ignNone, err)
	}
	gitIn(t, dir, "checkout", "-q", "-b", "feature")
	writeEntryFile(t, dir, "one.txt", "1\n")
	gitIn(t, dir, "add", "one.txt")
	gitIn(t, dir, "commit", "-q", "-m", "other person's commit")
	c1 := gitIn(t, dir, "rev-parse", "HEAD")
	writeEntryFile(t, dir, "two.txt", "2\n")
	gitIn(t, dir, "add", "two.txt")
	gitIn(t, dir, "commit", "-q", "-m", "session commit")
	c2 := gitIn(t, dir, "rev-parse", "HEAD")
	ahead, err := repo.AheadCommits(ctx, "main", 10, func(sha string) bool { return sha == c2 })
	if err != nil {
		t.Fatal(err)
	}
	if !ahead.Known || ahead.Total != 2 || ahead.Other != 1 || len(ahead.Commits) != 2 || ahead.Commits[0].SHA != c2 || ahead.Commits[1].SHA != c1 {
		t.Fatalf("AheadCommits = %+v", ahead)
	}
}

// CommitEntries must verify the resulting tree diff against spec.Entries before moving HEAD,
// refusing without updating HEAD, index, or leaving temporary refs if a directory/file
// conflict would silently delete or alter a left-out path.
func TestCommitEntriesRefusesCollateralTreeChangesBeforeMovingHead(t *testing.T) {
	ctx := context.Background()

	t.Run("file_to_dir_without_explicit_delete", func(t *testing.T) {
		dir := newRepo(t, "main")
		writeEntryFile(t, dir, "foo", "orig\n")
		gitIn(t, dir, "add", "foo")
		gitIn(t, dir, "commit", "-q", "-m", "add foo")
		parent := gitIn(t, dir, "rev-parse", "HEAD")

		writeEntryFile(t, dir, "foo", "staged\n")
		gitIn(t, dir, "add", "foo")
		staged := gitIn(t, dir, "rev-parse", ":foo")

		s := spec(parent, CommitEntry{Path: "foo/bar.txt", Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "bar"})
		s.Source = blobs{"bar": "bar\n"}.source
		_, err := localRepo(t, dir).CommitEntries(ctx, s)
		var refusal *CommitRefusal
		if !errors.As(err, &refusal) || refusal.Reason != CommitRefusedGit {
			t.Fatalf("err = %v, want CommitRefusedGit", err)
		}
		if got := gitIn(t, dir, "rev-parse", "HEAD"); got != parent {
			t.Fatalf("HEAD moved to %s, want %s", got, parent)
		}
		if got := gitIn(t, dir, "rev-parse", ":foo"); got != staged {
			t.Fatalf("staged :foo = %s, want %s", got, staged)
		}
		if got := gitIn(t, dir, "for-each-ref", "refs/olivares/"); got != "" {
			t.Fatalf("temporary ref left: %q", got)
		}
	})

	t.Run("dir_to_file_without_explicit_child_delete", func(t *testing.T) {
		dir := newRepo(t, "main")
		writeEntryFile(t, dir, "dir/a.txt", "a\n")
		writeEntryFile(t, dir, "dir/b.txt", "b\n")
		gitIn(t, dir, "add", "dir/a.txt", "dir/b.txt")
		gitIn(t, dir, "commit", "-q", "-m", "add dir")
		parent := gitIn(t, dir, "rev-parse", "HEAD")

		s := spec(parent,
			CommitEntry{Path: "dir/a.txt", Was: headEntry(t, dir, "dir/a.txt")},
			CommitEntry{Path: "dir", Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "dir"})
		s.Source = blobs{"dir": "file\n"}.source
		_, err := localRepo(t, dir).CommitEntries(ctx, s)
		var refusal *CommitRefusal
		if !errors.As(err, &refusal) || refusal.Reason != CommitRefusedGit {
			t.Fatalf("err = %v, want CommitRefusedGit", err)
		}
		if got := gitIn(t, dir, "rev-parse", "HEAD"); got != parent {
			t.Fatalf("HEAD moved to %s, want %s", got, parent)
		}
		if got := gitIn(t, dir, "cat-file", "-p", "HEAD:dir/b.txt"); got != "b" {
			t.Fatalf("HEAD:dir/b.txt = %q, want b", got)
		}
		if got := gitIn(t, dir, "for-each-ref", "refs/olivares/"); got != "" {
			t.Fatalf("temporary ref left: %q", got)
		}
	})
}

// takeIndex must never wipe an unrelated staged index entry via a directory/file conflict.
func TestCommitEntriesDFConflictPreservesStagedOnlyEntry(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t, "main")
	parent := gitIn(t, dir, "rev-parse", "HEAD")

	// Staged-only untracked file "foo" (not in HEAD).
	writeEntryFile(t, dir, "foo", "staged only\n")
	gitIn(t, dir, "add", "foo")
	staged := gitIn(t, dir, "rev-parse", ":foo")

	s := spec(parent, CommitEntry{Path: "foo/bar.txt", Now: TreeEntry{Mode: "100644", ID: "x"}, Inline: "bar"})
	s.Source = blobs{"bar": "bar\n"}.source
	head, err := localRepo(t, dir).CommitEntries(ctx, s)
	if err != nil {
		t.Fatalf("CommitEntries = %v", err)
	}
	if !head.Committed || !strings.Contains(strings.Join(head.Paths, ","), "foo/bar.txt") {
		t.Fatalf("head = %+v", head)
	}
	if got := gitIn(t, dir, "rev-parse", ":foo"); got != staged {
		t.Fatalf("staged-only :foo was wiped: got %s, want %s", got, staged)
	}
}
