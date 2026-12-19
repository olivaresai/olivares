// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package toolinstall

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

type verifiedIdentityCoverageFakeFileInfo struct {
	sys any
}

func (f verifiedIdentityCoverageFakeFileInfo) Name() string       { return "tool" }
func (f verifiedIdentityCoverageFakeFileInfo) Size() int64        { return 0 }
func (f verifiedIdentityCoverageFakeFileInfo) Mode() os.FileMode  { return 0o755 }
func (f verifiedIdentityCoverageFakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f verifiedIdentityCoverageFakeFileInfo) IsDir() bool        { return false }
func (f verifiedIdentityCoverageFakeFileInfo) Sys() any           { return f.sys }

func TestVerifiedIdentityLinuxCoverage_FileIdentity(t *testing.T) {
	t.Run("non_stat_sys_returns_false", func(t *testing.T) {
		cases := []struct {
			name string
			sys  any
		}{
			{name: "nil_sys", sys: nil},
			{name: "wrong_type_sys", sys: "not-stat"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				id, dev, changed, ok := fileIdentity(verifiedIdentityCoverageFakeFileInfo{sys: tc.sys})
				if ok || id != "" || dev != 0 || !changed.IsZero() {
					t.Fatalf("fileIdentity() = (%q, %d, %v, %v), want (\"\", 0, zero, false)", id, dev, changed, ok)
				}
			})
		}
	})

	t.Run("synthetic_stat_formats_exact_identity", func(t *testing.T) {
		st := &syscall.Stat_t{
			Dev:  7,
			Ino:  4242,
			Mode: 0o100755,
			Size: 1234,
			Mtim: syscall.Timespec{Sec: 1700000001, Nsec: 5},
			Ctim: syscall.Timespec{Sec: 1700000002, Nsec: 900000007},
		}
		id, dev, changed, ok := fileIdentity(verifiedIdentityCoverageFakeFileInfo{sys: st})
		if !ok {
			t.Fatal("fileIdentity() ok = false, want true")
		}
		wantID := "7:4242:100755:1234:1700000001.000000005:1700000002.900000007"
		if id != wantID {
			t.Fatalf("id = %q, want %q", id, wantID)
		}
		if dev != 7 {
			t.Fatalf("dev = %d, want 7", dev)
		}
		wantChanged := time.Unix(1700000002, 900000007)
		if !changed.Equal(wantChanged) {
			t.Fatalf("changed = %v, want %v", changed, wantChanged)
		}
	})

	t.Run("real_file_stable_and_changes_on_chmod", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "bin")
		if err := os.WriteFile(p, []byte("payload"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		fi1, err := os.Stat(p)
		if err != nil {
			t.Fatalf("Stat 1: %v", err)
		}
		id1, dev1, _, ok1 := fileIdentity(fi1)
		if !ok1 || id1 == "" {
			t.Fatalf("fileIdentity 1 = (%q, %d, %v), want non-empty ok=true", id1, dev1, ok1)
		}
		fi2, err := os.Stat(p)
		if err != nil {
			t.Fatalf("Stat 2: %v", err)
		}
		id2, dev2, _, ok2 := fileIdentity(fi2)
		if !ok2 || id2 != id1 || dev2 != dev1 {
			t.Fatalf("repeated Stat changed identity: (%q, %d) vs (%q, %d)", id2, dev2, id1, dev1)
		}
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatalf("Chmod: %v", err)
		}
		fi3, err := os.Stat(p)
		if err != nil {
			t.Fatalf("Stat 3: %v", err)
		}
		id3, _, _, ok3 := fileIdentity(fi3)
		if !ok3 || id3 == id1 {
			t.Fatalf("identity did not change after chmod: before=%q after=%q ok=%v", id1, id3, ok3)
		}
	})
}

func TestVerifiedIdentityLinuxCoverage_LocalChangeTimeFS(t *testing.T) {
	cases := []struct {
		name  string
		magic uint32
		want  bool
	}{
		{name: "ext_family", magic: 0xEF53, want: true},
		{name: "xfs", magic: 0x58465342, want: true},
		{name: "btrfs", magic: 0x9123683E, want: true},
		{name: "tmpfs", magic: 0x01021994, want: true},
		{name: "overlayfs", magic: 0x794C7630, want: true},
		{name: "f2fs", magic: 0xF2F52010, want: true},
		{name: "bcachefs", magic: 0xCA451A4E, want: true},
		{name: "zfs", magic: 0x2FC12FC1, want: true},
		{name: "fuse_excluded", magic: 0x65735546, want: false},
		{name: "nfs_excluded", magic: 0x6969, want: false},
		{name: "vfat_excluded", magic: 0x4D44, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := localChangeTimeFS[tc.magic]
			if ok != tc.want {
				t.Fatalf("localChangeTimeFS[0x%X] present = %v, want %v", tc.magic, ok, tc.want)
			}
		})
	}
}

func TestVerifiedIdentityLinuxCoverage_LocalChangeTimes(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "rel")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	t.Cleanup(func() { _ = root.Close() })

	t.Run("missing_rel_returns_false", func(t *testing.T) {
		if localChangeTimes(root, "does-not-exist") {
			t.Fatal("localChangeTimes(missing) = true, want false")
		}
	})

	t.Run("existing_rel_matches_statfs_table", func(t *testing.T) {
		var st syscall.Statfs_t
		if err := syscall.Statfs(sub, &st); err != nil {
			t.Fatalf("Statfs: %v", err)
		}
		_, want := localChangeTimeFS[uint32(st.Type)]
		if got := localChangeTimes(root, "rel"); got != want {
			t.Fatalf("localChangeTimes(rel) = %v, want %v (fs magic 0x%X)", got, want, uint32(st.Type))
		}
	})
}
