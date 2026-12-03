// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package unixsock

import (
	"fmt"
	"path/filepath"
	"strconv"
	"sync"

	"golang.org/x/sys/unix"
)

func viaProc(socket string) (string, func(), error) {
	fd, err := unix.Open(filepath.Dir(socket), unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", nil, fmt.Errorf("the socket's directory: %w", err)
	}
	route := "/proc/self/fd/" + strconv.Itoa(fd) + "/" + filepath.Base(socket)
	if len(route) > PathMax {
		_ = unix.Close(fd)
		return "", nil, &TooLong{N: len(socket)}
	}
	// Once: a second close could close a descriptor that has since been reused.
	var once sync.Once
	return route, func() { once.Do(func() { _ = unix.Close(fd) }) }, nil
}
