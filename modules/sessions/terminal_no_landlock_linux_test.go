// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A terminal on a node that cannot confine is refused with the one sentence that names the
// fix, never started unconfined (S9). The module is wired as the engine wires it
// (sessions.WithConfinement(protect, true), cmd/olivares/sessionruntime.go); the host's lack
// of Landlock is faked at the same seam TestEveryLaunchAHostWithoutLandlockRefusesAnswers502
// uses. The session half, against the kernel's own refusal, is
// TestSessionLaunchWithoutLandlockCannotReadEngineData in cmd/olivares.
func TestTerminalOnANodeWithoutLandlockIsRefusedWithOneSentence(t *testing.T) {
	saved := confineCommand
	t.Cleanup(func() { confineCommand = saved })
	asked := false
	confineCommand = func(context.Context, confine.Policy, bool, *os.File, []confine.ReadFile, []*os.File, []string, []confine.ReadFile, string, string, ...string) (*exec.Cmd, confine.State, error) {
		asked = true
		return nil, confine.State{Mode: confine.ModeNone, Reason: "Landlock is not enabled"}, errors.New("Landlock is not enabled")
	}

	m, _, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{t.TempDir()}, true))
	m.UseAccountsRoot(t.TempDir()) // the person's home is there: only confinement is missing
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})

	term, err := m.startTerminal(context.Background(), tenant, folder.WorkspaceRef, terminalWho1, 24, 80)
	if err == nil {
		term.close("test")
		t.Fatal("a shell started on a node that cannot confine")
	}
	if !asked {
		t.Fatalf("the terminal was refused before its confinement was asked (%v): this test does not reach the S9 path", err)
	}
	const want = "this server cannot confine sessions; enable Landlock on the engine host and run olivares doctor; the session was not started"
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusBadGateway || re.msg != want {
		t.Fatalf("refusal = %v, want 502 %q", err, want)
	}
	if open := m.terminals.listOf(tenant, folder.WorkspaceRef, terminalWho1); len(open) != 0 {
		t.Fatalf("the refused terminal is listed: %d", len(open))
	}
}
