// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package confine

import "syscall"

// Close is a no-op on non-Linux systems where ExecFD is unused.
func (r *ManagedLauncherResult) Close() {
	if r != nil {
		r.ExecFD = -1
	}
}

// SELinuxEnforcingConfined is always false outside Linux.
func SELinuxEnforcingConfined() bool { return false }

// ResolveManagedLauncher leaves launchers unchanged outside Linux (where SELinux
// confinement does not apply).
func ResolveManagedLauncher(program string, argv, env []string, _ ManagedLauncherOptions) (ManagedLauncherResult, error) {
	return ManagedLauncherResult{Program: program, Argv: argv, Env: env, ExecFD: -1}, nil
}

// ExecResolved executes res.Program directly outside Linux.
func ExecResolved(res ManagedLauncherResult) error {
	return syscall.Exec(res.Program, res.Argv, res.Env)
}

// CloseExtraFDsOnExec is a Linux-only default-deny FD close-on-exec helper.
func CloseExtraFDsOnExec(_ ...int) error { return nil }
