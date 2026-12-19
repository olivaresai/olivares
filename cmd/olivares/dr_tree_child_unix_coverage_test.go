// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

type drTreeChildCoverageFakeFileInfo struct {
	name string
	mode os.FileMode
	sys  any
}

func (f drTreeChildCoverageFakeFileInfo) Name() string       { return f.name }
func (f drTreeChildCoverageFakeFileInfo) Size() int64        { return 0 }
func (f drTreeChildCoverageFakeFileInfo) Mode() os.FileMode  { return f.mode }
func (f drTreeChildCoverageFakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f drTreeChildCoverageFakeFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f drTreeChildCoverageFakeFileInfo) Sys() any           { return f.sys }

func TestDRTreeFilesNamedCoverage(t *testing.T) {
	if !drTreeFilesNamed {
		t.Fatal("drTreeFilesNamed = false on unix, want true")
	}
}

func TestDRTreeFileOfCoverage(t *testing.T) {
	cases := []struct {
		name   string
		info   os.FileInfo
		want   drTreeFile
		wantOK bool
	}{
		{
			name:   "nil sys returns false",
			info:   drTreeChildCoverageFakeFileInfo{name: "sealed.tar", sys: nil},
			want:   drTreeFile{},
			wantOK: false,
		},
		{
			name:   "wrong sys type returns false",
			info:   drTreeChildCoverageFakeFileInfo{name: "sealed.tar", sys: "bad"},
			want:   drTreeFile{},
			wantOK: false,
		},
		{
			name:   "stat returns dev and ino",
			info:   drTreeChildCoverageFakeFileInfo{name: "sealed.tar", sys: &syscall.Stat_t{Dev: 77, Ino: 123456}},
			want:   drTreeFile{Dev: 77, Ino: 123456},
			wantOK: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := drTreeFileOf(tc.info)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("drTreeFileOf() = (%+v, %v), want (%+v, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}

	t.Run("real files return matching and distinct descriptors", func(t *testing.T) {
		dir := t.TempDir()
		p1 := filepath.Join(dir, "tree1.bin")
		p2 := filepath.Join(dir, "tree2.bin")
		if err := os.WriteFile(p1, []byte("a"), 0o600); err != nil {
			t.Fatalf("write p1: %v", err)
		}
		if err := os.WriteFile(p2, []byte("b"), 0o600); err != nil {
			t.Fatalf("write p2: %v", err)
		}
		fi1a, err := os.Stat(p1)
		if err != nil {
			t.Fatalf("stat p1: %v", err)
		}
		fi1b, err := os.Stat(p1)
		if err != nil {
			t.Fatalf("re-stat p1: %v", err)
		}
		fi2, err := os.Stat(p2)
		if err != nil {
			t.Fatalf("stat p2: %v", err)
		}

		f1a, ok1a := drTreeFileOf(fi1a)
		f1b, ok1b := drTreeFileOf(fi1b)
		f2, ok2 := drTreeFileOf(fi2)
		if !ok1a || !ok1b || !ok2 {
			t.Fatalf("expected ok=true for real files, got (%v, %v, %v)", ok1a, ok1b, ok2)
		}
		if f1a.Ino == 0 || f2.Ino == 0 {
			t.Fatalf("expected non-zero inodes, got %+v and %+v", f1a, f2)
		}
		if f1a != f1b {
			t.Fatalf("same file produced different drTreeFile: %+v vs %+v", f1a, f1b)
		}
		if f1a == f2 {
			t.Fatalf("distinct files produced identical drTreeFile: %+v", f1a)
		}
	})
}
