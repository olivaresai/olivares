// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openclaw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func boolPtrP44(v bool) *bool { return &v }

func TestUnmarshalJSONTypesP44(t *testing.T) {
	t.Parallel()

	t.Run("channelsConfig defaults and lowercased providers", func(t *testing.T) {
		var ch channelsConfig
		raw := []byte(`{"defaults":{"groupPolicy":"allowlist","contextVisibility":"private"},"Slack":{"dmPolicy":"pairing"},"TELEGRAM":{"enabled":false}}`)
		if err := json.Unmarshal(raw, &ch); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ch.Defaults.GroupPolicy != "allowlist" || ch.Defaults.ContextVisibility != "private" {
			t.Fatalf("unexpected defaults: %+v", ch.Defaults)
		}
		if ch.Providers["slack"].DMPolicy != "pairing" {
			t.Fatalf("expected lowercased slack provider, got %+v", ch.Providers)
		}
		if !ptrBoolFalse(ch.Providers["telegram"].Enabled) {
			t.Fatalf("expected telegram enabled=false, got %+v", ch.Providers["telegram"])
		}
	})

	t.Run("channelsConfig invalid payloads", func(t *testing.T) {
		var ch channelsConfig
		if err := json.Unmarshal([]byte(`[]`), &ch); err == nil {
			t.Fatal("expected error for non-object channelsConfig")
		}
		if err := json.Unmarshal([]byte(`{"defaults":"bad"}`), &ch); err == nil {
			t.Fatal("expected error for invalid defaults")
		}
		if err := json.Unmarshal([]byte(`{"slack":"bad"}`), &ch); err == nil {
			t.Fatal("expected error for invalid provider entry")
		}
	})

	t.Run("modelConfig string object and invalid", func(t *testing.T) {
		var m1 modelConfig
		if err := json.Unmarshal([]byte(`"anthropic/claude-sonnet"`), &m1); err != nil {
			t.Fatalf("unexpected string unmarshal error: %v", err)
		}
		if m1.Primary != "anthropic/claude-sonnet" || len(m1.Fallbacks) != 0 {
			t.Fatalf("unexpected m1: %+v", m1)
		}
		var m2 modelConfig
		if err := json.Unmarshal([]byte(`{"primary":"openai/gpt-5","fallbacks":["anthropic/claude-haiku"]}`), &m2); err != nil {
			t.Fatalf("unexpected object unmarshal error: %v", err)
		}
		if m2.Primary != "openai/gpt-5" || !reflect.DeepEqual([]string(m2.Fallbacks), []string{"anthropic/claude-haiku"}) {
			t.Fatalf("unexpected m2: %+v", m2)
		}
		var m3 modelConfig
		if err := json.Unmarshal([]byte(`123`), &m3); err == nil {
			t.Fatal("expected error for numeric modelConfig")
		}
	})

	t.Run("stringList variants", func(t *testing.T) {
		var nullList stringList = []string{"keep"}
		if err := json.Unmarshal([]byte(`null`), &nullList); err != nil || nullList != nil {
			t.Fatalf("null: got %v, err=%v", nullList, err)
		}
		var arr stringList
		if err := json.Unmarshal([]byte(`["b","a"]`), &arr); err != nil || !reflect.DeepEqual([]string(arr), []string{"b", "a"}) {
			t.Fatalf("array: got %v, err=%v", arr, err)
		}
		var blank stringList
		if err := json.Unmarshal([]byte(`"   "`), &blank); err != nil || blank != nil {
			t.Fatalf("blank string: got %v, err=%v", blank, err)
		}
		var single stringList
		if err := json.Unmarshal([]byte(`"solo"`), &single); err != nil || !reflect.DeepEqual([]string(single), []string{"solo"}) {
			t.Fatalf("single string: got %v, err=%v", single, err)
		}
		var fromMap stringList
		if err := json.Unmarshal([]byte(`{"zeta":true,"off":false,"alpha":{}}`), &fromMap); err != nil {
			t.Fatalf("map unmarshal error: %v", err)
		}
		if !reflect.DeepEqual([]string(fromMap), []string{"alpha", "zeta"}) {
			t.Fatalf("map: got %v, want [alpha zeta]", fromMap)
		}
		var bad stringList
		if err := json.Unmarshal([]byte(`42`), &bad); err == nil {
			t.Fatal("expected error for numeric stringList")
		}
	})
}

