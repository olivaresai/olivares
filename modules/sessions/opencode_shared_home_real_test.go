// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// realOpenCodeEngine is an engine whose OpenCode is the installed one, and the organization's shared
// profile of it on a model double.
type realOpenCodeEngine struct {
	m       *Module
	tenant  model.TenantID
	profile ProviderProfile
	double  *fakeChatEndpoint
	data    string
}

func newRealOpenCode(t *testing.T, bin string, runner Runner, call time.Duration) realOpenCodeEngine {
	t.Helper()
	double := newFakeChatEndpoint(t)
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The driver chooses OpenCode's command form by the release the engine probes before
	// launch (OpenCode 2 refuses the 1.x flags), so the test runs that probe on the binary,
	// confined as every run of the tool is: its own directory read-only, an empty home its only
	// writable place; a host that cannot confine it does not run it.
	probeBinary := func(ctx context.Context, _, path string) (ProbedProgram, error) {
		info, err := os.Stat(path)
		if err != nil {
			return ProbedProgram{}, err
		}
		home := t.TempDir()
		cmd, state, err := confine.Command(ctx, confine.Policy{ReadOnly: []string{filepath.Dir(path)}, ReadWrite: []string{home}}, path, "--version")
		if err != nil {
			return ProbedProgram{}, err
		}
		if state.Mode != confine.ModeLandlock {
			return ProbedProgram{}, fmt.Errorf("the version probe could not be confined (%s)", state.Reason)
		}
		cmd.Env = []string{"HOME=" + home, "XDG_CONFIG_HOME=" + home, "XDG_CACHE_HOME=" + home, "XDG_DATA_HOME=" + home, "XDG_STATE_HOME=" + home, "TMPDIR=" + home, "PATH=/usr/bin:/bin"}
		out, err := cmd.Output()
		if err != nil {
			return ProbedProgram{}, err
		}
		return ProbedProgram{Path: path, Info: info, Version: strings.TrimSpace(string(out))}, nil
	}
	detect := func(context.Context, string) ([]string, error) { return []string{bin}, nil }
	probe := &fakeProbe{result: ProviderProbeResult{Models: []string{"qwen3:8b"}}}
	m, _, tenant, _ := newRuntimeHarness(t,
		WithRunner(runner),
		WithProviderDriver(NewOpenCodeDriver()),
		WithDriverProgram(providerDriverOpenCode, bin),
		WithToolBinaries(detect, probeBinary),
		WithProductVersion("test"),
		WithStopWaitDelay(2*time.Second),
		WithDriverTimeouts(call, 2*time.Second),
		WithConfinement([]string{openCodeProtectedFixture()}, true),
		WithProviderSecretVault(newFakeVault()),
		WithProviderProbe(probe))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseProfileHomesRoot(filepath.Join(data, "profile-homes"))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	ctx := context.Background()
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "model double",
		APIKey: testProviderKey, BaseURL: double.url + "/v1"})
	if _, err := m.TestProviderRecord(ctx, tenant, rec.Ref); err != nil {
		t.Fatal(err)
	}
	prof, err := m.CreateProfile(ctx, tenant, CreateProfileInput{Driver: providerDriverOpenCode, DisplayName: "Organization OpenCode",
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref})
	if err != nil {
		t.Fatalf("create the organization's OpenCode profile: %v", err)
	}
	return realOpenCodeEngine{m: m, tenant: tenant, profile: prof, double: double, data: data}
}

// THE REAL OPENCODE STARTS IN A PERSON'S OWN HOME ON A SHARED PROFILE, AND ANSWERS A TURN.
//
// A person's launch on a provider profile the organization shares runs in that person's own
// home under the accounts root. The engine prepares OpenCode's configuration folder there
// before the child starts, and the child runs confined, with the persons tree covered except
// for that home. Nothing in the unit tests runs the real tool through that path: this test
// launches the installed OpenCode (OLIVARES_TEST_OPENCODE_BIN) through the engine's own
// launch, confined, against a loopback model double, and drives one turn to its answer.
func TestRealOpenCodeSessionStartsInTheLaunchersOwnHome(t *testing.T) {
	bin := os.Getenv("OLIVARES_TEST_OPENCODE_BIN")
	if bin == "" {
		t.Skip("OLIVARES_TEST_OPENCODE_BIN is not set: this regression runs the installed OpenCode")
	}
	f := newRealOpenCode(t, bin, NewProcRunner(), 60*time.Second)
	m, tenant, prof, double, data := f.m, f.tenant, f.profile, f.double, f.data
	ctx := context.Background()
	actor := "user:" + model.NewID().String()
	folder := t.TempDir()
	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: actor, ActorKind: model.ActorUser,
		ProviderProfileRef: prof.Ref, Model: "qwen3:8b",
		WorkspaceRef: registerTestWorkspace(t, m, tenant, folder),
	})
	if err != nil {
		// A wrapper given as OLIVARES_TEST_OPENCODE_BIN may keep the tool's stderr in the
		// session folder, the one place a confined child surely writes.
		stderr, _ := os.ReadFile(filepath.Join(folder, "opencode.stderr"))
		t.Fatalf("the real OpenCode's session on the shared profile did not start: %v\n%s", err, stderr)
	}
	t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, dto.RunRef, actor, model.ActorUser) })
	if dto.State != stateRunning {
		t.Fatalf("state = %q, want running", dto.State)
	}
	own := launcherHomes(t, m, tenant, prof, actor)
	persons := filepath.Join(data, "accounts", ".persons")
	if !within(persons, own.UserHome) {
		t.Fatalf("the session's home %q is not under the persons tree %q", own.UserHome, persons)
	}
	for _, name := range []string{"package.json", "package-lock.json"} {
		if _, err := os.Lstat(filepath.Join(own.ConfigHome, name)); err != nil {
			t.Fatalf("the launch did not prepare OpenCode's %s in the person's own home: %v", name, err)
		}
	}

	// An owned provider protocol takes the person's text (OpenCode speaks ACP).
	if err := m.sendTextInput(ctx, tenant, dto.RunRef, "say hi"); err != nil {
		t.Fatalf("send the turn: %v", err)
	}
	deadline := time.Now().Add(90 * time.Second)
	for double.count() == 0 {
		if time.Now().After(deadline) {
			d, _ := m.getRun(ctx, tenant, dto.RunRef)
			t.Fatalf("the model double received no request from the real OpenCode; run state %q", d.State)
		}
		time.Sleep(200 * time.Millisecond)
	}
	// The turn's own row ends, and the session lives on for the next one.
	var turn *runTurnDTO
	deadline = time.Now().Add(90 * time.Second)
	for {
		if err := m.Data.View(ctx, tenant, func(sc store.Scope) (err error) {
			turn, err = lastRunTurn(ctx, sc, dto.RunRef)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if turn != nil && turn.EndedAt != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the real OpenCode's turn did not end; its row: %+v", turn)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if d, _ := m.getRun(ctx, tenant, dto.RunRef); d.State != stateRunning && d.State != stateIdle {
		t.Fatalf("after the turn the session is %q (%s), want it still running", d.State, d.Reason)
	}
}
