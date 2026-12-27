// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

// aFolder is a registered folder's path that does not exist yet.
func aFolder(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "docs")
}

// backUpFolder backs up folder as it is, an hour old, and removes it.
func backUpFolder(t *testing.T, folder string) string {
	t.Helper()
	anHourOld(t, folder)
	bundle, _ := buildTestBundleWithTrees(t, "correct horse battery staple",
		[]dr.TreeSource{{Kind: dr.TreeKindFolder, Name: "docs", Path: folder}})
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	return bundle
}

func folderMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode()
}

func linkTo(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func consoleJournalOf(t *testing.T, dataDir string) (j consoleRestoreJournal) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dataDir, ConsoleRestoreJournal))
	if err == nil {
		err = json.Unmarshal(raw, &j)
	}
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// What another program writes in a registered folder once a console restore has noted what the folder
// holds is that program's, also at a name the bundle has. The undo took such a file for one the
// restore wrote and removed it: committed rows, when it was the log of a database.
func TestAnUndoneConsoleRestoreKeepsWhatAnotherProgramWroteMeanwhile(t *testing.T) {
	for _, side := range []string{"-wal", "-journal"} {
		for _, how := range []string{"cut before the files", "cut after the files", "failed"} {
			t.Run(side[1:]+" "+how, func(t *testing.T) {
				folder := aFolder(t)
				db := filepath.Join(folder, "app.db")
				writeFolderFile(t, folder, "report.txt", "the backup's\n")
				writeFolderFile(t, folder, "zz", "a file where this server has a folder\n")
				settingsDatabase(t, db, "backup")
				writeFolderFile(t, folder, "app.db"+side, "the bundle's own")
				if how != "failed" {
					if err := os.Remove(filepath.Join(folder, "zz")); err != nil {
						t.Fatal(err)
					}
				}
				bundle := backUpFolder(t, folder)
				writeFolderFile(t, folder, "zz/own.txt", "this server's\n")
				settingsDatabase(t, db, "live")
				before := ""
				meanwhile := func() {
					if err := os.Remove(db); err != nil {
						t.Fatal(err)
					}
					killedProgramsDatabase(t, db, side)
					writeFolderFile(t, folder, "report.txt", "saved meanwhile\n")
					before = folderState(t, folder)
				}
				if how == "failed" {
					consoleRestoreAtBoundary = func(stage, _ string) {
						if stage == "journaled" {
							meanwhile()
						}
					}
					defer func() { consoleRestoreAtBoundary = nil }()
					if job, _, _, _ := runConsoleRestoreBundle(t, bundle, false, false); job.Status != drJobFailed || before == "" {
						t.Fatalf("the restore did not fail over the folder: status=%q error=%q", job.Status, job.Error)
					}
				} else {
					stage := "keys_promoted"
					if how == "cut after the files" {
						stage = "files_restored"
					}
					dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, stage, func(at string) {
						if at == "journaled" {
							meanwhile()
						}
					})
					if !reached {
						t.Fatalf("the restore never reached the %s boundary", stage)
					}
					j := consoleJournalOf(t, dataDir)
					if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
						t.Fatalf("the start after a cut restore: recovered=%t err=%v", recovered, err)
					}
					// A start that was itself cut after this folder is repeated by the next one.
					folders := &dr.RestoredFolders{Dests: j.Ways}
					defer folders.Close()
					for _, f := range j.RegisteredFolders {
						if err := rollbackRegisteredFolder(folders, f, j.Suffix, false); err != nil {
							t.Fatal(err)
						}
					}
				}
				if after := folderState(t, folder); after != before {
					t.Errorf("the folder is not as it was before the restore:\nbefore %s\nafter  %s", before, after)
				}
				if live, others := settingsRows(t, db, "live"); live != 40 || others != 0 {
					t.Errorf("the database holds %d rows of this server's and %d others, want its 40", live, others)
				}
			})
		}
	}
}

// A log that another program wrote beside the database a cut restore had restored is that database's.
// The next start left it beside this server's own database, and SQLite would have replayed it there.
func TestTheStartAfterACutConsoleRestoreClearsTheRestoredDatabasesLog(t *testing.T) {
	for _, side := range dr.SQLiteSides {
		for _, here := range []bool{true, false} {
			t.Run(side[1:], func(t *testing.T) {
				folder := aFolder(t)
				db := filepath.Join(folder, "app.db")
				writeFolderFile(t, folder, "own.txt", "in both\n")
				settingsDatabase(t, db, "backup")
				bundle := backUpFolder(t, folder)
				writeFolderFile(t, folder, "own.txt", "this server's\n")
				if here {
					settingsDatabase(t, db, "live")
				}
				before := folderState(t, folder)
				dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, "files_restored", nil)
				if !reached {
					t.Fatal("the restore never reached the files_restored boundary")
				}
				writeFolderFile(t, folder, "app.db"+side, "another program's log of the restored database")
				if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
					t.Fatalf("the start after a cut restore: recovered=%t err=%v", recovered, err)
				}
				if after := folderState(t, folder); after != before {
					t.Errorf("the folder is not as it was before the restore:\nbefore %s\nafter  %s", before, after)
				}
			})
		}
	}
}

// The journal listed the bundle's files alone, so the start after a cut restore left the links it had
// made, and this server's own under the name of their copies; and the folders with no file in them.
func TestTheStartAfterACutConsoleRestorePutsLinksAndFoldersBack(t *testing.T) {
	folder := aFolder(t)
	writeFolderFile(t, folder, "a.txt", "the backup's\n")
	linkTo(t, "a.txt", filepath.Join(folder, "latest"))
	linkTo(t, "../a.txt", filepath.Join(folder, "links", "new"))
	if err := os.MkdirAll(filepath.Join(folder, "empty", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	bundle := backUpFolder(t, folder)
	writeFolderFile(t, folder, "own.txt", "this server's\n")
	linkTo(t, "own.txt", filepath.Join(folder, "latest"))
	before := folderState(t, folder)
	dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, "files_restored", nil)
	if !reached || folderState(t, folder) == before {
		t.Fatalf("the restore did not write the folder (%t)", reached)
	}
	// And the file a kill leaves half written.
	writeFolderFile(t, folder, dr.UnfinishedTreeFile+consoleJournalOf(t, dataDir).Suffix, "half a fi")
	if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
		t.Fatalf("the start after a cut restore: recovered=%t err=%v", recovered, err)
	}
	if after := folderState(t, folder); after != before {
		t.Errorf("the folder is not as it was before the restore:\nbefore %s\nafter  %s", before, after)
	}
}

// The journal an earlier version left says which files were not there and not what the bundle has.
func TestAnEarlierVersionsJournalStillRemovesWhatItsRestoreWrote(t *testing.T) {
	folder := aFolder(t)
	writeFolderFile(t, folder, "a.txt", "the backup's\n")
	writeFolderFile(t, folder, "b.txt", "the backup's\n")
	writeFolderFile(t, folder, "b.txt.pre-restore-x", "this server's\n")
	folders := &dr.RestoredFolders{}
	defer folders.Close()
	if err := rollbackRegisteredFolder(folders, consoleRestoreFolder{Dest: folder, Files: []string{"a.txt", "b.txt"}, Existed: []string{"b.txt"}}, ".pre-restore-x", false); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(folder)
	if err != nil || len(entries) != 1 {
		t.Fatalf("the folder holds %v (%v), want b.txt alone", entries, err)
	}
	if b, err := os.ReadFile(filepath.Join(folder, "b.txt")); err != nil || string(b) != "this server's\n" {
		t.Errorf("b.txt holds %q (%v)", b, err)
	}
}
