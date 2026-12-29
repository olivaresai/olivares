// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
)

// THE ORGANIZATION'S PROVIDER KEY STAYS IN THE SERVER.
// A session on a key from Providers holds a token of its own in the variable
// its tool reads; the key is held by the session proxy in the engine, which puts it in
// place of the token on the record's own endpoint. Nothing the session, its agent, its
// transcript or a terminal can read holds the key.

// keyPair is one official tool on one kind of provider key, as the product binds it.
type keyPair struct {
	name, driver string
	in           CreateProviderRecordInput
	// keyEnv is the variable the tool reads its key from.
	keyEnv string
	// endpoint is the one destination the session reaches (the record's endpoint).
	endpoint string
	// local: the record is a local server the launch looks at; its address is set at run time.
	local bool
	// proven: the swap is proved by a test and a real turn; any other pair refuses.
	proven bool
}

func keyPairs() []keyPair {
	key := testProviderKey
	// Kimi Code runs on a key only for a model it is told by name.
	kimiModel := "kimi-k2-test"
	return []keyPair{
		{"claude/anthropic", providerDriverClaude, CreateProviderRecordInput{Kind: ProviderKindAnthropic, DisplayName: "Anthropic", APIKey: key},
			"ANTHROPIC_API_KEY", "https://api.anthropic.com", false, true},
		{"claude/anthropic bearer preset", providerDriverClaude, CreateProviderRecordInput{Kind: ProviderKindAnthropic, DisplayName: "OpenRouter", Service: "openrouter-anthropic", BaseURL: "https://openrouter.ai/api", APIKey: key},
			"ANTHROPIC_AUTH_TOKEN", "https://openrouter.ai/api", false, true},
		{"codex/openai", providerDriverCodex, CreateProviderRecordInput{Kind: ProviderKindOpenAI, DisplayName: "OpenAI", APIKey: key},
			"OPENAI_API_KEY", "https://api.openai.com/v1", false, true},
		{"codex/openai_compatible", providerDriverCodex, CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "Gateway", BaseURL: "https://llm.example.com/v1", APIKey: key},
			"OPENAI_API_KEY", "https://llm.example.com/v1", false, true},
		{"gemini-cli/gemini", providerDriverGemini, CreateProviderRecordInput{Kind: ProviderKindGemini, DisplayName: "Gemini", APIKey: key},
			"GEMINI_API_KEY", "https://generativelanguage.googleapis.com", false, true},
		{"antigravity/gemini", providerDriverAntigravity, CreateProviderRecordInput{Kind: ProviderKindGemini, DisplayName: "Gemini", APIKey: key},
			"GEMINI_API_KEY", "https://generativelanguage.googleapis.com", false, true},
		{"opencode/anthropic", providerDriverOpenCode, CreateProviderRecordInput{Kind: ProviderKindAnthropic, DisplayName: "Anthropic", APIKey: key},
			"ANTHROPIC_API_KEY", "https://api.anthropic.com", false, true},
		{"opencode/openai", providerDriverOpenCode, CreateProviderRecordInput{Kind: ProviderKindOpenAI, DisplayName: "OpenAI", APIKey: key},
			"OPENAI_API_KEY", "https://api.openai.com/v1", false, true},
		{"opencode/xai", providerDriverOpenCode, CreateProviderRecordInput{Kind: ProviderKindXAI, DisplayName: "xAI", APIKey: key},
			"XAI_API_KEY", "https://api.x.ai/v1", false, true},
		{"opencode/openai_compatible local", providerDriverOpenCode, CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "Local server", APIKey: key},
			"OPENAI_API_KEY", "", true, true},
		{"qwen-code/openai", "qwen-code", CreateProviderRecordInput{Kind: ProviderKindOpenAI, DisplayName: "OpenAI", APIKey: key},
			"OPENAI_API_KEY", "https://api.openai.com/v1", false, true},
		{"qwen-code/openai_compatible", "qwen-code", CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "Gateway", BaseURL: "https://llm.example.com/v1", APIKey: key},
			"OPENAI_API_KEY", "https://llm.example.com/v1", false, true},
		{"mistral-vibe/openai_compatible", "mistral-vibe", CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "Mistral", BaseURL: "https://api.mistral.ai/v1", APIKey: key},
			"MISTRAL_API_KEY", "https://api.mistral.ai/v1", false, true},
		{"kimi-code/anthropic", "kimi-code", CreateProviderRecordInput{Kind: ProviderKindAnthropic, DisplayName: "Anthropic", APIKey: key, DefaultModel: &kimiModel},
			"KIMI_API_KEY", "https://api.anthropic.com", false, true},
		{"kimi-code/openai_compatible", "kimi-code", CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "Moonshot", BaseURL: "https://api.moonshot.ai/v1", APIKey: key, DefaultModel: &kimiModel},
			"KIMI_API_KEY", "https://api.moonshot.ai/v1", false, true},
		{"glm-agent/openai_compatible", "glm-agent", CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "Z.ai", BaseURL: "https://api.z.ai/api/paas/v4", APIKey: key},
			"Z_AI_API_KEY", "https://api.z.ai/api/paas/v4", false, true},
		{"glm-agent/anthropic", "glm-agent", CreateProviderRecordInput{Kind: ProviderKindAnthropic, DisplayName: "Anthropic", APIKey: key},
			"Z_AI_API_KEY", "https://api.anthropic.com", false, true},
		// Grok Build's key sessions keep the server's network: no session proxy is in
		// their path to put the key in, so the pair is refused. It is
		// no longer a binding; a profile bound before the upgrade must still refuse.
		{"grok/xai", providerDriverGrok, CreateProviderRecordInput{Kind: ProviderKindXAI, DisplayName: "xAI", APIKey: key},
			"XAI_API_KEY", "https://api.x.ai/v1", false, false},
	}
}

