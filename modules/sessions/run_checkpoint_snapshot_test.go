// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A snapshot the engine reads through the held root holds what `git add --all` held
// when git read the folder itself: the same paths, modes and contents, so the same tree.

// treeFixture is a folder, the run's checkpoint repository the engine snapshots it
// into, and a second repository, set up the same way, where git itself adds the folder: what
// a snapshot was before the engine read the folder.
type treeFixture struct {
	t                   *testing.T
	folder, repo, byGit string
}

func newTreeFixture(t *testing.T) *treeFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("SKIPPED, not passed: git is not installed")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &treeFixture{t: t, folder: filepath.Join(base, "folder")}
	if err := os.Mkdir(f.folder, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if f.repo, err = ensureCheckpointRepo(ctx, filepath.Join(base, "engine")); err != nil {
		t.Fatal(err)
	}
	if f.byGit, err = ensureCheckpointRepo(ctx, filepath.Join(base, "git")); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *treeFixture) write(rel, body string, mode os.FileMode) {
	f.t.Helper()
	full := filepath.Join(f.folder, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), mode); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chmod(full, mode); err != nil {
		f.t.Fatal(err)
	}
}

// engine is the tree of the engine's snapshot of the folder.
func (f *treeFixture) engine() string {
	f.t.Helper()
	held, err := holdRunDir(&resolvedWorkspace{}, f.folder)
	if err != nil {
		f.t.Fatal(err)
	}
	defer held.close()
	tree, err := checkpointSnapshot(context.Background(), f.repo, held, true)
	if err != nil {
		f.t.Fatalf("the engine's snapshot = %v", err)
	}
	return tree
}

// git is the tree `git add --all` makes of the folder.
func (f *treeFixture) git() string {
	f.t.Helper()
	ctx := context.Background()
	if _, err := shadowGit(ctx, f.byGit, f.folder, "add", "--all"); err != nil {
		f.t.Fatalf("git add --all = %v", err)
	}
	tree, err := gitOK(ctx, f.byGit, "--git-dir="+f.byGit, "write-tree")
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.TrimSpace(tree)
}

func (f *treeFixture) same(when string) {
	f.t.Helper()
	engine, git := f.engine(), f.git()
	if engine == git {
		return
	}
	ctx := context.Background()
	mine, _ := gitOK(ctx, f.repo, "--git-dir="+f.repo, "ls-tree", "-r", engine)
	theirs, _ := gitOK(ctx, f.byGit, "--git-dir="+f.byGit, "ls-tree", "-r", git)
	f.t.Errorf("%s: the engine's snapshot is not what git add --all holds.\nthe engine's:\n%s\ngit's:\n%s", when, mine, theirs)
}

