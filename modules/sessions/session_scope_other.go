// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import (
	"context"
	"os/exec"
)

// hostStopping is false off Linux: there is no systemd to ask.
func hostStopping(context.Context) bool { return false }

// A transient systemd scope is a Linux feature: off Linux the memory and task
// ceilings are not applied, and there is no runtime directory to keep from a session.
func sessionRuntimeDir() string { return "" }

func sessionScope(_ *exec.Cmd, memoryMax, tasksMax string, _ bool) (state, reason string) {
	if memoryMax == "" && tasksMax == "" {
		return CeilingsOff, ""
	}
	// launchd starts the engine; there is no systemd and no cgroup to give a session a scope.
	return CeilingsMissing, "this system has no systemd and no control groups: no scope gives a session its own ceilings"
}

// handlesScopeEnv is false off Linux: no scope, no environment stage.
func handlesScopeEnv([]string) bool { return false }

func runScopeEnv([]string) int { return 126 }
