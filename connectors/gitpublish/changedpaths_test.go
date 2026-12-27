// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// changeOn commits mutate on top of parent in a scratch clone of the fixture's
// server repository and returns the new commit, fed into the server repository.
func changeOn(t *testing.T, f *gitFixture, parent string, mutate func(work string)) string {
	t.Helper()
	dir := t.TempDir()
	work := filepath.Join(dir, "w")
	run(t, dir, "clone", "-q", f.server, work)
	run(t, work, "checkout", "-q", parent)
	mutate(work)
	run(t, work, "add", "-A")
	run(t, work, "commit", "-q", "--allow-empty", "-m", "change")
	commit := run(t, work, "rev-parse", "HEAD")
	run(t, work, "push", "-q", f.server, "HEAD:refs/heads/c-"+commit[:8])
	return commit
}

// writing is a change that gives a file its content.
func writing(t *testing.T, path, body string) func(string) {
	return func(w string) { writeFile(t, filepath.Join(w, path), body) }
}

// merging is a change that merges commit, with more changes in the merge itself.
func merging(t *testing.T, commit string, then ...func(string)) func(string) {
	return func(w string) {
		run(t, w, "merge", "-q", "--no-ff", "--no-commit", commit)
		for _, change := range then {
			change(w)
		}
	}
}

// guide is a text long enough for git to know it again after an edit and a rename.
const guide = "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\n"

func TestChangedPathsNamesEveryPathBothSidesOfARename(t *testing.T) {
	f := newGitFixture(t)
	ctx := context.Background()
	// A file the base does not have in workflows, to rename in and out.
	base := changeOn(t, f, f.base, func(w string) {
		writeFile(t, filepath.Join(w, "docs", "ci.md"), "notes\nnotes\nnotes\nnotes\n")
	})
	cases := []struct {
		name   string
		mutate func(w string)
		want   []string
	}{
		{"modify", func(w string) { writeFile(t, filepath.Join(w, "a.txt"), "three\n") }, []string{"a.txt"}},
		{"add", func(w string) { writeFile(t, filepath.Join(w, "src", "new.go"), "package x\n") }, []string{"src/new.go"}},
		{"delete", func(w string) {
			if err := os.Remove(filepath.Join(w, ".github", "workflows", "ci.yml")); err != nil {
				t.Fatal(err)
			}
		}, []string{".github/workflows/ci.yml"}},
		{"rename into workflows", func(w string) {
			run(t, w, "mv", "docs/ci.md", ".github/workflows/build.yml")
		}, []string{".github/workflows/build.yml", "docs/ci.md"}},
		{"rename out of workflows", func(w string) {
			run(t, w, "mv", ".github/workflows/ci.yml", "docs/ci-old.yml")
		}, []string{".github/workflows/ci.yml", "docs/ci-old.yml"}},
		{"empty", func(string) {}, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			commit := changeOn(t, f, base, tc.mutate)
			got, err := f.x.ChangedPaths(ctx, f.server, base, commit, true)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("paths = %q, want %q", got, tc.want)
			}
		})
	}
}

// A base that moved on since the commit left it does not count its own
// changes against the commit; a history with nothing in common does.
func TestChangedPathsAreTheCommitsOwnSinceTheMergeBase(t *testing.T) {
	f := newGitFixture(t)
	ctx := context.Background()
	moved := changeOn(t, f, f.base, func(w string) { writeFile(t, filepath.Join(w, "go.mod"), "module x\n") })
	got, err := f.x.ChangedPaths(ctx, f.server, moved, f.commit, true)
	if err != nil || !reflect.DeepEqual(got, []string{"a.txt"}) {
		t.Fatalf("paths against a moved base = %q %v, want [a.txt]", got, err)
	}
	dir := t.TempDir()
	work := filepath.Join(dir, "w")
	run(t, dir, "init", "-q", "-b", "other", work)
	writeFile(t, filepath.Join(work, "z.txt"), "z\n")
	run(t, work, "add", "-A")
	run(t, work, "commit", "-q", "-m", "unrelated")
	other := run(t, work, "rev-parse", "HEAD")
	run(t, work, "push", "-q", f.server, "HEAD:refs/heads/other")
	got, err = f.x.ChangedPaths(ctx, f.server, other, f.commit, true)
	if err != nil || !reflect.DeepEqual(got, []string{".github/workflows/ci.yml", "a.txt", "z.txt"}) {
		t.Fatalf("paths against an unrelated base = %q %v", got, err)
	}
}