func TestASnapshotHoldsWhatGitAddAllHeld(t *testing.T) {
	f := newTreeFixture(t)
	for rel, body := range map[string]string{
		"a.txt": "v1\n", "sub/b.txt": "b\n", "sub/deeper/c.txt": "c\n", "empty.txt": "",
		// What the folder's rules leave out, and what they keep.
		".gitignore":                "*.log\nbuild/\n!keep.log\n/rooted.txt\n",
		"x.log":                     "left out\n",
		"keep.log":                  "kept by a rule\n",
		"build/out.bin":             "left out with its folder\n",
		"sub/build":                 "a file, and the rule names folders\n",
		"rooted.txt":                "left out at the root\n",
		"sub/rooted.txt":            "kept below the root\n",
		"sub/.gitignore":            "only-here.txt\n",
		"sub/only-here.txt":         "left out by the folder's own rules\n",
		"only-here.txt":             "kept above them\n",
		"node_modules/pkg/index.js": "never the session's work\n",
		"deep/node_modules/x.js":    "nor here\n",
		// Names that are only names.
		":(top)odd": "1\n", "we\"ird": "2\n", "sp ace/in side": "3\n", "tab\tname": "4\n", "new\nline": "5\n",
		"-dash": "6\n", "ünï/cödë": "7\n", "*.star": "8\n", "back\\slash": "9\n", "!bang": "10\n", "#hash": "11\n",
	} {
		f.write(rel, body, 0o644)
	}
	f.write("bin/run.sh", "#!/bin/sh\n", 0o755)
	f.write("private.txt", "mode 0600\n", 0o600)
	for link, to := range map[string]string{"link": "a.txt", "sub/up": "../a.txt", "nowhere": "does/not/exist", "outside": "/etc/hostname"} {
		if err := os.Symlink(to, filepath.Join(f.folder, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(f.folder, "empty", "folders"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A nested repository: its place and its commit, not its files.
	nested := filepath.Join(f.folder, "vendor", "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, nested, "init", "-q", "-b", "main")
	fixtureWrite(t, nested, "theirs.txt", "the nested repository's own\n")
	gitFixture(t, nested, "add", ".")
	gitFixture(t, nested, "commit", "-qm", "one")
	// A repository whose own directory is kept elsewhere in the folder and named in a file,
	// as a submodule's is.
	module := filepath.Join(f.folder, "module")
	gitFixture(t, f.folder, "init", "-q", "-b", "main", "--separate-git-dir", filepath.Join(f.folder, "build", "module.git"), module)
	if err := os.WriteFile(filepath.Join(module, ".git"), []byte("gitdir: ../build/module.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixtureWrite(t, module, "theirs.txt", "the module's own\n")
	gitFixture(t, module, "add", ".")
	gitFixture(t, module, "commit", "-qm", "one")
	f.same("the first snapshot")

	// The folder changes: content of the same size, a file gone, a new one, a mode, a file
	// where a folder was and a folder where a file was, a link retargeted, a new commit in
	// each nested repository, and rules that now name files the last snapshot holds.
	f.write("a.txt", "v2\n", 0o644)
	f.write("sub/b.txt", "b changed\n", 0o755)
	f.write("added.txt", "new\n", 0o644)
	f.write("y.log", "left out\n", 0o644)
	for _, gone := range []string{"empty.txt", "bin", "sp ace", "link"} {
		if err := os.RemoveAll(filepath.Join(f.folder, gone)); err != nil {
			t.Fatal(err)
		}
	}
	f.write("bin", "a file now\n", 0o644)
	f.write("-dash.d/inside", "moved\n", 0o644)
	if err := os.Symlink("sub/b.txt", filepath.Join(f.folder, "link")); err != nil {
		t.Fatal(err)
	}
	fixtureWrite(t, nested, "theirs.txt", "changed\n")
	gitFixture(t, nested, "commit", "-qam", "two")
	gitFixture(t, nested, "pack-refs", "--all") // its branch is now a line of packed-refs
	fixtureWrite(t, module, "theirs.txt", "changed\n")
	gitFixture(t, module, "commit", "-qam", "two")
	f.write(".gitignore", "*.log\nbuild/\n/rooted.txt\na.txt\nsub/deeper/\nadded-later.txt\n", 0o644)
	f.write("sub/deeper/c.txt", "still held: the last snapshot holds it\n", 0o644)
	f.write("sub/deeper/new.txt", "left out: its folder is named by a rule now\n", 0o644)
	f.write("added-later.txt", "left out\n", 0o644)
	f.same("the second snapshot")

	// Nothing changed: the same tree again.
	before := f.engine()
	if again := f.engine(); again != before {
		t.Errorf("a snapshot of an unchanged folder = %s, want the last one, %s", again, before)
	}
	f.same("the snapshot of an unchanged folder")

	// Everything goes: an empty tree, as git's.
	entries, err := os.ReadDir(f.folder)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(f.folder, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	f.same("the snapshot of the folder once it is empty")
}

// A checkpoint repository kept by the release before this one has git's index and no record
// of the engine's own. The first snapshot after the upgrade still holds a file that release
// snapshotted and a rule names since, as that release's next snapshot would have.
func TestTheFirstSnapshotAfterAnUpgradeHoldsWhatTheLastReleaseHeld(t *testing.T) {
	f := newTreeFixture(t)
	f.write("held.txt", "v1\n", 0o644)
	f.write("other.txt", "o\n", 0o644)
	ctx := context.Background()
	// The last release: git added the folder into the run's own repository.
	if _, err := shadowGit(ctx, f.repo, f.folder, "add", "--all"); err != nil {
		t.Fatal(err)
	}
	f.git()
	f.write(".gitignore", "held.txt\nnew.txt\n", 0o644)
	f.write("held.txt", "v2\n", 0o644)
	f.write("new.txt", "left out\n", 0o644)
	f.same("the first snapshot after the upgrade")
	names, err := gitOK(ctx, f.repo, "--git-dir="+f.repo, "ls-tree", "-r", "--name-only", f.engine())
	if err != nil {
		t.Fatal(err)
	}
	if names != ".gitignore\nheld.txt\nother.txt\n" {
		t.Errorf("the snapshot after the upgrade holds %q, want .gitignore, held.txt and other.txt", names)
	}
}

// The current side of a turn's file is shown when a snapshot would hold the file, and only
// then: the same rules, asked for one path.
func TestTheCurrentSideFollowsTheSnapshotsRules(t *testing.T) {
	f := newTreeFixture(t)
	for rel, body := range map[string]string{
		".gitignore": "*.log\nbuild/\n!keep.log\n", "a.txt": "a\n", "x.log": "x\n", "keep.log": "k\n",
		"build/out.txt": "o\n", "sub/.gitignore": "inner.txt\n", "sub/inner.txt": "i\n", "sub/b.txt": "b\n",
		"node_modules/p.js": "p\n", ".git/config": "c\n", "sub/.git/x": "x\n", ":odd": "o\n",
	} {
		f.write(rel, body, 0o644)
	}
	// A link to a folder: a snapshot holds the link, never a file by a path through it.
	if err := os.Symlink("sub", filepath.Join(f.folder, "alias")); err != nil {
		t.Fatal(err)
	}
	held, err := holdRunDir(&resolvedWorkspace{}, f.folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.close()
	ctx := context.Background()
	for name, want := range map[string]bool{
		"a.txt": true, "keep.log": true, "sub/b.txt": true, ":odd": true, ".gitignore": true, "alias": true,
		"x.log": false, "build/out.txt": false, "sub/inner.txt": false, "node_modules/p.js": false,
		".git/config": false, "sub/.git/x": false, "gone/nothing.txt": false, "alias/b.txt": false,
	} {
		got, err := folderKeeps(ctx, f.repo, held, name)
		if err != nil || got != want {
			t.Errorf("a snapshot would hold %q = %v, %v; want %v", name, got, err, want)
		}
	}
	// A file the last snapshot holds stays shown when a rule names it afterwards.
	if _, err := checkpointSnapshot(ctx, f.repo, held, true); err != nil {
		t.Fatal(err)
	}
	f.write(".gitignore", "*.log\nbuild/\na.txt\n", 0o644)
	if got, err := folderKeeps(ctx, f.repo, held, "a.txt"); err != nil || !got {
		t.Errorf("a file the last snapshot holds, named by a rule since = %v, %v; want it shown", got, err)
	}
}

// Folders without .gitignore and unchanged folders with .gitignore skip spawning git
// check-ignore while keeping byte-identical trees to git add --all across every mutation.
func TestSnapshotSkipsIgnoreOracleOnUnchangedTurns(t *testing.T) {
	// 1. No .gitignore at all: even the first snapshot and skipped directories need no oracle.
	f := newTreeFixture(t)
	f.write("README.md", "# Speed project\n", 0o644)
	f.write("sub/file.txt", "hello\n", 0o644)
	f.write("node_modules/pkg/index.js", "skipped dir\n", 0o644)
	f.write("sub/.venv", "regular file with skipped-dir name stays kept\n", 0o644)

	before := checkpointIgnoreOracleStarts.Load()
	f.same("no-gitignore initial snapshot")
	if got := checkpointIgnoreOracleStarts.Load() - before; got != 0 {
		t.Fatalf("no-gitignore initial snapshot started git check-ignore %d times, want 0", got)
	}
	before = checkpointIgnoreOracleStarts.Load()
	f.same("no-gitignore repeat snapshot")
	if got := checkpointIgnoreOracleStarts.Load() - before; got != 0 {
		t.Fatalf("no-gitignore repeat snapshot started git check-ignore %d times, want 0", got)
	}

	// 2. Folder with .gitignore: first snapshot populates ignore cache; unchanged turns reuse it.
	g := newTreeFixture(t)
	g.write(".gitignore", "*.log\nbuild/\n", 0o644)
	g.write("a.txt", "v1\n", 0o644)
	g.write("ignored.log", "skip\n", 0o644)
	g.write("build/out.bin", "skip dir\n", 0o644)
	g.write("sub/.gitignore", "local.tmp\n", 0o644)
	g.write("sub/keep.txt", "keep\n", 0o644)
	g.write("sub/local.tmp", "skip local\n", 0o644)

	before = checkpointIgnoreOracleStarts.Load()
	g.same("gitignore initial snapshot")
	if got := checkpointIgnoreOracleStarts.Load() - before; got == 0 {
		t.Fatalf("gitignore initial snapshot did not invoke git check-ignore")
	}

	// Age cached Seen timestamps past checkpointRacyWindow so reuse is deterministic without sleeping.
	cachePath := filepath.Join(filepath.Dir(g.repo), checkpointCacheFile)
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	var cache snapshotCache
	if err := json.Unmarshal(raw, &cache); err != nil {
		t.Fatal(err)
	}
	age := int64(checkpointRacyWindow + time.Second)
	for k, e := range cache.Entries {
		e.Seen += age
		cache.Entries[k] = e
	}
	for k, r := range cache.Ignores {
		r.Seen += age
		cache.Ignores[k] = r
	}
	aged, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, aged, 0o600); err != nil {
		t.Fatal(err)
	}

	before = checkpointIgnoreOracleStarts.Load()
	g.same("gitignore unchanged repeat snapshot")
	if got := checkpointIgnoreOracleStarts.Load() - before; got != 0 {
		t.Fatalf("gitignore unchanged snapshot started git check-ignore %d times, want 0", got)
	}

	// Editing an already-tracked file still needs no git check-ignore fork.
	g.write("a.txt", "v2\n", 0o644)
	before = checkpointIgnoreOracleStarts.Load()
	g.same("gitignore modified tracked file")
	if got := checkpointIgnoreOracleStarts.Load() - before; got != 0 {
		t.Fatalf("editing tracked file under unchanged .gitignore started git check-ignore %d times, want 0", got)
	}

	// Adding a new ignored file and a new tracked file invokes git check-ignore and matches git add --all.
	g.write("extra.log", "ignored\n", 0o644)
	g.write("fresh.txt", "kept\n", 0o644)
	g.same("gitignore new files")

	// Deleting root .gitignore while sub/.gitignore remains clears stale mirrored root rules.
	if err := os.Remove(filepath.Join(g.folder, ".gitignore")); err != nil {
		t.Fatal(err)
	}
	g.same("root gitignore removed while sub gitignore remains")
}
