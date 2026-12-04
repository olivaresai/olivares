// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package cpufloor

import (
	"os"
	"os/exec"
	"syscall"
)

// Exec replaces this process with argv[0], found on PATH, keeping its process ID: the image's
// init stays PID 1.
func Exec(argv []string) error {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	return syscall.Exec(path, argv, os.Environ()) // #nosec G204 -- the container's own command line after LEVEL (the image's ENTRYPOINT and CMD), which already chooses what it runs; the process replaces itself, same user and environment, no shell
}
