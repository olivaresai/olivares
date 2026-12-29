// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// acpModelDouble serves acpModelAnswer over HTTP to the organization's key only.
type acpModelDouble struct {
	*httptest.Server
	mu     sync.Mutex
	models []string // the model each answered request named
	others int      // requests with another credential, or to another path
}

func newACPModelDouble(t *testing.T) *acpModelDouble {
	t.Helper()
	d := &acpModelDouble{}
	d.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body acpChatRequest
		known := r.URL.Path == "/v1/chat/completions" && r.Header.Get("Authorization") == "Bearer "+testProviderKey &&
			json.NewDecoder(r.Body).Decode(&body) == nil
		d.mu.Lock()
		if known {
			d.models = append(d.models, body.Model)
		} else {
			d.others++
		}
		d.mu.Unlock()
		if !known {
			http.Error(w, "not this model's request", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(acpChatResponse{Choices: []acpChatChoice{{Message: acpModelAnswer(body.Messages)}}})
	}))
	t.Cleanup(d.Close)
	return d
}

func (d *acpModelDouble) seen() (models []string, others int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.models), d.others
}

// Every agent the generic ACP driver serves runs a whole session as the product runs it: a
// confined child process of its own, its registry arguments, the profile's homes, the
// session proxy that holds the organization's key, a turn on a deterministic model, the
// person's approval, the stop and the record. A registry row added to the driver is a new
// case here, and fails until the stand-in knows its frames and where it reads its endpoint.
func TestEveryACPRegistryAgentRunsATurnEndToEndOnAModelDouble(t *testing.T) {
	confine.RequireLandlock(t, 0)
	for _, key := range ACPDriverKeys() {
		for name, allow := range map[string]bool{"approved": true, "refused": false} {
			t.Run(key+"/"+name, func(t *testing.T) { acpAgentEndToEnd(t, key, allow) })
		}
	}
}

