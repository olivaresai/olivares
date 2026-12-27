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
// not fit is not copied and stays read-only, so no launch fills the disk of the child's directory.
const ownCopiesLimit = 256 << 20

// bindFile shows the file at from in place of the one at to. A variable so tests can stand for a
// host whose policy refuses it.
var bindFile = func(from, to string) error { return unix.Mount(from, to, "", unix.MS_BIND, "") }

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

// showOwnCopy copies c.File into c.In, binds the copy onto the file's path and returns its size. The
// file is opened once, with no link in any of its names, and must be the one the caller judged: it is
// read, and covered, through that descriptor. The mount is as writable as c.In is. A file that SELinux
// lets nothing be mounted on gets no copy, like one that is too large: it stays read-only.
func showOwnCopy(c OwnCopy, left int64) (int64, error) {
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
		return 0, nil
	}
	held := fmt.Sprintf("/proc/self/fd/%d", fd)
	file, err := os.Open(held)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	name := filepath.Join(c.In, ".own-"+rand.Text())
	own, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fs.FileMode(st.Mode&0o777))
	if err != nil {
		return 0, err
	}
	defer own.Close()
	defer os.Remove(name)
	n, err := io.Copy(own, io.LimitReader(file, left))
	if err != nil {
		return 0, err
	}
	err = bindFile(fmt.Sprintf("/proc/self/fd/%d", own.Fd()), held)
	if errors.Is(err, unix.EACCES) {
		return 0, nil
	}
	return n, err
}