func TestIncludeListResolveAndDeepMergeP44(t *testing.T) {
	t.Parallel()

	if got := includeList("base.json5"); !reflect.DeepEqual(got, []string{"base.json5"}) {
		t.Fatalf("includeList string: got %v", got)
	}
	if got := includeList("   "); got != nil {
		t.Fatalf("includeList blank: got %v", got)
	}
	if got := includeList([]any{"a.json5", " ", 99, "b.json5"}); !reflect.DeepEqual(got, []string{"a.json5", "b.json5"}) {
		t.Fatalf("includeList slice: got %v", got)
	}
	if got := includeList(123); got != nil {
		t.Fatalf("includeList int: got %v", got)
	}

	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	incFile := filepath.Join(sub, "inc.json5")
	if err := os.WriteFile(incFile, []byte(`{gateway: {bind: "127.0.0.1"}}`), 0o600); err != nil {
		t.Fatalf("write inc: %v", err)
	}
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.json5")
	if err := os.WriteFile(outsideFile, []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}

	if _, err := resolveIncludePath(dir, ""); err == nil {
		t.Fatal("expected error for empty include path")
	}
	resolved, err := resolveIncludePath(dir, filepath.Join("sub", "inc.json5"))
	if err != nil || filepath.Base(resolved) != "inc.json5" {
		t.Fatalf("resolveIncludePath valid: got %q, err=%v", resolved, err)
	}
	if _, err := resolveIncludePath(dir, "."); err == nil {
		t.Fatal("expected error for self-dir include")
	}
	if _, err := resolveIncludePath(dir, outsideFile); err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("expected escape error, got %v", err)
	}

	// Test readJSON5Config with include, deep merge, cycle, and depth cap.
	mainFile := filepath.Join(dir, "openclaw.json")
	if err := os.WriteFile(mainFile, []byte(`{"$include":"sub/inc.json5","gateway":{"auth":{"mode":"token"}}}`), 0o600); err != nil {
		t.Fatalf("write main: %v", err)
	}
	merged, err := readJSON5Config(mainFile, 0, map[string]struct{}{})
	if err != nil {
		t.Fatalf("readJSON5Config: %v", err)
	}
	gw, ok := getMap(merged, "gateway")
	if !ok || gw["bind"] != "127.0.0.1" {
		t.Fatalf("expected merged gateway.bind, got %#v", merged)
	}
	if _, hasInc := merged["$include"]; hasInc {
		t.Fatal("expected $include key stripped from merged map")
	}
	if _, err := readJSON5Config(mainFile, maxIncludeDepth+1, map[string]struct{}{}); err == nil {
		t.Fatal("expected depth exceeded error")
	}

	cycleA := filepath.Join(dir, "a.json5")
	cycleB := filepath.Join(dir, "b.json5")
	if err := os.WriteFile(cycleA, []byte(`{"$include":"b.json5"}`), 0o600); err != nil {
		t.Fatalf("write cycleA: %v", err)
	}
	if err := os.WriteFile(cycleB, []byte(`{"$include":"a.json5"}`), 0o600); err != nil {
		t.Fatalf("write cycleB: %v", err)
	}
	if _, err := readJSON5Config(cycleA, 0, map[string]struct{}{}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
}

func TestSubstituteEnvAndCredentialsP44(t *testing.T) {
	t.Setenv("OPENCLAW_P44_HOST", "localhost")

	in := map[string]any{
		"url":   "https://${OPENCLAW_P44_HOST}/api",
		"items": []any{"${OPENCLAW_P44_HOST}", 7},
		"flag":  true,
	}
	out, err := substituteEnv(in)
	if err != nil {
		t.Fatalf("substituteEnv: %v", err)
	}
	outMap := out.(map[string]any)
	if outMap["url"] != "https://localhost/api" {
		t.Fatalf("unexpected url: %v", outMap["url"])
	}
	items := outMap["items"].([]any)
	if items[0] != "localhost" || items[1] != 7 {
		t.Fatalf("unexpected items: %#v", items)
	}

	if _, err := substituteEnvString("${OPENCLAW_P44_MISSING_VAR_XYZ}"); err == nil {
		t.Fatal("expected error for missing env var")
	}

	root := map[string]any{
		"gateway": map[string]any{
			"auth": map[string]any{
				"token":    "raw-" + "token-value",
				"password": "${GW_PASS}",
			},
		},
		"channels": map[string]any{
			"defaults": map[string]any{"token": "ign" + "ored-default"},
			"slack":    map[string]any{"botToken": "xoxb-literal", "appToken": "${SLACK_APP}"},
		},
		"models": map[string]any{
			"providers": map[string]any{
				"openai": map[string]any{"apiKey": "literal-key"},
				"custom": map[string]any{"apiKey": map[string]any{"source": "env"}},
			},
		},
		"skills":  map[string]any{"entries": map[string]any{"s1": map[string]any{"apiKey": "skill-literal"}}},
		"plugins": map[string]any{"entries": map[string]any{"p1": map[string]any{"apiKey": "plugin-literal"}}},
	}
	count, sources := countLiteralCredentials(root)
	wantSources := []string{
		"channels.slack.botToken",
		"gateway.auth.token",
		"models.providers.openai.apiKey",
		"plugins.entries.p1.apiKey",
		"skills.entries.s1.apiKey",
	}
	if count != len(wantSources) || !reflect.DeepEqual(sources, wantSources) {
		t.Fatalf("countLiteralCredentials: got (%d, %v), want (%d, %v)", count, sources, len(wantSources), wantSources)
	}
	if !credentialPresentAt(root, "models", "providers", "custom", "apiKey") {
		t.Fatal("expected env-source map credential to be present")
	}
	if credentialPresentAt(root) {
		t.Fatal("expected empty path to return false")
	}
	if credentialPresent(map[string]any{"source": "unknown"}) {
		t.Fatal("expected unknown credential source to return false")
	}

	envCases := map[string]string{
		"ANTHROPIC_API_KEY":  "anthropic",
		"OPENAI_API_KEY":     "openai",
		"OPENROUTER_API_KEY": "openrouter",
		"GOOGLE_API_KEY":     "google",
		"GEMINI_API_KEY":     "google",
		"MISTRAL_API_KEY":    "mistral",
		"XAI_API_KEY":        "xai",
		"DEEPSEEK_API_KEY":   "deepseek",
		"GROQ_API_KEY":       "groq",
		"UNRELATED_KEY":      "",
	}
	for k, want := range envCases {
		if got := providerForEnvKey(k); got != want {
			t.Errorf("providerForEnvKey(%q) = %q, want %q", k, got, want)
		}
	}
}

