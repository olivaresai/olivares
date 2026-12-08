// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package gitpublish

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

const maxHeldObjectDepth = 64

// openDirNoBlockNoFollow opens path as a directory without blocking on a FIFO
// and without following a symbolic link at the final component.
func openDirNoBlockNoFollow(path string) (*os.File, error) {
	var fd int
	var err error
	for {
		fd, err = unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	fst, err := f.Stat()
	if err != nil || !fst.IsDir() {
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		return nil, unix.ENOTDIR
	}
	return f, nil
}

// openRootSelfDir obtains a directory *os.File for the root directory already held by common.
func openRootSelfDir(common *os.Root) (*os.File, error) {
	f, err := common.OpenFile(".", os.O_RDONLY|unix.O_NONBLOCK|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	fst, err := f.Stat()
	if err != nil || !fst.IsDir() {
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		return nil, unix.ENOTDIR
	}
	return f, nil
}

// openatDirNoBlockNoFollow opens child directory name relative to parent without
// blocking on a FIFO and without following any symbolic link (even in-root links).
func openatDirNoBlockNoFollow(parent *os.File, name string) (*os.File, error) {
	var fd int
	var err error
	for {
		fd, err = unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	runtime.KeepAlive(parent)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

// openatRegularNoBlockNoFollow opens child file name relative to parent read-only
// without blocking on a FIFO and without following any symbolic link, then verifies
// via fstat that the opened descriptor is a regular file.
func openatRegularNoBlockNoFollow(parent *os.File, name string) (*os.File, error) {
	var fd int
	var err error
	for {
		fd, err = unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	runtime.KeepAlive(parent)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	fst, err := f.Stat()
	if err != nil || !fst.Mode().IsRegular() {
		_ = f.Close()
		return nil, ErrSource
	}
	return f, nil
}

// fstatatNoFollow stats entry name relative to parent without following symbolic links.
func fstatatNoFollow(parent *os.File, name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	var err error
	for {
		if name == "." {
			err = unix.Fstat(int(parent.Fd()), &st)
		} else {
			err = unix.Fstatat(int(parent.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
		}
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	runtime.KeepAlive(parent)
	return st, err
}

// fetchCommonPath opens layout.CommonDir without blocking or following a symlink
// and feeds commit from its validated object store into repo.
func (x *Executor) fetchCommonPath(ctx context.Context, repo, commonDirPath, commit string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	commonDir, err := openDirNoBlockNoFollow(commonDirPath)
	if err != nil {
		return ErrSource
	}
	defer commonDir.Close()
	objects, err := heldObjectsFromDir(ctx, commonDir)
	if err != nil {
		return err
	}
	defer objects.Close()
	return x.fetchFromObjects(ctx, repo, objects, commit)
}

// heldObjects returns the object directory of the held session repository common, open.
// The object store must not redirect reads and holds no symbolic links or special files
// (such as FIFOs) at any depth. Every directory and guard file is opened non-blocking
// with O_NOFOLLOW (and O_DIRECTORY for directories), and the opened objects directory
// descriptor is the same descriptor walked and handed to git as descriptor 3.
func heldObjects(ctx context.Context, common *os.Root) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	commonDir, err := openRootSelfDir(common)
	if err != nil {
		return nil, ErrSource
	}
	defer commonDir.Close()
	return heldObjectsFromDir(ctx, commonDir)
}

func heldObjectsFromDir(ctx context.Context, commonDir *os.File) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, p := range []string{".", "config", "objects", "refs", "HEAD"} {
		st, err := fstatatNoFollow(commonDir, p)
		if err != nil || uint32(st.Mode)&unix.S_IFMT == unix.S_IFLNK {
			return nil, ErrSource
		}
	}
	for _, r := range redirections {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := checkHeldRedirectionDir(commonDir, r); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Open objects ONCE with O_NOFOLLOW|O_NONBLOCK|O_DIRECTORY: never blocks on a
	// FIFO, never follows a symlink, and binds the descriptor we walk to the exact
	// descriptor git inherits as fd 3.
	objects, err := openatDirNoBlockNoFollow(commonDir, "objects")
	if err != nil {
		if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOENT) {
			return nil, ErrSource
		}
		return nil, fmt.Errorf("gitpublish: read the session objects: %w", err)
	}

	// Walk through an independent cursor on the exact same directory inode so
	// objects stays at offset 0 for git.
	walkRoot, err := openatDirNoBlockNoFollow(objects, ".")
	if err != nil {
		_ = objects.Close()
		return nil, fmt.Errorf("gitpublish: read the session objects: %w", err)
	}
	err = walkHeldObjectsDir(ctx, walkRoot, 0)
	_ = walkRoot.Close()
	if err == nil {
		// Re-check alternates directly on the held objects descriptor so no race
		// between checkHeldRedirectionDir and openat("objects") can introduce them.
		if err = checkNoSubEntry(objects, "info", "alternates"); err == nil {
			err = checkNoSubEntry(objects, "info", "http-alternates")
		}
	}
	if err != nil {
		_ = objects.Close()
		if errors.Is(err, ErrSource) {
			return nil, ErrSource
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, fmt.Errorf("gitpublish: read the session objects: %w", err)
	}
	return objects, nil
}

func walkHeldObjectsDir(ctx context.Context, dir *os.File, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > maxHeldObjectDepth {
		return ErrSource
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		st, err := fstatatNoFollow(dir, name)
		if err != nil {
			if errors.Is(err, unix.ENOENT) {
				return ErrSource
			}
			return err
		}
		switch uint32(st.Mode) & unix.S_IFMT {
		case unix.S_IFREG:
			continue
		case unix.S_IFDIR:
			sub, err := openatDirNoBlockNoFollow(dir, name)
			if err != nil {
				if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOENT) {
					return ErrSource
				}
				return err
			}
			werr := walkHeldObjectsDir(ctx, sub, depth+1)
			_ = sub.Close()
			if werr != nil {
				return werr
			}
		default:
			return ErrSource
		}
	}
	return nil
}

// checkNoSubEntry verifies that a relative sub-path (e.g. "info", "alternates")
// beneath dir does not exist, without blocking or following symlinks at any step.
func checkNoSubEntry(dir *os.File, parts ...string) error {
	if len(parts) == 0 {
		return nil
	}
	cur := dir
	var opened []*os.File
	defer func() {
		for _, f := range opened {
			_ = f.Close()
		}
	}()
	for _, seg := range parts[:len(parts)-1] {
		next, err := openatDirNoBlockNoFollow(cur, seg)
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		if err != nil {
			return ErrSource
		}
		opened = append(opened, next)
		cur = next
	}
	_, err := fstatatNoFollow(cur, parts[len(parts)-1])
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return ErrSource
}

// checkHeldRedirection refuses any redirection entry in a held session Git
// directory except the inert guard files that session confinement places in
// the repository's common directory before bind-mounting them read-only:
//   - commondir: a plain regular file naming only "." (the directory itself,
//     matching gitlayout.NamesItself);
//   - config.worktree: an empty plain regular file (0 bytes).
//
// Symlinks (including in-root symlinks), FIFOs, non-regular files, any other
// commondir target, any non-empty config.worktree, and every other redirection
// entry remain refused with ErrSource.
func checkHeldRedirection(common *os.Root, name string) error {
	commonDir, err := openRootSelfDir(common)
	if err != nil {
		return ErrSource
	}
	defer commonDir.Close()
	return checkHeldRedirectionDir(commonDir, name)
}

func checkHeldRedirectionDir(commonDir *os.File, name string) error {
	parts := strings.Split(name, "/")
	cur := commonDir
	var opened []*os.File
	defer func() {
		for _, f := range opened {
			_ = f.Close()
		}
	}()
	for _, seg := range parts[:len(parts)-1] {
		next, err := openatDirNoBlockNoFollow(cur, seg)
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		if err != nil {
			return ErrSource
		}
		opened = append(opened, next)
		cur = next
	}
	leaf := parts[len(parts)-1]
	st, err := fstatatNoFollow(cur, leaf)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return ErrSource
	}
	switch name {
	case "commondir":
		if uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG || st.Size > 4 {
			return ErrSource
		}
		f, err := openatRegularNoBlockNoFollow(cur, leaf)
		if err != nil {
			return ErrSource
		}
		defer f.Close()
		fst, err := f.Stat()
		if err != nil || !fst.Mode().IsRegular() || fst.Size() > 4 {
			return ErrSource
		}
		raw, err := io.ReadAll(io.LimitReader(f, 5))
		if err != nil || len(raw) > 4 || strings.TrimRight(string(raw), "\r\n") != "." {
			return ErrSource
		}
		return nil
	case "config.worktree":
		if uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG || st.Size != 0 {
			return ErrSource
		}
		f, err := openatRegularNoBlockNoFollow(cur, leaf)
		if err != nil {
			return ErrSource
		}
		defer f.Close()
		fst, err := f.Stat()
		if err != nil || !fst.Mode().IsRegular() || fst.Size() != 0 {
			return ErrSource
		}
		var buf [1]byte
		if n, err := f.Read(buf[:]); n != 0 || !errors.Is(err, io.EOF) {
			return ErrSource
		}
		return nil
	default:
		return ErrSource
	}
}
