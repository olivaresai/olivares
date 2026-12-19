// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A scratch folder whose lock nobody holds (its command was killed) is removed when the next
// command of the same kind makes its own there. One whose lock is held stays, whatever process
// ids say: a command in another PID namespace (another container on the same volume, or the
// host) holds it. So do one just made, one of another kind and a kept drill's.
func TestMakeScratchRemovesWhatAKilledCommandLeft(t *testing.T) {
	t.Setenv("TMPDIR", "")
	system := t.TempDir()
	scratchHost(t, system, nil)
	left := filepath.Join(system, "olivares-dr-verify-123")
	running := filepath.Join(system, "olivares-dr-verify-456")
	fresh := filepath.Join(system, "olivares-dr-verify-789")
	other := filepath.Join(system, "olivares-dr-backup-321")
	kept := filepath.Join(system, "olivares-dr-verify-kept-654")
	old := time.Now().Add(-2 * scratchSweepAge)
	for _, d := range []string{left, running, fresh, other, kept} {
		if err := os.MkdirAll(filepath.Join(d, "files"), 0o700); err != nil {
			t.Fatal(err)
		}
		if d != fresh {
			if err := os.Chtimes(d, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	// The running command's lock, held through a descriptor of its own (flock locks belong to
	// the open file, so this process's sweep sees it held, as another process's would).
	holder, err := os.Open(running)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	if err := unix.Flock(int(holder.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}

	s, err := MakeScratch("olivares-dr-verify-", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(left); !os.IsNotExist(err) {
		t.Fatalf("the folder a killed verify left is still there (%v)", err)
	}
	for _, d := range []string{running, fresh, other, kept} {
		if _, err := os.Lstat(d); err != nil {
			t.Fatalf("%s was removed: %v", d, err)
		}
	}

	// The new folder is held while its command runs: another command's sweep leaves it.
	if err := os.Chtimes(s.Dir, old, old); err != nil {
		t.Fatal(err)
	}
	other2, err := MakeScratch("olivares-dr-verify-", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer other2.Remove()
	if _, err := os.Lstat(s.Dir); err != nil {
		t.Fatalf("a running command's folder was removed: %v", err)
	}
	// Given back (Keep, or the process's end), it is the next sweep's.
	s.Keep()
	third, err := MakeScratch("olivares-dr-verify-", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer third.Remove()
	if _, err := os.Lstat(s.Dir); !os.IsNotExist(err) {
		t.Fatalf("a folder nobody holds is still there (%v)", err)
	}
}

// A sweep removes only folders of this process's effective user: root running a DR command
// leaves, in /var/tmp or TMPDIR, an old unlocked folder of the same name that another account
// made. The owner is read through the check's seam when the test does not run as root.
func TestMakeScratchLeavesAnotherAccountsFolder(t *testing.T) {
	t.Setenv("TMPDIR", "")
	system := t.TempDir()
	scratchHost(t, system, nil)
	theirs := filepath.Join(system, "olivares-dr-restore-123")
	if err := os.MkdirAll(filepath.Join(theirs, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * scratchSweepAge)
	if err := os.Chtimes(theirs, old, old); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(theirs, 4242, 4242); err != nil {
			t.Fatal(err)
		}
	} else {
		prev := scratchEUID
		scratchEUID = func() int { return os.Geteuid() + 1 }
		t.Cleanup(func() { scratchEUID = prev })
	}
	s, err := MakeScratch("olivares-dr-restore-", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Remove()
	if _, err := os.Lstat(filepath.Join(theirs, "files")); err != nil {
		t.Fatalf("another account's folder was removed: %v", err)
	}
}
