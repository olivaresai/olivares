// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAcquireConnectLeaseExclusiveAndContentionCoverage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	// Read-only lease when .lock does not exist returns nil, nil without creating it.
	ro, err := acquireConnectLeaseReadOnly(dir)
	if err != nil || ro != nil {
		t.Fatalf("acquireConnectLeaseReadOnly(missing) = (%v, %v), want (nil, nil)", ro, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, connectLockFileName)); !os.IsNotExist(err) {
		t.Fatalf("acquireConnectLeaseReadOnly created %s unexpectedly", connectLockFileName)
	}

	// Acquire exclusive lease.
	excl, err := acquireConnectLease(dir)
	if err != nil {
		t.Fatalf("acquireConnectLease: %v", err)
	}
	defer func() { _ = excl.Close() }()

	// Second exclusive lease must fail with errConnectBusy.
	if _, err := acquireConnectLease(dir); !errors.Is(err, errConnectBusy) {
		t.Fatalf("second acquireConnectLease err = %v, want errors.Is(_, errConnectBusy)", err)
	}

	// Read-only lease while exclusive is held must also fail with errConnectBusy.
	if _, err := acquireConnectLeaseReadOnly(dir); !errors.Is(err, errConnectBusy) {
		t.Fatalf("acquireConnectLeaseReadOnly while exclusive held err = %v, want errors.Is(_, errConnectBusy)", err)
	}
}

func TestAcquireConnectLeaseReadOnlySharedCoverage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	lockPath := filepath.Join(dir, connectLockFileName)
	if err := os.WriteFile(lockPath, nil, 0o600); err != nil {
		t.Fatalf("seed lock file: %v", err)
	}

	r1, err := acquireConnectLeaseReadOnly(dir)
	if err != nil || r1 == nil {
		t.Fatalf("first acquireConnectLeaseReadOnly = (%v, %v), want non-nil file and nil err", r1, err)
	}
	defer func() { _ = r1.Close() }()

	// Concurrent shared reader must succeed.
	r2, err := acquireConnectLeaseReadOnly(dir)
	if err != nil || r2 == nil {
		t.Fatalf("second acquireConnectLeaseReadOnly = (%v, %v), want non-nil file and nil err", r2, err)
	}
	defer func() { _ = r2.Close() }()

	// Exclusive writer while shared readers hold the lease must fail with errConnectBusy.
	if _, err := acquireConnectLease(dir); !errors.Is(err, errConnectBusy) {
		t.Fatalf("acquireConnectLease while shared held err = %v, want errors.Is(_, errConnectBusy)", err)
	}
}

func TestAcquireConnectLeaseUnsafeTargetsCoverage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		setup func(t *testing.T, dir, lockPath string)
	}{
		{
			name: "symlink_lock_file",
			setup: func(t *testing.T, dir, lockPath string) {
				t.Helper()
				realTarget := filepath.Join(dir, "other")
				if err := os.WriteFile(realTarget, nil, 0o600); err != nil {
					t.Fatalf("write target: %v", err)
				}
				if err := os.Symlink(realTarget, lockPath); err != nil {
					t.Fatalf("symlink: %v", err)
				}
			},
		},
		{
			name: "directory_at_lock_path",
			setup: func(t *testing.T, _ string, lockPath string) {
				t.Helper()
				if err := os.Mkdir(lockPath, 0o700); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			lockPath := filepath.Join(dir, connectLockFileName)
			tc.setup(t, dir, lockPath)

			if _, err := acquireConnectLease(dir); !errors.Is(err, errConnectStateUnsafe) {
				t.Fatalf("acquireConnectLease(%s) err = %v, want errors.Is(_, errConnectStateUnsafe)", tc.name, err)
			}
			if _, err := acquireConnectLeaseReadOnly(dir); !errors.Is(err, errConnectStateUnsafe) {
				t.Fatalf("acquireConnectLeaseReadOnly(%s) err = %v, want errors.Is(_, errConnectStateUnsafe)", tc.name, err)
			}
		})
	}
}
