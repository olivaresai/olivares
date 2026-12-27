// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

// backslashNames hold a backslash: in Shift JIS it is the second byte of many characters, and any other
// name may have one of its own.
var backslashNames = []string{"\x95\x5c.txt", `a\b.txt`}

// A backup that `olivares dr verify` passes is one that `olivares dr restore` restores. With one file
// name that is not UTF-8, or that holds a backslash, in a registered folder or a person's home, backup and
// verify ended well and the restore refused the whole bundle, the store and the keys included.
func TestDRABackupWithNamesThatAreNotUTF8Restores(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	clearSealerKeyEnv(t)
	src := t.TempDir()
	seedDataDir(t, src)
	home := filepath.Dir(seedPersonHome(t, src))
	team, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(team, "caf\xe9.txt"), "one\n")
	write(filepath.Join(team, "caf\xe8.txt"), "two\n")
	write(filepath.Join(home, "r\xe9sum\xe9", "notes.txt"), personNotes)
	for _, name := range backslashNames {
		write(filepath.Join(team, name), "the backup's "+name+"\n")
		write(filepath.Join(home, name), personNotes)
	}
	const last = "\xff.txt" // the restore writes the folder's files in the order of their names
	write(filepath.Join(team, last), "the last\n")
	registerFolder(t, src, "team-folder", team, "rw", nil)
	relHome, err := filepath.Rel(src, home)
	if err != nil {
		t.Fatal(err)
	}

	pf := passphraseFile(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	if out, err := runDR(t, "verify", "--in", bundle, "--passphrase-file", pf); err != nil || !strings.Contains(out, "DR drill PASSED") {
		t.Fatalf("verify: %v\n%s", err, out)
	}
	restore := func(dst, root string) (string, error) {
		return runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--files-root", root, "--passphrase-file", pf, "--force")
	}

	dst, root := t.TempDir(), t.TempDir()
	if out, err := restore(dst, root); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	files := map[string]string{
		filepath.Join(root, "folder-team-folder", "caf\xe9.txt"): "one\n",
		filepath.Join(root, "folder-team-folder", "caf\xe8.txt"): "two\n",
		filepath.Join(dst, relHome, "r\xe9sum\xe9", "notes.txt"): personNotes,
	}
	for _, name := range backslashNames {
		files[filepath.Join(root, "folder-team-folder", name)] = "the backup's " + name + "\n"
		files[filepath.Join(dst, relHome, name)] = personNotes
	}
	for path, want := range files {
		if body, err := os.ReadFile(path); err != nil || string(body) != want {
			t.Errorf("%q came back as %q, %v", path, body, err)
		}
	}

	// A restore that fails after the persons' homes, which a child of this program restores, takes
	// them back by the names they have, and the files of the registered folder too.
	dst, root = t.TempDir(), t.TempDir()
	for _, name := range backslashNames {
		write(filepath.Join(root, "folder-team-folder", name), "this server's "+name+"\n")
	}
	write(filepath.Join(root, "folder-team-folder", last, "own.txt"), "a folder where the backup has a file\n")
	before := dataDirState(t, root)
	out, err := restore(dst, root)
	if err == nil || !strings.Contains(err.Error(), "nothing was restored") || !strings.Contains(err.Error(), "is a directory and the backup holds a file there") {
		t.Fatalf("the restore over a folder: %v\n%s", err, out)
	}
	if strings.Contains(err.Error(), "directory not empty") {
		t.Errorf("the undo did not find what the restore wrote: %v", err)
	}
	if left, err := os.ReadDir(dst); err != nil || len(left) != 0 {
		t.Errorf("the failed restore left %v in the data directory (%v)", left, err)
	}
	if after := dataDirState(t, root); after != before {
		t.Errorf("the registered folder after the failed restore:\n%q\nbefore it:\n%q", after, before)
	}
}

// The console's restore brings the same names back in a person's home.
func TestAConsoleRestoreKeepsTheNamesInAPersonsHome(t *testing.T) {
	names := append([]string{"caf\xe9.txt"}, backslashNames...)
	relHome := ""
	_, cfg := restoreOwnBackup(t, func(dataDir string) {
		home := filepath.Dir(seedPersonHome(t, dataDir))
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(home, name), []byte(personNotes), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var err error
		if relHome, err = filepath.Rel(dataDir, home); err != nil {
			t.Fatal(err)
		}
	})
	// The restore moved the live tree aside and wrote the bundle's in its place.
	if aside, _ := filepath.Glob(filepath.Join(cfg.DataDir, "accounts.pre-restore-*")); len(aside) != 1 {
		t.Fatalf("the live accounts tree kept beside the restored one: %q", aside)
	}
	for _, name := range names {
		if body, err := os.ReadFile(filepath.Join(cfg.DataDir, relHome, name)); err != nil || string(body) != personNotes {
			t.Errorf("%q came back as %q, %v", name, body, err)
		}
	}
}

// The restore goes by the names the configuration files have, not by the manifest's list of them.
func TestARestoredConfigurationFileIsRelocatedByTheNameItHas(t *testing.T) {
	const source = "/var/lib/olivares/" + drActivationConfigTree
	dest := t.TempDir()
	file := filepath.Join(dest, "caf\xe9.json")
	if err := os.WriteFile(file, []byte(`{"credentials_file":"`+source+`/token"}`), 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("caf\xe9.json", filepath.Join(dest, "link.json")); err != nil {
		t.Fatal(err)
	}
	target := dr.TreeTarget{Tree: dr.Tree{Path: source, Files: []dr.TreeFile{{Path: "caf\ufffd.json", Mode: 0o400}}}, Dest: dest}
	if err := relocateRestoredConfigurationFiles(target, []string{dest, file, filepath.Join(dest, "link.json"), "/elsewhere/other.json"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]string
	if err := json.Unmarshal(raw, &fields); err != nil || fields["credentials_file"] != filepath.Join(dest, "token") {
		t.Errorf("the restored configuration names %q (%v), want the file under %s", fields["credentials_file"], err, dest)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o400 {
		t.Errorf("the restored configuration has %v, %v, want its mode 0400", info, err)
	}
}
