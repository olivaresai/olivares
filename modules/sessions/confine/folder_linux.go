// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// FindInFolder follows name, a relative path, from folder, a directory the caller holds since
// it judged it (OpenDirectory), and returns the file or directory found: where it really is
// now and its os.Stat. Links are followed as a path follows them, so the answer may lie
// outside the folder; the caller compares it with folder.Name(). The walk starts at the
// held directory itself and never passes through the folder's name, so a name that was
// given to another directory or to a link since the judgement changes nothing that is found.
func FindInFolder(folder *os.File, name string) (string, fs.FileInfo, error) {
	failed := func(err error) (string, fs.FileInfo, error) {
		return "", nil, &fs.PathError{Op: "open", Path: filepath.Join(folder.Name(), name), Err: err}
	}
	if name == "" || filepath.IsAbs(name) {
		return failed(errors.New("not a name in the folder"))
	}
	fd, err := unix.Openat(int(folder.Fd()), name, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return failed(err)
	}
	found := os.NewFile(uintptr(fd), name)
	defer found.Close()
	info, err := found.Stat()
	if err != nil {
		return failed(err)
	}
	path, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	if err != nil || !filepath.IsAbs(path) {
		return failed(fs.ErrNotExist)
	}
	return path, info, nil
}
