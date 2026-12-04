// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package toolinstall

import (
	"fmt"
	"os"
	"syscall"
	"time"
)

// fileIdentity is what a write, a replacement or a mode change alters: device,
// inode, mode, size, mtime and ctime (nanoseconds). On a filesystem whose change times
// the local kernel stamps (localChangeTimes), a write(2) moves the ctime and user space
// cannot set it; VerifiedCache lists the exceptions. changed is that ctime, from the
// same stat: the moment the file last changed, as the kernel's coarse clock saw it; dev
// is the device the file is on.
func fileIdentity(fi os.FileInfo) (id string, dev uint64, changed time.Time, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", 0, time.Time{}, false
	}
	return fmt.Sprintf("%d:%d:%o:%d:%d.%09d:%d.%09d", st.Dev, st.Ino, st.Mode, st.Size,
		st.Mtim.Sec, st.Mtim.Nsec, st.Ctim.Sec, st.Ctim.Nsec), uint64(st.Dev), time.Unix(st.Ctim.Unix()), true
}

// localChangeTimeFS are the filesystems, by statfs magic, whose change times the local
// kernel stamps from its own clock, and that user space cannot set. Any other (FUSE, 9p
// and virtiofs, NFS, SMB, vfat, where utimensat sets the ctime too) never has a verdict
// kept: a later write there may leave the identity as it was.
var localChangeTimeFS = map[uint32]string{
	0xEF53:     "ext2/ext3/ext4",
	0x58465342: "xfs",
	0x9123683E: "btrfs",
	0x01021994: "tmpfs",
	0x794C7630: "overlayfs",
	0xF2F52010: "f2fs",
	0xCA451A4E: "bcachefs",
	0x2FC12FC1: "zfs",
}

// localChangeTimes reports whether the release directory rel under root is on a filesystem
// of localChangeTimeFS. A directory that cannot be opened or stat'ed is not.
func localChangeTimes(root *os.Root, rel string) bool {
	f, err := root.Open(rel)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var st syscall.Statfs_t
	if err := syscall.Fstatfs(int(f.Fd()), &st); err != nil {
		return false
	}
	_, ok := localChangeTimeFS[uint32(st.Type)]
	return ok
}
