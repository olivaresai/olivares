// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"database/sql"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/dr"
)

// cutOverADatabase cuts a console restore, its files restored, over a folder that holds in app/ the
// database of a killed program, 40 rows with the log beside it (side).
func cutOverADatabase(t *testing.T, folder, side string) (dataDir, before string) {
	t.Helper()
	db := filepath.Join(folder, "app", "app.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	settingsDatabase(t, db, "backup")
	bundle, _ := buildTestBundleWithTrees(t, "correct horse battery staple",
		[]dr.TreeSource{{Kind: dr.TreeKindFolder, Name: "docs", Path: folder}})
	for _, s := range append([]string{""}, dr.SQLiteSides...) {
		if err := os.RemoveAll(db + s); err != nil {
			t.Fatal(err)
		}
	}
	killedProgramsDatabase(t, db, side)
	before = folderState(t, folder)
	dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, "files_restored", nil)
	if !reached || folderState(t, folder) == before {
		t.Fatalf("the restore wrote nothing in the folder (reached=%t)", reached)
	}
	return dataDir, before
}

// aStartThatStops is a start that cannot undo the restore: it refuses, keeps the journal, and does
// not tell anyone to remove it while copies wait to be put back.
func aStartThatStops(t *testing.T, dataDir string) {
	t.Helper()
	recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil)
	if err == nil {
		t.Errorf("the start could not put the folder back and says the state before the restore is back: recovered=%t", recovered)
	} else if text := err.Error(); !strings.Contains(text, "start the engine again") || strings.Contains(text, "then remove") ||
		!strings.Contains(text, "Do not remove "+filepath.Join(dataDir, ConsoleRestoreJournal)) {
		t.Errorf("the refusal does not say to keep the journal and start again: %s", text)
	}
	if _, err := os.Lstat(filepath.Join(dataDir, ConsoleRestoreJournal)); err != nil {
		t.Errorf("the journal is gone, so no later start puts the folder back: %v", err)
	}
}

// theNextStartPutsBack is the start after it, with nothing in its way.
func theNextStartPutsBack(t *testing.T, dataDir, folder, before string) {
	t.Helper()
	if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
		t.Errorf("the next start: recovered=%t err=%v", recovered, err)
	}
	if after := folderState(t, folder); after != before {
		t.Errorf("the folder is not as it was before the restore:\nbefore %s\nafter  %s", before, after)
	}
	if live, others := settingsRows(t, filepath.Join(folder, "app", "app.db"), "live"); live != 40 || others != 0 {
		t.Errorf("the database holds %d rows of this server's and %d others, want its 40", live, others)
	}
}

// A start that cannot look at a copy does not know that there is none. It took any error for «not
// there», said the state before the restore was back and removed the journal: this server's rows
// stayed in copies nothing would ever put back.
func TestAStartThatCannotReadTheFolderIsFinishedByTheNext(t *testing.T) {
	for _, side := range []string{"-wal", "-journal"} {
		for _, tc := range []struct {
			name  string
			err   error
			fails func(path string, lookup int) bool
		}{
			{"a disk that fails", syscall.EIO, func(string, int) bool { return true }},
			{"a share that is gone", syscall.ESTALE, func(string, int) bool { return true }},
			{"an account that may not look", syscall.EACCES, func(string, int) bool { return true }},
			{"the log's copy alone", syscall.EIO, func(path string, _ int) bool { return strings.Contains(path, "app.db"+side) }},
			{"the first lookups alone", syscall.EIO, func(_ string, lookup int) bool { return lookup <= len(dr.SQLiteSides) }},
			{"after the logs", syscall.EIO, func(_ string, lookup int) bool { return lookup > len(dr.SQLiteSides) }},
		} {
			t.Run(side[1:]+", "+tc.name, func(t *testing.T) {
				folder := filepath.Join(t.TempDir(), "docs")
				dataDir, before := cutOverADatabase(t, folder, side)
				lookup := 0
				consoleRestoreLstat = func(folders *dr.RestoredFolders, path string) (dr.RestoredEntry, error) {
					if lookup++; tc.fails(path, lookup) {
						return dr.RestoredEntry{}, &fs.PathError{Op: "lstat", Path: path, Err: tc.err}
					}
					return folders.Lstat(path)
				}
				t.Cleanup(func() { consoleRestoreLstat = (*dr.RestoredFolders).Lstat })
				aStartThatStops(t, dataDir)
				consoleRestoreLstat = (*dr.RestoredFolders).Lstat
				theNextStartPutsBack(t, dataDir, folder, before)
			})
		}
	}
	// This account can open its own folder again, so the first start puts it back.
	t.Run("a folder closed since", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root enters every folder")
		}
		folder := filepath.Join(t.TempDir(), "docs")
		dataDir, before := cutOverADatabase(t, folder, "-wal")
		app := filepath.Join(folder, "app")
		t.Cleanup(func() { _ = os.Chmod(app, 0o755) })
		if err := os.Chmod(app, 0); err != nil {
			t.Fatal(err)
		}
		theNextStartPutsBack(t, dataDir, folder, before)
	})
}

