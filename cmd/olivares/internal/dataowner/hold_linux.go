// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dataowner

import (
	"os"

	"golang.org/x/sys/unix"
)

// holdEntry opens name, below root and never through a link, as a path only (O_PATH): it
// reads, writes and locks nothing, opens a device or a FIFO without effect, and closing
// it leaves the POSIX locks this process holds on the file (a SQLite store's) in place.
// While it is open the inode stays allocated, removed or not, so its number names no
// other file.
func holdEntry(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, unix.O_PATH, 0)
}

// holdPath is holdEntry for a path named outside the walk: Keep's.
func holdPath(path string) (*os.File, error) {
	return os.OpenFile(path, unix.O_PATH|unix.O_NOFOLLOW, 0)
}
