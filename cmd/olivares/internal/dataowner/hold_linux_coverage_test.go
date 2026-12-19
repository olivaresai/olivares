// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dataowner

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestHoldEntryCoverage(t *testing.T) {
	dir := t.TempDir()
	regPath := filepath.Join(dir, "state.db")
	if err := os.WriteFile(regPath, []byte("data"), 0o600); err != nil {
		t.Fatalf("write regular file: %v", err)
	}
	subDir := filepath.Join(dir, "subdir")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}
	outsideFile := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("outside"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	escapeLink := filepath.Join(dir, "escape")
	if err := os.Symlink(outsideFile, escapeLink); err != nil {
		t.Fatalf("symlink escape: %v", err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer func() { _ = root.Close() }()

	cases := []struct {
		name      string
		entry     string
		wantErr   bool
		wantDir   bool
		checkPath string
	}{
		{
			name:      "regular file inside root",
			entry:     "state.db",
			wantErr:   false,
			wantDir:   false,
			checkPath: regPath,
		},
		{
			name:      "subdirectory inside root",
			entry:     "subdir",
			wantErr:   false,
			wantDir:   true,
			checkPath: subDir,
		},
		{
			name:    "missing entry returns error",
			entry:   "missing.db",
			wantErr: true,
		},
		{
			name:    "symlink escaping root is refused",
			entry:   "escape/target",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := holdEntry(root, tc.entry)
			if tc.wantErr {
				if err == nil {
					_ = f.Close()
					t.Fatalf("holdEntry(%q) = nil, want error", tc.entry)
				}
				return
			}
			if err != nil {
				t.Fatalf("holdEntry(%q) unexpected error: %v", tc.entry, err)
			}
			defer func() { _ = f.Close() }()

			gotInfo, err := f.Stat()
			if err != nil {
				t.Fatalf("f.Stat(%q): %v", tc.entry, err)
			}
			if gotInfo.IsDir() != tc.wantDir {
				t.Fatalf("holdEntry(%q) IsDir = %v, want %v", tc.entry, gotInfo.IsDir(), tc.wantDir)
			}
			wantInfo, err := os.Lstat(tc.checkPath)
			if err != nil {
				t.Fatalf("Lstat(%q): %v", tc.checkPath, err)
			}
			if !os.SameFile(gotInfo, wantInfo) {
				t.Fatalf("holdEntry(%q) returned different inode than %q", tc.entry, tc.checkPath)
			}
		})
	}
}

func TestHoldPathCoverage(t *testing.T) {
	dir := t.TempDir()
	regPath := filepath.Join(dir, "audit.log")
	if err := os.WriteFile(regPath, []byte("event"), 0o600); err != nil {
		t.Fatalf("write regular file: %v", err)
	}
	subDir := filepath.Join(dir, "nested")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}
	linkPath := filepath.Join(dir, "link")
	if err := os.Symlink(regPath, linkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	cases := []struct {
		name         string
		path         string
		wantErr      bool
		wantNotExist bool
		wantDir      bool
		wantSymlink  bool
	}{
		{
			name:    "regular file",
			path:    regPath,
			wantErr: false,
		},
		{
			name:    "directory",
			path:    subDir,
			wantErr: false,
			wantDir: true,
		},
		{
			name:        "symbolic link opens link itself without following",
			path:        linkPath,
			wantErr:     false,
			wantSymlink: true,
		},
		{
			name:         "missing path returns not exist error",
			path:         filepath.Join(dir, "does-not-exist"),
			wantErr:      true,
			wantNotExist: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := holdPath(tc.path)
			if tc.wantErr {
				if err == nil {
					_ = f.Close()
					t.Fatalf("holdPath(%q) = nil, want error", tc.path)
				}
				if tc.wantNotExist && !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("holdPath(%q) error = %v, want os.ErrNotExist", tc.path, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("holdPath(%q) unexpected error: %v", tc.path, err)
			}
			defer func() { _ = f.Close() }()

			gotInfo, err := f.Stat()
			if err != nil {
				t.Fatalf("f.Stat(%q): %v", tc.path, err)
			}
			if gotInfo.IsDir() != tc.wantDir {
				t.Fatalf("holdPath(%q) IsDir = %v, want %v", tc.path, gotInfo.IsDir(), tc.wantDir)
			}
			isLink := gotInfo.Mode()&os.ModeSymlink != 0
			if isLink != tc.wantSymlink {
				t.Fatalf("holdPath(%q) symlink = %v, want %v", tc.path, isLink, tc.wantSymlink)
			}
			wantInfo, err := os.Lstat(tc.path)
			if err != nil {
				t.Fatalf("Lstat(%q): %v", tc.path, err)
			}
			if !os.SameFile(gotInfo, wantInfo) {
				t.Fatalf("holdPath(%q) returned different inode than Lstat", tc.path)
			}
		})
	}
}
