// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package activation

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestAccountCanReadTableP14(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name             string
		perm             fs.FileMode
		fileUID, fileGID uint32
		acctUID, acctGID uint32
		want             bool
	}{
		{name: "root always reads even mode 0000", perm: 0o000, fileUID: 1000, fileGID: 1000, acctUID: 0, acctGID: 0, want: true},
		{name: "owner readable", perm: 0o400, fileUID: 500, fileGID: 500, acctUID: 500, acctGID: 999, want: true},
		{name: "owner denied even when other readable", perm: 0o044, fileUID: 500, fileGID: 500, acctUID: 500, acctGID: 500, want: false},
		{name: "group readable", perm: 0o040, fileUID: 500, fileGID: 600, acctUID: 700, acctGID: 600, want: true},
		{name: "group denied even when other readable", perm: 0o004, fileUID: 500, fileGID: 600, acctUID: 700, acctGID: 600, want: false},
		{name: "other readable", perm: 0o004, fileUID: 500, fileGID: 600, acctUID: 700, acctGID: 800, want: true},
		{name: "other denied", perm: 0o640, fileUID: 500, fileGID: 600, acctUID: 700, acctGID: 800, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := accountCanRead(tc.perm, tc.fileUID, tc.fileGID, tc.acctUID, tc.acctGID)
			if got != tc.want {
				t.Fatalf("accountCanRead(%04o, %d:%d, %d:%d) = %v, want %v",
					tc.perm, tc.fileUID, tc.fileGID, tc.acctUID, tc.acctGID, got, tc.want)
			}
		})
	}
}

func TestDescribeUIDGIDAndFormatAccountSpecP14(t *testing.T) {
	t.Parallel()

	rootDesc := describeUIDGID(0, 0)
	if !strings.Contains(rootDesc, "uid 0, gid 0") {
		t.Fatalf("describeUIDGID(0, 0) = %q, want uid 0, gid 0", rootDesc)
	}

	unknownDesc := describeUIDGID(4294967290, 4294967290)
	if !strings.Contains(unknownDesc, "uid 4294967290, gid 4294967290") {
		t.Fatalf("describeUIDGID(unknown) = %q, want numeric uid/gid", unknownDesc)
	}

	missingSpec := formatAccountSpec(filepath.Join(t.TempDir(), "does-not-exist"))
	if missingSpec != "olivares:olivares" {
		t.Fatalf("formatAccountSpec(missing) = %q, want %q", missingSpec, "olivares:olivares")
	}

	dirSpec := formatAccountSpec(t.TempDir())
	if !strings.Contains(dirSpec, ":") {
		t.Fatalf("formatAccountSpec(existing) = %q, want user:group", dirSpec)
	}
}

