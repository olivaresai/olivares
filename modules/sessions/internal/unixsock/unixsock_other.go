// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package unixsock

// viaProc has no /proc/self/fd route to take off Linux.
func viaProc(socket string) (string, func(), error) {
	return "", nil, &TooLong{N: len(socket)}
}

// Hold is the socket's own path off Linux, where no session's helper covers a directory.
func Hold(socket string) (route string, done func(), err error) {
	return socket, func() {}, nil
}