func TestEffectiveAgentsAndOverlaysP44(t *testing.T) {
	t.Parallel()

	cfg := clawConfig{
		AgentRef: "openclaw:prod",
		StateDir: "/tmp/state",
		Tools: toolsConfig{
			Profile: "minimal",
			Exec:    execConfig{Security: "allowlist", Ask: boolPtrP44(true)},
		},
		Channels: channelsConfig{
			Providers: map[string]channelConfig{
				"slack":   {Enabled: boolPtrP44(true)},
				"discord": {Enabled: boolPtrP44(false)},
				"signal":  {},
			},
		},
		MCP: mcpConfig{
			Servers: map[string]mcpServer{
				"docs":  {URL: "https://mcp.example.com"},
				"empty": {},
				"local": {Command: "npx"},
			},
		},
		Agents: agentsConfig{
			Defaults: agentConfig{
				Model:   modelConfig{Primary: "claude-sonnet", Fallbacks: []string{"openai/gpt-5"}},
				Sandbox: sandboxConfig{Mode: "non-main", Scope: "session", WorkspaceAccess: "ro"},
			},
			List: []agentConfig{
				{ID: "worker", Model: modelConfig{Primary: "openai/gpt-5-mini"}, MCPServers: []string{"docs", "missing", "empty"}},
				{Name: "named", Default: boolPtrP44(true), Sandbox: sandboxConfig{Mode: "all"}},
				{Tools: toolsConfig{Profile: "full", Exec: execConfig{Ask: boolPtrP44(false)}}},
			},
		},
	}

	agents := cfg.effectiveAgents()
	if len(agents) != 3 {
		t.Fatalf("expected 3 effective agents, got %d", len(agents))
	}
	// Sorted by Subject: openclaw:prod, openclaw:prod/agent-3, openclaw:prod/worker
	if agents[0].Subject != "openclaw:prod" || !agents[0].Default || agents[0].Sandbox.Mode != "all" {
		t.Fatalf("unexpected default agent: %+v", agents[0])
	}
	if agents[1].Subject != "openclaw:prod/agent-3" || agents[1].Tools.Profile != "full" || boolValue(agents[1].Tools.Exec.Ask) {
		t.Fatalf("unexpected fallback-named agent: %+v", agents[1])
	}
	if agents[2].Subject != "openclaw:prod/worker" || !reflect.DeepEqual(agents[2].MCPServers, []string{"docs"}) {
		t.Fatalf("unexpected worker agent: %+v", agents[2])
	}

	if got := cfg.enabledChannels(); !reflect.DeepEqual(got, []string{"signal", "slack"}) {
		t.Fatalf("enabledChannels: got %v, want [signal slack]", got)
	}
	if got := cfg.modelRefsForAgent(agents[0]); !reflect.DeepEqual(got, []string{"anthropic/claude-sonnet", "openai/gpt-5"}) {
		t.Fatalf("modelRefsForAgent: got %v", got)
	}
	if got := cfg.resolveAgentMCP(nil); !reflect.DeepEqual(got, []string{"docs", "local"}) {
		t.Fatalf("resolveAgentMCP(nil): got %v", got)
	}
	if got := allowListCount([]string{"a", "b"}); got != 2 {
		t.Fatalf("allowListCount([]string): got %d, want 2", got)
	}
	if got := allowListCount("  "); got != 0 {
		t.Fatalf("allowListCount(blank): got %d, want 0", got)
	}
	if !includesStar([]any{"alice", " * "}) || includesStar([]string{"alice"}) || !includesStar("*") {
		t.Fatal("includesStar check failed")
	}
}
