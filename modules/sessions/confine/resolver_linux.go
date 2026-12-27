// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os/exec"
	"path/filepath"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// A program finds a host name with /etc/resolv.conf, which on many systems is a link out of /etc. On a
// host with systemd-resolved (Fedora, Ubuntu) it leads to a file in the resolver's own folder,
// /run/systemd/resolve. Variables for tests.
var (
	resolvConf     = "/etc/resolv.conf"
	systemdRunDir  = "/run/systemd"
	inEngineDomain = coreconfine.InEngineDomain
)

// resolvedDir is systemd-resolved's folder.
func resolvedDir() string { return filepath.Join(systemdRunDir, "resolve") }

// resolverPath is what a child must read to find a host name, which the grant on /etc does not give it:
// /etc/resolv.conf by its own name, granted as the file it leads to or, when systemd-resolved keeps that
// file, the resolver's folder. A change of the server's DNS puts a new file there in place of the old
// one, and a grant on the old one does not cover it.
func resolverPath() string {
	if filepath.Dir(realPath(resolvConf)) == resolvedDir() {
		return resolvedDir()
	}
	return resolvConf
}

// showResolver makes cmd, a confined command, reach systemd-resolved's folder under the Olivares SELinux
// policy, which lets no tool, command or terminal look into /run/systemd, the folder above it: the child
// sees a /run/systemd that holds the resolver's folder and nothing else. Anywhere else cmd stays as it is.
func showResolver(cmd *exec.Cmd) error {
	if resolverPath() != resolvedDir() || !inEngineDomain() {
		return nil
	}
	return WrapMounts(cmd, Mounts{Isolate: []DirIsolate{{Root: systemdRunDir, Keep: resolvedDir()}}})
}