// Every tool that binds a kind carrying a key is one of keyPairs, and every proved pair is
// a binding: a new binding fails here until it is proved or refused.
func TestKeyPairsCoverEveryBindingThatCarriesAKey(t *testing.T) {
	listed := map[[2]string]bool{}
	for _, p := range keyPairs() {
		listed[[2]string{p.driver, p.in.Kind}] = true
	}
	for _, facts := range driverfacts.All() {
		for _, b := range facts.Bindings {
			if b.Kind == ProviderKindOllama {
				continue // a local model has no key
			}
			if !listed[[2]string{facts.Key, b.Kind}] {
				t.Errorf("%s binds a %s key and is not in keyPairs", facts.Key, b.Kind)
			}
		}
	}
	for _, p := range keyPairs() {
		facts, _ := driverfacts.Lookup(p.driver)
		bound := false
		for _, b := range facts.Bindings {
			bound = bound || b.Kind == p.in.Kind
		}
		if bound != p.proven {
			t.Errorf("%s: a binding = %v, proved = %v; a tool is offered exactly the keys it can run on", p.name, bound, p.proven)
		}
	}
}

// heldKeyForms are the spellings the key could take in text: as it is, and in base64 (a
// Basic header, an encoded blob).
func heldKeyForms(key string) []string {
	b := []byte(key)
	return []string{key, base64.StdEncoding.EncodeToString(b), base64.RawStdEncoding.EncodeToString(b),
		base64.URLEncoding.EncodeToString(b), base64.RawURLEncoding.EncodeToString(b)}
}

// requireNoKey fails when any text holds the organization's key. It never prints the text.
func requireNoKey(t *testing.T, where string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		for _, form := range heldKeyForms(testProviderKey) {
			if strings.Contains(text, form) {
				t.Errorf("the organization's key is in %s", where)
				return
			}
		}
	}
}

func envLines(env []EnvVar) []string {
	out := make([]string, 0, len(env))
	for _, v := range env {
		out = append(out, v.Name+"="+v.Value)
	}
	return out
}

func envOf(env []EnvVar, name string) string {
	value := ""
	for _, v := range env {
		if v.Name == name {
			value = v.Value // the last one wins, as in a process environment
		}
	}
	return value
}

// keyHarness is the runtime with every official tool's driver, a vault and a probe.
func keyHarness(t *testing.T, opts ...Option) (*Module, model.TenantID) {
	t.Helper()
	m, _, tenant, _ := newRuntimeHarness(t, append([]Option{
		WithProviderSecretVault(newFakeVault()),
		WithProviderProbe(&fakeProbe{result: ProviderProbeResult{Models: []string{"local-model"}}}),
		WithProviderDriver(NewCodexDriver()), WithProviderDriver(NewGeminiDriver()),
		WithProviderDriver(NewOpenCodeDriver()), WithProviderDriver(NewGrokDriver()),
		WithProviderDriver(mustACPDriver(providerDriverAntigravity)),
		WithProviderDriver(mustACPDriver("qwen-code")),
		WithProviderDriver(mustACPDriver("mistral-vibe")),
		WithProviderDriver(mustACPDriver("kimi-code")),
		WithProviderDriver(mustACPDriver("glm-agent")),
	}, opts...)...)
	m.UseExecutionEnvironmentRef(testEnvRef)
	return m, tenant
}