// What a pull request brings into its base is what merging it changes there, and that is not
// always what the branch differs in from where it left the base: git writes the change to a file
// the base renamed in the new name, and with several merge bases it weighs them all. A git that
// cannot make the merge (before 2.38, as Ubuntu 22.04's) answers every path one could change.
func TestChangedPathsAreThoseTheMergeChanges(t *testing.T) {
	f := newGitFixture(t)
	ctx := context.Background()
	root := changeOn(t, f, f.base, func(w string) {
		writing(t, "docs/assistant.md", guide)(w)
		writing(t, "ci/build.yml", "on: push\njobs: {}\n")(w)
		writing(t, "CODEOWNERS", "* @a\n")(w)
		writing(t, "logo.bin", "\x00one")(w)
	})
	edited := changeOn(t, f, root, writing(t, "docs/assistant.md", strings.Replace(guide, "five", "FIVE", 1)))
	renamed := changeOn(t, f, root, func(w string) {
		run(t, w, "mv", "docs/assistant.md", "AGENTS.md")
		writing(t, "go.mod", "module x\n")(w)
	})
	notes := changeOn(t, f, root, writing(t, "docs/notes.md", "notes\n"))
	owners := changeOn(t, f, root, writing(t, "CODEOWNERS", "* @a @security\n"))
	logo := changeOn(t, f, root, writing(t, "logo.bin", "\x00two"))
	for _, tc := range []struct {
		name     string
		from, to string
		base     string   // of several merge bases, the one a diff is against
		want     []string // when git can make the merge
		atMost   []string // when it cannot
	}{
		{name: "a file the base renamed", from: renamed, to: edited,
			want: []string{"AGENTS.md", "docs/assistant.md"}, atMost: []string{"AGENTS.md", "docs/assistant.md", "go.mod"}},
		{name: "a file the base removed", to: edited,
			from: changeOn(t, f, root, func(w string) {
				run(t, w, "rm", "-q", "docs/assistant.md")
				writing(t, "go.mod", "module x\n")(w)
			}),
			want: []string{"docs/assistant.md"}, atMost: []string{"docs/assistant.md", "go.mod"}},
		{name: "a file the base renamed and the branch left alone", from: renamed, to: changeOn(t, f, root, writing(t, "a.txt", "three\n")),
			want: []string{"a.txt"}, atMost: []string{"a.txt"}},
		// Git leaves this one as a conflict, so without the merge the new place is not named: nobody merges it as it is.
		{name: "a new file in a folder the base renamed", to: changeOn(t, f, root, writing(t, "ci/deploy.yml", "on: push\n")),
			from: changeOn(t, f, root, func(w string) { run(t, w, "mv", "ci/build.yml", ".github/workflows/build.yml") }),
			want: []string{".github/workflows/deploy.yml", "ci/deploy.yml"}, atMost: []string{"ci/deploy.yml"}},
		{name: "a change the base has already", from: changeOn(t, f, root, func(w string) {
			writing(t, "a.txt", "three\n")(w)
			writing(t, "go.mod", "module x\n")(w)
		}), to: changeOn(t, f, root, writing(t, "a.txt", "three\n")),
			want: []string{"a.txt"}, atMost: []string{"a.txt"}},
		{name: "what one of two merge bases brought, put back", base: notes,
			from: changeOn(t, f, notes, merging(t, owners)),
			to:   changeOn(t, f, notes, merging(t, owners, writing(t, "CODEOWNERS", "* @a\n"))),
			want: []string{"CODEOWNERS"}, atMost: []string{"CODEOWNERS", "docs/notes.md"}},
		{name: "a conflict the merged tree does not show", base: notes,
			from: changeOn(t, f, notes, merging(t, logo, writing(t, "logo.bin", "\x00three"))),
			to:   changeOn(t, f, notes, merging(t, logo, writing(t, "logo.bin", "\x00one"))),
			want: []string{"logo.bin"}, atMost: []string{"docs/notes.md", "logo.bin"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := run(t, f.server, "merge-base", tc.from, tc.to); tc.base != "" && got != tc.base {
				t.Fatalf("the diff is against %s, want %s: the case would prove nothing", got, tc.base)
			}
			want := tc.want
			if !makesMerges(t, f) {
				want = tc.atMost
			}
			before := filesUnder(t, filepath.Dir(f.server))
			for _, git := range []struct {
				name string
				x    *Executor
				want []string
			}{{"this git", f.x, want}, {"a git before 2.38", gitBeforeMergeTrees(t, f), tc.atMost}} {
				got, err := git.x.ChangedPaths(ctx, f.server, tc.from, tc.to, true)
				if err != nil || !reflect.DeepEqual(got, git.want) {
					t.Errorf("with %s: paths = %q %v, want %q", git.name, got, err, git.want)
				}
			}
			if after := filesUnder(t, filepath.Dir(f.server)); !reflect.DeepEqual(after, before) {
				t.Errorf("reading what a merge changes left files behind:\nbefore %q\nafter  %q", before, after)
			}
		})
	}
}

