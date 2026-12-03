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

// conflictRepo is a repository whose f.txt changed one line on main ("ours") and on
// other ("theirs"), and a file only theirs deleted, d.txt, that ours changed.
func conflictRepo(t *testing.T) (string, LocalRepository) {
	t.Helper()
	dir := newRepo(t, "main")
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("f.txt", "one\nbase\nthree\n")
	write("d.txt", "kept\n")
	gitIn(t, dir, "add", "f.txt", "d.txt")
	gitIn(t, dir, "commit", "-q", "-m", "base")
	gitIn(t, dir, "switch", "-q", "-c", "other")
	write("f.txt", "one\ntheirs\nthree\n")
	gitIn(t, dir, "rm", "-q", "d.txt")
	gitIn(t, dir, "commit", "-q", "-a", "-m", "theirs")
	gitIn(t, dir, "switch", "-q", "main")
	write("f.txt", "one\nours\nthree\n")
	write("d.txt", "changed\n")
	gitIn(t, dir, "commit", "-q", "-a", "-m", "ours")
	return dir, LocalRepository{Run: realGit(t, dir)}
}

// stopOn runs a Git command that is expected to stop on a conflict.
func stopOn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := realGit(t, dir)(context.Background(), args, "", []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test"}); err == nil {
		t.Fatalf("git %v did not stop on a conflict", args)
	}
}

const person, mail = "Session Person", "person@example.test"

func TestConflictReadsBaseOursTheirsAndChangesNothing(t *testing.T) {
	dir, repo := conflictRepo(t)
	stopOn(t, dir, "merge", "--no-edit", "other")
	index, _ := os.ReadFile(filepath.Join(dir, ".git", "index"))
	c, err := repo.Conflict(context.Background(), "f.txt")
	if err != nil {
		t.Fatal(err)
	}
	if c.Path != "f.txt" || !c.Text || c.Base == nil || *c.Base != "one\nbase\nthree\n" || c.Ours == nil || *c.Ours != "one\nours\nthree\n" || c.Theirs == nil || *c.Theirs != "one\ntheirs\nthree\n" {
		t.Fatalf("conflict = %+v", c)
	}
	d, err := repo.Conflict(context.Background(), "d.txt")
	if err != nil || d.Theirs != nil || d.Ours == nil || *d.Ours != "changed\n" {
		t.Fatalf("delete conflict = %+v %v, want no theirs", d, err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, ".git", "index")); string(after) != string(index) {
		t.Fatal("reading a conflict wrote the index")
	}
	// A file in conflict has no hunk to stage: it is resolved first.
	if h, err := repo.Hunks(context.Background(), "f.txt"); err != nil || len(h.Staged)+len(h.Unstaged) != 0 {
		t.Fatalf("hunks of a file in conflict = %+v %v, want none", h, err)
	}
	if _, err := repo.Conflict(context.Background(), "a.txt"); !errors.Is(err, ErrNoConflict) {
		t.Fatalf("a file without a conflict = %v, want ErrNoConflict", err)
	}
	for _, p := range []string{"../f.txt", ".git/MERGE_HEAD", "/etc/passwd", ""} {
		if _, err := repo.Conflict(context.Background(), p); !errors.Is(err, ErrLocalInput) {
			t.Errorf("Conflict(%q) = %v, want ErrLocalInput", p, err)
		}
	}
}

