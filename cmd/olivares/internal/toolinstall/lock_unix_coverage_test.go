// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package toolinstall

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLockFileCoverage(t *testing.T) {
	t.Run("acquire writes pid and release unlocks for next caller", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "install.lock")
		f1, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("open lock file: %v", err)
		}
		release1, err := lockFile(f1, "tool-dest")
		if err != nil {
			_ = f1.Close()
			t.Fatalf("lockFile(first) unexpected error: %v", err)
		}
		if release1 == nil {
			_ = f1.Close()
			t.Fatal("lockFile(first) returned nil release function")
		}

		data, err := os.ReadFile(path)
		if err != nil {
			release1()
			t.Fatalf("read lock file: %v", err)
		}
		wantPID := fmt.Sprintf("pid %d\n", os.Getpid())
		if string(data) != wantPID {
			release1()
			t.Fatalf("lock file contents = %q, want %q", string(data), wantPID)
		}

		// A second independent open descriptor on the same path must observe contention.
		f2, err := os.OpenFile(path, os.O_RDWR, 0o600)
		if err != nil {
			release1()
			t.Fatalf("open second descriptor: %v", err)
		}
		release2, err := lockFile(f2, "tool-dest")
		_ = f2.Close()
		if release2 != nil {
			release2()
		}
		if err == nil {
			release1()
			t.Fatal("lockFile(contended) = nil, want KindLocked refusal")
		}
		if got := KindOf(err); got != KindLocked {
			release1()
			t.Fatalf("KindOf(contended) = %q, want %q (err=%v)", got, KindLocked, err)
		}
		if !strings.Contains(err.Error(), "tool-dest") {
			release1()
			t.Fatalf("contended error = %q, want label %q", err.Error(), "tool-dest")
		}

		// Releasing the first lock allows a subsequent acquisition.
		release1()
		f3, err := os.OpenFile(path, os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("open third descriptor: %v", err)
		}
		release3, err := lockFile(f3, "tool-dest")
		if err != nil {
			_ = f3.Close()
			t.Fatalf("lockFile(after release) unexpected error: %v", err)
		}
		release3()
	})

	t.Run("closed file descriptor returns wrapped flock error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "closed.lock")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("open lock file: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close lock file: %v", err)
		}
		release, err := lockFile(f, "closed-dest")
		if release != nil {
			release()
		}
		if err == nil {
			t.Fatal("lockFile(closed) = nil, want error")
		}
		if got := KindOf(err); got != "" {
			t.Fatalf("KindOf(closed) = %q, want empty (plain wrapped error)", got)
		}
		if !strings.Contains(err.Error(), "lock closed-dest:") {
			t.Fatalf("lockFile(closed) error = %q, want prefix %q", err.Error(), "lock closed-dest:")
		}
	})
}
