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
	route := procFD(fd) + "/" + filepath.Base(socket)
	if len(route) > PathMax {
		_ = unix.Close(fd)
		return "", nil, &TooLong{N: len(socket)}
	}
	return route, closeOnce(fd), nil
}

// Hold is a path that goes on reaching the socket at socket after this process covers the
// directory it is in with another mount: /proc/self/fd/<fd>, an O_PATH descriptor of the socket,
// opened now. It holds the socket and not its directory, from which ".." would lead to
// everything else the cover hides. The descriptor is close-on-exec, and the route is short
// whatever the length of the socket's path. A link in the socket's place is never followed: the
// descriptor is then the link, and every dial is refused, as it is for a file or a directory.
// Hold does not look at what it opened: SELinux gives the engine no getattr on this socket.
// done closes the descriptor, once however often it is called; a dialer holds it for as long as
// it dials. A host with no /proc has no route but the path itself, and no cover either: the
// mounts of a session's helper go through /proc too.
func Hold(socket string) (route string, done func(), err error) {
	if !ProcFDRoute() {
		return socket, func() {}, nil
	}
	fd, err := unix.Open(socket, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", nil, fmt.Errorf("hold the socket: %w", err)
	}
	return procFD(fd), closeOnce(fd), nil
}

// procFD is the path of this process's descriptor fd.
func procFD(fd int) string { return "/proc/self/fd/" + strconv.Itoa(fd) }

// closeOnce closes fd at its first call only: a second close could close a descriptor that has
// since been reused.
func closeOnce(fd int) func() {
	var once sync.Once
	return func() { once.Do(func() { _ = unix.Close(fd) }) }
}
