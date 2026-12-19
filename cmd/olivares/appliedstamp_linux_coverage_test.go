// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

type appliedStampCoverageFakeFileInfo struct {
	name string
	mode os.FileMode
	sys  any
}

func (f appliedStampCoverageFakeFileInfo) Name() string       { return f.name }
func (f appliedStampCoverageFakeFileInfo) Size() int64        { return 0 }
func (f appliedStampCoverageFakeFileInfo) Mode() os.FileMode  { return f.mode }
func (f appliedStampCoverageFakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f appliedStampCoverageFakeFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f appliedStampCoverageFakeFileInfo) Sys() any           { return f.sys }

func TestFileIdentityCoverage(t *testing.T) {
	cases := []struct {
		name string
		fi   os.FileInfo
		want string
	}{
		{
			name: "nil sys returns empty string",
			fi:   appliedStampCoverageFakeFileInfo{name: "stamp", sys: nil},
			want: "",
		},
		{
			name: "non-stat sys returns empty string",
			fi:   appliedStampCoverageFakeFileInfo{name: "stamp", sys: "unexpected"},
			want: "",
		},
		{
			name: "stat fields format deterministically",
			fi: appliedStampCoverageFakeFileInfo{
				name: "stamp",
				sys: &syscall.Stat_t{
					Dev:  42,
					Ino:  9001,
					Size: 128,
					Mtim: syscall.Timespec{Sec: 1700000001, Nsec: 234},
					Ctim: syscall.Timespec{Sec: 1700000002, Nsec: 567},
				},
			},
			want: "42:9001:128:1700000001.234:1700000002.567",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fileIdentity(tc.fi); got != tc.want {
				t.Fatalf("fileIdentity() = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("real files produce stable non-empty distinct identities", func(t *testing.T) {
		dir := t.TempDir()
		p1 := filepath.Join(dir, "a.stamp")
		p2 := filepath.Join(dir, "b.stamp")
		if err := os.WriteFile(p1, []byte("one"), 0o600); err != nil {
			t.Fatalf("write p1: %v", err)
		}
		if err := os.WriteFile(p2, []byte("two-longer"), 0o600); err != nil {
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

		id1a := fileIdentity(fi1a)
		id1b := fileIdentity(fi1b)
		id2 := fileIdentity(fi2)
		if id1a == "" || id2 == "" {
			t.Fatalf("expected non-empty identities, got %q and %q", id1a, id2)
		}
		if id1a != id1b {
			t.Fatalf("same file identity drifted: %q vs %q", id1a, id1b)
		}
		if id1a == id2 {
			t.Fatalf("distinct files shared identity %q", id1a)
		}
	})
}

func TestOwnedPrivatelyCoverage(t *testing.T) {
	euid := uint32(os.Geteuid())

	cases := []struct {
		name string
		fi   os.FileInfo
		want bool
	}{
		{
			name: "nil sys is not private",
			fi:   appliedStampCoverageFakeFileInfo{name: "a", mode: 0o600, sys: nil},
			want: false,
		},
		{
			name: "wrong sys type is not private",
			fi:   appliedStampCoverageFakeFileInfo{name: "a", mode: 0o600, sys: 123},
			want: false,
		},
		{
			name: "same uid with 0600 is private",
			fi:   appliedStampCoverageFakeFileInfo{name: "a", mode: 0o600, sys: &syscall.Stat_t{Uid: euid}},
			want: true,
		},
		{
			name: "same uid with 0700 is private",
			fi:   appliedStampCoverageFakeFileInfo{name: "a", mode: 0o700, sys: &syscall.Stat_t{Uid: euid}},
			want: true,
		},
		{
			name: "same uid with group read 0640 is not private",
			fi:   appliedStampCoverageFakeFileInfo{name: "a", mode: 0o640, sys: &syscall.Stat_t{Uid: euid}},
			want: false,
		},
		{
			name: "same uid with world read 0604 is not private",
			fi:   appliedStampCoverageFakeFileInfo{name: "a", mode: 0o604, sys: &syscall.Stat_t{Uid: euid}},
			want: false,
		},
		{
			name: "different uid with 0600 is not private",
			fi:   appliedStampCoverageFakeFileInfo{name: "a", mode: 0o600, sys: &syscall.Stat_t{Uid: euid + 1}},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ownedPrivately(tc.fi); got != tc.want {
				t.Fatalf("ownedPrivately() = %v, want %v", got, tc.want)
			}
		})
	}
}
