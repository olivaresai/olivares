// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type syntheticFileInfo struct {
	name string
	mode fs.FileMode
}

func (s syntheticFileInfo) Name() string       { return s.name }
func (s syntheticFileInfo) Size() int64        { return 0 }
func (s syntheticFileInfo) Mode() fs.FileMode  { return s.mode }
func (s syntheticFileInfo) ModTime() time.Time { return time.Time{} }
func (s syntheticFileInfo) IsDir() bool        { return s.mode.IsDir() }
func (s syntheticFileInfo) Sys() any           { return nil }

func TestInfoOwnerAndGroupCoverage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	filePath := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(filePath, []byte("ok"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	fileInfo, err := os.Stat(filePath)
	if err != nil {
		t.Fatalf("stat file: %v", err)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}

	wantUID := os.Getuid()
	wantGID := os.Getgid()

	cases := []struct {
		name      string
		info      os.FileInfo
		wantUID   int
		wantGID   int
		wantKnown bool
	}{
		{name: "regular_file", info: fileInfo, wantUID: wantUID, wantGID: wantGID, wantKnown: true},
		{name: "directory", info: dirInfo, wantUID: wantUID, wantGID: wantGID, wantKnown: true},
		{name: "synthetic_nil_sys", info: syntheticFileInfo{name: "fake", mode: 0o600}, wantUID: 0, wantGID: 0, wantKnown: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			uid, known := infoOwner(tc.info)
			if known != tc.wantKnown || uid != tc.wantUID {
				t.Fatalf("infoOwner() = (%d, %v), want (%d, %v)", uid, known, tc.wantUID, tc.wantKnown)
			}
			uid2, gid2, known2 := infoOwnerGroup(tc.info)
			if known2 != tc.wantKnown || uid2 != tc.wantUID || gid2 != tc.wantGID {
				t.Fatalf("infoOwnerGroup() = (%d, %d, %v), want (%d, %d, %v)", uid2, gid2, known2, tc.wantUID, tc.wantGID, tc.wantKnown)
			}
		})
	}
}

func TestFileOwnerCoverage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	regPath := filepath.Join(dir, "regular.txt")
	if err := os.WriteFile(regPath, []byte("data"), 0o600); err != nil {
		t.Fatalf("write regular file: %v", err)
	}
	linkPath := filepath.Join(dir, "link.txt")
	if err := os.Symlink(regPath, linkPath); err != nil {
		t.Fatalf("create symlink: %v", err)
	}
	subDir := filepath.Join(dir, "sub")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	missingPath := filepath.Join(dir, "missing.txt")

	wantUID := os.Getuid()
	wantGID := os.Getgid()

	cases := []struct {
		name        string
		path        string
		wantErr     bool
		wantNotSize bool
	}{
		{name: "regular_file_succeeds", path: regPath, wantErr: false},
		{name: "symlink_refused", path: linkPath, wantErr: true},
		{name: "directory_refused", path: subDir, wantErr: true},
		{name: "missing_file_errors", path: missingPath, wantErr: true, wantNotSize: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			uid, gid, known, err := fileOwner(tc.path)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("fileOwner(%s) succeeded, want error", tc.path)
				}
				if known {
					t.Fatalf("fileOwner(%s) known = true on error", tc.path)
				}
				if tc.wantNotSize && !os.IsNotExist(err) {
					t.Fatalf("fileOwner(%s) err = %v, want os.IsNotExist", tc.path, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("fileOwner(%s) unexpected error: %v", tc.path, err)
			}
			if !known || uid != wantUID || gid != wantGID {
				t.Fatalf("fileOwner(%s) = (%d, %d, %v), want (%d, %d, true)", tc.path, uid, gid, known, wantUID, wantGID)
			}
		})
	}
}
