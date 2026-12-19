// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestLicenseOwnerUnixCoverage_InspectFileOwner(t *testing.T) {
	t.Run("missing_path", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing.lic")
		ownerDesc, permStr := inspectFileOwner(missing)
		if ownerDesc != "owner unavailable" {
			t.Fatalf("ownerDesc = %q, want %q", ownerDesc, "owner unavailable")
		}
		if permStr != "unknown" {
			t.Fatalf("permStr = %q, want %q", permStr, "unknown")
		}
	})

	permCases := []struct {
		name     string
		mode     os.FileMode
		wantPerm string
	}{
		{name: "mode_0600", mode: 0o600, wantPerm: "0600"},
		{name: "mode_0640", mode: 0o640, wantPerm: "0640"},
		{name: "mode_0644", mode: 0o644, wantPerm: "0644"},
		{name: "mode_0400", mode: 0o400, wantPerm: "0400"},
	}

	for _, tc := range permCases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), tc.name+".lic")
			if err := os.WriteFile(p, []byte("license"), tc.mode); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			if err := os.Chmod(p, tc.mode); err != nil {
				t.Fatalf("Chmod: %v", err)
			}

			ownerDesc, permStr := inspectFileOwner(p)
			if permStr != tc.wantPerm {
				t.Fatalf("permStr = %q, want %q", permStr, tc.wantPerm)
			}
			if !strings.HasPrefix(ownerDesc, "owned by ") {
				t.Fatalf("ownerDesc = %q, want prefix %q", ownerDesc, "owned by ")
			}

			info, err := os.Lstat(p)
			if err != nil {
				t.Fatalf("Lstat: %v", err)
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				t.Fatal("Lstat Sys() is not *syscall.Stat_t")
			}
			wantUID := fmt.Sprintf("uid %d", st.Uid)
			wantGID := fmt.Sprintf("gid %d", st.Gid)
			if !strings.Contains(ownerDesc, wantUID) || !strings.Contains(ownerDesc, wantGID) {
				t.Fatalf("ownerDesc = %q, want it to contain %q and %q", ownerDesc, wantUID, wantGID)
			}
		})
	}

	t.Run("dangling_symlink_inspected_via_lstat", func(t *testing.T) {
		dir := t.TempDir()
		link := filepath.Join(dir, "dangling.lic")
		if err := os.Symlink(filepath.Join(dir, "nonexistent"), link); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		ownerDesc, permStr := inspectFileOwner(link)
		if !strings.HasPrefix(ownerDesc, "owned by ") {
			t.Fatalf("ownerDesc = %q, want prefix %q", ownerDesc, "owned by ")
		}
		if permStr == "unknown" || len(permStr) != 4 {
			t.Fatalf("permStr = %q, want 4-digit octal permission string", permStr)
		}
	})
}

func TestLicenseOwnerUnixCoverage_AccountSpecForDir(t *testing.T) {
	t.Run("empty_and_missing_fallback", func(t *testing.T) {
		cases := []struct {
			name string
			dir  string
		}{
			{name: "empty_dir", dir: ""},
			{name: "missing_dir", dir: filepath.Join(t.TempDir(), "missing")},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := accountSpecForDir(tc.dir); got != "olivares:olivares" {
					t.Fatalf("accountSpecForDir(%q) = %q, want %q", tc.dir, got, "olivares:olivares")
				}
			})
		}
	})

	t.Run("existing_dir_matches_stat_owner", func(t *testing.T) {
		dir := t.TempDir()
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("Stat: %v", err)
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatal("Stat Sys() is not *syscall.Stat_t")
		}
		wantUser := strconv.FormatUint(uint64(st.Uid), 10)
		if u, err := user.LookupId(wantUser); err == nil && u.Username != "" {
			wantUser = u.Username
		}
		wantGroup := strconv.FormatUint(uint64(st.Gid), 10)
		if g, err := user.LookupGroupId(wantGroup); err == nil && g.Name != "" {
			wantGroup = g.Name
		}
		want := wantUser + ":" + wantGroup

		if got := accountSpecForDir(dir); got != want {
			t.Fatalf("accountSpecForDir(%q) = %q, want %q", dir, got, want)
		}
	})
}
