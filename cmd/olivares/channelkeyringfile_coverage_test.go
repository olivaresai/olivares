// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadCommunicationContentKeyringAllowedPermissions(t *testing.T) {
	payload := []byte(`{"format":"olivares.communication-content-keyring.v1","keys":[]}`)

	cases := []struct {
		name    string
		perm    os.FileMode
		symlink bool
	}{
		{name: "0400 owner read-only", perm: 0o400},
		{name: "0440 group read-only", perm: 0o440},
		{name: "0600 owner read-write", perm: 0o600},
		{name: "0640 owner read-write group read", perm: 0o640},
		{name: "symlink to 0600 regular file", perm: 0o600, symlink: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "keyring.json")
			if err := os.WriteFile(target, payload, 0o600); err != nil {
				t.Fatalf("write target: %v", err)
			}
			if err := os.Chmod(target, tc.perm); err != nil {
				t.Fatalf("chmod %04o: %v", tc.perm, err)
			}
			t.Cleanup(func() { _ = os.Chmod(target, 0o600) })

			readPath := target
			if tc.symlink {
				link := filepath.Join(dir, "projected-keyring.json")
				if err := os.Symlink(target, link); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				readPath = link
			}

			got, err := readCommunicationContentKeyring(readPath)
			if err != nil {
				t.Fatalf("readCommunicationContentKeyring(%q): %v", readPath, err)
			}
			if !bytes.Equal(got, payload) {
				t.Fatalf("payload mismatch: got %q, want %q", got, payload)
			}
		})
	}
}

func TestReadCommunicationContentKeyringRejectedCases(t *testing.T) {
	cases := []struct {
		name       string
		setup      func(t *testing.T, dir string) string
		wantErrSub string
		wantIs     error
	}{
		{
			name: "missing file",
			setup: func(_ *testing.T, dir string) string {
				return filepath.Join(dir, "missing.json")
			},
			wantErrSub: "open keyring",
			wantIs:     os.ErrNotExist,
		},
		{
			name: "directory is not a regular file",
			setup: func(t *testing.T, dir string) string {
				sub := filepath.Join(dir, "not-a-file")
				if err := os.Mkdir(sub, 0o600); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				t.Cleanup(func() { _ = os.Chmod(sub, 0o700) })
				return sub
			},
			wantErrSub: "not a regular file",
		},
		{
			name: "world-readable 0644 refused",
			setup: func(t *testing.T, dir string) string {
				p := filepath.Join(dir, "world.json")
				if err := os.WriteFile(p, []byte("secret"), 0o600); err != nil {
					t.Fatalf("write: %v", err)
				}
				if err := os.Chmod(p, 0o644); err != nil {
					t.Fatalf("chmod: %v", err)
				}
				return p
			},
			wantErrSub: "permissions 0644",
		},
		{
			name: "group-writable 0660 refused",
			setup: func(t *testing.T, dir string) string {
				p := filepath.Join(dir, "groupwrite.json")
				if err := os.WriteFile(p, []byte("secret"), 0o600); err != nil {
					t.Fatalf("write: %v", err)
				}
				if err := os.Chmod(p, 0o660); err != nil {
					t.Fatalf("chmod: %v", err)
				}
				return p
			},
			wantErrSub: "permissions 0660",
		},
		{
			name: "owner-executable 0700 refused",
			setup: func(t *testing.T, dir string) string {
				p := filepath.Join(dir, "exec.json")
				if err := os.WriteFile(p, []byte("secret"), 0o600); err != nil {
					t.Fatalf("write: %v", err)
				}
				if err := os.Chmod(p, 0o700); err != nil {
					t.Fatalf("chmod: %v", err)
				}
				return p
			},
			wantErrSub: "permissions 0700",
		},
		{
			name: "sticky special permission bit refused",
			setup: func(t *testing.T, dir string) string {
				p := filepath.Join(dir, "sticky.json")
				if err := os.WriteFile(p, []byte("secret"), 0o600); err != nil {
					t.Fatalf("write: %v", err)
				}
				if err := os.Chmod(p, 0o600|os.ModeSticky); err != nil {
					t.Skipf("filesystem does not allow setting sticky bit: %v", err)
				}
				fi, err := os.Stat(p)
				if err != nil {
					t.Fatalf("stat: %v", err)
				}
				if fi.Mode()&os.ModeSticky == 0 {
					t.Skip("filesystem cleared sticky bit on regular file")
				}
				return p
			},
			wantErrSub: "special permission bits",
		},
		{
			name: "empty file refused",
			setup: func(t *testing.T, dir string) string {
				p := filepath.Join(dir, "empty.json")
				if err := os.WriteFile(p, nil, 0o600); err != nil {
					t.Fatalf("write: %v", err)
				}
				return p
			},
			wantErrSub: "size is outside",
		},
		{
			name: "oversized file refused",
			setup: func(t *testing.T, dir string) string {
				p := filepath.Join(dir, "oversized.json")
				if err := os.WriteFile(p, bytes.Repeat([]byte("a"), communicationContentMaxKeyring+1), 0o600); err != nil {
					t.Fatalf("write: %v", err)
				}
				return p
			},
			wantErrSub: "size is outside",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.setup(t, t.TempDir())
			raw, err := readCommunicationContentKeyring(path)
			if err == nil {
				t.Fatalf("expected error containing %q, got %d bytes", tc.wantErrSub, len(raw))
			}
			if !errors.Is(err, errCommunicationContentSealer) {
				t.Fatalf("error %v does not wrap errCommunicationContentSealer", err)
			}
			if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
				t.Fatalf("error %v does not wrap %v", err, tc.wantIs)
			}
			if !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErrSub)
			}
		})
	}
}
