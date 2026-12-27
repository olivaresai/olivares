// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package agenttoolsapi

import (
	"os/exec"
	"syscall"
)

// configureSignInChildProcess starts the sign-in child in its own session (Setsid,
// making it both session leader and process-group leader) so no process in the engine's
// session can join its process group and cancellation stops only its process group.
func configureSignInChildProcess(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = false
	cmd.SysProcAttr.Setsid = true
	if cmd.Cancel != nil {
		prevCancel := cmd.Cancel
		cmd.Cancel = func() error {
			if cmd.Process != nil && cmd.Process.Pid > 0 {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			return prevCancel()
		}
	}
}
