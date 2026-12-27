// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

// gitThatRefuses puts a stand-in for git first on PATH. It runs the real git, except while
// state/refuse exists: then it refuses every call, as a repository that has become
// unreadable does.
func gitThatRefuses(t *testing.T, state string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("SKIPPED, not passed: git is not installed")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
if [ -e '` + state + `/refuse' ]; then
  echo "the stand-in git refuses" >&2
  exit 3
fi
exec '` + realGit + `' "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// diffTrees counts the diff-tree starts among the gits the engine started. The engine's own
// record is read, not a file the git writes: a checkpoint git is confined to its repository's
// directory and can write no log outside it.
func diffTrees(starts []gitStart) int {
	n := 0
	for _, g := range starts {
		if slices.Contains(g.args, "diff-tree") {
			n++
		}
	}
	return n
}

func filesOf(t *testing.T, v any) []string {
	t.Helper()
	list, _ := v.([]any)
	paths := make([]string, 0, len(list))
	for _, f := range list {
		m, _ := f.(map[string]any)
		p, _ := m["path"].(string)
		paths = append(paths, p)
	}
	return paths
}

// A snapshot of the folder that fails when the list is read (the repository became
// unreadable, git refuses) must not fail the list (S1): it answers 200 with every
// turn, the turns that were closed keep the files they were kept with, the turn that is
// still open says its files could not be read, and the session's files are empty, not an
// error. This is a proof test: the code already degrades, and no test held it.
func TestTheCheckpointListAnswersWhenTheFolderSnapshotFails(t *testing.T) {
	checkpointEveryTurn(t)
	state := t.TempDir()
	gitThatRefuses(t, state)
	n := newCheckpointNode(t)
	n.turn("first", "v2\n")
	n.turn("second", "v3\n")
	n.backgroundPassEnded()

	if err := os.WriteFile(filepath.Join(state, "refuse"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	list := n.h.do(http.MethodGet, n.base+"/checkpoints", n.admin, n.hdr)
	if list.code != http.StatusOK || list.body["available"] != true {
		t.Fatalf("checkpoints = %d %s, want 200 with the turns", list.code, list.raw)
	}
	turns, _ := list.body["turns"].([]any)
	if len(turns) != 2 {
		t.Fatalf("turns = %s, want both", list.raw)
	}
	first, second := turns[0].(map[string]any), turns[1].(map[string]any)
	if got := filesOf(t, first["files"]); len(got) != 1 || got[0] != "a.txt" || first["files_unreadable"] != nil {
		t.Fatalf("first turn = %v, want its a.txt and no marker", first)
	}
	if got := filesOf(t, second["files"]); len(got) != 0 || second["files_unreadable"] != true {
		t.Fatalf("second turn = %v, want no files and files_unreadable true", second)
	}
	if got := filesOf(t, list.body["files"]); len(got) != 0 {
		t.Fatalf("session files = %v, want none when the snapshot failed", got)
	}
}

// The list is read again and again by the open panel, and each read took a snapshot and ran
// diff-tree twice for the open turn and twice for the session (S1). A snapshot's
// trees never change, so what differs between two of them is kept: a second read of a
// folder that did not change runs no diff-tree, and a read after a change runs it again
// and shows the change. The cost of the first and the second read in a folder of 300
// files is logged.
func TestTheCheckpointListKeepsWhatDiffersBetweenTwoSnapshots(t *testing.T) {
	checkpointEveryTurn(t)
	starts := recordGitStarts(t)
	n := newCheckpointNode(t)
	for i := 0; i < 300; i++ {
		if err := os.WriteFile(filepath.Join(n.b, "f"+strconv.Itoa(i)+".txt"), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	n.turn("first", "v2\n")
	n.turn("second", "v3\n")
	n.backgroundPassEnded()
	// read asks for the list once, and says how many diff-trees that read started.
	read := func() (resp, int, time.Duration) {
		t.Helper()
		before := len(starts())
		start := time.Now()
		r := n.h.do(http.MethodGet, n.base+"/checkpoints", n.admin, n.hdr)
		took := time.Since(start)
		if r.code != http.StatusOK {
			t.Fatalf("checkpoints = %d %s", r.code, r.raw)
		}
		return r, diffTrees(starts()[before:]), took
	}
	one, got, firstTook := read()
	if got == 0 {
		t.Fatalf("the first read ran no diff-tree, so nothing was measured")
	}
	two, got, secondTook := read()
	t.Logf("GET checkpoints in a folder of 301 files: first read %s, second read %s", firstTook, secondTook)
	if got != 0 {
		t.Errorf("the second read of an unchanged folder ran diff-tree %d times, want 0", got)
	}
	if one.raw != two.raw {
		t.Errorf("the second read differs from the first:\n%s\n%s", one.raw, two.raw)
	}

	if err := os.WriteFile(filepath.Join(n.b, "a.txt"), []byte("v4\nmore\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	three, got, _ := read()
	if got == 0 {
		t.Errorf("a read after a change ran no diff-tree: the change cannot have been read")
	}
	turns, _ := three.body["turns"].([]any)
	open := turns[len(turns)-1].(map[string]any)
	files, _ := open["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("open turn files = %v, want a.txt only", open["files"])
	}
	if added, _ := files[0].(map[string]any)["added"].(float64); added != 2 {
		t.Errorf("open turn a.txt added = %v, want 2 after the change", files[0])
	}
}
