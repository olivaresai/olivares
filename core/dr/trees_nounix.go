// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package dr

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// openNoFollow is zero off unix: the flag is not portable.
const openNoFollow = 0

// flushDisks is a no-op off unix: the system offers no such call to a plain process.
var flushDisks = func() {}

// treeOwnerOf knows no numeric owner off unix: a backup records no folder above a tree.
func treeOwnerOf(fs.FileInfo) (int, int, bool) { return 0, 0, false }

// madeTreeDirStill cannot compare devices and inodes off unix: it checks m's path is a folder.
func madeTreeDirStill(m madeTreeDir) bool {
	info, err := os.Lstat(m.path)
	return err == nil && info.IsDir()
}

// treeDestinationBlocked finds nothing in the way off unix: the restore reports what it could
// not make as it goes.
func treeDestinationBlocked(string) (string, error) { return "", nil }

// treeWay is dest as it is: off unix nothing tells who can have put a link there.
func treeWay(_, _, dest string, _ bool) (string, error) { return dest, nil }

// heldDir is a directory named by its path: off unix nothing holds one open.
type heldDir struct{ path string }

func (d heldDir) close() {}

func (d heldDir) again() (heldDir, error) { return d, nil }

func (d heldDir) still() bool {
	info, err := os.Stat(d.path)
	return err == nil && info.IsDir()
}

func (d heldDir) lstat(name string) (RestoredEntry, error) {
	info, err := os.Lstat(d.at(name))
	if err != nil {
		return RestoredEntry{}, err
	}
	e := RestoredEntry{Mode: info.Mode(), ModTime: info.ModTime()}
	if e.Mode&fs.ModeSymlink != 0 {
		e.Link, err = os.Readlink(d.at(name))
	}
	return e, err
}

func (d heldDir) openDir(name string) (heldDir, error) {
	there, err := d.lstat(name)
	if err == nil && !there.Mode.IsDir() {
		err = fmt.Errorf("%s %w", d.at(name), errNotPlainDir)
	}
	return heldDir{path: d.at(name)}, err
}

func (d heldDir) openFile(name string) (*os.File, error) { return os.Open(d.at(name)) }

func (d heldDir) create(name string) (*os.File, error) {
	return os.OpenFile(d.at(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

func (d heldDir) mkdir(name string) error { return os.Mkdir(d.at(name), 0o700) }

func (d heldDir) symlink(target, name string) error { return os.Symlink(target, d.at(name)) }

func (d heldDir) rename(from, to string) error { return os.Rename(d.at(from), d.at(to)) }

func (d heldDir) remove(name string) error { return os.Remove(d.at(name)) }

// removeAll removes name with all that is in it, also in folders whose mode does not let their owner write.
func (d heldDir) removeAll(name string) error {
	_ = filepath.WalkDir(d.at(name), func(p string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(d.at(name))
}

func (d heldDir) chmodDir(name string, mode fs.FileMode) error { return os.Chmod(d.at(name), mode) }

func (d heldDir) forMeta() (*os.File, func()) {
	f, err := os.Open(d.path)
	if err != nil {
		return nil, func() {}
	}
	return f, func() { _ = f.Close() }
}

func (d heldDir) chownLink(name string, uid, gid int) error { return os.Lchown(d.at(name), uid, gid) }

func openTreeWay(path, _ string) (heldDir, error) {
	_, err := os.Stat(path)
	return heldDir{path: path}, err
}

// holdTreeWay makes the folder at path, and those above it that do not exist, and holds open each that it
// made; off unix a backup records no folder above a tree, so each of those only gets mode 0755.
func holdTreeWay(path, _ string, rep *TreeRestoreReport) (heldDir, []madeTreeDir, error) {
	rep.Dests = append(rep.Dests, TreeDest{Dest: path, Real: path})
	var missing []string
	for d := path; d != filepath.Dir(d); d = filepath.Dir(d) {
		if _, err := os.Lstat(d); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return heldDir{}, nil, err
		}
		missing = append([]string{d}, missing...)
	}
	var made []madeTreeDir
	for _, d := range missing {
		err := os.Mkdir(d, 0o700)
		var f *os.File
		if err == nil {
			rep.Wrote = append(rep.Wrote, d)
			f, err = os.Open(d)
		}
		if err != nil {
			closeMadeTreeDirs(made)
			return heldDir{}, nil, err
		}
		made = append(made, madeTreeDir{path: d, f: f})
	}
	return heldDir{path: path}, made, nil
}

func chownHandle(f *os.File, uid, gid int) error { return f.Chown(uid, gid) }

func treeFchmod(f *os.File, mode fs.FileMode) error {
	if f == nil {
		return fs.ErrInvalid
	}
	return os.Chmod(f.Name(), mode)
}

func treeFtimes(f *os.File, t time.Time) error {
	if f == nil {
		return fs.ErrInvalid
	}
	return os.Chtimes(f.Name(), t, t)
}
