// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package secure

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A data directory on a filesystem without hard links started through 1.0.5, so it still does:
// the key is written whole, a second mint never replaces it, and no staging file is left.
func TestCreateSecretFileWithoutHardLinks(t *testing.T) {
	linkFile = func(oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.EPERM}
	}
	t.Cleanup(func() { linkFile = os.Link })
	dir := t.TempDir()
	path := filepath.Join(dir, "a.key")
	if err := CreateSecretFile(path, []byte("first\n")); err != nil {
		t.Fatal(err)
	}
	if err := CreateSecretFile(path, []byte("second\n")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second create = %v, want fs.ErrExist", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "first\n" {
		t.Fatalf("the key reads %q, %v", b, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("the directory holds %v, %v; want the key alone", entries, err)
	}
}
