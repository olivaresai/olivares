// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

const (
	detectedClaude = "/usr/local/bin/claude"
	managedClaude  = "/srv/olivares/tools/claude/2.1.300/claude"
)

// toolBinaries stands in for the engine's own detection and version probe of a tool.
type toolBinaries struct {
	mu       sync.Mutex
	detected map[string][]string
	probed   []string
	probeErr error
}

func (b *toolBinaries) detect(_ context.Context, driver string) ([]string, error) {
	return b.detected[driver], nil
}

func (b *toolBinaries) probe(_ context.Context, driver, path string) (ProbedProgram, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.probed = append(b.probed, driver+" "+path)
	if b.probeErr != nil {
		return ProbedProgram{}, b.probeErr
	}
	return ProbedProgram{Path: path, Version: "2.1.300 (Claude Code)"}, nil
}

// superadminActor has completed the strongest step-up (AAL3), which satisfies every
// administrative step-up policy.
func superadminActor() auth.Principal {
	return auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true, AAL: auth.AAL3, DisplayName: "root"}
}

func launchTermsHarness(t *testing.T) (*Module, model.TenantID, string, *toolBinaries) {
	t.Helper()
	bins := &toolBinaries{detected: map[string][]string{providerDriverClaude: {detectedClaude, managedClaude}}}
	m, tenant, _, _ := registriesHarness(t, WithToolBinaries(bins.detect, bins.probe))
	return m, tenant, ensureRuntimeTestProfileRef(t, m, tenant), bins
}

// A binary path is chosen only from the executables the engine itself detected for the
// profile's tool, and only by a superadmin. Every change is in the ledger.
func TestProfileBinaryPath_SuperadminChoosesADetectedExecutable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, ref, _ := launchTermsHarness(t)
	root := superadminActor()

	path := detectedClaude
	if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{BinaryPath: &path, WorkGrantActor: testActor()}); statusOf(err) != http.StatusForbidden {
		t.Fatalf("a non-superadmin's binary path: %v, want 403", err)
	}
	for _, bad := range []string{"/tmp/claude", "claude", "/usr/local/bin/../bin/claude", "/usr/local/bin/claude\x00"} {
		bad := bad
		if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{BinaryPath: &bad, WorkGrantActor: root}); statusOf(err) != http.StatusUnprocessableEntity {
			t.Errorf("binary path %q: %v, want 422", bad, err)
		}
	}
	prof, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{BinaryPath: &path, WorkGrantActor: root})
	if err != nil {
		t.Fatal(err)
	}
	if prof.BinaryPath != detectedClaude {
		t.Fatalf("stored binary path = %q, want %q", prof.BinaryPath, detectedClaude)
	}
	if got, err := m.GetProfile(ctx, tenant, ref); err != nil || got.BinaryPath != detectedClaude {
		t.Fatalf("read binary path = %q %v", got.BinaryPath, err)
	}
	none := ""
	if prof, err = m.PatchProfile(ctx, tenant, ref, ProfilePatch{BinaryPath: &none, WorkGrantActor: root}); err != nil || prof.BinaryPath != "" {
		t.Fatalf("clear: %q %v", prof.BinaryPath, err)
	}
	events := acctAuditsOf(t, m, tenant, "sessions.provider_profile.launch_terms")
	if len(events) != 2 {
		t.Fatalf("audit events = %d, want the choice and the clear", len(events))
	}
	if events[0].actor != root.Actor() || events[0].meta["binary_path"] != detectedClaude {
		t.Fatalf("the choice's audit = %+v, want actor %q and the path", events[0], root.Actor())
	}
}