// The folders of the data directory (the sign-ins, the tools, the skills) are moved aside whole. When
// the copy of one could not be looked at, the start left the backup's in its place, said that the
// state before the restore was back and removed the journal.
func TestAStartThatCannotReadADataFoldersCopyIsFinishedByTheNext(t *testing.T) {
	names := []string{"accounts", "session-cockpit", "skills"} // this server has no skills
	state := func(t *testing.T, dataDir string) string {
		t.Helper()
		var all []string
		for _, name := range names {
			if _, err := os.Lstat(filepath.Join(dataDir, name)); err == nil {
				all = append(all, name+": "+folderState(t, filepath.Join(dataDir, name)))
			}
		}
		return strings.Join(all, "\n")
	}
	for _, unread := range names[:2] {
		t.Run(unread, func(t *testing.T) {
			backedUp := t.TempDir()
			var trees []dr.TreeSource
			for _, name := range names {
				writeFolderFile(t, backedUp, name+"/held.json", "the backup's\n")
				trees = append(trees, dr.TreeSource{Kind: dr.TreeKindData, Name: name, Path: filepath.Join(backedUp, name)})
			}
			bundle, _ := buildTestBundleWithTrees(t, "correct horse battery staple", trees)
			before := ""
			consoleRestoreAtBoundary = func(stage, dataDir string) {
				if stage == "preserved" {
					for _, name := range names[:2] {
						writeFolderFile(t, dataDir, name+"/held.json", "this server's\n")
						writeFolderFile(t, dataDir, name+"/own.json", "this server's\n")
					}
					before = state(t, dataDir)
				}
			}
			t.Cleanup(func() { consoleRestoreAtBoundary, consoleRestoreLstat = nil, (*dr.RestoredFolders).Lstat })
			dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, "files_restored", nil)
			if !reached || before == "" || state(t, dataDir) == before {
				t.Fatalf("the restore did not replace the data folders (reached=%t)", reached)
			}
			consoleRestoreLstat = func(folders *dr.RestoredFolders, path string) (dr.RestoredEntry, error) {
				if strings.HasPrefix(path, filepath.Join(dataDir, unread+".pre-restore-")) {
					return dr.RestoredEntry{}, &fs.PathError{Op: "lstat", Path: path, Err: syscall.EIO}
				}
				return folders.Lstat(path)
			}
			aStartThatStops(t, dataDir)
			consoleRestoreLstat = (*dr.RestoredFolders).Lstat
			if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
				t.Errorf("the next start: recovered=%t err=%v", recovered, err)
			}
			if after := state(t, dataDir); after != before {
				t.Errorf("the data folders are not as they were before the restore:\nbefore %s\nafter  %s", before, after)
			}
			if left, _ := filepath.Glob(filepath.Join(dataDir, "*.pre-restore-*")); len(left) != 0 {
				t.Errorf("copies are left that nothing puts back: %v", left)
			}
		})
	}
}

