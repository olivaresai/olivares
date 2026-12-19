// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestDescribeCRLLockTypeCoverage(t *testing.T) {
	cases := []struct {
		name string
		mode fs.FileMode
		want string
	}{
		{name: "symlink", mode: fs.ModeSymlink, want: "symbolic link"},
		{name: "directory", mode: fs.ModeDir, want: "directory"},
		{name: "fifo", mode: fs.ModeNamedPipe, want: "FIFO"},
		{name: "socket", mode: fs.ModeSocket, want: "socket"},
		{name: "device", mode: fs.ModeDevice, want: "device"},
		{name: "irregular_fallback", mode: fs.ModeIrregular, want: "non-regular file (" + fs.ModeIrregular.Type().String() + ")"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := describeCRLLockType(tc.mode); got != tc.want {
				t.Fatalf("describeCRLLockType(%v) = %q, want %q", tc.mode, got, tc.want)
			}
		})
	}
}

func TestFlockNonblockingHelpersCoverage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "flock-test.lock")

	f1, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f1.Close() }()

	f2, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f2.Close() }()

	if err := flockSharedNonblocking(f1); err != nil {
		t.Fatalf("first shared flock failed: %v", err)
	}
	if err := flockSharedNonblocking(f2); err != nil {
		t.Fatalf("second shared flock failed: %v", err)
	}
	if err := flockExclusiveNonblocking(f2); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("exclusive flock while shared held = %v, want EWOULDBLOCK", err)
	}

	_ = f1.Close()
	if err := flockExclusiveNonblocking(f2); err != nil {
		t.Fatalf("exclusive flock after releasing first reader failed: %v", err)
	}
}

func TestAcquireCRLStoreLockCoverage(t *testing.T) {
	ops := defaultCRLPersistOps()

	t.Run("acquire_excludes_second_caller_until_closed", func(t *testing.T) {
		dir := t.TempDir()
		lease, err := acquireCRLStoreLock(dir, ops)
		if err != nil {
			t.Fatalf("first acquireCRLStoreLock() failed: %v", err)
		}
		if lease == nil || lease.f == nil {
			t.Fatal("expected non-nil lease and file handle")
		}
		if lease.path != filepath.Join(dir, crlLockFileName) {
			t.Fatalf("lease.path = %q, want %q", lease.path, filepath.Join(dir, crlLockFileName))
		}

		if second, err := acquireCRLStoreLock(dir, ops); !errors.Is(err, errCRLStoreBusy) || second != nil {
			t.Fatalf("second acquireCRLStoreLock() = (%v, %v), want (nil, errCRLStoreBusy)", second, err)
		}

		if err := lease.f.Close(); err != nil {
			t.Fatal(err)
		}

		reacquired, err := acquireCRLStoreLock(dir, ops)
		if err != nil {
			t.Fatalf("reacquire after close failed: %v", err)
		}
		_ = reacquired.f.Close()
	})

	cases := []struct {
		name       string
		setup      func(t *testing.T, dir string) string
		wantErr    error
		wantSubstr string
	}{
		{
			name: "symlink_lock_path_refused",
			setup: func(t *testing.T, dir string) string {
				target := filepath.Join(dir, "real-target")
				if err := os.WriteFile(target, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(dir, crlLockFileName)); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			wantErr:    errCRLLockUnsafe,
			wantSubstr: "symbolic link",
		},
		{
			name: "directory_lock_path_refused",
			setup: func(t *testing.T, dir string) string {
				if err := os.Mkdir(filepath.Join(dir, crlLockFileName), 0o700); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			wantErr:    errCRLLockUnsafe,
			wantSubstr: "directory",
		},
		{
			name: "missing_parent_directory_unavailable",
			setup: func(t *testing.T, dir string) string {
				return filepath.Join(dir, "does-not-exist")
			},
			wantErr: errCRLLockUnavailable,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := tc.setup(t, t.TempDir())
			lease, err := acquireCRLStoreLock(dataDir, ops)
			if lease != nil {
				_ = lease.f.Close()
				t.Fatalf("expected nil lease, got %v", lease)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantSubstr != "" && !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("err = %q, want substring %q", err.Error(), tc.wantSubstr)
			}
		})
	}
}