// A Codex profile's executable is chosen as a Claude Code profile's is: by a superadmin,
// from what the engine detected for Codex (never another tool's executable), and it is
// version-probed before each launch of the profile's sessions.
func TestProfileBinaryPath_ACodexProfileRunsItsOwnDetectedExecutable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const managedCodex = "/srv/olivares/tools/codex/0.162.0/codex"
	m, tenant, _, bins := launchTermsHarness(t)
	bins.detected[providerDriverCodex] = []string{"/usr/local/bin/codex", managedCodex}
	codex := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: providerDriverCodex, ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "codex",
	})
	root := superadminActor()
	claude := detectedClaude
	if _, err := m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{BinaryPath: &claude, WorkGrantActor: root}); statusOf(err) != http.StatusUnprocessableEntity {
		t.Fatalf("Claude Code's executable for a Codex profile: %v, want 422", err)
	}
	path := managedCodex
	if _, err := m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{BinaryPath: &path, WorkGrantActor: testActor()}); statusOf(err) != http.StatusForbidden {
		t.Fatalf("a non-superadmin's binary path for a Codex profile: %v, want 403", err)
	}
	if prof, err := m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{BinaryPath: &path, WorkGrantActor: root}); err != nil || prof.BinaryPath != managedCodex {
		t.Fatalf("a Codex profile's binary path = %q %v, want %q", prof.BinaryPath, err, managedCodex)
	}
	stored, err := m.GetProfile(ctx, tenant, codex.Ref)
	if err != nil || stored.BinaryPath != managedCodex {
		t.Fatalf("read the Codex profile's binary path = %q %v", stored.BinaryPath, err)
	}
	// The harness operates no Codex runner, so the launch's policy is read from the stored
	// profile as resolveLaunchProfile reads it (profileSessionPolicy).
	p := CreateRunParams{Isolation: IsolationNative, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverCodex}}
	if err := applySessionPolicy(&p, providerDriverCodex, profileSessionPolicy(stored)); err != nil {
		t.Fatal(err)
	}
	program, err := m.resolveRunProgram(ctx, tenant, p)
	if err != nil || program != managedCodex {
		t.Fatalf("a Codex launch program = %q %v, want %q", program, err, managedCodex)
	}
	if len(bins.probed) != 1 || bins.probed[0] != "codex "+managedCodex {
		t.Fatalf("probes of the Codex launch = %v, want the chosen executable", bins.probed)
	}
}

// Without the engine's detection there is nothing to choose from: refused, never stored.
func TestProfileBinaryPath_RefusedWithoutDetection(t *testing.T) {
	t.Parallel()
	m, tenant, _, _ := registriesHarness(t)
	ref := ensureRuntimeTestProfileRef(t, m, tenant)
	path := detectedClaude
	if _, err := m.PatchProfile(context.Background(), tenant, ref, ProfilePatch{BinaryPath: &path, WorkGrantActor: superadminActor()}); statusOf(err) != http.StatusServiceUnavailable {
		t.Fatalf("binary path with no detection: %v, want 503", err)
	}
}

// The chosen executable is version-probed before each launch; a failed probe, or a path
// the engine no longer detects, refuses the launch instead of running something else.
func TestProfileBinaryPath_ProbedBeforeEachLaunch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, ref, bins := launchTermsHarness(t)
	path := managedClaude
	if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{BinaryPath: &path, WorkGrantActor: superadminActor()}); err != nil {
		t.Fatal(err)
	}
	_, policy, err := m.resolveLaunchProfile(ctx, tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	p := CreateRunParams{Isolation: IsolationNative, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude}}
	if err := applySessionPolicy(&p, providerDriverClaude, policy); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		program, err := m.resolveRunProgram(ctx, tenant, p)
		if err != nil || program != managedClaude {
			t.Fatalf("launch %d program = %q %v, want %q", i, program, err, managedClaude)
		}
		if len(bins.probed) != i || bins.probed[i-1] != "claude "+managedClaude {
			t.Fatalf("probes after launch %d = %v", i, bins.probed)
		}
	}
	bins.probeErr = errors.New("exit status 1")
	if _, err := m.resolveRunProgram(ctx, tenant, p); statusOf(err) != http.StatusServiceUnavailable {
		t.Fatalf("a failed probe: %v, want 503", err)
	}
	bins.probeErr = nil
	bins.detected[providerDriverClaude] = []string{detectedClaude}
	if _, err := m.resolveRunProgram(ctx, tenant, p); statusOf(err) != http.StatusServiceUnavailable {
		t.Fatalf("a path no longer detected: %v, want 503", err)
	}
}