// A start may stop at any of its looks at a folder, with some of it already back, and a program may
// open a database there before the next start. That one took a file another program had saved during
// the restore, already back under its name, for the restore's and removed it; and a database whose
// log alone was back lost rows, or was damaged, once it was opened.
func TestAStartThatStopsPartWayLosesNothingAtTheNext(t *testing.T) {
	for _, side := range []string{"-wal", "-journal"} {
		for _, meanwhile := range []bool{false, true} {
			name := side[1:] + ", there before the restore"
			if meanwhile {
				name = side[1:] + ", saved while it ran"
			}
			t.Run(name, func(t *testing.T) {
				folder := aFolder(t)
				db := filepath.Join(folder, "app.db")
				writeFolderFile(t, folder, "a.txt", "the backup's\n")
				writeFolderFile(t, folder, "z.txt", "the backup's\n")
				settingsDatabase(t, db, "backup")
				writeFolderFile(t, folder, "app.db"+side, "the bundle's own")
				bundle := backUpFolder(t, folder)
				writeFolderFile(t, folder, "z.txt", "this server's\n")
				save := func() {
					writeFolderFile(t, folder, "a.txt", "this server's\n")
					killedProgramsDatabase(t, db, side)
				}
				if !meanwhile {
					save()
				}
				before := ""
				dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, "files_restored", func(at string) {
					if at == "journaled" {
						if meanwhile {
							save()
						}
						before = folderState(t, folder)
					}
				})
				if !reached || before == "" || folderState(t, folder) == before {
					t.Fatalf("the restore wrote nothing in the folder (reached=%t)", reached)
				}
				cut := t.TempDir()
				dirs := map[string]string{folder: filepath.Join(cut, "folder"), dataDir: filepath.Join(cut, "data")}
				replace := func(from, to string) {
					if err := os.RemoveAll(to); err != nil {
						t.Fatal(err)
					}
					if out, err := exec.Command("cp", "-a", from, to).CombinedOutput(); err != nil {
						t.Fatalf("copy %s: %v: %s", from, err, out)
					}
				}
				for dir, kept := range dirs {
					replace(dir, kept)
				}
				t.Cleanup(func() { consoleRestoreLstat = (*dr.RestoredFolders).Lstat })
				for _, opened := range []bool{false, true} {
					for at := 1; ; at++ {
						for dir, kept := range dirs {
							replace(kept, dir)
						}
						lookup := 0
						consoleRestoreLstat = func(folders *dr.RestoredFolders, path string) (dr.RestoredEntry, error) {
							if lookup++; lookup == at {
								return dr.RestoredEntry{}, &fs.PathError{Op: "lstat", Path: path, Err: syscall.EIO}
							}
							return folders.Lstat(path)
						}
						if at == 1 {
							aStartThatStops(t, dataDir)
						} else if _, err := RecoverInterruptedConsoleRestore(dataDir, nil); lookup < at {
							if err != nil || at < 10 {
								t.Fatalf("the start with nothing in its way, after %d looks: %v", lookup, err)
							}
							break // every look has failed once
						} else if err == nil {
							t.Fatalf("look %d failed and the start says the state before the restore is back", at)
						}
						consoleRestoreLstat = (*dr.RestoredFolders).Lstat
						if opened {
							// Whichever database is there now; a program that opens it finishes or undoes what its log holds.
							if program, err := sql.Open("sqlite", db); err == nil {
								var rows int
								_ = program.QueryRow("SELECT count(*) FROM settings").Scan(&rows)
								_ = program.Close()
							}
						}
						if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
							t.Fatalf("the start after look %d failed: recovered=%t err=%v", at, recovered, err)
						}
						if after := folderState(t, folder); !opened && after != before {
							t.Fatalf("look %d failed, and the next start did not put the folder back:\nbefore %s\nafter  %s", at, before, after)
						}
						for _, own := range []string{"a.txt", "z.txt"} {
							if b, err := os.ReadFile(filepath.Join(folder, own)); err != nil || string(b) != "this server's\n" {
								t.Fatalf("look %d failed, and after the next start %s holds %q (%v)", at, own, b, err)
							}
						}
						if left, _ := filepath.Glob(filepath.Join(folder, "*.pre-restore-*")); len(left) != 0 {
							t.Fatalf("look %d failed, and the next start left copies: %v", at, left)
						}
						if live, others := settingsRows(t, db, "live"); live != 40 || others != 0 || t.Failed() {
							t.Fatalf("look %d failed (opened between the starts: %t), and the database holds %d rows of this server's and %d others, want its 40", at, opened, live, others)
						}
					}
				}
			})
		}
	}
}

// A restore that cannot look at what a folder holds before it writes does not write: its undo would
// take what is there for its own.
func TestAConsoleRestoreThatCannotReadTheFolderWritesNothing(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "docs")
	bundle := folderBundle(t, folder, "a.txt")
	writeFolderFile(t, folder, "a.txt", "this server's\n")
	before := folderState(t, folder)
	consoleRestoreAtBoundary = func(stage, _ string) {
		if stage == "preserved" {
			consoleRestoreLstat = func(folders *dr.RestoredFolders, path string) (dr.RestoredEntry, error) {
				if strings.HasPrefix(path, folder+"/") {
					return dr.RestoredEntry{}, &fs.PathError{Op: "lstat", Path: path, Err: syscall.EIO}
				}
				return folders.Lstat(path)
			}
		}
	}
	t.Cleanup(func() { consoleRestoreAtBoundary, consoleRestoreLstat = nil, (*dr.RestoredFolders).Lstat })
	job, dataDir, _, _ := runConsoleRestoreBundle(t, bundle, false, false)
	if job.Status != drJobFailed || !strings.Contains(job.Error, "record the restore journal") {
		t.Errorf("the restore over a folder it cannot read: status=%q error=%q", job.Status, job.Error)
	}
	if _, err := os.Lstat(filepath.Join(dataDir, ConsoleRestoreJournal)); !os.IsNotExist(err) {
		t.Errorf("a restore that wrote nothing left a journal: %v", err)
	}
	if after := folderState(t, folder); after != before {
		t.Errorf("the folder is not as it was before the restore:\nbefore %s\nafter  %s", before, after)
	}
}

