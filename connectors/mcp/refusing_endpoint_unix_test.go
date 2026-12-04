// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package mcp

import (
	"fmt"
	"syscall"
	"testing"
)

// refusingEndpoint is the base URL of a loopback port that refuses every connection for the
// whole test. A socket bound to the port and never listening holds it: a connection to it is
// refused (ECONNREFUSED), and no listener another test starts can take it, as one could take
// the port of a server that was started and closed, and answer there.
func refusingEndpoint(t *testing.T) string {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	syscall.CloseOnExec(fd)
	t.Cleanup(func() { _ = syscall.Close(fd) })
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	bound, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("http://127.0.0.1:%d", bound.(*syscall.SockaddrInet4).Port)
}