// localKeyServer is a local OpenAI-compatible server that answers a launch's look at it.
func localKeyServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"local-model","object":"model"}]}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

// keyPairProfile registers the pair's record and a profile of its tool bound to it, and
// resolves a launch of it as create and resume do.
func keyPairProfile(t *testing.T, m *Module, tenant model.TenantID, pair keyPair) (CreateRunParams, keyPair) {
	t.Helper()
	ctx := context.Background()
	if pair.local {
		pair.in.BaseURL = localKeyServer(t)
		pair.endpoint = pair.in.BaseURL
	}
	rec := mustCreateRecord(t, m, tenant, pair.in)
	if pair.local {
		if _, err := m.recordProbeOutcome(ctx, tenant, rec, ProbeOK, "accepted", []string{"local-model"}, time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	configHome, userHome := t.TempDir(), t.TempDir()
	// Gemini CLI and Antigravity keep their configuration in a directory named .gemini.
	if pair.driver == providerDriverGemini || pair.driver == providerDriverAntigravity {
		configHome = filepath.Join(configHome, ".gemini")
		if err := os.Mkdir(configHome, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var prof ProviderProfile
	if pair.proven {
		prof = mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: pair.driver, ConfigHome: configHome, UserHome: userHome,
			DisplayName: pair.name, AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref})
	} else {
		// Not a binding any more: a profile bound before the upgrade.
		prof = mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: pair.driver, ConfigHome: configHome, UserHome: userHome,
			DisplayName: pair.name, AuthSource: AuthSourceAccountHome})
		bindProfileBeforeUpgrade(t, m, tenant, prof.Ref, rec.Ref)
	}
	// A person launches it: a key-backed profile runs in its launcher's own home.
	p := CreateRunParams{ProviderProfileRef: prof.Ref, Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: "user:" + model.NewID().String(), ActorKind: model.ActorUser}
	if err := m.resolveLaunchProfileInto(ctx, tenant, &p); err != nil {
		t.Fatal(err)
	}
	return p, pair
}

// keyPairSpec is the child the one credential function and the child builder make for
// the pair, or the launch's refusal.
func keyPairSpec(t *testing.T, m *Module, tenant model.TenantID, pair keyPair) (LaunchSpec, keyPair, error) {
	t.Helper()
	p, pair := keyPairProfile(t, m, tenant, pair)
	cred, env, err := m.mintLaunchAuthority(context.Background(), tenant, "run-key-held", p)
	if err != nil {
		return LaunchSpec{}, pair, err
	}
	requireNoKey(t, "the minted credential environment", envLines(env)...)
	return m.childSpec(p, childDecision{cred: cred, providerEnv: env}), pair, nil
}