// The filesystem of a registered folder may not be mounted at the next start. The undo then met the
// empty folder underneath, found nothing to put back and removed the journal: this server's files
// stayed in copies on the filesystem that came back later.
func TestAStartWithoutTheFoldersMountIsFinishedByTheNext(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		disk := t.TempDir()
		folder := filepath.Join(t.TempDir(), "docs")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		fstab := filepath.Join(t.TempDir(), "fstab")
		if err := os.WriteFile(fstab, []byte(disk+" "+folder+" none bind 0 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		bind := func(from, to string) {
			if err := unix.Mount(from, to, "", unix.MS_BIND, ""); err != nil {
				t.Fatalf("mount %s on %s: %v", from, to, err)
			}
			t.Cleanup(func() { _ = unix.Unmount(to, unix.MNT_DETACH) })
		}
		bind(fstab, "/etc/fstab")
		bind(disk, folder)
		dataDir, before := cutOverADatabase(t, folder, "-wal")
		if err := unix.Unmount(folder, 0); err != nil {
			t.Fatal(err)
		}
		aStartThatStops(t, dataDir)
		_, err := RecoverInterruptedConsoleRestore(dataDir, nil)
		if err == nil || !strings.Contains(err.Error(), "sudo mount "+folder) {
			t.Errorf("the refusal does not say how to mount the folder: %v", err)
		}
		bind(disk, folder)
		theNextStartPutsBack(t, dataDir, folder, before)
	})
}

// A folder the backup recorded as read-only is read-only once restored, and the undo has to write in
// it: every start was refused. The folder takes back the mode it had.
func TestAnUnfinishedConsoleRestoreIsUndoneInAReadOnlyFolder(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "docs")
	dirs := []string{filepath.Join(folder, "both"), filepath.Join(folder, "backup")}
	chmod := func(mode os.FileMode) {
		for _, d := range dirs {
			if err := os.Chmod(d, mode); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() { chmod(0o755) })
	writeFolderFile(t, folder, "both/a.txt", "the backup's\n")
	writeFolderFile(t, folder, "backup/b.txt", "the backup's\n")
	anHourOld(t, folder)
	chmod(0o555)
	bundle, _ := buildTestBundleWithTrees(t, "correct horse battery staple",
		[]dr.TreeSource{{Kind: dr.TreeKindFolder, Name: "docs", Path: folder}})
	chmod(0o755)
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	writeFolderFile(t, folder, "both/a.txt", "this server's\n")
	if err := os.Chmod(dirs[0], 0o750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	modeBefore := folderMode(t, dirs[0])
	before := folderState(t, folder)
	dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, "files_restored", nil)
	if mode := folderMode(t, dirs[0]); !reached || mode != os.ModeDir|0o555 {
		t.Fatalf("the restored folder has the mode %v (reached=%t), want the backup's", mode, reached)
	}
	if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
		t.Fatalf("the start after a cut restore: recovered=%t err=%v", recovered, err)
	}
	if after := folderState(t, folder); after != before {
		t.Errorf("the folder is not as it was before the restore:\nbefore %s\nafter  %s", before, after)
	}
	if mode := folderMode(t, dirs[0]); mode != modeBefore {
		t.Errorf("the folder has the mode %v, want %v", mode, modeBefore)
	}
}

// A copy that is there and cannot be renamed stops the undo too, and the next start finishes it.
func TestAStartThatCannotRenameACopyIsFinishedByTheNext(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		folder := filepath.Join(t.TempDir(), "docs")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		mountConsoleTmpfs(t, folder, "8m")
		t.Cleanup(func() { _ = unix.Unmount(folder, unix.MNT_DETACH) })
		dataDir, before := cutOverADatabase(t, folder, "-wal")
		if err := unix.Mount("", folder, "", unix.MS_REMOUNT|unix.MS_RDONLY, ""); err != nil {
			t.Fatal(err)
		}
		aStartThatStops(t, dataDir)
		if err := unix.Mount("", folder, "", unix.MS_REMOUNT, ""); err != nil {
			t.Fatal(err)
		}
		theNextStartPutsBack(t, dataDir, folder, before)
	})
}
