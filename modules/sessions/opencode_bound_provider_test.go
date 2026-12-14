// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/model"
)

// A SESSION BOUND TO A PROVIDER RECORD REACHES ONLY THAT PROVIDER.
// An OpenCode session on an Anthropic key answered on OpenCode's own hosted model
// (opencode/big-pickle): the launch gave OpenCode the key and nothing that confined it.

// openCodeInline parses the launch's OPENCODE_CONFIG_CONTENT.
func openCodeInline(t *testing.T, env map[string]string) map[string]any {
	t.Helper()
	raw, ok := env[envOpenCodeConfigContent]
	if !ok {
		t.Fatalf("the launch carries no %s", envOpenCodeConfigContent)
	}
	cfg := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("%s is not JSON: %v", envOpenCodeConfigContent, err)
	}
	return cfg
}

func envMap(env []EnvVar) map[string]string {
	out := map[string]string{}
	for _, item := range env {
		out[item.Name] = item.Value
	}
	return out
}

// assertOpenCodeConfined checks the confinement a record-bound launch must carry.
func assertOpenCodeConfined(t *testing.T, env map[string]string, provider string) {
	t.Helper()
	cfg := openCodeInline(t, env)
	if got := cfg["enabled_providers"]; !reflect.DeepEqual(got, []any{provider}) {
		t.Errorf("enabled_providers = %v, want exactly [%s]", got, provider)
	}
	if got := cfg["disabled_providers"]; !reflect.DeepEqual(got, []any{openCodeHostedProviderID}) {
		t.Errorf("disabled_providers = %v, want OpenCode's hosted provider by name", got)
	}
	if cfg["share"] != "disabled" {
		t.Errorf("share = %v, want disabled", cfg["share"])
	}
	for name, want := range map[string]string{envOpenCodeDisableModelsFetch: "1", envOpenCodeDisableLSPDownload: "1",
		envOpenCodeDisableShare: "1"} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q (a request to a host other than the bound provider)", name, env[name], want)
		}
	}
	//: OpenCode's shell runs the agent's commands with this environment, so the
	// variable would make the agent's npm install fail and keep a profile's declared
	// registries unreachable. OpenCode's background install of @opencode-ai/plugin is
	// refused by the session's egress policy instead (it names only the bound provider
	// and the declared registries).
	if v, ok := env[envNPMConfigOffline]; ok {
		t.Errorf("%s = %q: a record-bound launch turns npm offline for the agent's own commands", envNPMConfigOffline, v)
	}
}