func TestOrganisationKeyNeverReachesTheSession(t *testing.T) {
	for _, pair := range keyPairs() {
		t.Run("launch/"+pair.name, func(t *testing.T) {
			m, tenant := keyHarness(t)
			spec, pair, err := keyPairSpec(t, m, tenant, pair)
			if err != nil {
				if !pair.proven {
					return // refused: no child exists (TestKindWithoutProvenSwapRefusesTheLaunch)
				}
				t.Fatalf("launch: %v", err)
			}
			requireNoKey(t, "the child's environment", envLines(spec.Env)...)
			requireNoKey(t, "the child's arguments", spec.Args...)
			if got := envOf(spec.Env, pair.keyEnv); got == "" || got == testProviderKey {
				t.Errorf("%s does not hold a session token in %s", pair.name, pair.keyEnv)
			}
		})
	}

	// The agent prints its environment; neither the key nor the session's token reaches
	// the stored output.
	t.Run("transcript", func(t *testing.T) {
		m, tenant, runner, _, _, _, prof := boundHarness(t)
		dto, err := launchBound(m, tenant, prof)
		if err != nil {
			t.Fatal(err)
		}
		spec := runner.lastSpec()
		dump := strings.Join(envLines(spec.Env), "\n")
		quoted, _ := json.Marshal(dump)
		proc := runner.lastProc()
		proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"user","message":{"content":[{"type":"tool_result","content":` + string(quoted) + `}]}}`)}
		proc.out <- OutputFrame{Stream: streamStderr, Data: []byte(dump)}
		live, ok := m.rt.getLive(tenant, dto.RunRef)
		if !ok {
			t.Fatal("expected a live run")
		}
		waitFor(t, "both frames in the stored output", func() bool { return len(live.ring.readFrom(0).frames) >= 2 })
		var out strings.Builder
		for _, f := range live.ring.readFrom(0).frames {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		requireNoKey(t, "the stored output", out.String())
		if token := envOf(spec.Env, "ANTHROPIC_API_KEY"); token != "" && strings.Contains(out.String(), token) {
			t.Error("the session's token is not withheld from the stored output")
		}
	})

	// No file the launch wrote, in any folder the session can read, holds the key.
	t.Run("files", func(t *testing.T) {
		m, tenant, runner, _, _, _, prof := boundHarness(t)
		if _, err := launchBound(m, tenant, prof); err != nil {
			t.Fatal(err)
		}
		spec := runner.lastSpec()
		roots := []string{spec.Dir, prof.ConfigHome, prof.UserHome}
		if spec.Confinement != nil {
			roots = append(roots, spec.Confinement.ReadWrite...)
			roots = append(roots, spec.Confinement.ReadOnly...)
		}
		tmp := os.TempDir()
		for _, root := range roots {
			if root == "" || !strings.HasPrefix(root, tmp) {
				continue // system folders: nothing of the launch is written there
			}
			_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !d.Type().IsRegular() {
					return nil
				}
				data, err := os.ReadFile(path)
				if err == nil {
					requireNoKey(t, "a file the session can read ("+filepath.Base(path)+")", string(data))
				}
				return nil
			})
		}
	})

	// A terminal of the folder starts with the terminal's own variables only (and the
	// person's own home, bee948bd8), so its history holds no key unless a process prints
	// one, and no session process has it. In a folder other people may write, its git is
	// also told to run no hook and no fsmonitor command (sharedFolderGitEnv), which carries
	// no credential.
	t.Run("terminal", func(t *testing.T) {
		m, _ := keyHarness(t)
		spec := m.terminalSpec(&resolvedWorkspace{rootReal: t.TempDir()}, t.TempDir())
		requireNoKey(t, "the terminal's environment", envLines(spec.Env)...)
		for _, v := range spec.Env {
			if v.Name != "TERM" && v.Name != "COLORTERM" && v.Name != envUserHome && !slices.Contains(sharedFolderGitEnv, v) {
				t.Errorf("the terminal starts with %s", v.Name)
			}
		}
	})
}

// keyPathOptions bind the lifecycle fixtures' runtime profile to an organization key:
// ensureRuntimeTestProfileRef reuses a profile of its name, so every path below starts
// on a key from Providers.
func keyRuntimeTestProfile(t *testing.T, m *Module, tenant model.TenantID) string {
	t.Helper()
	return keyRuntimeTestProfileAt(t, m, tenant, "")
}

// keyRuntimeTestProfileAt is keyRuntimeTestProfile with the key's provider at baseURL, "" for the
// vendor's own.
func keyRuntimeTestProfileAt(t *testing.T, m *Module, tenant model.TenantID, baseURL string) string {
	t.Helper()
	if m.rt.environmentRef == "" {
		m.UseExecutionEnvironmentRef(testEnvRef)
	}
	in := anthropicInput("Organization key")
	in.BaseURL = baseURL
	rec := mustCreateRecord(t, m, tenant, in)
	// Shared with everyone on the server, so every launch path below may run on it: what is
	// asserted is where the key goes, not who may use it.
	shared := true
	if _, err := m.PatchProviderRecord(context.Background(), tenant, rec.Ref, ProviderRecordPatch{Shared: &shared, Actor: testActor()}); err != nil {
		t.Fatal(err)
	}
	return mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverClaude, ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		DisplayName: "Runtime test profile", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref}).Ref
}

// requireNoKeyInLaunches fails when any child the runner started was given the key.
func requireNoKeyInLaunches(t *testing.T, path string, runner *fakeRunner, atLeast int) {
	t.Helper()
	runner.mu.Lock()
	specs := slices.Clone(runner.specs)
	runner.mu.Unlock()
	if len(specs) < atLeast {
		t.Fatalf("%s: %d children started, want at least %d", path, len(specs), atLeast)
	}
	for _, spec := range specs {
		requireNoKey(t, path+": a child's environment", envLines(spec.Env)...)
		requireNoKey(t, path+": a child's arguments", spec.Args...)
	}
}

func TestNoLaunchPathPutsAStoredKeyInAChildEnvironment(t *testing.T) {
	ctx := context.Background()

	t.Run("create and resume", func(t *testing.T) {
		runner := &fakeRunner{initSID: "key-create"}
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithProviderSecretVault(newFakeVault()))
		ref := keyRuntimeTestProfile(t, m, tenant)
		run, err := m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU, ProviderProfileRef: ref})
		if err != nil {
			t.Fatal(err)
		}
		requireNoKeyInLaunches(t, "create", runner, 1)
		waitFor(t, "conversation id", func() bool { d, _ := m.getRun(ctx, tenant, run.RunRef); return d.ClaudeSessionID != "" })
		if _, err := m.stopRun(ctx, tenant, run.RunRef, actorU, actorKindU); err != nil {
			t.Fatal(err)
		}
		if _, err := m.resumeRun(ctx, tenant, run.RunRef, actorU, actorKindU, ""); err != nil {
			t.Fatal(err)
		}
		requireNoKeyInLaunches(t, "resume", runner, 2)
	})

	t.Run("template", func(t *testing.T) {
		if !templatesHeld {
			t.Skip("session templates are part of Olivares AI Engineer; this build does not carry them")
		}
		runner := &fakeRunner{initSID: "key-template"}
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithProviderSecretVault(newFakeVault()))
		ref := keyRuntimeTestProfile(t, m, tenant)
		tpl := seedTemplate(t, m, tenant, "Key template", tplBody{})
		if _, err := m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU,
			ProviderProfileRef: ref, TemplateID: tpl}); err != nil {
			t.Fatal(err)
		}
		requireNoKeyInLaunches(t, "template", runner, 1)
	})

	// The turn continued after the engine stopped: the next engine resumes the run itself.
	t.Run("continue after the engine stops", func(t *testing.T) {
		runner := &fakeRunner{initSID: "key-engine-stop"}
		options := []Option{WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred()), WithProviderSecretVault(newFakeVault())}
		m, st, tenant, _ := newRuntimeHarness(t, options...)
		m.QueuedCredentialCapture = sealCredential
		ref := keyRuntimeTestProfile(t, m, tenant)
		token := auth.QueuedCredential{ID: model.NewID(), UserID: model.NewID(), Kind: auth.KindToken, Version: 1}
		run, err := m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU,
			ProviderProfileRef: ref, queuedCredential: token})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "conversation id", func() bool { d, _ := m.getRun(ctx, tenant, run.RunRef); return d.ClaudeSessionID != "" })
		if err := m.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		restarted := restartModule(t, m, st, tenant, options...)
		restarted.rt.ProfileAccess = fixtureToolAssignment{tenant: tenant, drivers: []string{"claude"}, profiles: []string{ref}, users: []model.ID{token.UserID}}
		restarted.QueuedLaunchAuthorization = func(_ context.Context, _ model.TenantID, c auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
			return auth.Principal{Kind: auth.KindToken, UserID: c.UserID, CredID: c.ID}, nil
		}
		if err := restarted.Start(ctx); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the run running again", func() bool {
			d, err := restarted.getRun(ctx, tenant, run.RunRef)
			return err == nil && d.ProcessState == stateRunning
		})
		restarted.rt.approvalWG.Wait()
		requireNoKeyInLaunches(t, "continue after the engine stops", runner, 2)
	})

	// A launch that waited for a person's approval starts when it is given.
	t.Run("queue", func(t *testing.T) {
		gate := &controlledLaunchApproval{}
		runner := &fakeRunner{initSID: "key-queued"}
		m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred()), WithLaunchGate(gate), WithProviderSecretVault(newFakeVault()))
		h := newHarness(t, m)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "key-queued")
		if r := h.doJSON("POST", "/v1/users", admin, map[string]any{"email": "queued-key@fh.invalid", "password": "synthetic-password1", "tenant": tenant.String(), "role": auth.RoleAdmin}, nil); r.code != http.StatusCreated {
			t.Fatalf("tenant admin = %d %s", r.code, r.raw)
		}
		login := h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": "queued-key@fh.invalid", "password": "synthetic-password1"}, nil)
		bearer, _ := login.body["token"].(string)
		issuer := auth.NewAuthenticator(h.st, nil)
		m.QueuedCredentialCapture = issuer.BindQueuedCredential
		m.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, credential auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
			return issuer.RevalidateQueuedCredential(ctx, credential)
		}
		ref := keyRuntimeTestProfile(t, m, tenant)
		m.rt.ProfileAccess = toolForPeople(t, h, tenant, "claude", bearer).withProfiles(ref)
		queued := h.doJSON("POST", "/v1/m/sessions/runs", bearer, map[string]any{"provider_profile_ref": ref, "name": "queued key launch"}, tenantHdr(tenant))
		if queued.code != http.StatusAccepted || launchCount(runner) != 0 {
			t.Fatalf("queued = %d %s", queued.code, queued.raw)
		}
		gate.approved.Store(true)
		waitFor(t, "the approved launch to start", func() bool { return launchCount(runner) >= 1 })
		requireNoKeyInLaunches(t, "queue", runner, 1)
	})

	t.Run("fork", func(t *testing.T) {
		repo := gitRepoFixture(t)
		fr := &fakeRunner{initSID: "key-fork-source"}
		m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()), WithCheckpointRoot(t.TempDir()), WithProviderSecretVault(newFakeVault()))
		// Forking needs a completed starting snapshot. Hold this module's
		// delivery timer so the real snapshot finishes before the fake child
		// receives its input, regardless of the runner's filesystem latency.
		m.rt.checkpointTimer = func(d time.Duration, fire func()) runTimer {
			return &fakeTimer{d: d, fire: fire}
		}
		if err := m.UseSessionWorktrees(t.TempDir(), ""); err != nil {
			t.Fatal(err)
		}
		h := newHarness(t, m)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "key-fork")
		profile := keyRuntimeTestProfile(t, m, tenant)
		m.rt.ProfileAccess = toolForPeople(t, h, tenant, "claude", admin).withProfiles(profile)
		wr := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": repo, "name": "repo"}, tenantHdr(tenant))
		ws, _ := wr.body["workspace_ref"].(string)
		if wr.code != http.StatusCreated || ws == "" {
			t.Fatalf("workspace = %d %s", wr.code, wr.raw)
		}
		create := func(extra map[string]any) resp {
			t.Helper()
			body := map[string]any{"provider_profile_ref": profile, "transport": "stream-json", "permission_mode": "default",
				"isolation": "native", "workspace_ref": ws, "worktree": true}
			for k, v := range extra {
				body[k] = v
			}
			return h.doJSON("POST", "/v1/m/sessions/runs", admin, body, tenantHdr(tenant))
		}
		src := create(map[string]any{"name": "source"})
		ref, _ := src.body["run_ref"].(string)
		folder, _ := src.body["workspace_path"].(string)
		if src.code != http.StatusCreated || folder == "" {
			t.Fatalf("source = %d %s", src.code, src.raw)
		}
		proc := fr.lastProc()
		base := "/v1/m/sessions/runs/" + ref
		if r := h.doJSON("POST", base+"/input", admin, map[string]any{"text": "first"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
			t.Fatalf("message = %d %s", r.code, r.raw)
		}
		waitFor(t, "the message reached the child", func() bool { return proc.sentCount() == 1 })
		// The index records the checkpoint after delivery succeeds.
		waitFor(t, "the source checkpoint to complete", func() bool {
			reply := h.do("GET", base+"/checkpoints", admin, tenantHdr(tenant))
			if reply.code != http.StatusOK {
				t.Fatalf("source checkpoints = %d %s", reply.code, reply.raw)
			}
			turns, _ := reply.body["turns"].([]any)
			if len(turns) == 0 {
				return false
			}
			turn, _ := turns[0].(map[string]any)
			if turn["checkpoint"] == checkpointFailed {
				t.Fatalf("source checkpoint failed before the folder changed: %v", turn["checkpoint_reason"])
			}
			return turn["seq"] == float64(1) && turn["checkpoint"] == checkpointComplete
		})
		if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte("first\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
		waitFor(t, "the turn ended", func() bool {
			q := h.do("GET", base+"/queue", admin, tenantHdr(tenant))
			return q.code == http.StatusOK && q.body["hold"] == nil
		})
		fr.initSID = "key-fork"
		fork := create(map[string]any{"name": "fork", "from_checkpoint": map[string]any{"run": ref, "turn": 1}})
		if fork.code != http.StatusCreated {
			t.Fatalf("fork = %d %s", fork.code, fork.raw)
		}
		requireNoKeyInLaunches(t, "fork", fr, 2)
	})
}

// A kind or a tool whose swap is not proved refuses the launch with one sentence, and
// no child starts. It never falls back to the key in the environment.
func TestKindWithoutProvenSwapRefusesTheLaunch(t *testing.T) {
	t.Run("grok on an xai key", func(t *testing.T) {
		runner := &countingRunner{Runner: NewProcRunner()}
		m, _, tenant, _ := newRuntimeHarness(t, grokRuntimeOptions(WithRunner(runner), WithProviderSecretVault(newFakeVault()))...)
		m.UseExecutionEnvironmentRef(testEnvRef)
		rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindXAI, DisplayName: "xAI", APIKey: testProviderKey})
		// The binding is no longer offered; a profile bound before the upgrade still refuses.
		prof := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverGrok, ConfigHome: t.TempDir(), UserHome: t.TempDir(),
			DisplayName: "Grok on a key", AuthSource: AuthSourceAccountHome})
		bindProfileBeforeUpgrade(t, m, tenant, prof.Ref, rec.Ref)
		prof.AuthSource, prof.ProviderRecordRef = AuthSourceManagedInjection, rec.Ref
		run, err := grokLaunch(t, m, tenant, prof)
		if err == nil {
			_, _ = m.stopRun(context.Background(), tenant, run.RunRef, "user:u1", model.ActorUser)
		}
		var re *runErr
		if !errors.As(err, &re) || !strings.Contains(re.msg, "Grok Build") || !strings.Contains(re.msg, "own sign-in") || !strings.Contains(re.msg, "OpenCode") {
			t.Fatalf("launch = %v, want the refusal that names Grok Build's own sign-in and OpenCode", err)
		}
		if n := runner.launches.Load(); n != 0 {
			t.Fatalf("a refused launch started %d children", n)
		}
	})
}

// A session on another node runs on a key from Providers, on create and on resume: its node gets
// the session's token and the way to this server, which keeps the key and puts it in the token's
// place.
func TestAKeySessionOnAnotherNodeLeavesItsKeyInThisServer(t *testing.T) {
	remote := &fakeRunner{initSID: "key-remote"}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunPlacement(&fakeRunPlacement{runner: remote}), WithCredentialSource(staticCred()), WithProviderSecretVault(newFakeVault()))
	run, err := m.createRun(t.Context(), tenant, CreateRunParams{RunOn: "node-remote", Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: "user:u1", ActorKind: model.ActorUser, ProviderProfileRef: keyRuntimeTestProfile(t, m, tenant)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.stopRun(t.Context(), tenant, run.RunRef, "user:u1", model.ActorUser); err != nil {
		t.Fatal(err)
	}
	if _, err := m.resumeRun(t.Context(), tenant, run.RunRef, "user:u1", model.ActorUser, ""); err != nil {
		t.Fatal(err)
	}
	requireNoKeyInLaunches(t, "another node", remote, 2)
	for _, spec := range remote.specs {
		if token := envOf(spec.Env, "ANTHROPIC_API_KEY"); !strings.HasPrefix(token, sessionTokenPrefix) {
			t.Error("the session on another node holds no token of its own")
		}
		policy := spec.NetworkPolicy
		if policy == nil || len(policy.ProviderKey) != 0 {
			t.Fatal("the node's network policy is missing, or holds the organization's key")
		}
		if !slices.Equal(policy.Relayed, []string{"https://api.anthropic.com"}) || policy.ProviderDial == nil {
			t.Fatalf("the node reaches %v through this server (a way to it: %v), want the key's provider", policy.Relayed, policy.ProviderDial != nil)
		}
	}
}

// askFromNode sends one request to target with credential, as the session proxy of spec's node does:
// over the connection to this server that the launch gave it. The error is of a connection that
// reaches nothing.
func askFromNode(t *testing.T, spec LaunchSpec, target, credential string) (int, string, error) {
	t.Helper()
	conn, err := spec.NetworkPolicy.ProviderDial(t.Context())
	if err != nil {
		return 0, "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(testHangBound))
	req, err := http.NewRequest(http.MethodPost, target, strings.NewReader(`{"model":"m"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Api-Key", credential)
	if err := req.WriteProxy(conn); err != nil {
		return 0, "", err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(answer), err
}

// What a node is given for a session on a key from Providers is worth that session's requests to
// its provider, while it runs: nothing of the launch holds the key, the token of another session of
// the node is refused, no other host is reached, and with the session's end the way is gone.
func TestANodeReachesOnlyTheProviderOfALiveKeySession(t *testing.T) {
	keys := make(chan string, 8)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys <- r.Header.Get("X-Api-Key")
		_, _ = io.WriteString(w, "a turn on "+r.Header.Get("X-Api-Key"))
	}))
	defer provider.Close()
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("a request for another host reached it: %s", r.URL)
	}))
	defer other.Close()

	remote := &fakeRunner{}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunPlacement(&fakeRunPlacement{runner: remote}), WithCredentialSource(staticCred()), WithProviderSecretVault(newFakeVault()))
	profile := keyRuntimeTestProfileAt(t, m, tenant, provider.URL)
	start := func(sid string) (string, LaunchSpec, string) {
		t.Helper()
		remote.initSID = sid
		run, err := m.createRun(t.Context(), tenant, CreateRunParams{RunOn: "node-remote", Transport: TransportStreamJSON, Isolation: IsolationNative,
			Actor: "user:u1", ActorKind: model.ActorUser, ProviderProfileRef: profile})
		if err != nil {
			t.Fatal(err)
		}
		spec := remote.lastSpec()
		return run.RunRef, spec, envOf(spec.Env, "ANTHROPIC_API_KEY")
	}
	run, spec, token := start("key-one")
	_, neighbor, neighborToken := start("key-two")
	if !strings.HasPrefix(token, sessionTokenPrefix) || token == neighborToken {
		t.Fatal("two sessions of a node do not hold a token each")
	}
	for _, launched := range []LaunchSpec{spec, neighbor} {
		for _, part := range []any{launched, launched.NetworkPolicy} { // what crosses to the node
			raw, err := json.Marshal(part)
			if err != nil {
				t.Fatal(err)
			}
			requireNoKey(t, "what the node is sent", string(raw))
		}
	}

	if code, answer, err := askFromNode(t, spec, provider.URL+"/v1/messages", token); err != nil || code != http.StatusOK || answer != "a turn on "+token {
		t.Fatalf("the session's request = %d %q %v, want 200 with its token where the provider said the key", code, answer, err)
	}
	if got := <-keys; got != testProviderKey {
		t.Fatal("the provider did not get the organization's key in place of the session's token")
	}
	for name, asked := range map[string]struct{ target, credential string }{
		"the token of another session": {provider.URL, neighborToken},
		"a token nobody was given":     {provider.URL, sessionTokenPrefix + "made-up"},
		"another host":                 {other.URL, token},
	} {
		if code, _, err := askFromNode(t, spec, asked.target+"/v1/messages", asked.credential); err != nil || code != http.StatusForbidden {
			t.Errorf("%s = %d %v, want 403", name, code, err)
		}
	}

	if _, err := m.stopRun(t.Context(), tenant, run, "user:u1", model.ActorUser); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(testHangBound); ; time.Sleep(5 * time.Millisecond) {
		if _, _, err := askFromNode(t, spec, provider.URL+"/v1/messages", "of-an-ended-session"); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the way to the provider outlived its session")
		}
	}
	if code, _, err := askFromNode(t, neighbor, provider.URL+"/v1/messages", token); err != nil || code != http.StatusForbidden {
		t.Errorf("the token of an ended session on a live one = %d %v, want 403", code, err)
	}
	if code, _, err := askFromNode(t, neighbor, provider.URL+"/v1/messages", neighborToken); err != nil || code != http.StatusOK {
		t.Fatalf("the other session after the end of the first = %d %v, want 200", code, err)
	}
	if got := <-keys; got != testProviderKey || len(keys) != 0 {
		t.Errorf("the provider was reached by a refused request, or without the organization's key: %d more requests", len(keys))
	}
}

// countingRunner counts the children a runner was asked to start.
type countingRunner struct {
	Runner
	launches atomic.Int32
}

func (r *countingRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	r.launches.Add(1)
	return r.Runner.Launch(ctx, spec)
}

// The token closes no destination: an official tool's key session reaches exactly the
// record's endpoint it reached before (each was already behind the session proxy).
func TestKeySessionReachIsUnchangedByTheSwap(t *testing.T) {
	for _, pair := range keyPairs() {
		if !pair.proven {
			continue
		}
		t.Run(pair.name, func(t *testing.T) {
			m, tenant := keyHarness(t)
			spec, pair, err := keyPairSpec(t, m, tenant, pair)
			if err != nil {
				t.Fatal(err)
			}
			policy := spec.NetworkPolicy
			if policy == nil {
				t.Fatalf("%s: a key session has no session proxy", pair.name)
			}
			if !slices.Equal(policy.Providers, []string{pair.endpoint}) || len(policy.PublicProviders) != 0 || len(policy.Granted) != 0 {
				t.Fatalf("%s reaches %v %v %v, want only %s", pair.name, policy.Providers, policy.PublicProviders, policy.Granted, pair.endpoint)
			}
		})
	}
}