// A tree can name one folder over and over, so a small commit can differ from its base in more than
// the server can hold. Git is stopped before it has printed all of it.
func TestChangedPathsAreBounded(t *testing.T) {
	f := newGitFixture(t)
	ctx := context.Background()
	file := "100644 blob " + run(t, f.server, "rev-parse", f.base+":a.txt")
	committed := func(tree string) string { return run(t, f.server, "commit-tree", tree, "-p", f.base, "-m", "many") }
	endless := committed(treeOf(t, f, 100, "040000 tree "+treeOf(t, f, 1000, file)))
	if changes, err := f.x.treeDiff(ctx, f.server, f.base, endless); !errors.Is(err, ErrContent) {
		t.Fatalf("read %d changes, err = %v, want ErrContent", len(changes), err)
	}
	// More files than are answered with are refused before the merge of them is made.
	moved, tooMany := changeOn(t, f, f.base, writing(t, "b.txt", "one\n")), committed(treeOf(t, f, maxChangedPaths+1, file))
	f.x.StartWith(func(git *exec.Cmd) error {
		if slices.Contains(git.Args, "merge-tree") {
			t.Error("the merge was made")
		}
		return git.Start()
	})
	for _, commit := range []string{endless, tooMany} {
		if paths, err := f.x.ChangedPaths(ctx, f.server, moved, commit, true); !errors.Is(err, ErrContent) {
			t.Fatalf("%d paths, err = %v, want ErrContent", len(paths), err)
		}
	}
}

