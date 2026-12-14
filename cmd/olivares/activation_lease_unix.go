// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
)

// lockActivationManifest takes the data directory's activation lease, the one every writer of
// the activation manifest takes (the Business build's enable, disable, promote, configure and
// licensed defaults, and releaseLicensedDefaults here), waiting up to activationLockBudget for
// another writer. It is the lease order of acquireCRLStoreLock: an existing entry that is not a
// regular file is refused unopened, the final component is never followed, the descriptor must
// be a regular file, flock LOCK_EX, and the path must still name the locked inode. The kernel
// drops the lock when its holder dies for any reason; the lock file is never removed.
//
// Run as root over a directory another account owns, a lock file this run creates is that
// account's (owner) from its first instant, so the engine can still take the lease after the
// command, wherever the command stops; one that was there keeps its owner.
func lockActivationManifest(dataDir string, owner *dataowner.Owner) (*os.File, error) {
	path := filepath.Join(dataDir, activationManifestLockFile)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s is a %s, refused without opening it", errActivationLockUnsafe, path, describeCRLLockType(info.Mode()))
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("inspect %s: %w", path, err)
	} else if err := createLeaseGiven(path, owner); err != nil {
		return nil, fmt.Errorf("create %s: %w", path, err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.EMLINK) {
			return nil, fmt.Errorf("%w: %s is a symbolic link, refused without following it", errActivationLockUnsafe, path)
		}
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	fail := func(cause error) (*os.File, error) {
		_ = f.Close()
		return nil, cause
	}
	held, err := f.Stat()
	if err != nil {
		return fail(fmt.Errorf("fstat %s: %w", path, err))
	}
	if !held.Mode().IsRegular() {
		return fail(fmt.Errorf("%w: %s opened as a %s", errActivationLockUnsafe, path, describeCRLLockType(held.Mode())))
	}
	deadline := time.Now().Add(activationLockBudget)
	for {
		ferr := flockExclusiveNonblocking(f)
		if ferr == nil {
			break
		}
		if !errors.Is(ferr, syscall.EWOULDBLOCK) {
			return fail(fmt.Errorf("flock %s: %w", path, ferr))
		}
		if !time.Now().Before(deadline) {
			return fail(fmt.Errorf("%w (%s): the running engine or another command is changing the activation; run this again once it has finished", errActivationLockBusy, path))
		}
		time.Sleep(20 * time.Millisecond)
	}
	named, err := os.Lstat(path)
	if err != nil {
		return fail(fmt.Errorf("re-inspect %s after locking it: %w", path, err))
	}
	if !named.Mode().IsRegular() || !os.SameFile(held, named) {
		return fail(fmt.Errorf("%w: %s was replaced while it was being locked", errActivationLockUnsafe, path))
	}
	return f, nil
}

// createLeaseGiven creates the lease file at path already given to owner: it is made under a
// staging name, given, and linked to path, so no instant shows a lease the engine cannot open.
// A lease another run linked first is kept. A nil owner creates nothing (the open creates it).
func createLeaseGiven(path string, owner *dataowner.Owner) error {
	if owner == nil {
		return nil
	}
	dir, base := filepath.Split(path)
	tmp, err := os.CreateTemp(dir, "."+base+".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := owner.Give(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), path); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// mkdirOwned creates dir (0700, with its parents) when it is missing. Created for an owner, dir is
// made under a staging name, given and renamed into place, so a directory a root command creates
// in the data directory is the engine's from its first instant, wherever the command stops. A
// directory that was there keeps its owner. A nil owner gives nothing.
//
//nolint:unused // called by the enterprise overlay (activation_apply_enterprise.go, activation_configuration_enterprise.go)
func mkdirOwned(dir string, owner *dataowner.Owner) error {
	if _, err := os.Lstat(dir); owner == nil || !errors.Is(err, fs.ErrNotExist) {
		return os.MkdirAll(dir, 0o700)
	}
	parent, base := filepath.Split(filepath.Clean(dir))
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, "."+base+".tmp-")
	if err != nil {
		return err
	}
	if err := giveDir(tmp, owner); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.Remove(tmp)
		if info, serr := os.Lstat(dir); serr == nil && info.IsDir() {
			return nil // another run made it first
		}
		return err
	}
	return nil
}

// giveDir gives the directory dir, opened without following a final symbolic link, to owner.
//
//nolint:unused // called by the enterprise overlay (activation_configuration_enterprise.go)
func giveDir(dir string, owner *dataowner.Owner) error {
	if owner == nil {
		return nil
	}
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return fmt.Errorf("give %s: %w", dir, err)
	}
	defer f.Close()
	return owner.Give(f)
}
