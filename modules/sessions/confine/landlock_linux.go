// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// systemReadOnly are the directories any program needs to load and run. A
// protected path inside one of them is carved out like any other grant.
var systemReadOnly = []string{
	"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
	"/etc", "/opt", "/proc", "/sys", "/snap", "/nix",
}

// immutableSystemReadOnly are the immutable OS binary and library trees that
// every confined child receives from systemReadOnly. Unlike /opt, /etc, /proc,
// /sys, /snap, /nix, or test-injected systemReadOnly roots, these trees do not
// hold tenant workspaces or operator data directories; callers still check
// Protect and workspace carve-outs before skipping per-file pinning.
var immutableSystemReadOnly = []string{
	"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
}

// AddSystemReadOnlyForTest adds paths to the directories every session child may read and run
// (systemReadOnly), so a test on a host whose toolchain lives outside them (a CI host's node under
// its own opt directory) can run that toolchain in a confined child the engine starts itself, a
// person's terminal among them. It returns the function that restores the list. Tests only; it is
// not safe while a child is being launched.
func AddSystemReadOnlyForTest(paths ...string) (restore func()) {
	saved := systemReadOnly
	systemReadOnly = append(append([]string{}, saved...), paths...)
	return func() { systemReadOnly = saved }
}

// deviceFiles are read and written by ordinary programs (and shells). /dev/ptmx opens a new
// pseudo-terminal, whose device then appears under /dev/pts.
var deviceFiles = []string{"/dev/null", "/dev/zero", "/dev/full", "/dev/random", "/dev/urandom", "/dev/tty", "/dev/ptmx"}

// deviceDirs hold pseudo-terminals and POSIX shared memory. In a private view of processes
// both are the child's own (coreconfine.MountPrivateProc): no other person's terminal device or
// shared memory file is there, where a device's or a file's mode would not keep a child of the
// same user out. A child without that view, on a server with a single person, has the host's.
var deviceDirs = []string{"/dev/pts", "/dev/shm"}

// defaultWritable are the paths the helper grants writable to every child.
func defaultWritable() []string {
	return append(append([]string{}, deviceDirs...), deviceFiles...)
}

var probe = func() State {
	s := coreconfine.Probe()
	return State{Mode: Mode(s.Mode), ABI: s.ABI, Reason: s.Reason}
}

// sessionPolicy is p with what every session child needs: the system directories, the
// devices, and what program loads from beside itself (its directory, package tree and
// library). An empty program adds nothing for it (CommandInFolder).
func sessionPolicy(p Policy, program string) coreconfine.Policy {
	q := coreconfine.Policy{ReadWrite: append([]string{}, p.ReadWrite...), ReadOnly: append([]string{}, p.ReadOnly...), Protect: p.Protect, Sealed: p.Sealed, Limits: sessionLimits()}
	q.ReadOnly = append(q.ReadOnly, systemReadOnly...)
	if program != "" {
		q.ReadOnly = append(q.ReadOnly, ProgramReadDirs(program)...)
	}
	if self, err := os.Executable(); err == nil {
		q.ReadOnly = append(q.ReadOnly, self)
	}
	for _, path := range deviceFiles {
		q.Devices = append(q.Devices, coreconfine.Device{Path: path, Write: true, Execute: true, IOCTL: true})
	}
	q.ReadWrite = append(q.ReadWrite, deviceDirs...)
	return q
}