// A file resolved by hand is written to the work tree and staged at once; a side is
// taken whole, and a side that deleted the file deletes it.
func TestResolveByContentOrSideThenContinueTheMerge(t *testing.T) {
	dir, repo := conflictRepo(t)
	ctx := context.Background()
	stopOn(t, dir, "merge", "--no-edit", "other")
	edited := "one\nours and theirs\nthree\n"
	if err := repo.Resolve(ctx, "f.txt", "", &edited); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "f.txt")); string(raw) != edited {
		t.Fatalf("work tree = %q", raw)
	}
	if got := gitIn(t, dir, "show", ":f.txt"); got+"\n" != edited {
		t.Fatalf("index = %q", got)
	}
	if err := repo.Resolve(ctx, "f.txt", "theirs", nil); !errors.Is(err, ErrNoConflict) {
		t.Fatalf("a resolved file resolved again = %v, want ErrNoConflict", err)
	}
	if err := repo.Continue(ctx, "merge", person, mail); err == nil {
		t.Fatal("continue with a conflict left succeeded")
	}
	if err := repo.Resolve(ctx, "d.txt", "theirs", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "d.txt")); !os.IsNotExist(err) {
		t.Fatalf("theirs deleted d.txt, the work tree still has it: %v", err)
	}
	if err := repo.Continue(ctx, "merge", person, mail); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, dir, "log", "-1", "--format=%P|%cn <%ce>|%s"); len(strings.Fields(strings.Split(got, "|")[0])) != 2 || !strings.Contains(got, "|Session Person <person@example.test>|Merge branch 'other'") {
		t.Fatalf("merge commit = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "MERGE_HEAD")); !os.IsNotExist(err) {
		t.Fatal("the merge is still paused")
	}
}

func TestResolveBySideAndContinueACherryPick(t *testing.T) {
	dir, repo := conflictRepo(t)
	ctx := context.Background()
	stopOn(t, dir, "cherry-pick", "other")
	if err := repo.Resolve(ctx, "f.txt", "theirs", nil); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "f.txt")); string(raw) != "one\ntheirs\nthree\n" {
		t.Fatalf("theirs = %q", raw)
	}
	// Ours kept d.txt, changed: it stays as ours has it.
	if err := repo.Resolve(ctx, "d.txt", "ours", nil); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "d.txt")); string(raw) != "changed\n" {
		t.Fatalf("ours = %q", raw)
	}
	if err := repo.Continue(ctx, "cherry-pick", person, mail); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, dir, "log", "-1", "--format=%an|%cn|%s"); got != "t|Session Person|theirs" {
		t.Fatalf("picked commit = %q, want the author kept and the person as committer", got)
	}
}

func TestResolveAndContinueARebase(t *testing.T) {
	dir, repo := conflictRepo(t)
	ctx := context.Background()
	gitIn(t, dir, "switch", "-q", "other")
	stopOn(t, dir, "rebase", "main")
	if err := repo.Resolve(ctx, "f.txt", "theirs", nil); err != nil {
		t.Fatal(err)
	}
	if err := repo.Resolve(ctx, "d.txt", "theirs", nil); err != nil {
		t.Fatal(err)
	}
	if err := repo.Continue(ctx, "rebase", person, mail); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, dir, "log", "-2", "--format=%s"); got != "theirs\nours" {
		t.Fatalf("rebased history = %q", got)
	}
	if got := gitIn(t, dir, "branch", "--show-current"); got != "other" {
		t.Fatalf("branch after the rebase = %q", got)
	}
}

func TestAbortEachPausedOperation(t *testing.T) {
	for _, op := range []struct {
		kind  string
		start []string
	}{{"merge", []string{"merge", "--no-edit", "other"}}, {"cherry-pick", []string{"cherry-pick", "other"}}, {"rebase", nil}} {
		t.Run(op.kind, func(t *testing.T) {
			dir, repo := conflictRepo(t)
			start := op.start
			if start == nil {
				gitIn(t, dir, "switch", "-q", "other")
				start = []string{"rebase", "main"}
			}
			head := gitIn(t, dir, "rev-parse", "HEAD")
			stopOn(t, dir, start...)
			if err := repo.Abort(context.Background(), op.kind); err != nil {
				t.Fatal(err)
			}
			if got := gitIn(t, dir, "rev-parse", "HEAD"); got != head {
				t.Fatalf("HEAD after abort = %s, want %s", got, head)
			}
			if got := gitIn(t, dir, "status", "--porcelain"); got != "" {
				t.Fatalf("status after abort = %q", got)
			}
		})
	}
}