func TestLockFailureDiagnosticAndCheckLockFilesP14(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	// Empty dataDir and missing directory return no diagnostic.
	if got := CheckLockFiles(""); got != "" {
		t.Fatalf("CheckLockFiles(\"\") = %q, want empty", got)
	}
	if got := CheckLockFiles(filepath.Join(dir, "missing")); got != "" {
		t.Fatalf("CheckLockFiles(missing) = %q, want empty", got)
	}
	// Clean directory with no lock files returns no diagnostic.
	if got := CheckLockFiles(dir); got != "" {
		t.Fatalf("CheckLockFiles(clean) = %q, want empty", got)
	}

	// Diagnostic for missing path includes repair command.
	missingPath := filepath.Join(dir, ActivationLockFile)
	diagMissing := LockFailureDiagnostic(dir, missingPath, fs.ErrPermission)
	if !strings.Contains(diagMissing, missingPath) || !strings.Contains(diagMissing, "sudo chown") {
		t.Fatalf("LockFailureDiagnostic(missing) = %q, want path and repair command", diagMissing)
	}

	// Diagnostic for non-regular file (directory) recommends removal.
	subDir := filepath.Join(dir, ActivationLockFile)
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	diagDir := LockFailureDiagnostic(dir, subDir, errors.New("not a regular file"))
	if !strings.Contains(diagDir, "not a regular file") || !strings.Contains(diagDir, "sudo rm -rf") {
		t.Fatalf("LockFailureDiagnostic(dir) = %q, want non-regular diagnostic", diagDir)
	}
	if got := CheckLockFiles(dir); !strings.Contains(got, "not a regular file") {
		t.Fatalf("CheckLockFiles(non-regular) = %q, want non-regular diagnostic", got)
	}
	if err := os.Remove(subDir); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// Regular lock file with 0644 passes CheckLockFiles.
	regPath := filepath.Join(dir, RequestLockFile)
	if err := os.WriteFile(regPath, nil, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if got := CheckLockFiles(dir); got != "" {
		t.Fatalf("CheckLockFiles(0644 regular) = %q, want empty", got)
	}
	diagReg := LockFailureDiagnostic(dir, regPath, fs.ErrPermission)
	if !strings.Contains(diagReg, "mode 0644") || !strings.Contains(diagReg, "sudo chmod 0644") {
		t.Fatalf("LockFailureDiagnostic(regular) = %q, want mode and chmod hint", diagReg)
	}
}

func TestOpenLockFileGuardsAndLockActivationP14(t *testing.T) {
	t.Parallel()

	t.Run("missing lock file without create returns nil", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		f, err := openLockFile(filepath.Join(dir, ActivationLockFile), false)
		if err != nil || f != nil {
			t.Fatalf("openLockFile(missing, create=false) = (%v, %v), want (nil, nil)", f, err)
		}
		unlock, err := lockActivation(dir, false, false)
		if err != nil {
			t.Fatalf("lockActivation(missing, create=false) error: %v", err)
		}
		unlock()
	})

	t.Run("refuses directory symlink non-empty file and hardlink", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()

		// Directory refused.
		dirPath := filepath.Join(dir, "as-dir.lock")
		if err := os.Mkdir(dirPath, 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		if _, err := openLockFile(dirPath, true); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("openLockFile(dir) = %v, want not a regular file error", err)
		}

		// Symlink refused.
		linkPath := filepath.Join(dir, "as-link.lock")
		if err := os.Symlink(filepath.Join(dir, "target"), linkPath); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		if _, err := openLockFile(linkPath, true); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("openLockFile(symlink) = %v, want not a regular file error", err)
		}

		// Non-empty file refused.
		nonEmpty := filepath.Join(dir, "non-empty.lock")
		if err := os.WriteFile(nonEmpty, []byte("x"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if _, err := openLockFile(nonEmpty, true); err == nil || !strings.Contains(err.Error(), "not empty") {
			t.Fatalf("openLockFile(non-empty) = %v, want not empty error", err)
		}

		// Hardlink (nlink > 1) refused.
		orig := filepath.Join(dir, "orig.lock")
		hard := filepath.Join(dir, "hard.lock")
		if err := os.WriteFile(orig, nil, 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if err := os.Link(orig, hard); err != nil {
			t.Fatalf("Link: %v", err)
		}
		if _, err := openLockFile(hard, true); err == nil || !strings.Contains(err.Error(), "links") {
			t.Fatalf("openLockFile(hardlink) = %v, want links error", err)
		}
	})

	t.Run("create lock file and contend with waitFlock", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()

		unlock, err := lockActivation(dir, true, true)
		if err != nil {
			t.Fatalf("lockActivation(exclusive, create) error: %v", err)
		}
		defer unlock()

		lockPath := filepath.Join(dir, ActivationLockFile)
		info, err := os.Stat(lockPath)
		if err != nil {
			t.Fatalf("Stat(%s): %v", lockPath, err)
		}
		if info.Mode().Perm() != 0o644 || info.Size() != 0 {
			t.Fatalf("lock file mode=%04o size=%d, want 0644 and 0", info.Mode().Perm(), info.Size())
		}

		// Second descriptor cannot acquire exclusive lock while first holds it.
		f2, err := openLockFile(lockPath, false)
		if err != nil {
			t.Fatalf("openLockFile second handle: %v", err)
		}
		defer func() { _ = f2.Close() }()

		ctx, cancel := context.WithCancel(context.Background())
		waited := 0
		err = waitFlock(ctx, f2, syscall.LOCK_EX, func() {
			waited++
			cancel()
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waitFlock() error = %v, want context.Canceled", err)
		}
		if waited != 1 {
			t.Fatalf("waiting callback called %d times, want 1", waited)
		}
	})
}
