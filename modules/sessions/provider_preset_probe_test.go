// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

func TestCodexNativeSandboxProbeKeepsOrRefusesBeforeFallback(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux native sandbox")
	}
	for _, tc := range []struct {
		name                       string
		fixture                    codexFixture
		mode                       string
		confined, refuse, fallback bool
		network                    bool
	}{
		{"native available", codexFixture{}, "default", false, false, false, false},
		{"native available under OS confinement", codexFixture{}, "default", true, false, false, false},
		{"native unavailable without OS policy", codexFixture{SandboxExit: 1}, "default", false, true, false, false},
		{"interrupted probe", codexFixture{SandboxSignal: true}, "default", true, true, false, false},
		{"read-only never widens", codexFixture{SandboxExit: 1}, "plan", true, true, false, false},
		{"fallback requires OS confinement", codexFixture{SandboxExit: 1}, "default", true, false, true, false},
		// A record-bound launch probes under its own network boundary, within the
		// probe's time limit.
		{"fallback under the network boundary", codexFixture{SandboxExit: 1}, "default", true, false, true, true},
	} {
		// A server with Podman or Docker installed routes its launches (containerRouter).
		for _, containers := range []bool{false, true} {
			name := tc.name
			if containers {
				name += ", with a container runtime installed"
			}
			t.Run(name, func(t *testing.T) {
				if tc.confined {
					confine.RequireLandlock(t, 0)
				}
				if tc.network && os.Getenv("OLIVARES_TEST_EGRESS_ENFORCE") != "1" {
					t.Skip("OLIVARES_TEST_EGRESS_ENFORCE=1 is not set: the host must allow user and network namespaces")
				}
				m, _, _, profile := codexHarness(t, AuthSourceAccountHome)
				if containers {
					m.rt.Runner = NewRunnerWithContainers(m.rt.Runner, ContainerRuntime{Path: "/usr/bin/podman"})
				}
				setCodexFixture(t, profile, tc.fixture)
				p := CreateRunParams{PermissionMode: tc.mode, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverCodex}}
				spec := LaunchSpec{Program: os.Args[0], Dir: t.TempDir(), Env: []EnvVar{{Name: envCodexHome, Value: profile.ConfigHome}, {Name: envUserHome, Value: profile.UserHome}}}
				if tc.confined {
					spec.Confinement = &confine.Policy{ReadWrite: []string{spec.Dir, profile.ConfigHome, profile.UserHome}, ReadOnly: []string{os.Args[0]}}
				}
				if tc.network {
					spec.NetworkPolicy = &egress.Policy{Providers: []string{"https://127.0.0.1:44399/v1"}} // no DNS lookup, no privileged port
				}
				err := m.prepareCodexSandbox(t.Context(), &p, &spec)
				if (err != nil) != tc.refuse || p.codexSandboxFallback != tc.fallback {
					t.Fatalf("error=%v fallback=%v", err, p.codexSandboxFallback)
				}
				if tc.fallback && (!spec.ConfinementRequired || !strings.Contains(strings.Join(spec.Args, " "), "danger-full-access")) {
					t.Fatal("fallback lost required confinement or native setting")
				}
				// The commands of a session the server confines may not read Codex's home, where its shell snapshot lives.
				if snapshotOff := slices.Contains(spec.Args, "features.shell_snapshot=false"); snapshotOff != tc.fallback {
					t.Fatalf("shell snapshot off = %v on a launch whose fallback = %v: %v", snapshotOff, tc.fallback, spec.Args)
				}
			})
		}
	}
}

// A session in a container of its own is not started by the native runner, so nothing of it is
// checked on the host.
func TestCodexInAContainerIsNotCheckedOnTheHost(t *testing.T) {
	m, _, _, profile := codexHarness(t, AuthSourceAccountHome)
	setCodexFixture(t, profile, codexFixture{SandboxExit: 1})
	m.rt.Runner = NewRunnerWithContainers(m.rt.Runner, ContainerRuntime{Path: "/usr/bin/podman"})
	p := CreateRunParams{PermissionMode: "default", ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverCodex}}
	spec := LaunchSpec{Program: os.Args[0], Dir: t.TempDir(), Isolation: IsolationContainer, Env: []EnvVar{{Name: envCodexHome, Value: profile.ConfigHome}, {Name: envUserHome, Value: profile.UserHome}}}
	if err := m.prepareCodexSandbox(t.Context(), &p, &spec); err != nil || p.codexSandboxFallback {
		t.Fatalf("error=%v fallback=%v", err, p.codexSandboxFallback)
	}
}