func TestResolveRefusals(t *testing.T) {
	dir, repo := conflictRepo(t)
	ctx := context.Background()
	stopOn(t, dir, "merge", "--no-edit", "other")
	text := "x\n"
	binary := "a\x00b"
	for name, call := range map[string]func() error{
		"neither":         func() error { return repo.Resolve(ctx, "f.txt", "", nil) },
		"both":            func() error { return repo.Resolve(ctx, "f.txt", "ours", &text) },
		"unknown side":    func() error { return repo.Resolve(ctx, "f.txt", "--theirs", nil) },
		"outside":         func() error { return repo.Resolve(ctx, "../f.txt", "ours", nil) },
		"git directory":   func() error { return repo.Resolve(ctx, ".git/config", "", &text) },
		"binary content":  func() error { return repo.Resolve(ctx, "f.txt", "", &binary) },
		"unknown kind":    func() error { return repo.Continue(ctx, "revert", person, mail) },
		"no identity":     func() error { return repo.Continue(ctx, "merge", "", "") },
		"forged identity": func() error { return repo.Continue(ctx, "merge", "a\nb", mail) },
		"abort unknown":   func() error { return repo.Abort(ctx, "--hard") },
	} {
		if err := call(); !errors.Is(err, ErrLocalInput) {
			t.Errorf("%s = %v, want ErrLocalInput", name, err)
		}
	}
	if got := gitIn(t, dir, "ls-files", "-u", "--", "f.txt"); got == "" {
		t.Fatal("a refused request resolved the file")
	}
}

// Continuing a rebase or cherry-pick replays the remaining commits with a content merge,
// and Git runs merge.<name>.driver for any path whose attributes name it. The session's
// tool can write those attributes, so continue refuses while a driver is configured.
func TestContinueRefusesAConfiguredMergeDriver(t *testing.T) {
	dir, repo := conflictRepo(t)
	ctx := context.Background()
	stopOn(t, dir, "cherry-pick", "other")
	if err := repo.Resolve(ctx, "f.txt", "theirs", nil); err != nil {
		t.Fatal(err)
	}
	if err := repo.Resolve(ctx, "d.txt", "ours", nil); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	gitIn(t, dir, "config", "Merge.Probe.Driver", "touch "+marker)
	err := repo.Continue(ctx, "cherry-pick", person, mail)
	if !errors.Is(err, ErrLocalInput) {
		t.Fatalf("continue with a merge driver configured = %v, want ErrLocalInput", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "CHERRY_PICK_HEAD")); err != nil {
		t.Fatalf("the cherry-pick did not stay paused: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the merge driver ran")
	}
}

// Aborting a merge or rebase applies a saved autostash, which is a content merge, so
// Git would run a configured merge driver. Abort refuses while one is configured, for
// every kind, and the operation stays paused.
func TestAbortRefusesAConfiguredMergeDriver(t *testing.T) {
	for _, op := range []struct {
		kind, state string
		start       []string
	}{{"merge", "MERGE_HEAD", []string{"merge", "--no-edit", "other"}}, {"cherry-pick", "CHERRY_PICK_HEAD", []string{"cherry-pick", "other"}}, {"rebase", "rebase-merge", nil}} {
		t.Run(op.kind, func(t *testing.T) {
			dir, repo := conflictRepo(t)
			start := op.start
			if start == nil {
				gitIn(t, dir, "switch", "-q", "other")
				start = []string{"rebase", "main"}
			}
			stopOn(t, dir, start...)
			marker := filepath.Join(t.TempDir(), "ran")
			gitIn(t, dir, "config", "merge.probe.driver", "touch "+marker)
			if err := repo.Abort(context.Background(), op.kind); !errors.Is(err, ErrLocalInput) {
				t.Fatalf("abort with a merge driver configured = %v, want ErrLocalInput", err)
			}
			if _, err := os.Stat(filepath.Join(dir, ".git", op.state)); err != nil {
				t.Fatalf("the %s did not stay paused: %v", op.kind, err)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("the merge driver ran")
			}
		})
	}
}
