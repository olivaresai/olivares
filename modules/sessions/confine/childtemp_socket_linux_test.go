// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// A person's temporary directory holds the sockets their tools make in it: tmux makes
// tmux-<uid>/default there. A Unix socket's path is at most 107 bytes on Linux, so the
// directory's own name must leave room under a root of the length a server or a runner has.
// The development suite's runner gave the children's root 48 bytes (2026-11-19), and a person's
// directory named p-<32 hex digits>-<n> left tmux «bind: invalid argument», so no
// terminal and no session of that person started.
func TestAPersonsTemporaryDirectoryHoldsATmuxSocketUnderALongRoot(t *testing.T) {
	base, err := os.MkdirTemp("/tmp", "pt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	const runnerRoot = 48 // len("/home/runner/main-1/_work/_temp/exec/u3818028422")
	root := base + "/" + strings.Repeat("r", runnerRoot-len(base)-1)
	if len(root) != runnerRoot {
		t.Fatalf("the root is %d bytes, want %d", len(root), runnerRoot)
	}
	UseChildTempRoot(root)
	t.Cleanup(func() { UseChildTempRoot("") })
	dir, release, err := PersonTempDir("a-person-of-this-server")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// The largest uid a tmux server can run as.
	sockets := filepath.Join(dir, "tmux-4294967295")
	if err := os.MkdirAll(sockets, 0o700); err != nil {
		t.Fatal(err)
	}
	// The bind tmux makes, through the system call and not package net: net links cgo into this package's
	// test binary, and the owned-rootfs proof of this package needs that binary static (limits_linux_test.go).
	socket := filepath.Join(sockets, "default")
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := unix.Bind(fd, &unix.SockaddrUnix{Name: socket}); err != nil {
		t.Fatalf("tmux cannot listen at %s (%d bytes): %v", socket, len(socket), err)
	}
}
