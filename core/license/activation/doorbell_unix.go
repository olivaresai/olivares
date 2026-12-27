// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package activation

import (
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// doorbellModeChangePause is how long RingInPlace waits after changing a doorbell's mode before
// writing once more without fchmod. On systemd 255 (Ubuntu 24.04), fchmod emits IN_ATTRIB on the
// parent directory, which causes a PathChanged= unit with an absent sibling spec to re-arm watches
// and drop the first IN_CLOSE_WRITE; pausing lets systemd finish re-arming before the clean ring.
var doorbellModeChangePause = 100 * time.Millisecond

// RingInPlace rewrites the doorbell at path in place and reports whether it did. A doorbell is a
// file a root path unit watches with PathChanged=. A unit that watches two files of one directory, as
// olivares-edition-switch.path did from 1.0.2 to 1.0.5, can lose the event of a rename over one while the
// other is absent: the directory's own event re-arms every watch of the unit before the file's event is
// read (measured on Debian 13 and Fedora 45: `olivares activate` started the switch once in 5,
// a write in place every time). Closing a file opened for writing always raises IN_CLOSE_WRITE on
// the watched inode, so an existing doorbell is rewritten in place.
//
// Only a regular file with one link that belongs to the directory's owner is written: the final
// name is opened without following a symlink and without blocking on a FIFO, and the checks run
// on the opened descriptor, before anything is truncated. Anything else (no file yet, a symlink,
// a hard link, another owner, an error) returns false and the caller replaces the file
// atomically, which never writes through the old name.
func RingInPlace(path string, data []byte, mode os.FileMode) bool {
	ok, changedMode := ringInPlaceOnce(path, data, mode)
	if !ok {
		return false
	}
	if changedMode {
		if doorbellModeChangePause > 0 {
			time.Sleep(doorbellModeChangePause)
		}
		ok, _ = ringInPlaceOnce(path, data, mode)
	}
	return ok
}

func ringInPlaceOnce(path string, data []byte, mode os.FileMode) (ok, changedMode bool) {
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return false, false
	}
	dirSt, ok := dir.Sys().(*syscall.Stat_t)
	if !ok {
		return false, false
	}
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false, false
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return false, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != dirSt.Uid {
		_ = f.Close()
		return false, false
	}
	// Do not call fchmod when the mode already matches: on Linux fchmod unconditionally
	// emits IN_ATTRIB on the parent directory as well as the file, and when a sibling
	// PathChanged= spec in the same directory is absent (as in the units of 1.0.2 to 1.0.5), systemd 255
	// watches the parent directory for IN_ATTRIB and re-arms all watches of the path unit,
	// dropping the subsequent IN_CLOSE_WRITE (measured on Ubuntu 24.04).
	if info.Mode().Perm() != mode {
		if f.Chmod(mode) != nil {
			_ = f.Close()
			return false, false
		}
		changedMode = true
	}
	if f.Truncate(0) != nil {
		_ = f.Close()
		return false, changedMode
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return false, changedMode
	}
	if f.Sync() != nil {
		_ = f.Close()
		return false, changedMode
	}
	return f.Close() == nil, changedMode
}
