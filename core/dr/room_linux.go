// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// The seams a test replaces: whether this process writes as root, and statfs(2).
var (
	roomAsRoot = func() bool { return os.Geteuid() == 0 }
	roomStatfs = unix.Statfs
)

// probeRoom reads the filesystem of the nearest folder that exists at or above p, and how many
// folders below it the restore makes to reach p. ok is false when it cannot be read. The room is what
// this process can write there: run as root, the free blocks the filesystem reserves for root count
// (f_bfree); run as another account, only those it may use (f_bavail).
func probeRoom(p string) (RoomFilesystem, int, bool) {
	at, missing, ok := nearestExisting(p)
	if !ok {
		return RoomFilesystem{}, 0, false
	}
	var st unix.Stat_t
	var sfs unix.Statfs_t
	if unix.Stat(at, &st) != nil || roomStatfs(at, &sfs) != nil {
		return RoomFilesystem{}, 0, false
	}
	blk := sfs.Frsize
	if blk <= 0 {
		blk = sfs.Bsize
	}
	free := sfs.Bavail
	if roomAsRoot() {
		free = sfs.Bfree
	}
	out := RoomFilesystem{
		ID:          uint64(st.Dev), //nolint:unconvert // Dev is uint32 on some architectures.
		BlockSize:   blk,
		Avail:       free * uint64(blk),
		FreeEntries: sfs.Ffree,
		HasEntries:  sfs.Files > 0,
	}
	out.MountPoint = mountPointOf(at, out.ID)
	return out, missing, true
}

// nearestExisting is p, or the nearest folder above it that exists, and how many path elements
// below it do not exist. ok is false when a path cannot be read for another reason.
func nearestExisting(p string) (string, int, bool) {
	at, missing := filepath.Clean(p), 0
	for {
		_, err := os.Lstat(at)
		if err == nil {
			return at, missing, true
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", 0, false
		}
		up := filepath.Dir(at)
		if up == at {
			return "", 0, false
		}
		at, missing = up, missing+1
	}
}

// heldBy is the room the regular file at p holds on the filesystem id.
func heldBy(p string, id uint64) (uint64, bool) {
	var st unix.Stat_t
	if unix.Lstat(p, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || uint64(st.Dev) != id { //nolint:unconvert // Dev is uint32 on some architectures.
		return 0, false
	}
	return uint64(st.Blocks) * 512, true
}

// mountPointOf names the mount that holds at (a folder that exists): the longest mount point above
// it of the same device, else the longest mount point above it, else at itself.
func mountPointOf(at string, dev uint64) string {
	resolved, err := filepath.EvalSymlinks(at)
	if err != nil {
		resolved = at
	}
	mounts, err := readMountTable()
	if err != nil {
		return resolved
	}
	best, bestDev := "", ""
	want := majorMinor(dev)
	for _, m := range mounts {
		if !pathWithin(resolved, m.Point) {
			continue
		}
		if m.Dev == want && len(m.Point) > len(bestDev) {
			bestDev = m.Point
		}
		if len(m.Point) > len(best) {
			best = m.Point
		}
	}
	switch {
	case bestDev != "":
		return bestDev
	case best != "":
		return best
	}
	return resolved
}
