//go:build linux

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestSnapshotOpensAFolderWhoseAncestorsItMayOnlyPassThrough: the folder's ancestors are searched, never
// read, as SELinux lets the engine do with /srv and /var (var_t): an ancestor with search and no read
// permission does not keep the folder from being read.
func TestSnapshotOpensAFolderWhoseAncestorsItMayOnlyPassThrough(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory whatever its mode")
	}
	base := t.TempDir()
	parent := filepath.Join(base, "srv")
	folder := filepath.Join(parent, "folder")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o100); err != nil { // search only
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
	dir, err := openSnapshotDirectory(context.Background(), folder)
	if err != nil {
		t.Fatalf("openSnapshotDirectory under a search-only ancestor: %v", err)
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil || len(names) != 1 || names[0] != "SKILL.md" {
		t.Fatalf("the folder reads %v, %v; want [SKILL.md]", names, err)
	}
}

// TestSnapshotRefusesALinkAmongTheAncestors: passing through an ancestor still follows no link.
func TestSnapshotRefusesALinkAmongTheAncestors(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(filepath.Join(real, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if dir, err := openSnapshotDirectory(context.Background(), filepath.Join(link, "folder")); err == nil {
		dir.Close()
		t.Fatal("openSnapshotDirectory followed a link among the ancestors")
	}
	if dir, err := openSnapshotDirectory(context.Background(), link); err == nil {
		dir.Close()
		t.Fatal("openSnapshotDirectory opened a folder that is a link")
	}
}
