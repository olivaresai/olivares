// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// errCapabilitiesNeedStaticBuild: only a build with cgo; the engine's release is built with CGO_ENABLED=0.
var errCapabilitiesNeedStaticBuild = errors.New("the engine was started with capabilities its programs would inherit and, built with cgo, cannot take them out of every thread: build it with CGO_ENABLED=0")

// keepCapabilitiesToSelf keeps what the engine was started with to its own listeners. The
// deb and rpm unit gives the engine CAP_NET_BIND_SERVICE as an ambient capability
// (packaging/service/systemd.service), the one way systemd gives a capability to an account
// that is not root, so that the console can listen on a port below 1024 such as 443. An
// ambient capability passes to every program the process executes: a person's shell, a
// tool, git. The engine keeps it in its permitted and effective sets, where its listeners
// use it (and the next start's, after a self-restart in the same process), and empties its
// inheritable set, which empties the ambient set with it (capabilities(7)): what it starts
// holds no capability. Capabilities are per thread, so every thread changes. A process
// started with no inheritable capability (every other install) changes nothing.
func keepCapabilitiesToSelf() error {
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&header, &data[0]); err != nil {
		return fmt.Errorf("read the engine's capabilities: %w", err)
	}
	if data[0].Inheritable == 0 && data[1].Inheritable == 0 {
		return nil
	}
	data[0].Inheritable, data[1].Inheritable = 0, 0
	_, _, errno := syscall.AllThreadsSyscall(unix.SYS_CAPSET, uintptr(unsafe.Pointer(&header)), uintptr(unsafe.Pointer(&data[0])), 0)
	switch errno {
	case 0:
		return nil
	case syscall.ENOTSUP:
		return errCapabilitiesNeedStaticBuild
	}
	return fmt.Errorf("take the engine's capabilities out of what its programs inherit: %w", errno)
}