// Under the Olivares SELinux policy the engine does not run Codex's sandbox check: SELinux refuses Codex re-running
// itself (N-TOOL-PROGRAM-RUN), so the check could only fail, and log that refusal at every session. The launch takes the
// answer a failed check gives: the engine's own confinement where the host enforces it, a refusal otherwise and for the
// read-only preset. The fixture's native sandbox would succeed, so a check that still ran would keep it.
func TestCodexUnderTheSELinuxPolicyIsNotAskedForItsNativeSandbox(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux native sandbox")
	}
	for _, tc := range []struct {
		name                       string
		mode                       string
		confined, refuse, fallback bool
	}{
		{"the engine confines the session", "default", true, false, true},
		{"refused where the host cannot confine it", "default", false, true, false},
		{"read-only never widens", "plan", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.confined {
				confine.RequireLandlock(t, 0)
			}
			labeledHost(t, "olivares_workspace_t", true)
			m, _, _, profile := codexHarness(t, AuthSourceAccountHome)
			setCodexFixture(t, profile, codexFixture{})
			p := CreateRunParams{PermissionMode: tc.mode, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverCodex}}
			spec := LaunchSpec{Program: os.Args[0], Dir: t.TempDir(), Env: []EnvVar{{Name: envCodexHome, Value: profile.ConfigHome}, {Name: envUserHome, Value: profile.UserHome}}}
			if tc.confined {
				spec.Confinement = &confine.Policy{ReadWrite: []string{spec.Dir, profile.ConfigHome, profile.UserHome}, ReadOnly: []string{os.Args[0]}}
			}
			err := m.prepareCodexSandbox(t.Context(), &p, &spec)
			if (err != nil) != tc.refuse || p.codexSandboxFallback != tc.fallback {
				t.Fatalf("error=%v fallback=%v", err, p.codexSandboxFallback)
			}
			if tc.fallback && (!spec.ConfinementRequired || !strings.Contains(strings.Join(spec.Args, " "), "danger-full-access")) {
				t.Fatal("fallback lost required confinement or native setting")
			}
			// The commands of a session the server confines may not read Codex's home, where its shell snapshot lives.
			if snapshotOff := slices.Contains(spec.Args, "features.shell_snapshot=false"); snapshotOff != tc.fallback {
				t.Fatalf("shell snapshot off = %v on a launch whose fallback = %v: %v", snapshotOff, tc.fallback, spec.Args)
			}
		})
	}
}

// A sandbox check that is slow but healthy, as on a loaded server of the documented minimum, keeps the
// session: on a 2-vCPU host under load the probe measured up to 1.7 s, and under -race up to 11 s.
func TestASlowCodexSandboxCheckStillStartsTheSession(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux native sandbox")
	}
	m, _, _, profile := codexHarness(t, AuthSourceAccountHome)
	setCodexFixture(t, profile, codexFixture{SandboxDelayMillis: 4000})
	p := CreateRunParams{PermissionMode: "default", ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverCodex}}
	spec := LaunchSpec{Program: os.Args[0], Dir: t.TempDir(), Env: []EnvVar{{Name: envCodexHome, Value: profile.ConfigHome}, {Name: envUserHome, Value: profile.UserHome}}}
	if err := m.prepareCodexSandbox(t.Context(), &p, &spec); err != nil {
		t.Fatalf("a sandbox check that answered in 4 s refused the session: %v", err)
	}
	if p.codexSandboxFallback {
		t.Fatal("a healthy native sandbox fell back")
	}
}

