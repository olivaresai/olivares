// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// OpenCode 2 refuses OpenCode 1's acp flags ("Unrecognized flag: --hostname / --cwd / --port
// in command opencode acp", and --log-level ERROR, measured on 2.2.0 and 2.4.5): its launch
// is the bare acp, whose private server opens no ACP port. A 1.x release, and a program whose
// version was not read, keep the 1.x form.
func TestOpenCodeLaunchArgsFollowTheRelease(t *testing.T) {
	t.Parallel()
	d := NewOpenCodeDriver()
	for _, version := range []string{"opencode v2.4.5", "2.2.0", "opencode v2.3.2"} {
		if got := d.LaunchArgs(DriverLaunch{WorkDir: "/srv/work", OwnNetwork: true, ToolVersion: version}); !slices.Equal(got, []string{"acp"}) {
			t.Errorf("%s: argv %q, want acp alone", version, got)
		}
	}
	for _, version := range []string{"1.19.6", "", "unknown"} {
		got := d.LaunchArgs(DriverLaunch{WorkDir: "/srv/work", OwnNetwork: true, ToolVersion: version})
		want := []string{"acp", "--hostname", "127.0.0.1", "--print-logs", "--log-level", "ERROR", "--cwd", "/srv/work", "--port", "4096"}
		if !slices.Equal(got, want) {
			t.Errorf("%q: argv %q, want %q", version, got, want)
		}
	}
}

// A session of OpenCode 2 is held to the same hosts as one of 1.x, and reaches its own
// loopback directly: its private server takes a port it picks at start, which no pinned
// port names, and 2.2.0 sends its own calls to that server through the proxy otherwise
// ("OpenCode server is unavailable", measured behind a refusing proxy).
func TestOpenCode2SessionsReachTheirOwnLoopback(t *testing.T) {
	m := New(WithConfinement([]string{"/srv/olivares"}, false), WithProviderDriver(NewOpenCodeDriver()))
	home := &ProviderHomeSnapshot{Driver: providerDriverOpenCode, AuthSource: AuthSourceAccountHome, ConfigHome: "/homes/p/config", UserHome: "/homes/p/user"}
	for _, tc := range []struct {
		model string
		cred  Credential
		hosts []string
	}{
		{"opencode/glm-5.3-flash-free", Credential{}, []string{"https://opencode.ai"}},
		{"claude-sonnet-5-5", Credential{bound: BoundProvider{Kind: ProviderKindAnthropic, Endpoint: "https://api.anthropic.com"}}, []string{"https://api.anthropic.com"}},
	} {
		p := CreateRunParams{WorkspaceDir: "/srv/work", Model: tc.model, ProviderHome: home, resolvedVersion: "opencode v2.4.5"}
		spec := m.childSpec(p, childDecision{cred: tc.cred})
		if !slices.Equal(spec.Args, []string{"acp"}) {
			t.Fatalf("%s: argv %q", tc.model, spec.Args)
		}
		got := spec.NetworkPolicy
		if got == nil || !got.Loopback || len(got.LoopbackPorts) != 0 || !slices.Equal(got.Providers, tc.hosts) {
			t.Fatalf("%s: policy %+v, want its hosts and its own loopback", tc.model, got)
		}
		p.resolvedVersion = "1.19.6"
		if old := m.childSpec(p, childDecision{cred: tc.cred}).NetworkPolicy; old == nil || old.Loopback || !slices.Equal(old.LoopbackPorts, []int{openCodeACPPort}) {
			t.Fatalf("%s on 1.19.6: policy %+v, want port 4096 alone", tc.model, old)
		}
	}
}

// The launch reads the release of the program it runs once per file: the profile's own
// probe when it ran one, else the engine's probe, kept until the file at that path changes.
// A probe that fails, or a tool whose releases all take one form, reads nothing.
func TestLaunchReleaseIsReadOncePerFile(t *testing.T) {
	program := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	calls, answer := 0, "opencode v2.4.5"
	var fail error
	probe := func(_ context.Context, driver, path string) (ProbedProgram, error) {
		calls++
		info, err := os.Stat(path)
		if err != nil {
			return ProbedProgram{}, err
		}
		return ProbedProgram{Path: path, Info: info, Version: answer}, fail
	}
	m := New(WithToolBinaries(func(context.Context, string) ([]string, error) { return nil, nil }, probe))
	identity := func() os.FileInfo {
		info, err := os.Stat(program)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	ctx := t.Context()
	if got := m.launchRelease(ctx, providerDriverOpenCode, program, identity(), nil); got != "opencode v2.4.5" || calls != 1 {
		t.Fatalf("first read %q after %d probes", got, calls)
	}
	if got := m.launchRelease(ctx, providerDriverOpenCode, program, identity(), nil); got != "opencode v2.4.5" || calls != 1 {
		t.Fatalf("second read %q after %d probes, want the kept answer", got, calls)
	}
	// An update at the same path is a new file.
	answer = "1.19.6"
	if err := os.WriteFile(program, []byte("#!/bin/sh\n# 1.19.6\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(program, time.Now().Add(time.Minute), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := m.launchRelease(ctx, providerDriverOpenCode, program, identity(), nil); got != "1.19.6" || calls != 2 {
		t.Fatalf("after an update %q after %d probes", got, calls)
	}
	// The profile's probe answers for its own launch.
	if got := m.launchRelease(ctx, providerDriverOpenCode, program, identity(), &ProbedProgram{Version: "opencode v2.2.0"}); got != "opencode v2.2.0" || calls != 2 {
		t.Fatalf("profile probe %q after %d probes", got, calls)
	}
	if got := m.launchRelease(ctx, providerDriverClaude, program, identity(), nil); got != "" || calls != 2 {
		t.Fatalf("Claude Code %q after %d probes, want nothing read", got, calls)
	}
	fail = errors.New("no answer")
	other := filepath.Join(filepath.Dir(program), "opencode-other")
	if err := os.WriteFile(other, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(other)
	if got := m.launchRelease(ctx, providerDriverOpenCode, other, info, nil); got != "" {
		t.Fatalf("a failed probe read %q", got)
	}
}
