// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package localinstall

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type manifestOwnerCoverageFakeFileInfo struct {
	name string
	mode os.FileMode
	sys  any
}

func (f manifestOwnerCoverageFakeFileInfo) Name() string       { return f.name }
func (f manifestOwnerCoverageFakeFileInfo) Size() int64        { return 0 }
func (f manifestOwnerCoverageFakeFileInfo) Mode() os.FileMode  { return f.mode }
func (f manifestOwnerCoverageFakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f manifestOwnerCoverageFakeFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f manifestOwnerCoverageFakeFileInfo) Sys() any           { return f.sys }

func TestManifestOwnerUnixCoverage_OpenRecord(t *testing.T) {
	dir := t.TempDir()
	regPath := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(regPath, []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	linkPath := filepath.Join(dir, "manifest-link.json")
	if err := os.Symlink(regPath, linkPath); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	fifoPath := filepath.Join(dir, "manifest.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}

	t.Run("opens_regular_file", func(t *testing.T) {
		f, err := openRecord(regPath)
		if err != nil {
			t.Fatalf("openRecord(regular): %v", err)
		}
		defer f.Close()
		raw, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if string(raw) != `{"ok":true}` {
			t.Fatalf("content = %q, want %q", string(raw), `{"ok":true}`)
		}
	})

	t.Run("refuses_symlink", func(t *testing.T) {
		f, err := openRecord(linkPath)
		if f != nil {
			_ = f.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "not a link") {
			t.Fatalf("openRecord(symlink) err = %v, want error containing %q", err, "not a link")
		}
	})

	t.Run("missing_file_returns_read_error", func(t *testing.T) {
		f, err := openRecord(filepath.Join(dir, "missing.json"))
		if f != nil {
			_ = f.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "read local install manifest") {
			t.Fatalf("openRecord(missing) err = %v, want error containing %q", err, "read local install manifest")
		}
	})

	t.Run("fifo_opens_nonblocking_as_non_regular", func(t *testing.T) {
		f, err := openRecord(fifoPath)
		if err != nil {
			t.Fatalf("openRecord(fifo): %v", err)
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			t.Fatalf("Stat: %v", err)
		}
		if fi.Mode().IsRegular() {
			t.Fatalf("fifo Stat mode = %v, want non-regular", fi.Mode())
		}
	})
}

func TestManifestOwnerUnixCoverage_ValidateManifestOwner(t *testing.T) {
	myUID := uint32(os.Getuid())
	otherUID := myUID + 1
	if otherUID == 0 {
		otherUID = 1
	}

	cases := []struct {
		name        string
		info        os.FileInfo
		mode        string
		wantErrPart string
	}{
		{
			name: "nil_sys_rejected",
			info: manifestOwnerCoverageFakeFileInfo{
				name: "manifest.json",
				mode: 0o600,
				sys:  nil,
			},
			mode:        "user",
			wantErrPart: "cannot establish local install manifest owner",
		},
		{
			name: "wrong_sys_type_rejected",
			info: manifestOwnerCoverageFakeFileInfo{
				name: "manifest.json",
				mode: 0o600,
				sys:  42,
			},
			mode:        "user",
			wantErrPart: "cannot establish local install manifest owner",
		},
		{
			name: "user_mode_valid_0600",
			info: manifestOwnerCoverageFakeFileInfo{
				name: "manifest.json",
				mode: 0o600,
				sys:  &syscall.Stat_t{Uid: myUID},
			},
			mode: "user",
		},
		{
			name: "user_mode_valid_0644",
			info: manifestOwnerCoverageFakeFileInfo{
				name: "manifest.json",
				mode: 0o644,
				sys:  &syscall.Stat_t{Uid: myUID},
			},
			mode: "user",
		},
		{
			name: "user_mode_wrong_uid",
			info: manifestOwnerCoverageFakeFileInfo{
				name: "manifest.json",
				mode: 0o600,
				sys:  &syscall.Stat_t{Uid: otherUID},
			},
			mode:        "user",
			wantErrPart: "for user mode",
		},
		{
			name: "system_mode_valid_uid_0_0640",
			info: manifestOwnerCoverageFakeFileInfo{
				name: "manifest.json",
				mode: 0o640,
				sys:  &syscall.Stat_t{Uid: 0},
			},
			mode: "system",
		},
		{
			name: "system_mode_nonzero_uid_rejected",
			info: manifestOwnerCoverageFakeFileInfo{
				name: "manifest.json",
				mode: 0o600,
				sys:  &syscall.Stat_t{Uid: 1000},
			},
			mode:        "system",
			wantErrPart: "want 0 for system mode",
		},
		{
			name: "group_writable_rejected",
			info: manifestOwnerCoverageFakeFileInfo{
				name: "manifest.json",
				mode: 0o620,
				sys:  &syscall.Stat_t{Uid: myUID},
			},
			mode:        "user",
			wantErrPart: "writable by group or others",
		},
		{
			name: "world_writable_rejected",
			info: manifestOwnerCoverageFakeFileInfo{
				name: "manifest.json",
				mode: 0o602,
				sys:  &syscall.Stat_t{Uid: myUID},
			},
			mode:        "user",
			wantErrPart: "writable by group or others",
		},
		{
			name: "group_and_world_writable_rejected",
			info: manifestOwnerCoverageFakeFileInfo{
				name: "manifest.json",
				mode: 0o666,
				sys:  &syscall.Stat_t{Uid: 0},
			},
			mode:        "system",
			wantErrPart: "writable by group or others",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateManifestOwner(tc.info, tc.mode)
			if tc.wantErrPart == "" {
				if err != nil {
					t.Fatalf("validateManifestOwner() unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrPart) {
				t.Fatalf("validateManifestOwner() err = %v, want substring %q", err, tc.wantErrPart)
			}
		})
	}
}