// treeOf stores a tree of n entries, each with the mode, type and object of entry and a long name
// of its own.
func treeOf(t *testing.T, f *gitFixture, n int, entry string) string {
	t.Helper()
	var list strings.Builder
	for i := range n {
		fmt.Fprintf(&list, "%s\t%s-%05d\n", entry, strings.Repeat("n", 200), i)
	}
	tree, err := realGit(t, f.server)(context.Background(), []string{"mktree"}, list.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(tree)
}

// A rebase writes every commit of the branch again, so it can change in the base what the branch
// in the end does not: where the base made one of its changes too, the commit that takes it back
// takes the base's away. What git's own rebase changes is the measure of each case.
func TestReplayedPathsAreThoseARebaseChanges(t *testing.T) {
	f := newGitFixture(t)
	edit := strings.Replace(guide, "five", "FIVE", 1)
	root := changeOn(t, f, f.base, func(w string) {
		writing(t, "docs/assistant.md", guide)(w)
		writing(t, "CODEOWNERS", "* @a\n")(w)
	})
	and := func(changes ...func(string)) func(string) {
		return func(w string) {
			for _, change := range changes {
				change(w)
			}
		}
	}
	rename := func(w string) { run(t, w, "mv", "docs/assistant.md", "AGENTS.md") }
	notes := writing(t, "notes.md", "notes\n")
	secured := writing(t, "CODEOWNERS", "* @a @security\n")
	owners := changeOn(t, f, root, secured)
	ownersBack := changeOn(t, f, owners, and(writing(t, "CODEOWNERS", "* @a\n"), notes))
	edited := changeOn(t, f, root, writing(t, "docs/assistant.md", edit))
	editBack := changeOn(t, f, edited, writing(t, "docs/assistant.md", guide))
	renamed := changeOn(t, f, root, and(rename, writing(t, "go.mod", "module x\n")))
	for _, tc := range []struct {
		name     string
		from, to string
		rebased  []string // what git's rebase changes
		want     []string
	}{
		{name: "a change the base made too, taken back",
			from: changeOn(t, f, root, and(secured, writing(t, "go.mod", "module x\n"))), to: ownersBack,
			rebased: []string{"CODEOWNERS", "notes.md"}, want: []string{"CODEOWNERS", "notes.md"}},
		{name: "that change in a file the base renamed",
			from: changeOn(t, f, root, and(rename, writing(t, "AGENTS.md", edit))), to: changeOn(t, f, editBack, notes),
			rebased: []string{"AGENTS.md", "notes.md"}, want: []string{"AGENTS.md", "docs/assistant.md", "notes.md"}},
		{name: "that change in a branch older than the merge base",
			from:    changeOn(t, f, renamed, writing(t, "AGENTS.md", edit)),
			to:      changeOn(t, f, changeOn(t, f, renamed, writing(t, "a.txt", "three\n")), merging(t, editBack)),
			rebased: []string{"AGENTS.md", "a.txt"}, want: []string{"AGENTS.md", "a.txt", "docs/assistant.md", "go.mod"}},
		{name: "a change taken back by a merge, which a rebase leaves out", from: root,
			to:      changeOn(t, f, owners, merging(t, changeOn(t, f, root, notes), writing(t, "CODEOWNERS", "* @a\n"))),
			rebased: []string{"CODEOWNERS", "notes.md"}, want: []string{"CODEOWNERS", "notes.md"}},
		// Each commit is one of the base's own afterwards, so what one of them changes counts here too.
		{name: "a branch on the head of the base", from: root, to: ownersBack,
			rebased: []string{"notes.md"}, want: []string{"CODEOWNERS", "notes.md"}},
		{name: "a commit the base has already", from: owners, to: root},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := filepath.Join(t.TempDir(), "w")
			run(t, filepath.Dir(work), "clone", "-q", f.server, work)
			run(t, work, "checkout", "-q", tc.to)
			run(t, work, "rebase", "-q", tc.from)
			if got := strings.Fields(run(t, work, "diff", "--name-only", "--no-renames", tc.from, "HEAD")); !slices.Equal(got, tc.rebased) {
				t.Fatalf("git's rebase changes %q, want %q: the case would prove nothing", got, tc.rebased)
			}
			if got, err := f.x.ReplayedPaths(context.Background(), f.server, tc.from, tc.to); err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("paths = %q %v, want %q", got, err, tc.want)
			}
		})
	}
}

// Every commit prints the files it changes, however many before it changed the same ones.
func TestReplayedPathsAreBounded(t *testing.T) {
	f := newGitFixture(t)
	var trees []string
	for _, commit := range []string{f.base, f.commit} {
		trees = append(trees, treeOf(t, f, 10000, "100644 blob "+run(t, f.server, "rev-parse", commit+":a.txt")))
	}
	tip := f.base
	for i := range 17 {
		tip = run(t, f.server, "commit-tree", trees[i%2], "-p", tip, "-m", "again")
	}
	if paths, err := f.x.ReplayedPaths(context.Background(), f.server, f.base, tip); !errors.Is(err, ErrContent) {
		t.Fatalf("%d paths, err = %v, want ErrContent", len(paths), err)
	}
}

// A merge driver is a command. One that somebody put in the server repository's config does not
// run to list what a commit changes: no merge is made, and the paths are those one could change.
func TestChangedPathsRunNoMergeDriver(t *testing.T) {
	f := newGitFixture(t)
	from := changeOn(t, f, f.base, func(w string) { writeFile(t, filepath.Join(w, "a.txt"), "three\n") })
	ran := filepath.Join(t.TempDir(), "ran")
	run(t, f.server, "config", "merge.own.driver", "touch "+ran)
	writeFile(t, filepath.Join(f.server, "info", "attributes"), "* merge=own\n")
	if makesMerges(t, f) {
		run(t, f.server, "merge-tree", "--write-tree", from, f.commit)
		if err := os.Remove(ran); err != nil {
			t.Fatalf("a merge does not run the driver, so the case would prove nothing: %v", err)
		}
	}
	got, err := f.x.ChangedPaths(context.Background(), f.server, from, f.commit, true)
	if err != nil || !reflect.DeepEqual(got, []string{"a.txt"}) {
		t.Fatalf("paths = %q %v, want [a.txt]", got, err)
	}
	if _, err := os.Stat(ran); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the merge driver ran (%v)", err)
	}
}

