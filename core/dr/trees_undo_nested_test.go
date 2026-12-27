// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// nestedTrees packs a folder and, on its own, the folder alpha inside it, as a backup does when both
// are registered. inner changes alpha between the two: they are packed one after the other.
func nestedTrees(t *testing.T, outer, inner func(t *testing.T, alpha string)) (work string, trees [2]Tree) {
	t.Helper()
	src := t.TempDir()
	alpha := filepath.Join(src, "alpha")
	seamWrite(t, filepath.Join(src, "notes.txt"), "the backup's notes\n", 0o600)
	seamWrite(t, filepath.Join(alpha, "plan.txt"), "the backup's plan\n", 0o600)
	seamWrite(t, filepath.Join(alpha, "new", "deep.txt"), "a file the folder does not have\n", 0o600)
	if err := os.Symlink("plan.txt", filepath.Join(alpha, "latest")); err != nil {
		t.Fatal(err)
	}
	chmodTo(t, alpha, 0o755)
	work = t.TempDir()
	for i, s := range []struct {
		name, path string
		change     func(*testing.T, string)
	}{{"projects", src, outer}, {"alpha", alpha, inner}} {
		if s.change != nil {
			s.change(t, alpha)
		}
		p, err := PackTree(seamCipher(t), TreeSource{Kind: TreeKindFolder, Name: s.name, Path: s.path}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := os.ReadFile(p.sealed)
		if err != nil {
			t.Fatal(err)
		}
		seamWrite(t, filepath.Join(work, filepath.FromSlash(p.Tree.Member)), string(sealed), 0o600)
		trees[i] = p.Tree
	}
	return work, trees
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func chmodTo(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// One registered folder may be inside another, and the backup then has its files twice. A restore of
// both that fails gives this server's folders back as they were, whichever goes first. The undo took
// each such file back twice: the first time put this server's file back, the second removed it.
func TestAnUndoneRestoreOfAFolderInsideAnotherGivesBothBack(t *testing.T) {
	const keep = ".pre-restore-test"
	full := errors.New("the disk is full")
	snapshot := func(t *testing.T, alpha string) { snapshotStore(t, filepath.Join(alpha, "app.db"), "backup") }
	backupsLog := func(t *testing.T, alpha, side string) {
		seamWrite(t, filepath.Join(alpha, "app.db"+side), "the backup's own log", 0o600)
	}
	withLog := func(t *testing.T, alpha string) { snapshot(t, alpha); backupsLog(t, alpha, "-wal") }
	for _, tc := range []struct {
		name         string
		outer, inner func(t *testing.T, alpha string) // what the backup has in alpha, the second time what changed since
		here         func(t *testing.T, alpha string) // what this server has there; nil, it has no alpha
		meanwhile    string                           // a log another program writes between the two folders
	}{
		{name: "a log in the backup and none here", outer: withLog,
			here: func(t *testing.T, alpha string) { snapshotStore(t, filepath.Join(alpha, "app.db"), "live") }},
		{name: "a log in the backup and one here", outer: withLog,
			here: func(t *testing.T, alpha string) { crashedStore(t, filepath.Join(alpha, "app.db"), "live") }},
		{name: "a log another program wrote meanwhile", outer: snapshot, meanwhile: "-journal",
			here: func(t *testing.T, alpha string) { snapshotStore(t, filepath.Join(alpha, "app.db"), "live") }},
		{name: "a log another program wrote where the second folder has one and no database", outer: snapshot, meanwhile: "-journal",
			inner: func(t *testing.T, alpha string) {
				if err := os.Remove(filepath.Join(alpha, "app.db")); err != nil {
					t.Fatal(err)
				}
				backupsLog(t, alpha, "-journal")
			},
			here: func(t *testing.T, alpha string) { snapshotStore(t, filepath.Join(alpha, "app.db"), "live") }},
		{name: "a folder that is not here, read-only in the backup", outer: func(t *testing.T, alpha string) {
			snapshot(t, alpha)
			chmodTo(t, alpha, 0o555)
			t.Cleanup(func() { _ = os.Chmod(alpha, 0o755) })
		}},
	} {
		for _, first := range []string{"projects", "alpha"} {
			t.Run(tc.name+", "+first+" first", func(t *testing.T) {
				work, trees := nestedTrees(t, tc.outer, tc.inner)
				dest := filepath.Join(t.TempDir(), "projects")
				alpha := filepath.Join(dest, "alpha")
				t.Cleanup(func() { _ = os.Chmod(alpha, 0o755) })
				seamWrite(t, filepath.Join(dest, "notes.txt"), "this server's notes\n", 0o600)
				if tc.here != nil {
					seamWrite(t, filepath.Join(alpha, "plan.txt"), "this server's plan\n", 0o600)
					seamWrite(t, filepath.Join(alpha, "own.txt"), "only this server has it\n", 0o600)
					tc.here(t, alpha)
					chmodTo(t, alpha, 0o700)
				}
				before := treeState(t, dest)
				targets := []TreeTarget{{Tree: trees[0], Dest: dest, Keep: keep}, {Tree: trees[1], Dest: alpha, Keep: keep}}
				if first == "alpha" {
					targets[0], targets[1] = targets[1], targets[0]
				}
				trip := 0
				rep, err := RestoreTreesWith(seamCipher(t), work, targets, func(c *KeyCipher, work string, tg TreeTarget) (TreeRestoreReport, error) {
					if trip++; trip == 1 {
						return RestoreTree(c, work, tg)
					}
					if tc.meanwhile != "" {
						seamWrite(t, filepath.Join(alpha, "app.db"+tc.meanwhile), "another program's log", 0o600)
					}
					one, err := RestoreTree(c, work, tg)
					return one, errors.Join(err, full)
				})
				if !errors.Is(err, full) {
					t.Fatalf("the restore did not fail in the second folder: %v", err)
				}
				if tc.here != nil && strings.Count(strings.Join(rep.Wrote, "\n")+"\n", filepath.Join(alpha, "plan.txt")+"\n") != 2 {
					t.Fatalf("the restore did not write the plan twice: %v", rep.Wrote)
				}
				if err := UndoTreeRestore(rep, keep); err != nil {
					t.Error(err)
				}
				if after := treeState(t, dest); after != before {
					entries, _ := os.ReadDir(alpha)
					t.Errorf("the folders are not as they were before the restore; alpha holds %v", entries)
				}
				if tc.here == nil {
					return
				}
				if mode := modeOf(t, alpha); mode != 0o700 {
					t.Errorf("the folder inside has the mode %v, want its own 0700", mode)
				}
				wantLabel(t, filepath.Join(alpha, "app.db"), "live")
			})
		}
	}
}

// The undo sets the modes of the folders it goes through, and none of a folder that a link put there
// since leads to. A folder above another is opened first, whatever the order they were noted in.
func TestFoldersAreReopenedOutermostFirstAndNotThroughALink(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folders := &RestoredFolders{Dests: []TreeDest{{Dest: root, Real: root}}}
	defer folders.Close()
	other, moved := filepath.Join(root, "other"), filepath.Join(root, "moved")
	seamWrite(t, filepath.Join(other, "sub", "deep", "a.txt"), "", 0o600)
	chmodTo(t, filepath.Join(other, "sub"), 0o755)
	chmodTo(t, filepath.Join(other, "sub", "deep"), 0o555)
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(other, "sub", "deep"), 0o755) })
	if err := os.Symlink(other, moved); err != nil {
		t.Fatal(err)
	}
	folders.Reopen([]TreeDirMode{{moved, 0o700}, {filepath.Join(moved, "sub"), 0o700}}, []string{filepath.Join(moved, "sub", "deep")})
	if sub, deep := modeOf(t, filepath.Join(other, "sub")), modeOf(t, filepath.Join(other, "sub", "deep")); sub != 0o755 || deep != 0o555 {
		t.Errorf("the folders a link leads to have the modes %v and %v, want their own 0755 and 0555", sub, deep)
	}

	top := filepath.Join(root, "top")
	sub := filepath.Join(top, "sub")
	seamWrite(t, filepath.Join(sub, "a.txt"), "", 0o600)
	chmodTo(t, sub, 0o555)
	chmodTo(t, top, 0)
	t.Cleanup(func() { _, _ = os.Chmod(top, 0o755), os.Chmod(sub, 0o755) })
	folders.Reopen([]TreeDirMode{{sub, 0o700}, {top, 0o750}, {sub, 0o555}}, nil)
	if modeOf(t, top) != 0o750 || modeOf(t, sub) != 0o700 {
		t.Errorf("the folders have the modes %v and %v, want the first noted, 0750 and 0700", modeOf(t, top), modeOf(t, sub))
	}
}
