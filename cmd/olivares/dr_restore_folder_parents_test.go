// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Journey 1 on a clean machine: IT made the company folders under /srv/larkspur and registered them, backed the server
// up and restored it on a second machine that has no /srv/larkspur. The restore brings each folder back where it was,
// and makes the folders above it as the backup found them: a parent made with mode 0700 left every restored shared
// folder unreachable to the engine's account (424 workspace root path is unavailable).
func TestARestoreOnACleanMachineLeavesARegisteredFolderReachable(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	src := t.TempDir()
	seedDataDir(t, src)
	base := t.TempDir()
	parent := filepath.Join(base, "srv", "larkspur")
	folder := filepath.Join(parent, "platform-api")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "plan.md"), []byte("Q1 rate engine migration plan"), 0o640); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(base, "srv"), parent, folder} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	registerFolder(t, src, "platform-api", folder, "rw", nil)
	pf := l3Passphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}

	// The second machine has no /srv/larkspur.
	if err := os.RemoveAll(filepath.Join(base, "srv")); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	for _, d := range []string{filepath.Join(base, "srv"), parent} {
		info, err := os.Stat(d)
		if err != nil {
			t.Fatalf("%s was not made: %v", d, err)
		}
		if got := info.Mode().Perm(); got != 0o755 {
			t.Fatalf("%s was made with mode %#o, want 0755 as the backup found it: the folder below is unreachable", d, got)
		}
	}
	if b, err := os.ReadFile(filepath.Join(folder, "plan.md")); err != nil || string(b) != "Q1 rate engine migration plan" {
		t.Fatalf("the restored folder's file: %q, %v", b, err)
	}
}