func acpAgentEndToEnd(t *testing.T, key string, allow bool) {
	t.Setenv(acpFixtureAgentEnv, key)
	facts, _ := driverfacts.Lookup(key)
	double := newACPModelDouble(t)
	gate := &grokGate{seen: make(chan ProviderApprovalRequest, 4)}
	if allow {
		// Everything the agent offers is granted: only the one-shot option may be selected.
		gate.decision = ProviderApprovalDecision{Allow: true, Granted: []string{"allow_once", "allow_always", "allow_always_permanent"}, SessionScope: true}
	}
	recorder := &capturingRecorder{}
	m, st, tenant, _ := newRuntimeHarness(t,
		func(m *Module) {
			m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
		},
		WithRunner(NewProcRunner()), WithProviderDriver(mustACPDriver(key)), WithDriverProgram(key, os.Args[0]),
		WithProductVersion("test"), WithStopWaitDelay(2*time.Second), WithDriverTimeouts(20*time.Second, 2*time.Second),
		WithConfinement([]string{t.TempDir()}, true),
		WithProviderSecretVault(newFakeVault()), WithProviderProbe(&fakeProbe{}),
		WithProviderApprovalGate(gate), WithRecorder(recorder),
		WithLaunchGate(&spyGate{inner: LaunchDecision{Allowed: true, RecordIO: true}}))
	m.UseExecutionEnvironmentRef(testEnvRef)
	ctx := context.Background()

	// The home is named as the tool names it, which Antigravity requires.
	configHome := filepath.Join(t.TempDir(), filepath.Base(facts.ConfigDir))
	if err := os.Mkdir(configHome, 0o700); err != nil {
		t.Fatal(err)
	}
	profile := CreateProfileInput{Driver: key, ConfigHome: configHome, UserHome: t.TempDir(), DisplayName: key, AuthSource: AuthSourceAccountHome}
	bound := facts.CanBind(ProviderKindOpenAICompatible, double.URL+"/v1")
	wantModel := ""
	if bound {
		// GLM Agent offers its own models; the others run on the one the provider names.
		if wantModel = "lab-double"; key == "glm-agent" {
			wantModel = "glm-5.3"
		}
		rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "Model double",
			BaseURL: double.URL + "/v1", APIKey: testProviderKey, DefaultModel: &wantModel})
		shared := true
		if _, err := m.PatchProviderRecord(ctx, tenant, rec.Ref, ProviderRecordPatch{Shared: &shared, Actor: testActor()}); err != nil {
			t.Fatal(err)
		}
		profile.AuthSource, profile.ProviderRecordRef = AuthSourceManagedInjection, rec.Ref
	}
	prof := mustCreateProfile(t, m, tenant, profile)

	// Start.
	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: "user:u1", ActorKind: model.ActorUser, ProviderProfileRef: prof.Ref, EnvAllow: []string{acpFixtureAgentEnv},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, dto.RunRef, "user:u1", model.ActorUser) })
	if dto.State != stateRunning || dto.ProviderDriver != key || dto.ProviderConversationID != "ses-"+key {
		t.Fatalf("started as %s on %s, conversation %q", dto.State, dto.ProviderDriver, dto.ProviderConversationID)
	}
	live, ok := m.rt.getLive(tenant, dto.RunRef)
	if !ok {
		t.Fatal("the started session is not live")
	}
	folder := func() string {
		got, err := m.getRun(ctx, tenant, dto.RunRef)
		if err != nil {
			t.Fatal(err)
		}
		return got.WorkspacePath
	}()
	readRecord := func() acpFixtureRecord {
		var rec acpFixtureRecord
		raw, err := os.ReadFile(filepath.Join(folder, acpFixtureRecordFile))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}

	// A turn with an approval.
	if err := m.sendTextInput(ctx, tenant, dto.RunRef, "Write "+acpFixtureFile); err != nil {
		t.Fatalf("input: %v", err)
	}
	waitFor(t, "the turn ended", func() bool { return live.session.ActiveTurn() == "" && readRecord().Outcome+readRecord().Failure != "" })
	agent := readRecord()
	if agent.Failure != "" {
		t.Fatalf("the turn failed: %s", agent.Failure)
	}
	said, outcome := acpFixtureSaid+"wrote "+acpFixtureFile, "allow_once"
	if !allow {
		said, outcome = acpFixtureSaid+"the write was refused", "reject_once"
	}
	if agent.Outcome != outcome {
		t.Errorf("the agent was answered %q, want %q", agent.Outcome, outcome)
	}
	written := filepath.Join(agent.Cwd, acpFixtureFile)
	select {
	case req := <-gate.seen:
		if req.Driver != key || req.RunRef != dto.RunRef || req.ConversationID != "ses-"+key || req.TurnID == "" ||
			req.ToolKind != "edit" || !req.FactsComplete || !slices.Equal(req.FilePaths, []string{written}) {
			t.Errorf("the approval asked was %+v, want the write of %s", req, written)
		}
	default:
		t.Error("the person was never asked")
	}
	content, err := os.ReadFile(filepath.Join(folder, acpFixtureFile))
	if allow && (err != nil || string(content) != acpFixtureText) {
		t.Errorf("the approved write left %q, %v", content, err)
	}
	if !allow && !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused write left a file: %q, %v", content, err)
	}

	// The launch: the ask mode and nothing that approves by itself, the profile's homes, and
	// the model reached only through the session proxy, which holds the key.
	var settings []string
	if key != providerDriverKimi { // no session of Kimi Code was measured: it offers no mode here
		settings = append(settings, "mode="+facts.ACP.AskMode)
	}
	if bound && facts.ACP.CarriesModel {
		carried := wantModel
		if key == providerDriverQwen {
			carried = "$runtime|openai|" + wantModel + "(openai)"
		}
		settings = append(settings, "model="+carried)
	}
	for _, option := range facts.ACP.OffOptions {
		settings = append(settings, option+"=off")
	}
	if !slices.Equal(agent.Settings, settings) {
		t.Errorf("the session was set %q, want %q", agent.Settings, settings)
	}
	var auth []string
	if bound && facts.ACP.KeyAuthMethod != "" {
		auth = []string{facts.ACP.KeyAuthMethod}
	}
	if !slices.Equal(agent.Auth, auth) {
		t.Errorf("the client authenticated with %q, want %q", agent.Auth, auth)
	}
	home := ""
	for _, item := range agent.Environ {
		if value, ok := strings.CutPrefix(item, "HOME="); ok {
			home = value
		}
	}
	// On a key, each launcher has a home of their own under the profile's (ownerHomes).
	if home != prof.UserHome && (!bound || !strings.HasPrefix(home, prof.UserHome+"/")) {
		t.Errorf("the agent runs in the home %q, want the profile's %q", home, prof.UserHome)
	}
	requireNoKey(t, "the agent's arguments", agent.Argv...)
	requireNoKey(t, "the agent's environment", agent.Environ...)
	models, others := double.seen()
	var wantModels []string
	if bound {
		wantModels = []string{wantModel, wantModel}
	}
	if !slices.Equal(models, wantModels) || others != 0 {
		t.Errorf("the model answered requests for %q and refused %d, want %q and none", models, others, wantModels)
	}

	// Stop.
	pid := live.proc.PID()
	if _, err := m.stopRun(ctx, tenant, dto.RunRef, "user:u1", model.ActorUser); err != nil {
		t.Fatalf("stop: %v", err)
	}
	waitFor(t, "the session stopped and its process is gone", func() bool {
		got, err := m.getRun(ctx, tenant, dto.RunRef)
		return err == nil && got.State == stateStopped && !processRunning(pid)
	})

	// The record: what the agent said, without the key, and an intact audit chain.
	waitFor(t, "the record was closed", recorder.didFinalize)
	var recorded strings.Builder
	recorder.mu.Lock()
	for _, frame := range recorder.frames {
		recorded.Write(frame.Data)
		recorded.WriteByte('\n')
	}
	recorder.mu.Unlock()
	if !strings.Contains(recorded.String(), said) {
		t.Errorf("the record does not hold the agent's reply %q", said)
	}
	requireNoKey(t, "the record", recorded.String())
	assertSubsequence(t, eventNames(listRunEvents(t, st, tenant, dto.RunRef)), "created", "launched", "stopping", "stopped")
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		report, err := sc.Audit().Verify(ctx, 0)
		if err == nil && !report.OK {
			t.Errorf("the audit chain is broken at %d: %s", report.BreakAt, report.Reason)
		}
		return err
	}); err != nil {
		t.Fatalf("audit verify: %v", err)
	}
}
