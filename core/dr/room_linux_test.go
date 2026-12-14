// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"testing"

	"golang.org/x/sys/unix"
)

// The room of a filesystem is what the restore can write there. Run as root, a restore may use the
// blocks the filesystem reserves for root (5% of an ext4 filesystem by default): a root restore that
// fit on 1.0.1 only within them must not be refused. Run as another account, it may not.
func TestARestoreCountsTheRoomOfTheAccountItRunsAs(t *testing.T) {
	prevRoot, prevStatfs := roomAsRoot, roomStatfs
	t.Cleanup(func() { roomAsRoot, roomStatfs = prevRoot, prevStatfs })
	roomStatfs = func(_ string, st *unix.Statfs_t) error {
		*st = unix.Statfs_t{Bsize: 4096, Frsize: 4096, Blocks: 1000, Bfree: 100, Bavail: 50, Files: 100, Ffree: 10}
		return nil
	}
	dir := t.TempDir()
	for _, c := range []struct {
		root bool
		want uint64
	}{{true, 100 * 4096}, {false, 50 * 4096}} {
		roomAsRoot = func() bool { return c.root }
		fs, _, ok := probeRoom(dir)
		if !ok || fs.Avail != c.want {
			t.Fatalf("as root %v: room %d (ok %v), want %d", c.root, fs.Avail, ok, c.want)
		}
	}
	// A restore that needs 80 blocks fits as root and not as another account.
	needs := []RoomNeed{{What: "folder docs", Path: dir, Files: []TreeFile{{Path: "big.bin", SizeBytes: 79 * 4096}}, Dirs: 1}}
	roomAsRoot = func() bool { return true }
	if err := CheckRestoreRoom(needs); err != nil {
		t.Fatalf("as root, within the reserved blocks: %v", err)
	}
	roomAsRoot = func() bool { return false }
	if err := CheckRestoreRoom(needs); err == nil {
		t.Fatal("as another account, the reserved blocks were counted")
	}
}
