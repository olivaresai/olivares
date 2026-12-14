// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The lock file names its holder while the run lasts and is emptied when it finishes, so a note
// still there at the next lock is a run that did not finish. The "pid N" a release before the note
// left after every run names nothing.
func TestTheLockNamesOnlyARunThatDidNotFinish(t *testing.T) {
	target := filepath.Join(t.TempDir(), "olivares")
	lock := target + upgradeLockSuffix
	take := func(t *testing.T) string {
		t.Helper()
		unlock, previous, err := lockUpgradeTargetNoting(target)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(lock); string(b) != fmt.Sprintf("pid %d upgrading\n", os.Getpid()) {
			t.Fatalf("while held the lock file says %q", b)
		}
		unlock()
		if b, _ := os.ReadFile(lock); len(b) != 0 {
			t.Fatalf("after release the lock file says %q", b)
		}
		return previous
	}
	if got := take(t); got != "" {
		t.Fatalf("first run: previous = %q", got)
	}
	if got := take(t); got != "" {
		t.Fatalf("after a finished run: previous = %q", got)
	}
	for content, want := range map[string]string{"pid 77 upgrading\n": "pid 77", "pid 77\n": ""} {
		if err := os.WriteFile(lock, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := take(t); got != want {
			t.Fatalf("lock file %q: previous = %q, want %q", content, got, want)
		}
	}
}