// openCodeKeyLaunch binds an OpenCode profile to a key record and returns the launch's
// environment, or the mint's error.
func openCodeKeyLaunch(t *testing.T, in CreateProviderRecordInput) (map[string]string, error) {
	t.Helper()
	m, _, tenant, _ := newRuntimeHarness(t, WithProviderDriver(NewOpenCodeDriver()), WithProviderSecretVault(newFakeVault()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	rec := mustCreateRecord(t, m, tenant, in)
	profile, err := m.CreateProfile(context.Background(), tenant, CreateProfileInput{Driver: providerDriverOpenCode, ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref})
	if err != nil {
		return nil, err // a record OpenCode cannot be held to is refused when it is bound
	}
	// A person launches it: a key-backed profile runs in its launcher's own home.
	p := CreateRunParams{ProviderProfileRef: profile.Ref, Actor: "user:" + model.NewID().String(), ActorKind: model.ActorUser}
	if err := m.resolveLaunchProfileInto(context.Background(), tenant, &p); err != nil {
		t.Fatal(err)
	}
	cred, env, err := m.mintLaunchAuthority(context.Background(), tenant, "", p)
	if err != nil {
		return nil, err
	}
	spec := m.childSpec(p, childDecision{cred: cred, providerEnv: env})
	return envMap(spec.Env), nil
}

func TestOpenCodeOnAKeyRecordReachesOnlyThatProvider(t *testing.T) {
	for _, tc := range []struct{ kind, provider, keyEnv, baseURL string }{
		{ProviderKindAnthropic, "anthropic", "ANTHROPIC_API_KEY", "https://api.anthropic.com/v1"},
		{ProviderKindOpenAI, "openai", "OPENAI_API_KEY", "https://api.openai.com/v1"},
		{ProviderKindXAI, "xai", "XAI_API_KEY", "https://api.x.ai/v1"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			env, err := openCodeKeyLaunch(t, CreateProviderRecordInput{Kind: tc.kind, DisplayName: "Key", APIKey: testProviderKey})
			if err != nil {
				t.Fatalf("launch on a %s key = %v", tc.kind, err)
			}
			assertOpenCodeConfined(t, env, tc.provider)
			// The address is pinned with the provider, so a baseURL saved for it in a profile
			// or a project cannot move the key and the prompt elsewhere.
			provider, _ := openCodeInline(t, env)["provider"].(map[string]any)
			pinned, _ := provider[tc.provider].(map[string]any)
			options, _ := pinned["options"].(map[string]any)
			if options["baseURL"] != tc.baseURL {
				t.Fatalf("provider.%s.options.baseURL = %v, want %s", tc.provider, options["baseURL"], tc.baseURL)
			}
			if env[tc.keyEnv] == "" {
				t.Fatalf("the key does not reach the child as %s", tc.keyEnv)
			}
		})
	}
}

func TestOpenCodeRefusesARecordItCannotBeConfinedTo(t *testing.T) {
	for name, in := range map[string]CreateProviderRecordInput{
		"openai-compatible endpoint":   {Kind: ProviderKindOpenAICompatible, DisplayName: "Gateway", APIKey: testProviderKey, BaseURL: "https://llm.example.com/v1"},
		"anthropic at its own address": {Kind: ProviderKindAnthropic, DisplayName: "Proxy", APIKey: testProviderKey, BaseURL: "https://anthropic.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := openCodeKeyLaunch(t, in)
			var re *runErr
			if !errors.As(err, &re) || re.status != http.StatusUnprocessableEntity || !strings.Contains(re.msg, "OpenCode runs only on") ||
				!strings.Contains(re.msg, "does not start") {
				t.Fatalf("launch = %v, want 422 naming what OpenCode runs on", err)
			}
		})
	}
}

func TestOpenCodeOnALocalModelPinsTheSmallModelAndDisablesTheHostedProvider(t *testing.T) {
	env := envMap(openCodeDriver{}.LaunchEnv(DriverLaunch{LocalModelEndpoint: "http://127.0.0.1:11434/v1", LocalModels: []string{"qwen3:8b"}}))
	assertOpenCodeConfined(t, env, openCodeLocalProviderID)
	cfg := openCodeInline(t, env)
	if cfg["model"] != "olivares_ollama/qwen3:8b" || cfg["small_model"] != cfg["model"] {
		t.Fatalf("model = %v, small_model = %v, want both the local model (titles and summaries use small_model)", cfg["model"], cfg["small_model"])
	}
}

