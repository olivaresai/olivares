// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

// The console registers a folder inside another that is registered too, and the backup then has its
// files twice, in two versions when one is saved in between. A console restore of both that fails, or
// that is cut and undone by the next start, gives this server's folders back as they were. A failed
// one removed the files they share, with the copies it had kept of them, and answered that the state
// before it was back.
func TestAnUndoneConsoleRestoreOfAFolderInsideAnotherGivesBothBack(t *testing.T) {
	for _, first := range []string{"projects", "alpha"} {
		for _, how := range []string{"failed", "cut after the files"} {
			t.Run(first+" first, "+how, func(t *testing.T) {
				projects := filepath.Join(t.TempDir(), "projects")
				alpha := filepath.Join(projects, "alpha")
				db := filepath.Join(alpha, "app.db")
				writeFolderFile(t, projects, "report.txt", "the backup's\n")
				writeFolderFile(t, alpha, "plan.txt", "the backup's\n")
				writeFolderFile(t, alpha, "new/deep.txt", "a file this server does not have\n")
				settingsDatabase(t, db, "backup")
				writeFolderFile(t, alpha, "app.db-wal", "the bundle's own")
				anHourOld(t, projects)
				trees := []dr.TreeSource{{Kind: dr.TreeKindFolder, Name: "projects", Path: projects}, {Kind: dr.TreeKindFolder, Name: "alpha", Path: alpha}}
				if first == "alpha" {
					slices.Reverse(trees)
				}
				// Saved after the first folder is packed and before the second one gets to it.
				trees[1].Substitute = func(_ string, _ *os.Root, base string, _ *os.File, _ string) (dr.TreeSubstitute, error) {
					if base != "app.db" {
						return dr.TreeSubstitute{}, nil
					}
					return dr.TreeSubstitute{}, os.WriteFile(filepath.Join(alpha, "new", "deep.txt"), []byte("a later version of that file\n"), 0o644)
				}
				bundle, _ := buildTestBundleWithTrees(t, "correct horse battery staple", trees)
				if err := os.RemoveAll(projects); err != nil {
					t.Fatal(err)
				}
				writeFolderFile(t, projects, "report.txt", "this server's\n")
				writeFolderFile(t, alpha, "plan.txt", "this server's\n")
				writeFolderFile(t, alpha, "own.txt", "only this server has it\n")
				settingsDatabase(t, db, "live")
				if err := os.Chmod(alpha, 0o700); err != nil {
					t.Fatal(err)
				}
				before := folderState(t, projects)

				if how == "failed" {
					restored := 0
					consoleRestoreUnpack = func(c *dr.KeyCipher, work string, tg dr.TreeTarget) (dr.TreeRestoreReport, error) {
						rep, err := dr.RestoreTree(c, work, tg)
						if restored++; err == nil && restored == 2 {
							err = errors.New("the disk is full")
						}
						return rep, err
					}
					defer func() { consoleRestoreUnpack = nil }()
					job, _, _, _ := runConsoleRestoreBundle(t, bundle, false, false)
					if job.Status != drJobFailed || restored != 2 || !strings.Contains(job.Error, "the disk is full; the state before this restore is back") {
						t.Fatalf("the restore did not fail in the second folder: status=%q error=%q", job.Status, job.Error)
					}
					if strings.Contains(job.Error, "left as it is") {
						t.Errorf("the answer names something the undo left, and nothing is: %q", job.Error)
					}
				} else {
					dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, "files_restored", nil)
					if !reached || folderState(t, projects) == before {
						t.Fatal("the restore was not cut once the files were restored")
					}
					if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
						t.Fatalf("the start after a cut restore: recovered=%t err=%v", recovered, err)
					}
				}
				if after := folderState(t, projects); after != before {
					t.Errorf("the folders are not as they were before the restore:\nbefore %s\nafter  %s", before, after)
				}
				if mode := folderMode(t, alpha); mode != os.ModeDir|0o700 {
					t.Errorf("the folder inside has the mode %v, want its own 0700", mode)
				}
				if live, others := settingsRows(t, db, "live"); live != 40 || others != 0 {
					t.Errorf("the database holds %d rows of this server's and %d others, want its 40", live, others)
				}
			})
		}
	}
}

// A database made while the backup runs can have its log in the files of both folders, and itself in
// only one's. The start after a cut restore gives this server's database back with its own log all the
// same: put back beside the restored database, before its own, the log was taken for that one's and
// removed, with the rows only it held.
func TestTheStartAfterACutConsoleRestoreGivesALogBackAfterItsDatabase(t *testing.T) {
	for _, first := range []string{"projects", "alpha"} {
		for _, side := range []string{"-wal", "-journal"} {
			t.Run(first+" first, "+side[1:], func(t *testing.T) {
				projects := filepath.Join(t.TempDir(), "projects")
				alpha := filepath.Join(projects, "alpha")
				db := filepath.Join(alpha, "app.db")
				writeFolderFile(t, alpha, "plan.txt", "the backup's\n")
				settingsDatabase(t, db, "backup")
				writeFolderFile(t, alpha, "app.db"+side, "the bundle's own")
				trees := []dr.TreeSource{{Kind: dr.TreeKindFolder, Name: "projects", Path: projects}, {Kind: dr.TreeKindFolder, Name: "alpha", Path: alpha}}
				if first == "alpha" {
					slices.Reverse(trees)
				}
				// As if the database were made once the first folder is packed.
				trees[0].Substitute = func(_ string, _ *os.Root, base string, _ *os.File, _ string) (dr.TreeSubstitute, error) {
					return dr.TreeSubstitute{Omit: base == "app.db"}, nil
				}
				bundle, _ := buildTestBundleWithTrees(t, "correct horse battery staple", trees)
				killedProgramsDatabase(t, db, side)
				before := folderState(t, projects)

				dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, "files_restored", nil)
				if !reached || folderState(t, projects) == before {
					t.Fatal("the restore was not cut once the files were restored")
				}
				if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
					t.Fatalf("the start after a cut restore: recovered=%t err=%v", recovered, err)
				}
				if after := folderState(t, projects); after != before {
					t.Errorf("the folders are not as they were before the restore:\nbefore %s\nafter  %s", before, after)
				}
				if live, others := settingsRows(t, db, "live"); live != 40 || others != 0 {
					t.Errorf("the database holds %d rows of this server's and %d others, want its 40", live, others)
				}
			})
		}
	}
}
