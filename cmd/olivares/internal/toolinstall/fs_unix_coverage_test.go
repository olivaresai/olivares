// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package toolinstall

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type fsUnixCoverageFakeFileInfo struct {
	name string
	mode os.FileMode
	sys  any
}

func (f fsUnixCoverageFakeFileInfo) Name() string       { return f.name }
func (f fsUnixCoverageFakeFileInfo) Size() int64        { return 0 }
func (f fsUnixCoverageFakeFileInfo) Mode() os.FileMode  { return f.mode }
func (f fsUnixCoverageFakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fsUnixCoverageFakeFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fsUnixCoverageFakeFileInfo) Sys() any           { return f.sys }

func TestOwnedByCallerCoverage(t *testing.T) {
	euid := os.Geteuid()
	otherUID := uint32(euid + 1)

	cases := []struct {
		name        string
		fi          os.FileInfo
		wantErr     bool
		wantContain string
	}{
		{
			name:        "nil sys returns unreadable owner error",
			fi:          fsUnixCoverageFakeFileInfo{name: "staging", mode: 0o700, sys: nil},
			wantErr:     true,
			wantContain: "cannot read the owner of staging",
		},
		{
			name:        "wrong sys type returns unreadable owner error",
			fi:          fsUnixCoverageFakeFileInfo{name: "receipt.json", mode: 0o600, sys: "not-a-stat-t"},
			wantErr:     true,
			wantContain: "cannot read the owner of receipt.json",
		},
		{
			name:    "matching effective uid succeeds",
			fi:      fsUnixCoverageFakeFileInfo{name: "dest", mode: 0o700, sys: &syscall.Stat_t{Uid: uint32(euid)}},
			wantErr: false,
		},
		{
			name:        "different uid is refused for non-root and allowed for root",
			fi:          fsUnixCoverageFakeFileInfo{name: "foreign", mode: 0o700, sys: &syscall.Stat_t{Uid: otherUID}},
			wantErr:     euid != 0,
			wantContain: "is owned by uid",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ownedByCaller(tc.fi)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ownedByCaller(%s) = nil, want error containing %q", tc.fi.Name(), tc.wantContain)
				}
				if tc.wantContain != "" && !strings.Contains(err.Error(), tc.wantContain) {
					t.Fatalf("ownedByCaller(%s) error = %q, want substring %q", tc.fi.Name(), err.Error(), tc.wantContain)
				}
				return
			}
			if err != nil {
				t.Fatalf("ownedByCaller(%s) unexpected error: %v", tc.fi.Name(), err)
			}
		})
	}

	t.Run("real file owned by current process succeeds", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "probe.txt")
		if err := os.WriteFile(path, []byte("ok"), 0o600); err != nil {
			t.Fatalf("write temp file: %v", err)
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat temp file: %v", err)
		}
		if err := ownedByCaller(fi); err != nil {
			t.Fatalf("ownedByCaller(real file) unexpected error: %v", err)
		}
	})
}
