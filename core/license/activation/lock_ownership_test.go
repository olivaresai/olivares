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
	"time"
)

// TestLockFilesKeepMode0644UnderRestrictiveUmask verifies B1/N8: both lock files are created with
// explicit mode 0644 regardless of a restrictive process umask (0027 as in olivares.service, or
// 0077 on hardened hosts), so the engine account and root can always open them.
func TestLockFilesKeepMode0644UnderRestrictiveUmask(t *testing.T) {
	for _, mask := range []int{0o027, 0o077} {
		t.Run("umask_"+string([]byte{'0', byte('0' + (mask>>6)&7), byte('0' + (mask>>3)&7), byte('0' + mask&7)}), func(t *testing.T) {
			dir := t.TempDir()
			old := syscall.Umask(mask)
			t.Cleanup(func() { syscall.Umask(old) })

			release, err := Serialize(context.Background(), dir, nil)
			if err != nil {
				t.Fatalf("Serialize: %v", err)
			}
			release()
			if err := Update(dir, func(*Tx) error { return nil }); err != nil {
				t.Fatalf("Update: %v", err)
			}
			syscall.Umask(old)

			for _, name := range []string{RequestLockFile, ActivationLockFile} {
				info, err := os.Stat(filepath.Join(dir, name))
				if err != nil {
					t.Fatalf("stat %s: %v", name, err)
				}
				if got := info.Mode().Perm(); got != 0o644 {
					t.Errorf("%s mode = %04o under umask %04o, want 0644", name, got, mask)
				}
			}
		})
	}
}

type fakeDirInfo struct {
	fs.FileInfo
	uid, gid uint32
}

func (f fakeDirInfo) Sys() any {
	return &syscall.Stat_t{Uid: f.uid, Gid: f.gid}
}

// TestRootRepairsPreExistingRootOwnedLockFiles verifies B1: when a root command opens or creates
// a lock file in a data directory owned by the engine's account (997:996), it gives the lock file
// the data directory's owner and mode 0644 even when a pre-existing lock file was left restrictive
// and owned by root.
func TestRootRepairsPreExistingRootOwnedLockFiles(t *testing.T) {
	dir := t.TempDir()
	// Pre-create both lock files with restrictive mode 0600 (as an interrupted root run under
	// umask 0077 would leave).
	for _, name := range []string{RequestLockFile, ActivationLockFile} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	origAsRoot, origChown, origStat := ownerAsRoot, ownerChown, ownerStat
	t.Cleanup(func() {
		ownerAsRoot, ownerChown, ownerStat = origAsRoot, origChown, origStat
	})
	ownerAsRoot = func() bool { return true }
	ownerStat = func(p string) (fs.FileInfo, error) {
		fi, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if p == dir {
			return fakeDirInfo{FileInfo: fi, uid: 997, gid: 996}, nil
		}
		return fi, nil
	}
	chowned := map[string][2]int{}
	ownerChown = func(f *os.File, uid, gid int) error {
		chowned[filepath.Base(f.Name())] = [2]int{uid, gid}
		return nil
	}

	release, err := Serialize(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("Serialize as root: %v", err)
	}
	release()
	if err := Update(dir, func(*Tx) error { return nil }); err != nil {
		t.Fatalf("Update as root: %v", err)
	}

	for _, name := range []string{RequestLockFile, ActivationLockFile} {
		if got := chowned[name]; got != [2]int{997, 996} {
			t.Errorf("%s chowned to %v, want [997 996]", name, got)
		}
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Errorf("%s mode = %04o after root repair, want 0644", name, info.Mode().Perm())
		}
	}
	_ = time.Second
}

