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
	"time"

	"golang.org/x/sys/unix"
)

// specialModeBits are the set-id and sticky bits of a mode, as Go and as the system write them.
var specialModeBits = map[fs.FileMode]uint32{fs.ModeSetuid: unix.S_ISUID, fs.ModeSetgid: unix.S_ISGID, fs.ModeSticky: unix.S_ISVTX}

// heldDir is a directory held open, reached at path. Its methods take the name of an entry of it, and follow
// no link there.
type heldDir struct {
	path string
	f    *os.File
}

func (d heldDir) close() { _ = d.f.Close() }

// call runs fn on the descriptor of d, again when a signal interrupted it, and names the entry in its error.
func (d heldDir) call(op, name string, fn func(dir int) error) error {
	for {
		err := fn(int(d.f.Fd()))
		switch {
		case err == nil:
			return nil
		case !errors.Is(err, unix.EINTR):
			return &fs.PathError{Op: op, Path: d.at(name), Err: err}
		}
	}
}

func (d heldDir) open(name string, flags int) (*os.File, error) {
	fd := -1
	err := d.call("open", name, func(dir int) (err error) {
		fd, err = unix.Openat(dir, name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		return err
	})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), d.at(name)), nil
}

// again is d held once more, to be closed on its own.
func (d heldDir) again() (heldDir, error) {
	fd := -1
	err := d.call("dup", ".", func(dir int) (err error) {
		fd, err = unix.FcntlInt(uintptr(dir), unix.F_DUPFD_CLOEXEC, 0)
		return err
	})
	if err != nil {
		return heldDir{}, err
	}
	return heldDir{path: d.path, f: os.NewFile(uintptr(fd), d.path)}, nil
}

// still reports whether the path of d still leads to it.
func (d heldDir) still() bool {
	was, err := d.f.Stat()
	if err != nil {
		return false
	}
	now, err := os.Stat(d.path)
	return err == nil && os.SameFile(was, now)
}

// lstat is what is at name.
func (d heldDir) lstat(name string) (RestoredEntry, error) {
	var st unix.Stat_t
	if err := d.call("lstat", name, func(dir int) error { return unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
		return RestoredEntry{}, err
	}
	e := RestoredEntry{Mode: fs.FileMode(st.Mode & 0o777), ModTime: time.Unix(st.Mtim.Unix())}
	for bit, sys := range specialModeBits {
		if uint32(st.Mode)&sys != 0 {
			e.Mode |= bit
		}
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
	case unix.S_IFDIR:
		e.Mode |= fs.ModeDir
	case unix.S_IFLNK:
		e.Mode |= fs.ModeSymlink
		to := make([]byte, unix.PathMax)
		n := 0
		err := d.call("readlink", name, func(dir int) (err error) {
			n, err = unix.Readlinkat(dir, name, to)
			return err
		})
		if err == nil {
			e.Link = string(to[:n])
		} else if !errors.Is(err, unix.EINVAL) { // that is no link any more, and points to nothing
			return RestoredEntry{}, err
		}
	default:
		e.Mode |= fs.ModeIrregular
	}
	return e, nil
}

func (d heldDir) openDir(name string) (heldDir, error) {
	f, err := d.open(name, treeDirSearch|unix.O_DIRECTORY)
	switch {
	case err == nil:
		return heldDir{path: d.at(name), f: f}, nil
	case errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ELOOP), errors.Is(err, unix.EMLINK): // the last is FreeBSD's
		err = fmt.Errorf("%s %w", d.at(name), errNotPlainDir)
	}
	return heldDir{}, err
}

// openFile opens the regular file name for reading. A pipe that took its place would wait for its other end.
func (d heldDir) openFile(name string) (*os.File, error) {
	f, err := d.open(name, unix.O_RDONLY|unix.O_NONBLOCK)
	if err == nil {
		var info fs.FileInfo
		if info, err = f.Stat(); err == nil && info.Mode().IsRegular() {
			return f, nil
		}
		_ = f.Close()
	}
	// What the system says of a link (EMLINK is FreeBSD's) and of a socket.
	if err == nil || errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EMLINK) || errors.Is(err, unix.ENXIO) {
		err = fmt.Errorf("%s %w", d.at(name), errNotPlainFile)
	}
	return nil, err
}

func (d heldDir) create(name string) (*os.File, error) {
	return d.open(name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL)
}

func (d heldDir) mkdir(name string) error {
	return d.call("mkdir", name, func(dir int) error { return unix.Mkdirat(dir, name, 0o700) })
}

func (d heldDir) symlink(target, name string) error {
	return d.call("symlink", name, func(dir int) error { return unix.Symlinkat(target, dir, name) })
}

func (d heldDir) rename(from, to string) error {
	return d.call("rename", from, func(dir int) error { return unix.Renameat(dir, from, dir, to) })
}

