// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix && !linux

package dr

import (
	"io/fs"
	"os"
	"runtime"
	"time"

	"golang.org/x/sys/unix"
)

// treeDirSearch opens a directory to reach what is in it: on macOS that asks only for the right to search
// it (O_SEARCH), elsewhere for the right to read it.
var treeDirSearch = func() int {
	if runtime.GOOS == "darwin" {
		return 0x40100000
	}
	return unix.O_RDONLY
}()

func chownHandle(f *os.File, uid, gid int) error { return f.Chown(uid, gid) }

// chownLink gives the link name of d, which the restore just made, its owner.
func (d heldDir) chownLink(name string, uid, gid int) error {
	return d.call("chown", name, func(dir int) error {
		return unix.Fchownat(dir, name, uid, gid, unix.AT_SYMLINK_NOFOLLOW)
	})
}

// chmodDir gives the folder name of d a mode, by its name: this account may not open one that is closed to it.
func (d heldDir) chmodDir(name string, mode fs.FileMode) error {
	sys := uint32(mode.Perm())
	for bit, special := range specialModeBits {
		if mode&bit != 0 {
			sys |= special
		}
	}
	return d.call("chmod", name, func(dir int) error {
		return unix.Fchmodat(dir, name, sys, unix.AT_SYMLINK_NOFOLLOW)
	})
}

func treeFchmod(f *os.File, mode fs.FileMode) error { return f.Chmod(mode) }

func treeFtimes(f *os.File, t time.Time) error {
	tv := unix.NsecToTimeval(t.UnixNano())
	return unix.Futimes(int(f.Fd()), []unix.Timeval{tv, tv})
}