// Launch arguments pass an engine allow-list per tool. A flag that touches permissions,
// sandbox, settings, MCP configuration or extra directories is refused with 422, as is any
// flag the list does not name; every accepted change is audited.
func TestProfileLaunchArgs_AllowListPerTool(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, ref, _ := launchTermsHarness(t)
	actor := testActor()

	for _, bad := range [][]string{
		{"--dangerously-skip-permissions"},
		{"--permission-mode", "bypassPermissions"},
		{"--settings", "/tmp/s.json"},
		{"--setting-sources", "user"},
		{"--mcp-config", "/tmp/mcp.json"},
		{"--strict-mcp-config"},
		{"--add-dir", "/"},
		{"--allowedTools", "Bash"},
		{"--disallowedTools", "Bash"},
		{"--sandbox"},
		{"--max-turns=5"},
		{"--max-turns", "lots"},
		{"--max-turns"},
		{"--fallback-model", "a b"},
		{"--frobnicate"},
		{"plain-word"},
		{"-pc"},
		{"--"},
		{"--max\u2010turns", "5"},
		{"--fallback-model", "--settings"},
		{"--fallback-model=x"},
	} {
		bad := bad
		if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{LaunchArgs: &bad, WorkGrantActor: actor}); statusOf(err) != http.StatusUnprocessableEntity {
			t.Errorf("launch args %q: %v, want 422", bad, err)
		}
	}
	if got, _ := m.GetProfile(ctx, tenant, ref); len(got.LaunchArgs) != 0 {
		t.Fatalf("a refused change was stored: %q", got.LaunchArgs)
	}

	args := []string{"--max-turns", "40", "--fallback-model", "claude-sonnet-5"}
	prof, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{LaunchArgs: &args, WorkGrantActor: actor})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prof.LaunchArgs, args) || !slices.Equal(m.toProfileDTO(prof).LaunchArgs, args) {
		t.Fatalf("stored args = %q, read %q, want %q", prof.LaunchArgs, m.toProfileDTO(prof).LaunchArgs, args)
	}
	_, policy, err := m.resolveLaunchProfile(ctx, tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	p := CreateRunParams{Isolation: IsolationNative}
	if err := applySessionPolicy(&p, providerDriverClaude, policy); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.profileLaunchArgs, args) {
		t.Fatalf("the launch carries %q, want %q", p.profileLaunchArgs, args)
	}
	events := acctAuditsOf(t, m, tenant, "sessions.provider_profile.launch_terms")
	if len(events) != 1 || events[0].actor != actor.Actor() {
		t.Fatalf("audit events = %+v, want one by %q", events, actor.Actor())
	}

	none := []string{}
	if prof, err = m.PatchProfile(ctx, tenant, ref, ProfilePatch{LaunchArgs: &none, WorkGrantActor: actor}); err != nil || len(prof.LaunchArgs) != 0 {
		t.Fatalf("withdraw: %q %v", prof.LaunchArgs, err)
	}
	if got := len(acctAuditsOf(t, m, tenant, "sessions.provider_profile.launch_terms")); got != 2 {
		t.Fatalf("audit events after the withdrawal = %d, want 2", got)
	}

	// A tool whose launch the engine owns end to end allows no argument at all.
	codex := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "codex",
	})
	one := []string{"--max-turns", "5"}
	if _, err := m.PatchProfile(ctx, tenant, codex.Ref, ProfilePatch{LaunchArgs: &one, WorkGrantActor: actor}); statusOf(err) != http.StatusUnprocessableEntity {
		t.Fatalf("a Codex profile's launch args: %v, want 422", err)
	}
}

// A stored argument the current allow-list refuses (a release narrowed it) refuses the
// launch by name instead of passing it on.
func TestProfileLaunchArgs_RecheckedAtLaunch(t *testing.T) {
	t.Parallel()
	p := CreateRunParams{Isolation: IsolationNative}
	policy := sessionPolicy{launchArgs: []string{"--dangerously-skip-permissions"}}
	if err := applySessionPolicy(&p, providerDriverClaude, policy); statusOf(err) != http.StatusUnprocessableEntity {
		t.Fatalf("a stored forbidden flag at launch: %v, want 422", err)
	}
}