// remove is os.Remove: name is a file, a link or an empty folder.
func (d heldDir) remove(name string) error {
	return d.call("remove", name, func(dir int) error {
		err := unix.Unlinkat(dir, name, 0)
		if err == nil || errors.Is(err, unix.EINTR) {
			return err
		}
		if derr := unix.Unlinkat(dir, name, unix.AT_REMOVEDIR); !errors.Is(derr, unix.ENOTDIR) {
			return derr
		}
		return err
	})
}

// removeAll removes name with all that is in it, also in folders whose mode does not let their owner write.
func (d heldDir) removeAll(name string) error {
	if d.remove(name) == nil {
		return nil
	}
	_ = d.chmodDir(name, 0o700)
	in, err := d.openDir(name)
	if err != nil {
		return err
	}
	defer in.close()
	f, err := in.open(".", unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	entries, _ := f.Readdirnames(-1)
	_ = f.Close()
	for _, entry := range entries {
		_ = in.removeAll(entry) // what stays keeps the last step from working
	}
	return d.remove(name)
}

// forMeta is d opened for its mode, ACLs and times, and what closes it. An account may own a folder that it
// cannot read: that one is changed through the handle that d is.
func (d heldDir) forMeta() (*os.File, func()) {
	f, err := d.open(".", unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return d.f, func() {}
	}
	return f, func() { _ = f.Close() }
}

// treeTop is the top of the filesystem.
func treeTop() (heldDir, error) {
	top := string(filepath.Separator)
	f, err := os.OpenFile(top, treeDirSearch|unix.O_DIRECTORY, 0)
	return heldDir{path: top, f: f}, err
}

// openTreeWay opens the folder at path by way, its path without links; without one, as path leads.
func openTreeWay(path, way string) (heldDir, error) {
	if way == "" {
		f, err := os.OpenFile(path, treeDirSearch|unix.O_DIRECTORY, 0)
		return heldDir{path: path, f: f}, err
	}
	top, err := treeTop()
	if err != nil {
		return heldDir{}, err
	}
	defer top.close()
	in, err := top.enter(way, nil)
	in.path = path
	return in, err
}

// holdTreeWay opens the folder at path by way, its path without links as a plan found it: from the top of the
// filesystem down and through no link, so one that is on the way now, put there since, stops it. What is
// missing it makes, each folder in the one above it and with mode 0700, notes in rep.Wrote, and returns held
// open from its making: giveTreeParents gives those their mode and owner once the tree is read. It notes
// the way in rep.Dests, for the undo.
func holdTreeWay(path, way string, rep *TreeRestoreReport) (heldDir, []madeTreeDir, error) {
	if way == "" {
		// No plan: the links on the way are followed as they are now.
		var err error
		if way, err = treeWay(TreeKindFolder, path, path, false); err != nil {
			return heldDir{}, nil, err
		}
	}
	rep.Dests = append(rep.Dests, TreeDest{Dest: path, Real: way})
	in, err := treeTop()
	var made []madeTreeDir
	names := splitRelSegments(way)
	for i, name := range names {
		if err != nil {
			break
		}
		above := in
		if in, err = above.openDir(name); errors.Is(err, fs.ErrNotExist) {
			named := path // as the report names that folder
			for range len(names) - 1 - i {
				named = filepath.Dir(named)
			}
			var m madeTreeDir
			if in, m, err = above.makeHeld(name, named, rep); err == nil {
				made = append(made, m)
			}
		}
		above.close()
	}
	if err != nil {
		if errors.Is(err, errNotPlainDir) {
			err = fmt.Errorf("%w: %w", treeReplacedError(path), err)
		}
		in.close()
		closeMadeTreeDirs(made)
		return heldDir{}, nil, err
	}
	in.path = path
	return in, made, nil
}

// makeHeld makes the folder name of d, the one that the report names by path.
func (d heldDir) makeHeld(name, path string, rep *TreeRestoreReport) (heldDir, madeTreeDir, error) {
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		// A link that leads nowhere, for example: an undo would remove it for the folder.
		return heldDir{}, madeTreeDir{}, &fs.PathError{Op: "mkdir", Path: path, Err: fs.ErrExist}
	}
	if err := d.mkdir(name); err != nil {
		return heldDir{}, madeTreeDir{}, err
	}
	rep.Wrote = append(rep.Wrote, path)
	in, err := d.openDir(name)
	if err != nil {
		return heldDir{}, madeTreeDir{}, err
	}
	in.path = path
	var st unix.Stat_t
	f, err := in.open(".", unix.O_RDONLY|unix.O_DIRECTORY)
	if err == nil {
		err = unix.Fstat(int(f.Fd()), &st)
	}
	if err != nil {
		_ = f.Close()
		in.close()
		return heldDir{}, madeTreeDir{}, err
	}
	return in, madeTreeDir{path: path, f: f, dev: uint64(st.Dev), ino: st.Ino}, nil
}
