// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/driverfacts"
)

// versionRead answers the engine's one --version read of an OpenCode program
// (tool_release.go) as OpenCode 1.19.6 does, for a toolCommand hook that stands for the
// tool's status command: that read is not a status read, and no count of them includes it.
func versionRead(ctx context.Context, args []string) (*exec.Cmd, bool) {
	if len(args) == 1 && args[0] == "--version" {
		return exec.CommandContext(ctx, "/bin/sh", "-c", "echo 1.19.6"), true
	}
	return nil, false
}

// The release of a tool whose later releases change their command line is read from the
// program once per file, confined, and read again when the file at that path changes; a
// program that does not answer keeps the first forms; any other tool is never asked.
func TestToolReleaseIsReadOncePerFile(t *testing.T) {
	m, err := New(t.Context(), toolinstall.NewEngine(toolinstall.NewCatalog(), toolinstall.EngineOptions{}), filepath.Join(t.TempDir(), "tools"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	dir := t.TempDir()
	log := filepath.Join(dir, "runs")
	program := filepath.Join(dir, "opencode")
	write := func(version string) {
		t.Helper()
		script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\n[ \"$1\" = --version ] && echo '" + version + "'\n"
		if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	runs := func() int {
		body, _ := os.ReadFile(log)
		return strings.Count(string(body), "--version")
	}
	write("opencode v2.4.5")
	for range 3 {
		if got := m.release(t.Context(), "opencode", program); got != "opencode v2.4.5" {
			t.Fatalf("release = %q", got)
		}
	}
	if runs() != 1 {
		t.Fatalf("--version ran %d times for one file", runs())
	}
	if f := m.facts(t.Context(), "opencode", program); !driverfacts.AtLeast("2.4.5", driverfacts.OpenCode2) || f.StatusArgs[len(f.StatusArgs)-1] != "json" {
		t.Fatalf("OpenCode 2's facts: status %v", f.StatusArgs)
	}
	later := time.Now().Add(time.Minute)
	write("1.19.6")
	if err := os.Chtimes(program, later, later); err != nil {
		t.Fatal(err)
	}
	if got := m.release(t.Context(), "opencode", program); got != "1.19.6" || runs() != 2 {
		t.Fatalf("after an update: release %q, %d runs", got, runs())
	}
	if f := m.facts(t.Context(), "opencode", program); strings.Join(f.StatusArgs, " ") != "auth list" {
		t.Fatalf("OpenCode 1's facts: status %v", f.StatusArgs)
	}
	if got := m.release(t.Context(), "claude", program); got != "" || runs() != 2 {
		t.Fatalf("Claude Code: release %q, %d runs; want none read", got, runs())
	}
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(program, later.Add(time.Minute), later.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := m.release(t.Context(), "opencode", program); got != "" {
		t.Fatalf("a program that does not answer: release %q", got)
	}
}

func TestToolReleasePreservesPathForEnvShebangTools(t *testing.T) {
	m, err := New(t.Context(), toolinstall.NewEngine(toolinstall.NewCatalog(), toolinstall.EngineOptions{}), filepath.Join(t.TempDir(), "tools"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	binDir := t.TempDir()
	interpName := "olivares-test-node-interp"
	interpPath := filepath.Join(binDir, interpName)
	if err := os.WriteFile(interpPath, []byte("#!/bin/sh\nexec /bin/sh \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	program := filepath.Join(t.TempDir(), "opencode")
	script := "#!/usr/bin/env " + interpName + "\n[ \"$1\" = --version ] && echo 'opencode v2.5.0'\n"
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := m.release(t.Context(), "opencode", program); got != "opencode v2.5.0" {
		t.Fatalf("env-shebang tool release = %q, want %q", got, "opencode v2.5.0")
	}
}
