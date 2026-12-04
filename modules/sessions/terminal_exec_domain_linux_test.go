// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// On the Olivares Server a person's shell runs in the terminal's own SELinux domain, which the
// policy lets only the confine helper enter by naming it for its exec of the shell. The
// terminal names it; an SFTP session in the same folder does not.
func TestTerminalShellNamesTheTerminalDomainForItsExec(t *testing.T) {
	folder, data := t.TempDir(), t.TempDir()
	m := New(WithConfinement([]string{data}, true))
	ws := &resolvedWorkspace{rootReal: folder}
	spec := m.terminalSpec(ws, t.TempDir())
	if spec.ConfinementExecDomain != confine.TerminalDomain {
		t.Fatalf("the terminal names exec domain %q, want %q", spec.ConfinementExecDomain, confine.TerminalDomain)
	}
	if other := m.folderChildSpec(ws, false).ConfinementExecDomain; other != "" {
		t.Fatalf("a folder child that is not the terminal names exec domain %q", other)
	}
	confine.RequireLandlock(t, 0)
	requireSessionMounts(t)
	spec.Program, spec.Args = "/bin/sh", []string{"-c", "echo started"}
	cmd, env, _, release, err := (&procRunner{}).command(t.Context(), &spec)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if payload := strings.Join(cmd.Args, " "); !strings.Contains(payload, `"ExecDomain":"`+confine.TerminalDomain+`"`) {
		t.Fatalf("the helper's payload does not name the terminal domain: %s", payload)
	}
	// Off the Olivares policy the named domain changes nothing: the shell starts.
	cmd.Dir, cmd.Env = folder, sanitizedEnv(spec.EnvAllow, env)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "started" {
		t.Fatalf("the terminal's shell: %v\n%s", err, out)
	}
}