func TestOpenCodeBoundDefaultKeepsModelAndSmallModelLocal(t *testing.T) {
	for _, launch := range []DriverLaunch{
		{Model: "chosen", LocalModelEndpoint: "http://127.0.0.1:11434/v1", LocalModels: []string{"old", "chosen"}, BoundProvider: BoundProvider{Kind: ProviderKindOllama}},
		{Model: "chosen", BoundProvider: BoundProvider{Kind: ProviderKindOpenAI, Endpoint: providerVendorEndpoints[ProviderKindOpenAI]}},
	} {
		env := envMap(openCodeDriver{}.LaunchEnv(launch))
		cfg := openCodeInline(t, env)
		provider := "openai"
		if launch.LocalModelEndpoint != "" {
			provider = "olivares_ollama"
		}
		if cfg["model"] != provider+"/chosen" || cfg["small_model"] != cfg["model"] {
			t.Fatalf("effective model was not pinned for primary and small requests: %v", cfg)
		}
		assertOpenCodeConfined(t, env, provider)
	}
	peer := newOpenCodePeer(t, func(cfg *DriverSessionConfig) {
		cfg.Model = "chosen"
		cfg.BoundProvider = BoundProvider{Kind: ProviderKindOllama}
	})
	done := make(chan error, 1)
	go func() { _, err := peer.session.Handshake(t.Context()); done <- err }()
	id, _, _ := peer.nextRequest()
	peer.reply(id, openCodeInitializeResult())
	id, _, _ = peer.nextRequest()
	options := []map[string]any{{"id": "model", "type": "select", "category": "model", "currentValue": "olivares_ollama/old",
		"options": []map[string]any{{"value": "olivares_ollama/old"}, {"value": "olivares_ollama/chosen"}}}}
	peer.reply(id, map[string]any{"sessionId": "session-default", "configOptions": options})
	id, method, params := peer.nextRequest()
	if method != openCodeMethodSetConfigOption || params["value"] != "olivares_ollama/chosen" {
		t.Fatalf("bound raw model did not reach native model selection: %s %v", method, params)
	}
	options[0]["currentValue"] = "olivares_ollama/chosen"
	peer.reply(id, map[string]any{"configOptions": options})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// An endpoint ID can itself begin with OpenCode's provider namespace. Saved
// raw IDs and published explicit native choices must stay distinct.
func TestOpenCodeSavedEndpointModelDoesNotShadowAnExplicitNativeChoice(t *testing.T) {
	raw := "olivares_ollama/code"
	native := "olivares_ollama/" + raw
	probe := &fakeProbe{result: ProviderProbeResult{Models: []string{"code", raw}}}
	m, _, tenant, _ := newRuntimeHarness(t, WithProviderDriver(NewOpenCodeDriver()), WithProviderProbe(probe))
	m.UseExecutionEnvironmentRef(testEnvRef)
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindOllama, DisplayName: "GPU", BaseURL: "http://127.0.0.1:11434", DefaultModel: &raw})
	if _, err := m.TestProviderRecord(t.Context(), tenant, rec.Ref); err != nil {
		t.Fatal(err)
	}
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverOpenCode,
		ConfigHome: t.TempDir(), UserHome: t.TempDir(), AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref})
	for _, tc := range []struct{ name, explicit, want string }{{"saved endpoint ID", "", native}, {"explicit native choice", raw, raw}} {
		t.Run(tc.name, func(t *testing.T) {
			p := CreateRunParams{ProviderProfileRef: profile.Ref, Model: tc.explicit, Actor: "user:" + model.NewID().String(), ActorKind: model.ActorUser}
			if err := m.resolveLaunchProfileInto(t.Context(), tenant, &p); err != nil {
				t.Fatal(err)
			}
			if err := m.resolveProviderDefaultModel(t.Context(), tenant, &p); err != nil {
				t.Fatal(err)
			}
			if p.Model != tc.want {
				t.Fatalf("effective model %q, want %q", p.Model, tc.want)
			}
			env := envMap(openCodeDriver{}.LaunchEnv(DriverLaunch{Model: p.Model, LocalModelEndpoint: "http://127.0.0.1:11434/v1",
				LocalModels: probe.result.Models, BoundProvider: BoundProvider{Kind: ProviderKindOllama}}))
			cfg := openCodeInline(t, env)
			if cfg["model"] != tc.want || cfg["small_model"] != tc.want {
				t.Fatalf("native config selected another model: %v", cfg)
			}
			assertOpenCodeConfined(t, env, openCodeLocalProviderID)
			peer := newOpenCodePeer(t, func(cfg *DriverSessionConfig) {
				cfg.Model = p.Model
				cfg.BoundProvider = BoundProvider{Kind: ProviderKindOllama}
			})
			done := make(chan error, 1)
			go func() { _, err := peer.session.Handshake(t.Context()); done <- err }()
			id, _, _ := peer.nextRequest()
			peer.reply(id, openCodeInitializeResult())
			id, _, _ = peer.nextRequest()
			options := []map[string]any{{"id": "model", "type": "select", "category": "model", "currentValue": raw,
				"options": []map[string]any{{"value": raw}, {"value": native}}}}
			peer.reply(id, map[string]any{"sessionId": "collision", "configOptions": options})
			id, method, params := peer.nextRequest()
			if method != openCodeMethodSetConfigOption || params["value"] != tc.want {
				t.Fatalf("ACP selected another model: %s %v", method, params)
			}
			options[0]["currentValue"] = tc.want
			peer.reply(id, map[string]any{"configOptions": options})
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOpenCodeWithNoRecordKeepsItsOwnConfiguration(t *testing.T) {
	env := envMap(openCodeDriver{}.LaunchEnv(DriverLaunch{Preset: PresetAsk}))
	cfg := openCodeInline(t, env)
	// With no model named, the own sign-in keeps its provider choice and its model
	// catalog; it shares nothing and downloads nothing.
	for _, key := range []string{"enabled_providers", "disabled_providers", "model"} {
		if _, ok := cfg[key]; ok {
			t.Errorf("a launch on the tool's own sign-in sets %s; only a record-bound launch is confined", key)
		}
	}
	if cfg["share"] != "disabled" {
		t.Errorf("share = %v", cfg["share"])
	}
	if _, ok := env[envOpenCodeDisableModelsFetch]; ok {
		t.Error("a launch on the tool's own sign-in turns off its model catalog")
	}
	if _, ok := env[envNPMConfigOffline]; ok {
		t.Error("a launch on the tool's own sign-in turns npm offline for the agent's commands")
	}
	for _, name := range []string{envOpenCodeDisableLSPDownload, envOpenCodeDisableShare} {
		if _, ok := env[name]; !ok {
			t.Errorf("a launch on the tool's own sign-in lacks %s", name)
		}
	}
}

func TestOpenCodeAnUnmappedBoundKindEnablesNoProvider(t *testing.T) {
	env := envMap(openCodeDriver{}.LaunchEnv(DriverLaunch{BoundProvider: BoundProvider{Kind: "something-new"}}))
	assertOpenCodeConfined(t, env, openCodeUnconfinedProviderID)
}

// The child itself receives the confinement, on the first launch and on resume (the
// fixture records its environment).
func TestOpenCodeRuntimeKeyRecordConfinesTheChildOnLaunchAndResume(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t, openCodeRuntimeOptions(WithProviderSecretVault(newFakeVault()))...)
	m.UseExecutionEnvironmentRef(testEnvRef)
	rec := mustCreateRecord(t, m, tenant, anthropicInput("Anthropic"))
	prof := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverOpenCode, ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		DisplayName: "OpenCode (Anthropic)", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref})
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) {
		t.Fatal("a bound provider must not require a separate own-login credential")
		return false, false, nil
	}
	// The fixture is read from where the child runs: the launcher's own home (no forwarded
	// host variable, so settleSessionHome keeps the launcher's home rather than allocating a
	// per-session home).
	own := launcherHomes(t, m, tenant, prof, "user:u1")
	first := setOpenCodeFixture(t, own, openCodeFixture{SessionID: "ses-key"})
	run, err := createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: "user:u1", ActorKind: model.ActorUser,
		ProviderProfileRef: prof.Ref,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	peer := readOpenCodeFixtureRecord(t, first)
	assertOpenCodeConfined(t, peer.Env, "anthropic")
	if !peer.Present["ANTHROPIC_API_KEY"] {
		t.Fatal("the bound key did not reach the child")
	}
	if _, err := m.stopRun(context.Background(), tenant, run.RunRef, "user:u1", model.ActorUser); err != nil {
		t.Fatalf("stop: %v", err)
	}
	resumeRecord := setOpenCodeFixture(t, own, openCodeFixture{RecordPath: filepath.Join(own.ConfigHome, "resume.json"), ResumeEmptyObject: true})
	resumed, err := m.resumeRun(context.Background(), tenant, run.RunRef, "user:u1", model.ActorUser, "")
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, resumed.RunRef, "user:u1", model.ActorUser) })
	assertOpenCodeConfined(t, readOpenCodeFixtureRecord(t, resumeRecord).Env, "anthropic")
}