// makesMerges reports whether the git of this host makes a merge without a working tree.
func makesMerges(t *testing.T, f *gitFixture) bool {
	t.Helper()
	_, code, err := f.x.run(context.Background(), f.server, Secret{}, "", "merge-tree", "--write-tree", f.base, f.base)
	if err != nil {
		t.Fatal(err)
	}
	return code == 0
}

// gitBeforeMergeTrees is the fixture's executor with a git that answers merge-tree as one before
// 2.38 does, and everything else as this host's.
func gitBeforeMergeTrees(t *testing.T, f *gitFixture) *Executor {
	t.Helper()
	old := filepath.Join(t.TempDir(), "git")
	writeFile(t, old, `#!/bin/sh
for arg; do
	if [ "$arg" = merge-tree ]; then
		echo 'usage: git merge-tree <base-tree> <branch1> <branch2>' >&2
		exit 129
	fi
done
exec `+shellQuote(gitPath(t))+` "$@"
`)
	if err := os.Chmod(old, 0o755); err != nil {
		t.Fatal(err)
	}
	x, err := NewExecutor(old, f.x.home)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// filesUnder lists every file and folder under dir.
func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var paths []string
	if err := filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		paths = append(paths, p)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return paths
}

// Moving a branch to a commit that does not descend from its tip takes away
// what only the tip had: the plain difference of the trees names it, the
// merge-base view of the new commit alone would not.
func TestChangedPathsOfALeasedMoveIncludeWhatTheOldTipHad(t *testing.T) {
	f := newGitFixture(t)
	ctx := context.Background()
	tip := changeOn(t, f, f.base, func(w string) { writeFile(t, filepath.Join(w, "CODEOWNERS"), "* @a\n") })
	rewind := f.base
	got, err := f.x.ChangedPaths(ctx, f.server, tip, rewind, true)
	if err != nil || len(got) != 0 {
		t.Fatalf("merge-base view of a rewind = %q %v, want none: nothing of rewind is new", got, err)
	}
	got, err = f.x.ChangedPaths(ctx, f.server, tip, rewind, false)
	if err != nil || !reflect.DeepEqual(got, []string{"CODEOWNERS"}) {
		t.Fatalf("tree difference of a rewind = %q %v, want [CODEOWNERS]", got, err)
	}
}

// A rename that also edits the file, and names git would quote, come back as
// the exact paths.
func TestChangedPathsKeepsExactNames(t *testing.T) {
	f := newGitFixture(t)
	ctx := context.Background()
	base := changeOn(t, f, f.base, func(w string) {
		writeFile(t, filepath.Join(w, "docs", "guide.md"), "one\ntwo\nthree\nfour\nfive\nsix\n")
	})
	commit := changeOn(t, f, base, func(w string) {
		run(t, w, "mv", "docs/guide.md", ".github/workflows/guide.yml")
		writeFile(t, filepath.Join(w, ".github", "workflows", "guide.yml"), "one\ntwo\nthree\nfour\nfive\nsix\nseven\n")
		writeFile(t, filepath.Join(w, "sp ace", "caf\u00e9 \"q\".txt"), "x\n")
	})
	got, err := f.x.ChangedPaths(ctx, f.server, base, commit, true)
	want := []string{".github/workflows/guide.yml", "docs/guide.md", "sp ace/caf\u00e9 \"q\".txt"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %q %v, want %q", got, err, want)
	}
}

func TestChangedPathsRefusesAnAbsentOrMalformedCommit(t *testing.T) {
	f := newGitFixture(t)
	ctx := context.Background()
	absent := "1111111111111111111111111111111111111111"
	for _, tc := range []struct{ name, from, to string }{
		{"absent to", f.base, absent},
		{"absent from", absent, f.commit},
		{"not a sha", f.base, "main"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := f.x.ChangedPaths(ctx, f.server, tc.from, tc.to, true); !errors.Is(err, ErrContent) {
				t.Fatalf("err = %v, want ErrContent", err)
			}
			if _, err := f.x.ReplayedPaths(ctx, f.server, tc.from, tc.to); !errors.Is(err, ErrContent) {
				t.Fatalf("of its commits: err = %v, want ErrContent", err)
			}
		})
	}
}
