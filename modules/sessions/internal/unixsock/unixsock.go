// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package unixsock binds and dials a unix socket whose path is over the limit for one. The
// container folder check and the egress relay reach their sockets through it.
package unixsock

import (
	"context"
	"fmt"
	"net"
	"os"
)

// PathMax is the longest path a unix socket is bound or dialed at on Linux: sun_path holds
// 108 bytes, the last one the terminating NUL.
const PathMax = 107

// ProcFDRoute says whether /proc/self/fd can stand for an open directory in a path. A
// variable so a test can take the route away.
var ProcFDRoute = func() bool {
	info, err := os.Stat("/proc/self/fd")
	return err == nil && info.IsDir()
}

// TooLong is a socket path over PathMax on a host with no shorter route to it (no /proc):
// nothing that needs the socket starts there, and the error says why and what to change.
type TooLong struct{ N int }

func (e *TooLong) Error() string {
	return fmt.Sprintf("socket path is %d bytes, over the %d-byte limit for a unix socket, and this host has no /proc to reach it by a shorter path. Set TMPDIR for the engine to a shorter directory", e.N, PathMax)
}

// Route is the path to bind or dial socket at. That is socket itself when it fits PathMax.
// Otherwise it is /proc/self/fd/<fd>/<name>, through an O_PATH descriptor of the socket's own
// directory (about 30 bytes, whatever TMPDIR is); the socket stays where it is. done closes
// the descriptor, once however often it is called: a binder holds it while the socket is
// bound, a dialler until it has connected. The descriptor is this process's own, opened on
// its own view of the path, so every peer of a socket calls Route for itself. With no /proc
// either, Route refuses with the reason (TooLong).
func Route(socket string) (route string, done func(), err error) {
	if len(socket) <= PathMax {
		return socket, func() {}, nil
	}
	if !ProcFDRoute() {
		return "", nil, &TooLong{N: len(socket)}
	}
	return viaProc(socket)
}

// Dial connects to the unix socket at socket through Route, and closes the route's descriptor
// once connected: each dial opens its own, on this process's view of the path. Every client
// of a socket that may sit under a long TMPDIR dials through it, tests included.
func Dial(ctx context.Context, socket string) (net.Conn, error) {
	route, done, err := Route(socket)
	if err != nil {
		return nil, err
	}
	defer done()
	return (&net.Dialer{}).DialContext(ctx, "unix", route)
}
