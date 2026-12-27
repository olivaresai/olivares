// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

// A console restore brings back the files of a registered folder whose names are not UTF-8, or hold a
// backslash, and one that fails, or is cut and undone by the next start, gives them back as they were.
// The start goes by the restore's journal, which is JSON: with another name in it, it would find
// neither the copy of this server's file nor the file the restore wrote.
func TestAConsoleRestoreKeepsNamesThatAreNotUTF8(t *testing.T) {
	for _, how := range []string{"completed", "failed", "cut after the files"} {
		t.Run(how, func(t *testing.T) {
			folder := aFolder(t)
			writeFolderFile(t, folder, "caf\xe9.txt", "the backup's\n")
			writeFolderFile(t, folder, "caf\xe8.txt", "the backup's, and not here\n")
			writeFolderFile(t, folder, "\x95\x5c.txt", "the backup's\n")
			writeFolderFile(t, folder, `a\b.txt`, "the backup's\n")
			writeFolderFile(t, folder, "\x97\x5c.txt", "the backup's, and not here\n")
			writeFolderFile(t, folder, `my\x2ddocs.mount`, "the backup's, and not here\n")
			writeFolderFile(t, folder, "old\xe9/plan.txt", "the backup's\n")
			writeFolderFile(t, folder, "new\xe9/plan.txt", "the backup's, and not here\n")
			linkTo(t, "caf\xe9.txt", filepath.Join(folder, "latest\xe9"))
			wanted := folderState(t, folder)
			bundle := backUpFolder(t, folder)

			writeFolderFile(t, folder, "caf\xe9.txt", "this server's\n")
			writeFolderFile(t, folder, "\x95\x5c.txt", "this server's\n")
			writeFolderFile(t, folder, `a\b.txt`, "this server's\n")
			writeFolderFile(t, folder, "old\xe9/plan.txt", "this server's\n")
			if err := os.Chmod(filepath.Join(folder, "old\xe9"), 0o700); err != nil {
				t.Fatal(err)
			}
			before := folderState(t, folder)
			switch how {
			case "completed":
				if job, _, _, _ := runConsoleRestoreBundle(t, bundle, false, false); job.Status != drJobCompleted {
					t.Fatalf("the restore: status=%q error=%q", job.Status, job.Error)
				}
				if after := folderState(t, folder); after != wanted {
					t.Errorf("the folder is not as the backup has it:\nbackup %q\nhere   %q", wanted, after)
				}
				return
			case "failed":
				consoleRestoreUnpack = func(c *dr.KeyCipher, work string, tg dr.TreeTarget) (dr.TreeRestoreReport, error) {
					rep, err := dr.RestoreTree(c, work, tg)
					return rep, errors.Join(err, errors.New("the disk is full"))
				}
				defer func() { consoleRestoreUnpack = nil }()
				if job, _, _, _ := runConsoleRestoreBundle(t, bundle, false, false); job.Status != drJobFailed {
					t.Fatalf("the restore did not fail: status=%q", job.Status)
				}
			default:
				dataDir, _, reached := stopConsoleRestoreOfBundleAt(t, bundle, "files_restored", nil)
				if !reached || folderState(t, folder) == before {
					t.Fatal("the restore was not cut once the files were restored")
				}
				if recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil); err != nil || !recovered {
					t.Fatalf("the start after a cut restore: recovered=%t err=%v", recovered, err)
				}
			}
			if after := folderState(t, folder); after != before {
				t.Errorf("the folder is not as it was before the restore:\nbefore %q\nafter  %q", before, after)
			}
			if info, err := os.Lstat(filepath.Join(folder, "old\xe9")); err != nil || !info.IsDir() || info.Mode()&(os.ModePerm|os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0o700 {
				t.Errorf("a folder that was here has mode=%v err=%v, want directory mode 0700", info, err)
			}
		})
	}
}

// The next start reads in the journal the paths that the restore wrote there, that of a data folder it
// moved aside too: with another path in it, the start would not find that copy.
func TestTheJournalOfAConsoleRestoreKeepsEveryPath(t *testing.T) {
	const dir = "/srv/caf\xe9/"
	want := consoleRestoreJournal{
		Job: "job", Suffix: ".pre-restore-test",
		Folders: []consoleRestoreTree{{Dest: dir + "tools", Existed: true}, {Dest: "/srv/plain"}},
		Ways:    []dr.TreeDest{{Dest: dir + "tools", Real: "/disk/caf\xe9/tools"}, {Dest: "/srv/plain", Real: "/srv/plain"}},
		RegisteredFolders: []consoleRestoreFolder{{
			Dest: dir + "docs", Files: []string{"a\xe9", `a\b`}, Existed: []string{"a\xe9"},
			New:  map[string]consoleRestoreEntry{`a\b`: {Link: "a\xe9"}},
			Made: []string{dir + "docs/new"}, Modes: []dr.TreeDirMode{{Path: dir + "docs", Mode: 0o700}},
		}},
	}
	text, err := want.mapPaths(func(p string) (string, error) { return dr.PathText(p), nil })
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	var read consoleRestoreJournal
	if err := json.Unmarshal(raw, &read); err != nil {
		t.Fatal(err)
	}
	if read, err = read.mapPaths(dr.ParsePathText); err != nil || !reflect.DeepEqual(read, want) {
		t.Errorf("the journal comes back as\n%+v (%v)\nwant\n%+v", read, err, want)
	}
}
