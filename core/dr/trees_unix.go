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

// treeOwnerOf is the numeric owner and group of a file the walk found.
func treeOwnerOf(info fs.FileInfo) (uid, gid int, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}

// makeTreeParents makes the folders above dest that do not exist, outermost first, each in
// the one above it through that folder's descriptor (no path is looked up again, no link
// followed), holds each open, and checks it is a folder this process owns: the one it made.
// giveTreeParents gives them their mode and owner once the tree is read.
func makeTreeParents(dest string) ([]madeTreeDir, error) {
	var names []string
	at := filepath.Dir(dest)
	for ; at != filepath.Dir(at); at = filepath.Dir(at) {
		if _, err := os.Lstat(at); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		names = append([]string{filepath.Base(at)}, names...)
	}
	if len(names) == 0 {
		return nil, nil
	}
	dirfd, err := unix.Open(at, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s to make the folders below it: %w", at, err)
	}
	defer func() { _ = unix.Close(dirfd) }()
	var made []madeTreeDir
	fail := func(err error) ([]madeTreeDir, error) {
		closeMadeTreeDirs(made)
		return nil, err
	}
	path, parent := at, dirfd
	for _, name := range names {
		path = filepath.Join(path, name)
		if err := unix.Mkdirat(parent, name, 0o700); err != nil {
			return fail(fmt.Errorf("make %s: %w", path, err))
		}
		fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return fail(fmt.Errorf("open %s, just made: %w", path, err))
		}
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil || st.Uid != uint32(os.Geteuid()) {
			_ = unix.Close(fd)
			return fail(fmt.Errorf("%s is not the folder this restore made", path))
		}
		m := madeTreeDir{path: path, f: os.NewFile(uintptr(fd), path), dev: uint64(st.Dev), ino: st.Ino}
		made = append(made, m)
		parent = fd
	}
	return made, nil
}

// madeTreeDirStill reports whether m's path still names the folder the restore made.
func madeTreeDirStill(m madeTreeDir) bool {
	var st unix.Stat_t
	if err := unix.Lstat(m.path, &st); err != nil {
		return false
	}
	return st.Mode&unix.S_IFMT == unix.S_IFDIR && uint64(st.Dev) == m.dev && st.Ino == m.ino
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
