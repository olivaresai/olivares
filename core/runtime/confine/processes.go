// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
)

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
// engine's user shares: /tmp, /var/tmp and the root of the confined children's own TMPDIRs. Landlock
// does not govern connect(2) to a socket at a path, so a socket another session's tool made in its
// TMPDIR (a tmux server, an ssh agent), or one the engine made in /tmp, can only be taken out of the
// child's view. Each directory of Cover is an empty tmpfs in the child's private view of processes
// (MountPrivateTemp), and each path of Keep that lies under one is bound back at its own path: what
// the launch hands the child (its own TMPDIR, its folder, its program and the other paths its
// confinement grants). Nothing else of those directories is in its view. A directory of Cover that
// Own names is instead the child's own: a tmpfs of that launch alone, which it may write, with the
// size and the number of files Own states.
type PrivateTemp struct {
	Cover []string `json:"cover"`
	Keep  []string `json:"keep,omitempty"`
	// Tmp is accepted from engines predating 1.0.2 (which bind the person's own TMPDIR at /tmp
	// instead of mounting Own): kept so a 1.0.0/1.0.1 engine that outlives its binary during an
	// update can still start sessions through the 1.0.2 helper.
	Tmp string   `json:"tmp,omitempty"`
	Own *OwnTemp `json:"own,omitempty"`
}

// OwnTemp is what a confined child gets at /tmp and /var/tmp: at each directory of At, a tmpfs of
// its own, mode 1777, that no other process of the server sees and that goes with the child's mount
// namespace. Source names each of them in the mount table, unique to the launch, so the confinement
// helper grants the child the directories it finds mounted under that name and no other
// (Policy.OwnTemp). Each holds at most Size bytes and Inodes files and directories: a write past
// either fails with ENOSPC in that child alone. No kept path lies under one of them.
type OwnTemp struct {
	At     []string `json:"at"`
	Source string   `json:"source"`
	Size   uint64   `json:"size"`
	Inodes uint64   `json:"inodes"`
	// Label is the SELinux context the tmpfs takes at its root (rootcontext=), which what is made
	// in it then inherits: the label of the person's temporary directory, which the session's
	// domains may write. Empty without SELinux. A policy that does not let the mount take it
	// leaves the tmpfs with the default label of its kind.
	Label string `json:"label,omitempty"`
}

// ownTempPrefix begins the name, in the mount table, of every tmpfs a process init mounts as a
// child's own /tmp or /var/tmp (OwnTemp.Source); 32 hexadecimal digits follow.
const ownTempPrefix = "olivares-tmp-"

// NewOwnTempSource is a name for the own temporary directories of one launch (OwnTemp.Source),
// random, so no other mount of the server bears it.
func NewOwnTempSource() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return ownTempPrefix + hex.EncodeToString(b[:]), nil
}

// validOwnTempSource reports whether source is a name NewOwnTempSource gives.
func validOwnTempSource(source string) bool {
	digits, ok := strings.CutPrefix(source, ownTempPrefix)
	if !ok || len(digits) != 32 {
		return false
	}
	_, err := hex.DecodeString(digits)
	return err == nil && strings.ToLower(digits) == digits
}
