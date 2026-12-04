// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import (
	"os/exec"
	"testing"
)

// inTestView is pid itself: without Linux there is no private view of processes, so a
// session numbers its processes as this test does.
func inTestView(_ *testing.T, _, pid int) int { return pid }

// Without a process-tree guard, setup must refuse a mode that could leave detached
// descendants behind. Ordinary sessions keep their existing process-group behavior.
func TestWatchEngineRefusesUnconfirmedSetupCleanup(t *testing.T) {
	if _, err := watchEngine(exec.Command("/bin/true"), true); err == nil {
		t.Fatal("setup cleanup without a process-tree guard was accepted")
	}
	if _, err := watchEngine(exec.Command("/bin/true"), false); err != nil {
		t.Fatalf("ordinary session guard behavior changed: %v", err)
	}
}
