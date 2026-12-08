// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package gitlayout

import (
	"os"
	"syscall"
)

// openRegularNoBlockNoFollow opens path read-only without blocking on a FIFO
// and without following a symbolic link at the final path component.
func openRegularNoBlockNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
