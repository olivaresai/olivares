// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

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

// On a host without Landlock a terminal in a folder with read-only sub-paths or a no-delete
// mount took the branch that holds them, which refuses the launch with a plain error: a 500.
// Every launch such a host refuses answers the 502 that names the fix. The confine
// package's own test pins that each branch refuses with ModeNone there.
func TestEveryLaunchAHostWithoutLandlockRefusesAnswers502(t *testing.T) {
	saved := confineCommand
	t.Cleanup(func() { confineCommand = saved })
	confineCommand = func(context.Context, confine.Policy, bool, *os.File, []confine.ReadFile, []*os.File, []string, []confine.ReadFile, string, string, ...string) (*exec.Cmd, confine.State, error) {
		return nil, confine.State{Mode: confine.ModeNone, Reason: "Landlock is not enabled"}, errors.New("Landlock is not enabled")
	}
	held, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	folder := t.TempDir()
	const want = "this server cannot confine sessions; enable Landlock on the engine host and run olivares doctor; the session was not started"
	for name, spec := range map[string]LaunchSpec{
		"read-only sub-paths": {ConfinementFiles: []*os.File{held}},
		"no-delete mount":     {ConfinementNoDelete: []string{folder}},
		"named domain":        {ConfinementExecDomain: confine.TerminalDomain},
	} {
		for _, required := range []bool{true, false} {
			spec.Program, spec.Dir = "/bin/sh", folder
			spec.Confinement = &confine.Policy{ReadWrite: []string{folder}}
			spec.ConfinementRequired = required
			_, _, _, _, err := NewProcRunner().(*procRunner).command(t.Context(), &spec)
			var re *runErr
			if !errors.As(err, &re) || re.status != http.StatusBadGateway || re.msg != want {
				t.Errorf("%s (required=%v): %v, want 502 %q", name, required, err, want)
			}
		}
	}
}
