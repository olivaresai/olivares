// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The agent tools' children, the server's (confinedToolCommand) and the host administrator's
// (adminToolCommand), are built with the cover of the data directory's folders of homes: a tool's
// login given Bruno's own-key home does not find Ana's beside it by its path, and keeps its own.
func TestTheToolChildrenAreBuiltWithTheDataDirectorysCover(t *testing.T) {
	confine.RequireLandlock(t, 0)
	if err := confine.MountsUnavailable(); err != nil {
		if os.Getenv("OLIVARES_TEST_REQUIRE_CONFINEMENT") == "1" {
			t.Fatalf("this host has no mount namespaces: %v", err)
		}
		t.Skipf("this host has no mount namespaces: %v", err)
	}
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	homes := filepath.Join(data, sessions.ProfileHomesDirName)
	ana, bruno := filepath.Join(homes, "ppf_ana"), filepath.Join(homes, "ppf_bruno")
	for _, dir := range []string{filepath.Join(ana, ".claude"), filepath.Join(bruno, ".claude")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const probe = `for p in "$@"; do if [ -e "$p" ]; then echo "reached $p"; else echo "absent $p"; fi; done`
	for name, build := range map[string]func(string) func(context.Context, []string, []string, string, ...string) (*exec.Cmd, func(), error){
		"the server's (confinedToolCommand)":          confinedToolCommandFunc,
		"the host administrator's (adminToolCommand)": adminToolCommandFunc,
	} {
		cmd, release, err := build(data)(context.Background(), []string{filepath.Join(bruno, ".claude")}, nil, "/bin/sh", "-c", probe, "probe", ana, filepath.Join(bruno, ".claude"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out, err := cmd.Output()
		release()
		if err != nil {
			t.Fatalf("%s ran: %v", name, err)
		}
		got := string(out)
		if !strings.Contains(got, "absent "+ana) || !strings.Contains(got, "reached "+filepath.Join(bruno, ".claude")) {
			t.Errorf("%s: %s; want Ana's home absent and its own reached", name, got)
		}
	}
}

// A model server the engine runs names a SELinux domain of its own (agenttoolsapi startModelServer), which the helper
// enters for its exec of the program; a tool's login, probe or Ollama names none.
func TestAToolChildEntersTheDomainItsStartNames(t *testing.T) {
	confine.RequireLandlock(t, 0)
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		ctx  context.Context
		want bool
	}{
		"a model server": {confine.WithExecDomain(t.Context(), confine.ModelServerDomain), true},
		"any other tool": {t.Context(), false},
	} {
		cmd, release, err := confinedToolCommand(data)(tc.ctx, []string{t.TempDir()}, nil, "/bin/true")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		release()
		if got := strings.Contains(strings.Join(cmd.Args, " "), `"ExecDomain":"`+confine.ModelServerDomain+`"`); got != tc.want {
			t.Errorf("%s: the helper names the model servers' domain: %v, want %v", name, got, tc.want)
		}
	}
}

func confinedToolCommandFunc(dataDir string) func(context.Context, []string, []string, string, ...string) (*exec.Cmd, func(), error) {
	return confinedToolCommand(dataDir)
}

func adminToolCommandFunc(dataDir string) func(context.Context, []string, []string, string, ...string) (*exec.Cmd, func(), error) {
	f := adminToolCommand(dataDir)
	return func(ctx context.Context, rw, ro []string, program string, args ...string) (*exec.Cmd, func(), error) {
		cmd, err := f(ctx, rw, ro, program, args...)
		return cmd, func() {}, err
	}
}
