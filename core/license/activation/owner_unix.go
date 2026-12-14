// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package activation

import (
	"os"
	"path/filepath"
	"syscall"
)

// Test seams for root lock/file ownership repair; defaults use the real OS.
var (
	ownerAsRoot = func() bool { return os.Geteuid() == 0 }
	ownerChown  = func(f *os.File, uid, gid int) error { return f.Chown(uid, gid) }
	ownerStat   = os.Stat
)

// keepOwner gives tmp, before it replaces dst, the owner and group of dst (when dst already
// exists and belongs to a non-root account), or of dst's directory when dst does not exist yet
// or was left root-owned inside a non-root data directory. A file root replaces in the engine's
// data directory (`olivares activate`, `license install`) then belongs to the engine's account
// from the instant it has its name: there is no moment, and no interrupted command, that leaves
// the engine a file it cannot open. Only root can give a file away; for any other account this
// changes nothing.
func keepOwner(tmp *os.File, dst string) error {
	if !ownerAsRoot() {
		return nil
	}
	dirInfo, dirErr := ownerStat(filepath.Dir(dst))
	if dirErr != nil {
		return dirErr
	}
	dirSt, dirOK := dirInfo.Sys().(*syscall.Stat_t)
	if !dirOK {
		return nil
	}
	uid, gid := int(dirSt.Uid), int(dirSt.Gid)
	if info, err := os.Lstat(dst); err == nil && info.Mode().IsRegular() {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
			uid, gid = int(st.Uid), int(st.Gid)
		}
	}
	return ownerChown(tmp, uid, gid)
}

// keepDirOwner ensures f belongs to the owner and group of dir when running as root. It reports
// whether a chown was performed.
func keepDirOwner(f *os.File, dir string, held os.FileInfo) (bool, error) {
	if !ownerAsRoot() {
		return false, nil
	}
	dirInfo, err := ownerStat(dir)
	if err != nil {
		return false, err
	}
	dirSt, dirOK := dirInfo.Sys().(*syscall.Stat_t)
	if !dirOK {
		return false, nil
	}
	if held != nil {
		if fSt, ok := held.Sys().(*syscall.Stat_t); ok && fSt.Uid == dirSt.Uid && fSt.Gid == dirSt.Gid {
			return false, nil
		}
	}
	if err := ownerChown(f, int(dirSt.Uid), int(dirSt.Gid)); err != nil {
		return false, err
	}
	return true, nil
}

// syncDir makes a rename in dir durable.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}
