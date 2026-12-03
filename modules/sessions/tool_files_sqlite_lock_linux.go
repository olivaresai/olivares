// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"os"

	"golang.org/x/sys/unix"
)

// lockSQLiteStore takes a write lock on the bytes every SQLite connection locks, on f's open
// file description (F_OFD_SETLK: it conflicts with SQLite's own locks, and no other descriptor
// of this process releases it). It does not wait: a store another connection holds is refused.
func lockSQLiteStore(f *os.File) error {
	return unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK, Whence: 0, Start: sqlitePendingByte, Len: sqliteLockSpan})
}