// A sandbox check that runs out of its time refuses the session and names the step that did not finish: the
// network boundary, or the tool's own run after the boundary was ready.
func TestACodexSandboxCheckPastItsLimitNamesTheStep(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux native sandbox")
	}
	for _, tc := range []struct {
		name    string
		limit   time.Duration
		delay   int
		network bool
		want    string
	}{
		{"the tool's run", 500 * time.Millisecond, 3000, false, "Codex sandbox check: the check did not finish within 500ms; the session was not started"},
		{"the tool's run under the network boundary", 5 * time.Second, 8000, true, "Codex sandbox check: the check did not finish within 5s (its network boundary was ready after "},
		{"the network boundary", time.Nanosecond, 0, true, "Codex sandbox check: the session's network boundary was not ready within 1ns; the session was not started"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.network {
				confine.RequireLandlock(t, 0)
				if os.Getenv("OLIVARES_TEST_EGRESS_ENFORCE") != "1" {
					t.Skip("OLIVARES_TEST_EGRESS_ENFORCE=1 is not set: the host must allow user and network namespaces")
				}
			}
			limit := codexSandboxProbeLimit
			codexSandboxProbeLimit = tc.limit
			t.Cleanup(func() { codexSandboxProbeLimit = limit })
			m, _, _, profile := codexHarness(t, AuthSourceAccountHome)
			setCodexFixture(t, profile, codexFixture{SandboxDelayMillis: tc.delay})
			p := CreateRunParams{PermissionMode: "default", ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverCodex}}
			spec := LaunchSpec{Program: os.Args[0], Dir: t.TempDir(), Env: []EnvVar{{Name: envCodexHome, Value: profile.ConfigHome}, {Name: envUserHome, Value: profile.UserHome}}}
			if tc.network {
				spec.Confinement = &confine.Policy{ReadWrite: []string{spec.Dir, profile.ConfigHome, profile.UserHome}, ReadOnly: []string{os.Args[0]}}
				spec.NetworkPolicy = &egress.Policy{Providers: []string{"https://127.0.0.1:44399/v1"}} // no DNS lookup, no privileged port
			}
			err := m.prepareCodexSandbox(t.Context(), &p, &spec)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
			if p.codexSandboxFallback {
				t.Fatal("a check that ran out of time fell back")
			}
		})
	}
}

func TestCodexSandboxProbeKeepsNetworkBoundaryFailure(t *testing.T) {
	launchErr := networkBoundaryErr(errors.New("namespace fixture"))
	err := codexSandboxReadinessError(context.Background(), launchErr, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "network boundary could not be set up") || !strings.Contains(err.Error(), "namespace fixture") {
		t.Fatalf("the probe hid its network boundary failure: %v", err)
	}
}

func TestCodexSandboxUnreapedProbeKeepsProcessForLaunchCustody(t *testing.T) {
	proc := &fakeProc{}
	err := codexSandboxStopError(proc, ErrChildNotReaped, nil)
	var probeErr *codexSandboxLaunchError
	if !errors.As(err, &probeErr) || probeErr.proc != proc {
		t.Fatalf("probe error = %#v, want its unreaped process", err)
	}
	if got := launchPreparationProcess(err); got != proc {
		t.Fatalf("launch preparation returned %v, want the unreaped probe for caller custody", got)
	}
}

// The run's origin is the first process OnStart reports. The probe is a copy of the
// session's spec, but it is not the session: reporting it would bind the origin to a
// process that exits at once, and refuse the real child at the engine's own endpoints.
func TestTheCodexSandboxProbeIsNotToldAsTheRunsFirstProcess(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux native sandbox")
	}
	m, _, _, profile := codexHarness(t, AuthSourceAccountHome)
	p := CreateRunParams{PermissionMode: "default", ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverCodex}}
	// A stand-in codex that leaves a mark when it is run, so the test knows the probe launched.
	dir := t.TempDir()
	ran := dir + "/probe-ran"
	program := dir + "/codex"
	if err := os.WriteFile(program, []byte("#!/bin/sh\n: > "+ran+"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var told []int
	spec := LaunchSpec{
		Program: program, Dir: dir,
		Env:     []EnvVar{{Name: envCodexHome, Value: profile.ConfigHome}, {Name: envUserHome, Value: profile.UserHome}},
		OnStart: func(pid int) { told = append(told, pid) },
	}
	if err := m.prepareCodexSandbox(t.Context(), &p, &spec); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ran); err != nil {
		t.Fatalf("the probe did not run, so the test proves nothing: %v", err)
	}
	if len(told) != 0 {
		t.Fatalf("the Codex sandbox probe told its own process %v as the run's before the run's child started", told)
	}
	if spec.OnStart == nil {
		t.Fatal("the session's own launch lost its OnStart: the run's origin would never learn the child")
	}
}