// TestOpenLockFileRefusesHardlinkAndNonEmptyFile verifies B2: openLockFile refuses a hard-linked
// file (nlink != 1) or a non-empty file (such as a renamed root-owned install-manifest.json)
// BEFORE calling chown or chmod on the open descriptor.
func TestOpenLockFileRefusesHardlinkAndNonEmptyFile(t *testing.T) {
	origAsRoot, origChown, origStat := ownerAsRoot, ownerChown, ownerStat
	t.Cleanup(func() {
		ownerAsRoot, ownerChown, ownerStat = origAsRoot, origChown, origStat
	})
	ownerAsRoot = func() bool { return true }
	chowned := false
	ownerChown = func(*os.File, int, int) error {
		chowned = true
		return nil
	}

	t.Run("hardlink_refused", func(t *testing.T) {
		chowned = false
		dir := t.TempDir()
		ownerStat = func(p string) (fs.FileInfo, error) {
			fi, err := os.Stat(p)
			if err != nil {
				return nil, err
			}
			if p == dir {
				return fakeDirInfo{FileInfo: fi, uid: 997, gid: 996}, nil
			}
			return fi, nil
		}
		target := filepath.Join(t.TempDir(), "root-secret")
		if err := os.WriteFile(target, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		lockPath := filepath.Join(dir, RequestLockFile)
		if err := os.Link(target, lockPath); err != nil {
			t.Fatal(err)
		}
		if rel, err := Serialize(context.Background(), dir, nil); err == nil {
			rel()
			t.Fatal("Serialize succeeded on hard-linked lock file; want refusal")
		} else if !strings.Contains(err.Error(), "links") {
			t.Errorf("unexpected error %v, want link-count refusal", err)
		}
		if chowned {
			t.Fatal("ownerChown was called on a hard-linked lock file")
		}
		info, err := os.Lstat(target)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("hardlink target mode changed to %04o, want 0600", info.Mode().Perm())
		}
	})

	t.Run("non_empty_file_refused", func(t *testing.T) {
		chowned = false
		dir := t.TempDir()
		ownerStat = func(p string) (fs.FileInfo, error) {
			fi, err := os.Stat(p)
			if err != nil {
				return nil, err
			}
			if p == dir {
				return fakeDirInfo{FileInfo: fi, uid: 997, gid: 996}, nil
			}
			return fi, nil
		}
		lockPath := filepath.Join(dir, RequestLockFile)
		if err := os.WriteFile(lockPath, []byte(`{"schema":"olivares.ai/local-install/v2"}`+"\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		if rel, err := Serialize(context.Background(), dir, nil); err == nil {
			rel()
			t.Fatal("Serialize succeeded on non-empty lock file; want refusal")
		} else if !strings.Contains(err.Error(), "not empty") {
			t.Errorf("unexpected error %v, want non-empty refusal", err)
		}
		if chowned {
			t.Fatal("ownerChown was called on a non-empty lock file")
		}
		info, err := os.Lstat(lockPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o640 {
			t.Fatalf("non-empty file mode changed to %04o, want 0640", info.Mode().Perm())
		}
	})
}

// TestLockFailureDiagnosticIsNotNested verifies N2: an EACCES on openLockFile renders
// LockFailureDiagnostic exactly once in both RefreshOnce's error and state.LastErrorDetail while
// preserving errors.Is(err, fs.ErrPermission).
func TestLockFailureDiagnosticIsNotNested(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can open 0000 files")
	}
	dir := t.TempDir()
	if err := Update(dir, func(tx *Tx) error {
		return tx.WriteState(&RefreshState{
			Schema:       RefreshStateSchema,
			InstanceID:   "inst_n2",
			RefreshToken: "ort_n2",
			RefreshAfter: time.Now().UTC().Add(-time.Hour),
			Edition:      "business",
			State:        StateActive,
		})
	}); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(dir, RequestLockFile)
	if err := os.WriteFile(lockPath, nil, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockPath, 0o644) })

	r := &Refresher{DataDir: dir}
	_, err := r.RefreshOnce(context.Background(), true, 0)
	if err == nil {
		t.Fatal("expected EACCES error, got nil")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("err %v does not wrap fs.ErrPermission", err)
	}
	if n := strings.Count(err.Error(), "Repair with:"); n != 1 {
		t.Fatalf("RefreshOnce error contains %d occurrences of 'Repair with:', want 1:\n%s", n, err.Error())
	}
	st, ok, rerr := ReadRefreshState(dir)
	if rerr != nil || !ok {
		t.Fatalf("ReadRefreshState: ok=%v err=%v", ok, rerr)
	}
	if n := strings.Count(st.LastErrorDetail, "Repair with:"); n != 1 {
		t.Fatalf("LastErrorDetail contains %d occurrences of 'Repair with:', want 1:\n%s", n, st.LastErrorDetail)
	}
}
