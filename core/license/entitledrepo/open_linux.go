// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package entitledrepo

import (
	"os"
	"syscall"
)

// openHandoff opens name in root for reading without waiting: a named pipe opens at once instead of blocking until
// a writer comes, and the caller refuses it on what the descriptor reports. root keeps the open inside the handoff
// directory.
func openHandoff(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

// openNoFollow opens path for reading, refusing a symbolic link at its last element and never blocking on a FIFO.
func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