func TestProviderPresetRetainsConfiguredCodexGranularControls(t *testing.T) {
	granular := &CodexGranularApproval{MCPElicitations: true, Rules: true, SandboxApproval: true, RequestPermissions: true, SkillApproval: true}
	d := codexDriver{policy: CodexPolicy{Approval: CodexApprovalPolicy{Granular: granular}}}
	for _, preset := range []string{PresetReadOnly, PresetAsk, PresetEditsOnly, PresetEditsAndCommands, PresetFull} {
		policy := d.launchPolicy(preset, false)
		if policy.Approval.Granular != granular || policy.Approval.Mode != "" {
			t.Fatalf("%s discarded typed policy: %+v", preset, policy)
		}
	}
}

type presetMCPFailure struct{ t *testing.T }

func (f presetMCPFailure) ConfigureSessionMCP(ctx context.Context, _ model.TenantID, _, _ string, _ *LaunchSpec) (func(), error) {
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > sessionLaunchSetupTimeout {
		f.t.Error("MCP setup has no bounded deadline")
	}
	return nil, errors.New("fixture-secret-from-lower-trust-setup")
}

func TestProviderLaunchSetupFailureNamesSafeStageAndIsBounded(t *testing.T) {
	m := New()
	m.SessionMCP = presetMCPFailure{t}
	p, spec := CreateRunParams{ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude}}, LaunchSpec{}
	stage, err := m.prepareSessionLaunch(t.Context(), t.Context(), model.TenantID("fixture"), "run", &p, &spec)
	if err == nil {
		t.Fatal("a session MCP setup failure did not refuse the launch")
	}
	refusal := launchFailedErr(stage, err).Error()
	if !strings.Contains(refusal, "session MCP setup") || strings.Contains(refusal, "fixture-secret") {
		t.Fatalf("unsafe or unhelpful refusal: %s", refusal)
	}
}

// queuedMCP is a session MCP source whose store read waits its turn behind the
// other launches on the engine's one store connection, then succeeds.
type queuedMCP struct{ wait time.Duration }

func (f queuedMCP) ConfigureSessionMCP(ctx context.Context, _ model.TenantID, _, _ string, _ *LaunchSpec) (func(), error) {
	select {
	case <-time.After(f.wait):
		return func() {}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// A start that queues behind a burst of other starts is slow, not refused: the
// store read of a setup waited 4 s on a disk under sync load, and a burst can
// wait longer than the 5 s this deadline used to be.
func TestProviderLaunchSetupWaitsBehindOtherLaunches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New()
		m.SessionMCP = queuedMCP{wait: 20 * time.Second}
		p, spec := CreateRunParams{ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude}}, LaunchSpec{}
		stage, err := m.prepareSessionLaunch(t.Context(), t.Context(), model.TenantID("fixture"), "run", &p, &spec)
		if err != nil {
			t.Fatalf("a setup that queued 20 s was refused at %q: %v", stage, err)
		}
	})
}

// The wait stays bounded: a setup that never answers is refused at the deadline.
func TestProviderLaunchSetupStillRefusesAtTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New()
		m.SessionMCP = queuedMCP{wait: 24 * time.Hour}
		p, spec := CreateRunParams{ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude}}, LaunchSpec{}
		start := time.Now()
		stage, err := m.prepareSessionLaunch(t.Context(), t.Context(), model.TenantID("fixture"), "run", &p, &spec)
		if !errors.Is(err, context.DeadlineExceeded) || stage != "session MCP setup" || time.Since(start) != sessionLaunchSetupTimeout {
			t.Fatalf("stage=%q err=%v after %v, want a refusal at %v", stage, err, time.Since(start), sessionLaunchSetupTimeout)
		}
	})
}

// The deadline derives from the create request: a request the client abandoned
// stops the setup at once, not at the deadline.
func TestProviderLaunchSetupStopsWhenTheRequestIsCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New()
		m.SessionMCP = queuedMCP{wait: 24 * time.Hour}
		p, spec := CreateRunParams{ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude}}, LaunchSpec{}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(10*time.Second, cancel)
		start := time.Now()
		stage, err := m.prepareSessionLaunch(ctx, t.Context(), model.TenantID("fixture"), "run", &p, &spec)
		if !errors.Is(err, context.Canceled) || stage != "session MCP setup" || time.Since(start) != 10*time.Second {
			t.Fatalf("stage=%q err=%v after %v, want a canceled setup at 10s", stage, err, time.Since(start))
		}
	})
}
