// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package dr

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// openNoFollow makes a read refuse a file that became a symlink after the walk.
const openNoFollow = unix.O_NOFOLLOW

// flushDisks writes to the disks what the system still holds in memory. A restore writes to several
// filesystems (the data directory, a store and folders outside it), so it flushes them all.
var flushDisks = func() { syscall.Sync() }

// treeOwnerOf is the numeric owner and group of a file the walk found.
func treeOwnerOf(info fs.FileInfo) (uid, gid int, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}

// madeTreeDirStill reports whether m's path still names the folder the restore made.
func madeTreeDirStill(m madeTreeDir) bool {
	var st unix.Stat_t
	if err := unix.Lstat(m.path, &st); err != nil {
		return false
	}
	return st.Mode&unix.S_IFMT == unix.S_IFDIR && uint64(st.Dev) == m.dev && st.Ino == m.ino
}

// treeWay is dest, where a tree of kind goes, without the links on the way to it. It follows the links on
// the way to given, the directory the administrator named (the data directory, --files-root; "" for a
// registered path), as they are, and any other only when no other account can have put it there
// (onlyOwnersPut). With replaced, the caller moves what is at dest aside first, a link too. What does not
// exist yet, or this account may not look at, stays as it is written.
func treeWay(kind, given, dest string, replaced bool) (string, error) {
	if replaced {
		above, err := treeWay(kind, given, filepath.Dir(dest), false)
		return filepath.Join(above, filepath.Base(dest)), err
	}
	dest, err := filepath.Abs(dest)
	if err != nil {
		return "", err
	}
	rest := splitRelSegments(dest)
	named := 0 // how many of the names of dest are given's
	if given != "" {
		if given, err = filepath.Abs(given); err != nil {
			return "", err
		}
		named = len(splitRelSegments(given))
	}
	below := len(rest) - named
	way, asked := string(filepath.Separator), false
	for links := 0; len(rest) > 0; {
		// Once below given, the names a link brings are asked about too.
		asked = asked || len(rest) <= below
		name := rest[0]
		rest = rest[1:]
		if name == ".." {
			way = filepath.Dir(way)
			continue
		}
		at := filepath.Join(way, name)
		info, err := os.Lstat(at)
		if err != nil {
			return filepath.Join(append([]string{at}, rest...)...), nil
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			way = at
			continue
		}
		if asked && !onlyOwnersPut(at, info) {
			return "", linkInTheWayError(kind, at)
		}
		target, err := os.Readlink(at)
		if err != nil {
			return "", err
		}
		if links++; links > maxSymlinkHops {
			return "", fmt.Errorf("%s: too many symbolic links on the way", dest)
		}
		if filepath.IsAbs(target) {
			way = string(filepath.Separator)
		}
		rest = append(splitRelSegments(target), rest...)
	}
	return way, nil
}

// onlyOwnersPut reports whether only root, or the account this process runs as, can have put the link at p
// there, p being without links up to it: one of the two owns the link and every folder above it, and no
// other account may write in those folders, unless the sticky bit keeps what is there from it, as in
// /tmp. An ACL that lets another account write shows in the group's bits.
func onlyOwnersPut(p string, link fs.FileInfo) bool {
	ours := func(info fs.FileInfo) bool {
		uid, _, ok := treeOwnerOf(info)
		return ok && (uid == 0 || uid == os.Geteuid())
	}
	if !ours(link) {
		return false
	}
	for dir := p; dir != filepath.Dir(dir); {
		dir = filepath.Dir(dir)
		info, err := os.Lstat(dir)
		if err != nil || !ours(info) || (info.Mode().Perm()&0o022 != 0 && info.Mode()&fs.ModeSticky == 0) {
			return false
		}
	}
	return true
}

// treeDestinationBlocked reports the folder that keeps this process from making dest and
// writing in it, and why: dest itself when it exists, else the nearest folder above it that
// exists, checked for write and search by this process's effective ids. "" when nothing does.
func treeDestinationBlocked(dest string) (string, error) {
	at := dest
	for {
		_, err := os.Lstat(at)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return at, err
		}
		up := filepath.Dir(at)
		if up == at {
			return "", nil
		}
		at = up
	}
	if err := unix.Faccessat(unix.AT_FDCWD, at, unix.W_OK|unix.X_OK, unix.AT_EACCESS); err != nil {
		return at, err
	}
	return "", nil
}
