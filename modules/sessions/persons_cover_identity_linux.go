// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import "golang.org/x/sys/unix"

// rootIdentity is the directory a root's path led to when it was looked at: its device, its
// inode and, where the filesystem records it, its birth. An inode number can be given again to a
// directory made after another was removed; its birth is new. The zero value is no directory.
type rootIdentity struct {
	dev, ino     uint64
	birthSec     int64
	birthNsec    uint32
	isDir, valid bool
}

// rootCtime is the metadata-change timestamp (ctime) of a root's directory, tracked separately
// from rootIdentity so a label or permission fix (restorecon -R, chmod, xattr) invalidates a
// cached mount-helper refusal without bumping the registry clock or triggering spurious 409s.
type rootCtime struct {
	sec   int64
	nsec  uint32
	valid bool
}

// exists reports a directory.
func (i rootIdentity) exists() bool { return i.valid && i.isDir }

// identityAndCtimeOf returns both the directory identity and its metadata-change time (ctime).
func identityAndCtimeOf(path string) (rootIdentity, rootCtime) {
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_STATX_SYNC_AS_STAT, unix.STATX_TYPE|unix.STATX_INO|unix.STATX_BTIME|unix.STATX_CTIME, &st); err != nil {
		return rootIdentity{}, rootCtime{}
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return rootIdentity{}, rootCtime{}
	}
	id := rootIdentity{dev: unix.Mkdev(st.Dev_major, st.Dev_minor), ino: st.Ino, isDir: true, valid: true}
	if st.Mask&unix.STATX_BTIME != 0 {
		id.birthSec, id.birthNsec = st.Btime.Sec, st.Btime.Nsec
	}
	var ct rootCtime
	if st.Mask&unix.STATX_CTIME != 0 {
		ct = rootCtime{sec: st.Ctime.Sec, nsec: st.Ctime.Nsec, valid: true}
	}
	return id, ct
}