// Telling the engine to run a host executable asks for the administrative step-up, as
// probing one through Detect does. A refusal stores and audits nothing; withdrawing the
// choice needs no step-up. A service principal is never a superadmin here.
func TestProfileBinaryPath_AsksForTheStepUp(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, ref, _ := launchTermsHarness(t)
	path := detectedClaude
	password := superadminActor()
	password.AAL = auth.AAL1 // no step-up done; with no policy read, the strict one stands
	_, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{BinaryPath: &path, WorkGrantActor: password})
	var coded *codedRunErr
	if statusOf(err) != http.StatusForbidden || !errors.As(err, &coded) || coded.code != "step_up_required" {
		t.Fatalf("a binary path without the step-up: %v, want 403 step_up_required", err)
	}
	if got, _ := m.GetProfile(ctx, tenant, ref); got.BinaryPath != "" {
		t.Fatalf("a refused choice was stored: %q", got.BinaryPath)
	}
	if n := len(acctAuditsOf(t, m, tenant, "sessions.provider_profile.launch_terms")); n != 0 {
		t.Fatalf("a refused choice was audited (%d events)", n)
	}
	none := ""
	if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{BinaryPath: &none, WorkGrantActor: password}); err != nil {
		t.Fatalf("withdrawing needs no step-up: %v", err)
	}
	token := superadminActor()
	token.Kind = auth.KindToken
	if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{BinaryPath: &path, WorkGrantActor: token}); statusOf(err) != http.StatusForbidden {
		t.Fatalf("an API token's binary path: %v, want 403", err)
	}
}

// The deployment's pin (OLIVARES_SESSION_RUNTIME_*_BIN) is the host's explicit choice and
// wins: a profile cannot set a binary path on a node that pins the tool, and a stored one
// refuses the launch there, naming the variable, rather than being silently ignored.
func TestProfileBinaryPath_TheDeploymentPinWins(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, ref, _ := launchTermsHarness(t)
	path := detectedClaude
	if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{BinaryPath: &path, WorkGrantActor: superadminActor()}); err != nil {
		t.Fatal(err)
	}
	_, policy, err := m.resolveLaunchProfile(ctx, tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	p := CreateRunParams{Isolation: IsolationNative, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude}}
	if err := applySessionPolicy(&p, providerDriverClaude, policy); err != nil {
		t.Fatal(err)
	}
	m.rt.program, m.rt.programPinned = "/opt/pinned/claude", true
	if _, err := m.resolveRunProgram(ctx, tenant, p); statusOf(err) != http.StatusConflict || !strings.Contains(err.Error(), "OLIVARES_SESSION_RUNTIME_CLAUDE_BIN") {
		t.Fatalf("a stored binary path on a pinned node at launch: %v, want 409 naming the variable", err)
	}
	other := managedClaude
	if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{BinaryPath: &other, WorkGrantActor: superadminActor()}); statusOf(err) != http.StatusConflict || !strings.Contains(err.Error(), "OLIVARES_SESSION_RUNTIME_CLAUDE_BIN") {
		t.Fatalf("a binary path on a pinned node: %v, want 409 naming the variable", err)
	}
	none := ""
	if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{BinaryPath: &none, WorkGrantActor: superadminActor()}); err != nil {
		t.Fatalf("withdrawing on a pinned node: %v", err)
	}
}

// The launch runs the exact file the probe ran: when the probed path is replaced between
// the probe and the identity freeze, the launch is refused instead of running bytes nobody
// probed.
func TestProfileBinaryPath_LaunchRunsTheProbedFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	probedPath := filepath.Join(dir, "claude")
	if err := os.WriteFile(probedPath, []byte("#!/bin/sh\necho probed\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(probedPath)
	if err != nil {
		t.Fatal(err)
	}
	probed := &ProbedProgram{Path: probedPath, Info: info, Version: "2.1.300"}
	path, identity := toolProgramIdentity(probedPath)
	if err := probedIsLaunched(probed, path, identity); err != nil {
		t.Fatalf("the unchanged probed file: %v", err)
	}
	swap := filepath.Join(dir, "other")
	if err := os.WriteFile(swap, []byte("#!/bin/sh\necho never probed\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(swap, probedPath); err != nil {
		t.Fatal(err)
	}
	path, identity = toolProgramIdentity(probedPath)
	if err := probedIsLaunched(probed, path, identity); statusOf(err) != http.StatusServiceUnavailable {
		t.Fatalf("a file replaced after its probe: %v, want 503", err)
	}
	if err := probedIsLaunched(nil, path, identity); err != nil {
		t.Fatalf("a launch with no profile binary checks nothing: %v", err)
	}
}
