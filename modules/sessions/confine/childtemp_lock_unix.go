// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package confine

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// noLockTries is how often a lock is asked for before ENOLCK means that the storage keeps none.
const noLockTries = 5

// Variables for tests.
var (
	flock       = syscall.Flock
	noLockPause = 250 * time.Millisecond
)

// lockChildTemp opens path (never through a symbolic link) and takes an exclusive flock on it without waiting. The
// returned file holds the lock until the process ends; flock rather than a sentinel file, so a dead engine's lock
// is gone with it. When another engine holds it, the error is ErrChildTempHeld and the file is returned still open,
// so the caller can wait for the lock on it.
func lockChildTemp(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the child temporary root's lock: %w", err)
	}
	err = flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	// The kernel answers ENOLCK where no lock can ever be kept, and also when it is short of memory or
	// an NFS 3 client does not reach the lock service, which passes: it is asked again before the
	// engine goes on without a lock.
	for try := 1; try < noLockTries && errors.Is(err, syscall.ENOLCK); try++ {
		time.Sleep(noLockPause)
		err = flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return f, ErrChildTempHeld
		}
		_ = f.Close()
		if lockUnsupported(err) {
			return nil, fmt.Errorf("lock the child temporary root: %w (%w)", ErrRootLockUnsupported, err)
		}
		return nil, fmt.Errorf("lock the child temporary root: %w", err)
	}
	return f, nil
}

// lockUnsupported reports the answers of a storage that keeps no flock: a network file system whose
// lock service is not there, or a file system that never had one.
func lockUnsupported(err error) bool {
	return errors.Is(err, syscall.ENOLCK) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.EINVAL)
}

// openNoFollow opens a file by its name and never through a symbolic link.
const openNoFollow = syscall.O_NOFOLLOW | syscall.O_CLOEXEC

// unlockChildTemp gives f's lock back and closes it. The unlock comes first because a child being
// started at that moment may still have a copy of the descriptor.
func unlockChildTemp(f *os.File) {
	if f == nil {
		return
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}

// waitChildTemp blocks until this process holds f's exclusive flock.
func waitChildTemp(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
