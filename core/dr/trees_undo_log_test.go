// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// An undone restore takes back the logs another program wrote beside a database it restored: they are
// of that database, and beside the old one SQLite would replay them into it. They were left there, and
// one the restore met on its way was put back as if the old database had it.
func TestAnUndoneRestoreLeavesNoLogOfTheRestoredDatabase(t *testing.T) {
	const keep = ".pre-restore-test"
	for _, tc := range []struct {
		name         string
		brings, here bool // the backup has a log of its own; the folder has the database
	}{{"over a database", false, true}, {"with a log of the backup's own", true, true}, {"a database that was not there", false, false}} {
		for _, crash := range crashes {
			t.Run(tc.name+", "+crash.name, func(t *testing.T) {
				side := crash.files[1]
				work, tree := packedStoreTree(t, func(dir string) {
					if tc.brings {
						crash.leave(t, filepath.Join(dir, "app.db"), "backup")
						return
					}
					snapshotStore(t, filepath.Join(dir, "app.db"), "backup")
				})
				dest := filepath.Join(t.TempDir(), "data")
				db := filepath.Join(dest, "app.db")
				seamWrite(t, filepath.Join(dest, "own.txt"), "this server's\n", 0o600)
				if tc.here {
					crash.leave(t, db, "live")
				}
				before := treeState(t, dest)
				rep, err := RestoreTree(seamCipher(t), work, TreeTarget{Tree: tree, Dest: dest, Keep: keep})
				if err != nil {
					t.Fatal(err)
				}
				seamWrite(t, db+side, "another program's log of the restored database", 0o600)
				if err := UndoTreeRestore(rep, keep); err != nil {
					t.Fatal(err)
				}
				if after := treeState(t, dest); after != before {
					t.Error("the folder is not as it was before the restore")
				}
				if tc.here {
					wantLabel(t, db, "live")
				}
			})
		}
	}
}

// The log a restore finds where it writes the backup's own, once the database is restored, is another
// program's log of that database. The first log set aside is the one that comes back.
func TestALogWrittenBesideTheRestoredDatabaseIsNotKept(t *testing.T) {
	const keep = ".pre-restore-test"
	dir := t.TempDir()
	db := filepath.Join(dir, "app.db")
	snapshotStore(t, db, "backup")
	seamWrite(t, db+"-wal", "another program's log", 0o600)
	seamWrite(t, db+"-wal"+keep, "the old database's log", 0o600)
	rep := TreeRestoreReport{Kept: []string{db + "-wal"}}
	in, err := openTreeWay(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer in.close()
	if err := replaceTreeEntry(in, "app.db-wal", keep, &rep); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(db + "-wal" + keep); err != nil || string(b) != "the old database's log" || len(rep.Kept) != 1 {
		t.Fatalf("the log set aside first is %q (%v), kept %v", b, err, rep.Kept)
	}
	if _, err := os.Lstat(db + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("the later log is still there: %v", err)
	}
}

// The backup's mode of a folder may not let the undo write in it, so the folder takes its own again
// first, and what the restore made is removed.
func TestAnUndoneRestoreGivesFoldersTheirModesBack(t *testing.T) {
	const keep = ".pre-restore-test"
	dest := filepath.Join(t.TempDir(), "data")
	open := func(dir string) {
		for _, d := range []string{"both", "backup"} {
			_ = os.Chmod(filepath.Join(dir, d), 0o700)
		}
	}
	work, tree := packedStoreTree(t, func(dir string) {
		for _, d := range []string{"both", "backup"} {
			seamWrite(t, filepath.Join(dir, d, "a.txt"), "the backup's\n", 0o600)
			if err := os.Chmod(filepath.Join(dir, d), 0o555); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() { open(dir) })
	})
	t.Cleanup(func() { open(dest) })
	seamWrite(t, filepath.Join(dest, "both", "a.txt"), "this server's\n", 0o600)
	if err := os.Chmod(filepath.Join(dest, "both"), 0o750); err != nil {
		t.Fatal(err)
	}
	before := treeState(t, dest)
	rep, err := RestoreTree(seamCipher(t), work, TreeTarget{Tree: tree, Dest: dest, Keep: keep})
	if err != nil {
		t.Fatal(err)
	}
	if mode := modeOf(t, filepath.Join(dest, "both")); mode != 0o555 {
		t.Fatalf("the restored folder has the mode %v, want the backup's", mode)
	}
	if err := UndoTreeRestore(rep, keep); err != nil {
		t.Fatal(err)
	}
	if after := treeState(t, dest); after != before {
		t.Errorf("the folder after the undo:\n%s\nbefore the restore:\n%s", after, before)
	}
	if mode := modeOf(t, filepath.Join(dest, "both")); mode != 0o750 {
		t.Errorf("the folder has the mode %v, want its own 0750", mode)
	}
}

// A copy's name is the file's with the suffix, and a shorter one, still the file's alone, when that is
// longer than a file name may be.
func TestKeptPathFitsAFileName(t *testing.T) {
	const keep = ".pre-restore-drj_0123456789abcdef0123456789abcdef"
	short := "/srv/docs/" + strings.Repeat("a", fileNameMax-len(keep))
	if got := KeptPath(short, keep); got != short+keep {
		t.Errorf("a name with room for the suffix: %q", got)
	}
	seen := map[string]bool{}
	for _, name := range []string{short + "a", short + "b", "/srv/docs/a" + strings.Repeat("議", 84), "/srv/docs/" + strings.Repeat("議", 85), "/srv/docs/" + strings.Repeat("議", 84) + "abc"} {
		got := KeptPath(name, keep)
		base := filepath.Base(got)
		if filepath.Dir(got) != "/srv/docs" || len(base) > fileNameMax || !strings.HasSuffix(base, keep) || !utf8.ValidString(base) || seen[got] {
			t.Errorf("%q is set aside as %q (%d bytes)", name, got, len(base))
		}
		seen[got] = true
		seamWrite(t, filepath.Join(t.TempDir(), base), "", 0o600)
	}
}

// ListTree names every entry of a tree, the folders and links too, which the manifest does not list.
func TestListTreeNamesFoldersAndLinks(t *testing.T) {
	work, tree := packedStoreTree(t, func(dir string) {
		seamWrite(t, filepath.Join(dir, "sub", "a.txt"), "a\n", 0o600)
		if err := os.Mkdir(filepath.Join(dir, "empty"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("sub/a.txt", filepath.Join(dir, "latest")); err != nil {
			t.Fatal(err)
		}
	})
	entries, err := ListTree(seamCipher(t), work, tree)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		line := e.Path
		if e.Dir {
			line += "/"
		}
		if e.Link != "" {
			line += " -> " + e.Link
		}
		if e.ModTime.IsZero() {
			t.Errorf("%s has no time", e.Path)
		}
		got = append(got, line)
	}
	if want := "./ empty/ latest -> sub/a.txt sub/ sub/a.txt"; strings.Join(got, " ") != want {
		t.Errorf("the tree holds %q, want %q", strings.Join(got, " "), want)
	}
}