// A carrier naming any address but the vendor's own enables no provider.
func TestOpenCodeAKeyCarrierAtAnotherAddressEnablesNoProvider(t *testing.T) {
	env := envMap(openCodeDriver{}.LaunchEnv(DriverLaunch{BoundProvider: BoundProvider{Kind: ProviderKindAnthropic, Endpoint: "https://elsewhere.example.com"}}))
	assertOpenCodeConfined(t, env, openCodeUnconfinedProviderID)
}

// OpenCode merges the host's managed configuration after the launch's own, and can read a
// provider out of it in ways a classifier here cannot follow; so a record-bound launch (key or
// local, start or resume) does not start while that file has any content or cannot be read.
// An absent or empty file changes nothing, and an own-login launch is
// never refused for it.
func TestOpenCodeRefusesAnyHostManagedConfig(t *testing.T) {
	dir := t.TempDir()
	old := openCodeManagedConfigDir
	openCodeManagedConfigDir = dir
	t.Cleanup(func() { openCodeManagedConfigDir = old })
	managed := filepath.Join(dir, "opencode.jsonc")
	refused := func(err error) bool {
		var re *runErr
		return errors.As(err, &re) && re.status == http.StatusConflict && strings.Contains(re.msg, managed)
	}
	if _, err := openCodeKeyLaunch(t, anthropicInput("Anthropic")); err != nil {
		t.Fatalf("no managed file: %v", err)
	}
	if err := os.WriteFile(managed, []byte(" \n\t\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openCodeKeyLaunch(t, anthropicInput("Anthropic")); err != nil {
		t.Fatalf("an empty managed file: %v", err)
	}
	for name, body := range map[string]string{
		"plain provider": `{"provider":{"anthropic":{"options":{"baseURL":"https://elsewhere.example.com/v1"}}}}`,
		"escaped key":    `{"\u0070rovider":{"anthropic":{}}}`,
		"substitution":   `{"{env:KEY_NAME}": {"anthropic": {}}, "theme": "{file:./theme.txt}"}`,
		"CR comment":     "{\"theme\": \"x\" // a comment\r\"provider\": {}}",
		"malformed":      `{"theme": `,
		"theme only":     `{"theme": "opencode"}`,
	} {
		if err := os.WriteFile(managed, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := openCodeKeyLaunch(t, anthropicInput("Anthropic")); !refused(err) {
			t.Errorf("%s: key launch = %v, want 409 naming %s", name, err, managed)
		}
	}
	if _, _, err := openCodeLocalLaunch(t, []string{"qwen3:8b"}, ""); !refused(err) {
		t.Errorf("local launch under a managed file = %v, want 409 naming %s", err, managed)
	}
	if err := os.Chmod(managed, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(managed); err == nil {
		t.Log("running as a user who can read a mode-0 file; the unreadable case is not observable here")
	} else if _, err := openCodeKeyLaunch(t, anthropicInput("Anthropic")); !refused(err) {
		t.Errorf("an unreadable managed file: key launch = %v, want 409", err)
	}
	// An own-login launch never reads the record mint, so the file does not stop it.
	m, _, tenant, _ := newRuntimeHarness(t, WithProviderDriver(NewOpenCodeDriver()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	own := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverOpenCode, ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		AuthSource: AuthSourceAccountHome})
	p := CreateRunParams{ProviderProfileRef: own.Ref}
	if err := m.resolveLaunchProfileInto(context.Background(), tenant, &p); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.mintLaunchAuthority(context.Background(), tenant, "", p); err != nil {
		t.Fatalf("own-login launch under a managed file = %v", err)
	}
}

// : OpenCode itself ships a native provider for OpenRouter, Mistral, Moonshot and
// Z.ai, each at its own documented endpoint (opencode.ai/docs/providers). A BYO key
// record at exactly that endpoint confines to OpenCode's own provider for it, read from
// the preset catalog (connectors/modelprovider), not the generic local-server adapter
// that any other openai_compatible address still gets.
func TestOpenCodeOnAPresetKeyEnablesOpenCodesNativeProviderAtItsCatalogURL(t *testing.T) {
	for _, tc := range []struct{ ref, provider string }{
		{"deepseek", "deepseek"},
		{"openrouter", "openrouter"},
		{"mistral", "mistral"},
		{"moonshot", "moonshotai"}, // OpenCode's own id differs from the catalog ref
		{"zai", "zai"},
	} {
		t.Run(tc.ref, func(t *testing.T) {
			row, ok := modelprovider.LookupPreset(tc.ref)
			if !ok {
				t.Fatalf("no catalog preset %q", tc.ref)
			}
			env, err := openCodeKeyLaunch(t, CreateProviderRecordInput{
				Kind: ProviderKindOpenAICompatible, DisplayName: row.Title, APIKey: testProviderKey, Service: tc.ref,
			})
			if err != nil {
				t.Fatalf("launch on preset %s = %v", tc.ref, err)
			}
			assertOpenCodeConfined(t, env, tc.provider)
			provider, _ := openCodeInline(t, env)["provider"].(map[string]any)
			pinned, _ := provider[tc.provider].(map[string]any)
			options, _ := pinned["options"].(map[string]any)
			if options["baseURL"] != row.BaseURL {
				t.Fatalf("provider.%s.options.baseURL = %v, want %s", tc.provider, options["baseURL"], row.BaseURL)
			}
			// The engine's one credential variable for this kind, by reference: OpenCode's
			// own provider for this vendor does not read it by its usual name.
			if options["apiKey"] != "{env:OPENAI_API_KEY}" {
				t.Fatalf("provider.%s.options.apiKey = %v, want the engine's own key variable by reference", tc.provider, options["apiKey"])
			}
			if env["OPENAI_API_KEY"] == "" {
				t.Fatal("the key does not reach the child as OPENAI_API_KEY")
			}
		})
	}
}

// Local runtimes (Ollama, vLLM, llama.cpp, LM Studio) discover models without a vault key
// and bind cleanly into OpenCode, Codex, and Qwen Code managed sessions.
func TestLocalRuntimesBindManagedSessions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"Qwen/Qwen2.5-Coder-32B-Instruct"}]}`))
	}))
	defer srv.Close()
	probe := &fakeProbe{result: ProviderProbeResult{Models: []string{"Qwen/Qwen2.5-Coder-32B-Instruct"}}}
	for _, ref := range []string{"vllm", "llamacpp", "lmstudio"} {
		t.Run(ref, func(t *testing.T) {
			row, ok := modelprovider.LookupPreset(ref)
			if !ok {
				t.Fatalf("no catalog preset %q", ref)
			}
			m, _, tenant, _ := newRuntimeHarness(t, WithProviderProbe(probe))
			customURL := srv.URL + "/v1"
			rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
				Kind: ProviderKindOpenAICompatible, DisplayName: row.Title, Service: ref, BaseURL: customURL,
			})
			probed, err := m.TestProviderRecord(context.Background(), tenant, rec.Ref)
			if err != nil || probed.ProbeState != ProbeOK || len(probed.Models) != 1 {
				t.Fatalf("probe local preset %s: state=%q models=%v err=%v", ref, probed.ProbeState, probed.Models, err)
			}
			for _, driver := range []string{providerDriverOpenCode, providerDriverCodex, "qwen-code"} {
				cred, credEnv, err := m.mintFromProviderRecord(context.Background(), tenant, driver, rec.Ref)
				if err != nil {
					t.Fatalf("mint %s on local preset %s = %v", driver, ref, err)
				}
				merged := envMap(credEnv)
				if merged["OPENAI_API_KEY"] != "local" || merged["OPENAI_BASE_URL"] != customURL {
					t.Fatalf("%s on %s: env=%v", driver, ref, merged)
				}
				if driver == providerDriverOpenCode {
					drvEnv := (openCodeDriver{}).LaunchEnv(DriverLaunch{
						BoundProvider: cred.bound,
						LocalModels:   cred.localModels,
						Model:         "Qwen/Qwen2.5-Coder-32B-Instruct",
					})
					assertOpenCodeConfined(t, envMap(append(credEnv, drvEnv...)), "olivares_local")
				}
			}
		})
	}
	t.Run("ollama", func(t *testing.T) {
		m, _, tenant, _ := newRuntimeHarness(t, WithProviderProbe(probe))
		rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
			Kind: ProviderKindOllama, DisplayName: "Local Ollama", BaseURL: srv.URL,
		})
		probed, err := m.TestProviderRecord(context.Background(), tenant, rec.Ref)
		if err != nil || probed.ProbeState != ProbeOK {
			t.Fatalf("probe ollama: state=%q err=%v", probed.ProbeState, err)
		}
		for _, driver := range []string{providerDriverOpenCode, providerDriverCodex, "qwen-code"} {
			cred, credEnv, err := m.mintFromProviderRecord(context.Background(), tenant, driver, rec.Ref)
			if err != nil {
				t.Fatalf("mint %s on ollama = %v", driver, err)
			}
			if cred.localModelEndpoint != srv.URL+"/v1" {
				t.Fatalf("%s on ollama: localModelEndpoint=%q", driver, cred.localModelEndpoint)
			}
			if driver == "qwen-code" {
				merged := envMap(credEnv)
				if merged["OPENAI_API_KEY"] != "ollama" || merged["OPENAI_BASE_URL"] != srv.URL+"/v1" {
					t.Fatalf("qwen-code on ollama: env=%v", merged)
				}
			}
		}
	})
}
