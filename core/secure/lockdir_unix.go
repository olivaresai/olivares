// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package secure

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// lockDirWait bounds how long LockDir waits: each holder replaces one file.
const lockDirWait = 10 * time.Second

// LockDir waits for the lock of dir and returns what releases it: of the processes that would
// replace the same key file, one does it at a time. It is the kernel's lock on the directory
// itself, so it leaves no file behind and ends with its holder. A filesystem that locks no
// directory (NFS), or a holder that keeps it past lockDirWait, gives no lock, and the caller
// goes on: what it replaces is checked under the name again either way.
func LockDir(dir string) (unlock func()) {
	d, err := os.Open(dir)
	if err != nil {
		return func() {}
	}
	for deadline := time.Now().Add(lockDirWait); ; time.Sleep(20 * time.Millisecond) {
		err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil || !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) || time.Now().After(deadline) {
			return func() { _ = d.Close() }
		}
	}
}
