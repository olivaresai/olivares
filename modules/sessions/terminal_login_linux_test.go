// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// A person's terminal is a login shell, so it reads the system's profile (/etc/profile and
// /etc/profile.d, where the server's shell profile is installed) on every distribution. An
// interactive shell that is not a login reads only ~/.bashrc on AlmaLinux, and a person's new
// home has none.
func TestTerminalShellIsALoginShell(t *testing.T) {
	m := New()
	spec := m.terminalSpec(&resolvedWorkspace{rootReal: t.TempDir()}, t.TempDir())
	if !slices.Equal(spec.Args, []string{"-l"}) {
		t.Fatalf("the terminal starts %s with %q, want a login shell (-l)", spec.Program, spec.Args)
	}
	if !strings.HasSuffix(spec.Program, "bash") {
		t.Skip("this host has no bash; the terminal starts " + spec.Program)
	}
	// The shell started with these arguments says it is a login shell.
	out, err := exec.Command(spec.Program, append(slices.Clone(spec.Args), "-c", "shopt -q login_shell && echo login")...).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "login" {
		t.Fatalf("%s %q: %v %q, want it to report a login shell", spec.Program, spec.Args, err, out)
	}
}
