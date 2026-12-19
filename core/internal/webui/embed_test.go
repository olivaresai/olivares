// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package webui

import (
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"
)

func TestFSReturnsRootedSubtree(t *testing.T) {
	fsys := FS()
	if fsys == nil {
		t.Fatal("FS() returned nil")
	}

	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		t.Fatalf("fs.ReadDir(FS(), \".\"): %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("FS() root directory is empty, want at least one embedded asset")
	}

	// The internal "dist/" prefix must be stripped.
	if _, err := fs.Stat(fsys, "dist"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("fs.Stat(FS(), \"dist\") err = %v, want fs.ErrNotExist", err)
	}

	var expected []string
	for _, e := range entries {
		expected = append(expected, e.Name())
	}
	if err := fstest.TestFS(fsys, expected...); err != nil {
		t.Fatalf("fstest.TestFS(FS()): %v", err)
	}
}
