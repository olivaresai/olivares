// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import "errors"

// Every child the engine confines runs as the engine's own OS user, so the kernel's user
// checks do not keep one person's session away from another's processes. Landlock refuses
// what needs ptrace access (another process's environment and memory, an attach), but a
// process's arguments are readable by every process that can name it, and a signal needs
// Landlock ABI 6 to be refused. A private view of processes is a PID namespace of the
// child's own with a /proc that shows only that namespace: no other session's process and
// not the engine can be named, read or signaled from it. Its IPC namespace is its own too,
// so no other session's or the engine's System V shared memory is in its view, and so are its
// /dev/shm, an empty tmpfs in its mount namespace (POSIX shared memory is files there), and its
// /dev/pts, a devpts instance of its own: another session's terminal device is not there.

// ErrProcessViewUnavailable is wrapped by PrivateProcesses when this host cannot give a
// child a private view of processes. The child can still be started without it.
var ErrProcessViewUnavailable = errors.New("confine: this host does not give a child a private view of processes (unprivileged user and PID namespaces, and a /proc mounted in them)")

const processViewProbeArg = "--process-view-probe-v1"

// PrivateTemp is what a confined child keeps of the temporary directories every process of the
// engine's user shares: /tmp and the root of the confined children's own TMPDIRs. Landlock does not
// govern connect(2) to a socket at a path, so a socket another session's tool made in its TMPDIR
// (a tmux server, an ssh agent), or one the engine made in /tmp, can only be taken out of the
// child's view. Each directory of Cover is an empty tmpfs in the child's private view of processes
// (MountPrivateTemp), and each path of Keep that lies under one is bound back at its own path:
// what the launch hands the child (its own TMPDIR, its folder, its program and the other paths its
// confinement grants). Nothing else of those directories is in its view. Tmp, when set, is what
// the child sees at /tmp in place of an empty one: its own TMPDIR, the one its person's other
// children share; no kept path then lies under /tmp.
type PrivateTemp struct {
	Cover []string `json:"cover"`
	Keep  []string `json:"keep,omitempty"`
	Tmp   string   `json:"tmp,omitempty"`
}
