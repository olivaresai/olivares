// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/dr"
)

// writeFolderFile writes body at rel under folder, with the folders above it.
func writeFolderFile(t *testing.T, folder, rel, body string) {
	t.Helper()
	path := filepath.Join(folder, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// anHourOld gives every file of folder the time of an hour ago: a backup is older than its restore.
func anHourOld(t *testing.T, folder string) {
	t.Helper()
	then := time.Now().Add(-time.Hour)
	if err := filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			err = os.Chtimes(p, then, then)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// folderBundle backs up a registered folder that holds rel, and leaves the folder empty.
func folderBundle(t *testing.T, folder, rel string) string {
	t.Helper()
	writeFolderFile(t, folder, rel, "the backup's\n")
	anHourOld(t, folder)
	bundle, _ := buildTestBundleWithTrees(t, "correct horse battery staple",
		[]dr.TreeSource{{Kind: dr.TreeKindFolder, Name: "docs", Path: folder}})
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	return bundle
}

// The start after a console restore that did not finish puts a registered folder back, and an error
// there keeps the engine from starting. A copy the restore never made has other errors than «does not
// exist», and each of these stopped every start: a file name too long with the suffix of a copy (or
// with a database log's before it; such a file could not be restored at all), a file where the bundle has a folder, and a folder the engine's
// account cannot enter.
func TestAnUnfinishedConsoleRestoreIsUndoneWhateverTheFolderHolds(t *testing.T) {
	inJapanese := func(prefix string, runes int) string { return prefix + strings.Repeat("議", runes) + ".pdf" }
	for _, tc := range []struct {
		name string
		rel  string // the bundle's file
		here string // this server's file
		lock string // a folder nobody can enter
		// stage is where the restore is cut; completes, that it ends well when it is not.
		stage     string
		completes bool
	}{
		{name: "a name with no room for the copy's suffix", rel: inJapanese("a-", 68), here: inJapanese("a-", 68), stage: "files_restored", completes: true},
		{name: "a name with no room for a log's copy", rel: inJapanese("", 67), here: inJapanese("", 67), stage: "files_restored", completes: true},
		{name: "a file where the bundle has a folder", rel: "plans/a.txt", here: "plans", stage: "keys_promoted"},
		{name: "a folder this account cannot enter", rel: "plans/a.txt", here: "plans/own.txt", lock: "plans", stage: "keys_promoted"},
	} {
		if tc.lock != "" && os.Geteuid() == 0 {
			continue // root enters every folder
		}
		prepare := func(t *testing.T) (bundle, folder string, state func() string) {
			t.Helper()
			folder = filepath.Join(t.TempDir(), "docs")
			bundle = folderBundle(t, folder, tc.rel)
			writeFolderFile(t, folder, tc.here, "this server's\n")
			chmod := func(mode os.FileMode) {
				if tc.lock == "" {
					return
				}
				if err := os.Chmod(filepath.Join(folder, tc.lock), mode); err != nil {
					t.Fatal(err)
				}
			}
			chmod(0)
			t.Cleanup(func() { chmod(0o755) })
			return bundle, folder, func() string {
				chmod(0o755)
				defer chmod(0)
				return folderState(t, folder)
			}
		}
		t.Run(tc.name+", cut", func(t *testing.T) {
			bundle, _, state := prepare(t)
			before := state()
			dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, tc.stage, nil)
			if !reached {
				t.Fatalf("the restore never reached the %s boundary", tc.stage)
			}
			if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
				t.Fatalf("the start after a cut restore: recovered=%t err=%v", recovered, err)
			}
			if after := state(); after != before {
				t.Errorf("the folder is not as it was before the restore:\nbefore %s\nafter  %s", before, after)
			}
		})
		t.Run(tc.name+", to its end", func(t *testing.T) {
			bundle, folder, state := prepare(t)
			before := state()
			job, dataDir, _, _ := runConsoleRestoreBundle(t, bundle, false, false)
			if tc.completes {
				if job.Status != drJobCompleted || state() == before {
					t.Fatalf("the restore did not write the folder: status=%q error=%q", job.Status, job.Error)
				}
				entries, err := os.ReadDir(folder)
				if b, rerr := os.ReadFile(filepath.Join(folder, tc.rel)); err != nil || len(entries) != 1 || string(b) != "the backup's\n" {
					t.Errorf("the folder after the restore holds %v, and %q (%v, %v)", entries, b, err, rerr)
				}
				return
			}
			if job.Status != drJobFailed || !strings.Contains(job.Error, "nothing was restored: ") || !strings.Contains(job.Error, "the state before this restore is back") {
				t.Fatalf("the restore that cannot write the folder: status=%q error=%q", job.Status, job.Error)
			}
			if _, err := os.Lstat(filepath.Join(dataDir, ConsoleRestoreJournal)); !os.IsNotExist(err) {
				t.Errorf("the restore was undone and its journal is still there: %v", err)
			}
			if after := state(); after != before {
				t.Errorf("the folder is not as it was before the restore:\nbefore %s\nafter  %s", before, after)
			}
			theStateBeforeTheRestore(t, dataDir)
		})
	}
}

// The same with a read-only mount inside the registered folder, where the bundle has a file.
func TestAnUnfinishedConsoleRestoreIsUndoneOverAReadOnlyMount(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		folder := filepath.Join(t.TempDir(), "docs")
		bundle := folderBundle(t, folder, "archive/app.db")
		archive := filepath.Join(folder, "archive")
		if err := os.MkdirAll(archive, 0o755); err != nil {
			t.Fatal(err)
		}
		mountConsoleTmpfs(t, archive, "1m")
		t.Cleanup(func() { _ = unix.Unmount(archive, unix.MNT_DETACH) })
		writeFolderFile(t, folder, "archive/app.db", "this server's\n")
		if err := unix.Mount("", archive, "", unix.MS_REMOUNT|unix.MS_RDONLY, ""); err != nil {
			t.Fatalf("make the mount read-only: %v", err)
		}
		before := folderState(t, folder)
		dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, "keys_promoted", nil)
		if !reached {
			t.Fatal("the restore never reached the keys_promoted boundary")
		}
		if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
			t.Fatalf("the start after a cut restore: recovered=%t err=%v", recovered, err)
		}
		if after := folderState(t, folder); after != before {
			t.Errorf("the folder is not as it was before the restore:\nbefore %s\nafter  %s", before, after)
		}
		theStateBeforeTheRestore(t, dataDir)
	})
}
