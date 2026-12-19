// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestLockUpgradeTargetLifecycleCoverage(t *testing.T) {
	t.Parallel()

	target := filepath.Join(t.TempDir(), "olivares")
	lockPath := target + upgradeLockSuffix

	unlock, err := lockUpgradeTarget(target)
	if err != nil {
		t.Fatalf("lockUpgradeTarget: %v", err)
	}

	raw, err := os.ReadFile(lockPath)
	if err != nil {
		unlock()
		t.Fatalf("read lock file while held: %v", err)
	}
	wantNote := fmt.Sprintf("pid %d%s", os.Getpid(), lockHolderNote)
	if strings.TrimSpace(string(raw)) != wantNote {
		unlock()
		t.Fatalf("lock file content = %q, want %q", strings.TrimSpace(string(raw)), wantNote)
	}

	// Second concurrent lock must fail with exitcode.Conflict.
	if _, err := lockUpgradeTarget(target); err == nil {
		unlock()
		t.Fatalf("second lockUpgradeTarget succeeded while lock was held")
	} else if gotCode := exitcode.From(err); gotCode != exitcode.Conflict {
		unlock()
		t.Fatalf("second lockUpgradeTarget exit code = %d, want %d (err: %v)", gotCode, exitcode.Conflict, err)
	}

	unlock()

	// Lock file remains on disk (never unlinked) and is truncated on clean release.
	after, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatalf("lock file should remain on disk after release: %v", err)
	}
	if len(after) != 0 {
		t.Fatalf("lock file after release = %q, want empty", string(after))
	}

	// Re-acquiring after clean release succeeds with no previous interrupted holder.
	unlock2, prev, err := lockUpgradeTargetNoting(target)
	if err != nil {
		t.Fatalf("re-acquire lockUpgradeTargetNoting: %v", err)
	}
	defer unlock2()
	if prev != "" {
		t.Fatalf("previous holder after clean release = %q, want empty", prev)
	}
}

func TestLockUpgradeTargetNotingPreviousHolderCoverage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		initial  string
		wantPrev string
	}{
		{
			name:     "interrupted_holder_note",
			initial:  "pid 4242" + lockHolderNote + "\n",
			wantPrev: "pid 4242",
		},
		{
			name:     "legacy_pid_without_upgrading_suffix",
			initial:  "pid 4242\n",
			wantPrev: "",
		},
		{
			name:     "empty_lock_file",
			initial:  "",
			wantPrev: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			target := filepath.Join(t.TempDir(), "olivares")
			if err := os.WriteFile(target+upgradeLockSuffix, []byte(tc.initial), 0o600); err != nil {
				t.Fatalf("seed lock file: %v", err)
			}
			unlock, prev, err := lockUpgradeTargetNoting(target)
			if err != nil {
				t.Fatalf("lockUpgradeTargetNoting: %v", err)
			}
			defer unlock()
			if prev != tc.wantPrev {
				t.Fatalf("previous = %q, want %q", prev, tc.wantPrev)
			}
		})
	}
}

func TestLockUpgradeTargetMissingParentDirCoverage(t *testing.T) {
	t.Parallel()

	target := filepath.Join(t.TempDir(), "does-not-exist", "olivares")
	if _, err := lockUpgradeTarget(target); err == nil {
		t.Fatalf("lockUpgradeTarget on missing parent dir succeeded, want error")
	}
}
