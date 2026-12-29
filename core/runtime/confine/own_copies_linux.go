// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// ownCopiesLimit is how many bytes one launch copies for its child (Mounts.Own). A file that does
// not fit is not copied and stays read-only, so no launch fills the memory that holds the copies.
const ownCopiesLimit = 256 << 20

// bindFile shows the file at from in place of the one at to. A variable so tests can stand for a
// host whose policy refuses it.
var bindFile = func(from, to string) error { return unix.Mount(from, to, "", unix.MS_BIND, "") }

// mountCover mounts an empty tmpfs at target. A variable so tests can stand for a host that refuses it.
var mountCover = func(target string, flags uintptr, options string) error {
	return unix.Mount("tmpfs", target, "tmpfs", flags, options)
}

// coverFolder covers the directory at path with an empty tmpfs, in this mount namespace alone, and
// returns the tmpfs held, or -1 where the host refuses it: the directory is then as it was.
func coverFolder(path string, flags uintptr) (int, error) {
	node, err := openNode(path)
	if err != nil {
		return -1, err
	}
	defer unix.Close(node)
	target := fmt.Sprintf("/proc/self/fd/%d", node)
	options := fmt.Sprintf("mode=0700,size=%d", ownCopiesLimit)
	// Under SELinux the child may use what is made in its directory, and not a tmpfs's own files: the
	// copy gets the label it would have in the directory.
	label := make([]byte, 4096)
	if n, err := unix.Getxattr(target, "security.selinux", label); err == nil {
		if option := ownTempLabelOption(string(label[:n])); option != "" {
			options += "," + option
		}
	}
	// What cannot be uncovered is not covered. The system call filter of a service unit older than
	// 1.0.1 refuses umount2 (EPERM); without one, the kernel answers ENOENT for no path at all.
	if !errors.Is(unix.Unmount("", unix.MNT_DETACH), unix.ENOENT) || mountCover(target, flags, options) != nil {
		return -1, nil
	}
	return unix.Open(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
}

// newOwnCopy makes the file for a copy and returns it with what to call once it is bound. The kernel
// binds only a file that has a name: one made with O_TMPFILE, or removed, is refused with ENOENT. In
// the directory in, which other programs may write, one of them could open the copy by that name and
// write it later. So the name is on a tmpfs that covers the directory until then, which no other
// process sees. Where the host refuses the tmpfs, the name is in the directory itself.
func newOwnCopy(in string, mode fs.FileMode, flags uintptr) (*os.File, func() error, error) {
	cover, err := coverFolder(in, flags)
	if err != nil {
		return nil, nil, err
	}
	folder := in
	if cover >= 0 {
		folder = fmt.Sprintf("/proc/self/fd/%d", cover)
	}
	own, err := os.OpenFile(filepath.Join(folder, ".own-"+rand.Text()), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		if cover >= 0 {
			_ = unix.Close(cover)
		}
		return nil, nil, err
	}
	return own, func() error {
		_ = own.Close()
		if cover < 0 {
			_ = os.Remove(own.Name())
			return nil
		}
		defer unix.Close(cover)
		// The copy keeps its name on the tmpfs, so that a sandbox of the child's own can bind it again.
		if err := unix.Unmount(folder, unix.MNT_DETACH); err != nil {
			return fmt.Errorf("uncover %s: %w", in, err)
		}
		return nil
	}, nil
}

// showOwnCopies gives the child the copies of Mounts.Own.
func showOwnCopies(copies []OwnCopy) error {
	left := int64(ownCopiesLimit)
	for _, c := range copies {
		n, err := showOwnCopy(c, left)
		if err != nil {
			return fmt.Errorf("give the child a copy of %s: %w", c.File.Path, err)
		}
		left -= n
	}
	return nil
}

// showOwnCopy copies c.File, binds the copy onto the file's path and returns its size. The file is
// opened once, with no link in any of its names, and must be the one the caller judged: it is read, and
// covered, through that descriptor. A file that SELinux lets nothing be mounted on gets no copy, like
// one that is too large: it stays read-only.
func showOwnCopy(c OwnCopy, left int64) (n int64, retErr error) {
	fd, err := openNoSymlinks(c.File.Path, 0)
	if err != nil {
		return 0, err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return 0, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || uint64(st.Dev) != c.File.Dev || uint64(st.Ino) != c.File.Ino {
		return 0, errors.New("it is not the file that was checked")
	}
	if st.Size > left {
		fmt.Fprintf(os.Stderr, "confine: program %q got no writable copy: larger than what is left of the 256 MiB launch copy limit\n", c.File.Path)
		return 0, nil
	}
	held := fmt.Sprintf("/proc/self/fd/%d", fd)
	file, err := os.Open(held)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	// A copy of a file on a noexec mount does not run either.
	var on unix.Statfs_t
	if err := unix.Fstatfs(fd, &on); err != nil {
		return 0, fmt.Errorf("read its mount flags: %w", err)
	}
	flags := unix.MS_NOSUID | unix.MS_NODEV | lockedFlags(uint64(on.Flags))&unix.MS_NOEXEC
	own, bound, err := newOwnCopy(c.In, fs.FileMode(st.Mode&0o777), flags)
	if err != nil {
		return 0, err
	}
	defer func() { retErr = errors.Join(retErr, bound()) }()
	n, err = io.Copy(own, io.LimitReader(file, left))
	if err != nil {
		return 0, err
	}
	err = bindFile(fmt.Sprintf("/proc/self/fd/%d", own.Fd()), held)
	if errors.Is(err, unix.EACCES) {
		fmt.Fprintf(os.Stderr, "confine: program %q got no writable copy: host policy refused mounting over it\n", c.File.Path)
		return 0, nil
	}
	return n, err
}
