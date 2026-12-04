// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The error texts are what a person on a package install reads, so they are pinned word for word.
func TestCheckBackupOutputSaysTheCauseAndTheRemedy(t *testing.T) {
	base := t.TempDir()
	missing := filepath.Join(base, "backups")

	err := checkBackupOutput(filepath.Join(missing, "x.drbundle"))
	want := "the output directory " + missing + " does not exist: create it (sudo install -d -m 0700 " + missing + ") or pass --out in a directory that exists"
	if err == nil || err.Error() != want {
		t.Fatalf("missing directory:\n got %v\nwant %s", err, want)
	}

	file := filepath.Join(base, "afile")
	if werr := os.WriteFile(file, []byte("x"), 0o600); werr != nil {
		t.Fatal(werr)
	}
	err = checkBackupOutput(filepath.Join(file, "x.drbundle"))
	if err == nil || err.Error() != file+" is not a directory: pass --out in a directory that exists" {
		t.Fatalf("a file where the directory should be: %v", err)
	}

	if err := os.Mkdir(missing, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := checkBackupOutput(filepath.Join(missing, "x.drbundle")); err != nil {
		t.Fatalf("an existing writable directory must pass: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(missing, ".drbundle-probe-*")); len(left) != 0 {
		t.Fatalf("the writability probe left %v behind", left)
	}
	if err := checkBackupOutput("/dev/null"); err != nil {
		t.Fatalf("an existing device is written through and must pass: %v", err)
	}
}

func TestCheckBackupOutputNamesAnUnwritableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	dir := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	err := checkBackupOutput(filepath.Join(dir, "x.drbundle"))
	want := "permission denied on " + dir + ": run the command as root (sudo olivares dr backup ...), or pass a --out directory you can write"
	if err == nil || err.Error() != want {
		t.Fatalf("unwritable directory:\n got %v\nwant %s", err, want)
	}
}

func TestExplainBackupErrorNamesThePathAndSudo(t *testing.T) {
	raw := &fs.PathError{Op: "lstat", Path: "/var/lib/olivares/memory-portability.key", Err: fs.ErrPermission}
	got := explainBackupError(raw)
	want := "permission denied on /var/lib/olivares/memory-portability.key: the data directory belongs to the service account, so run the command as root (sudo olivares dr backup ...)"
	if got == nil || !strings.HasPrefix(got.Error(), want) {
		t.Fatalf("permission refusal:\n got %v\nwant prefix %s", got, want)
	}
	if !errors.Is(got, fs.ErrPermission) {
		t.Fatalf("the cause must stay in the chain: %v", got)
	}
	other := errors.New("ledger does not verify")
	if explainBackupError(other) != other {
		t.Fatal("any other error must come back unchanged")
	}
	if explainBackupError(nil) != nil {
		t.Fatal("nil stays nil")
	}
}
