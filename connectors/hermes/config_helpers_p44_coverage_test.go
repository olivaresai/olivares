// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package hermes

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

func boolPtrHermesP44(v bool) *bool { return &v }

func TestStringListUnmarshalYAMLP44(t *testing.T) {
	t.Parallel()

	t.Run("sequence trims and drops blanks", func(t *testing.T) {
		var l stringList
		if err := yaml.Unmarshal([]byte("  - alpha \n  - '  '\n  - beta\n"), &l); err != nil {
			t.Fatalf("sequence unmarshal error: %v", err)
		}
		if !reflect.DeepEqual([]string(l), []string{"alpha", "beta"}) {
			t.Fatalf("got %v, want [alpha beta]", l)
		}
	})

	t.Run("scalar non-empty and blank", func(t *testing.T) {
		var l stringList
		if err := yaml.Unmarshal([]byte(`" single "`), &l); err != nil {
			t.Fatalf("scalar unmarshal error: %v", err)
		}
		if !reflect.DeepEqual([]string(l), []string{"single"}) {
			t.Fatalf("got %v, want [single]", l)
		}
		var blank stringList = []string{"prev"}
		if err := yaml.Unmarshal([]byte(`"   "`), &blank); err != nil {
			t.Fatalf("blank scalar error: %v", err)
		}
		if blank != nil {
			t.Fatalf("expected nil for blank scalar, got %v", blank)
		}
	})

	t.Run("mapping filters false 0 off and sorts keys", func(t *testing.T) {
		var l stringList
		raw := "zeta: true\ndisabled1: false\ndisabled2: 0\ndisabled3: off\nalpha: enabled\n"
		if err := yaml.Unmarshal([]byte(raw), &l); err != nil {
			t.Fatalf("mapping unmarshal error: %v", err)
		}
		if !reflect.DeepEqual([]string(l), []string{"alpha", "zeta"}) {
			t.Fatalf("got %v, want [alpha zeta]", l)
		}
	})

	t.Run("zero node is no-op", func(t *testing.T) {
		var l stringList
		if err := l.UnmarshalYAML(&yaml.Node{}); err != nil {
			t.Fatalf("zero node error: %v", err)
		}
	})
}

func TestDeepMergeAndAsStringMapP44(t *testing.T) {
	t.Parallel()

	if m, ok := asStringMap(map[string]any{"a": 1}); !ok || m["a"] != 1 {
		t.Fatalf("asStringMap(map[string]any) failed: %v, %v", m, ok)
	}
	if m, ok := asStringMap(map[any]any{"k": "v"}); !ok || m["k"] != "v" {
		t.Fatalf("asStringMap(map[any]any string keys) failed: %v, %v", m, ok)
	}
	if _, ok := asStringMap(map[any]any{1: "v"}); ok {
		t.Fatal("expected false for non-string map[any]any key")
	}
	if _, ok := asStringMap("not-a-map"); ok {
		t.Fatal("expected false for scalar")
	}

	dst := map[string]any{
		"model": map[string]any{"provider": "anthropic", "default": "claude-sonnet"},
		"keep":  true,
	}
	src := map[string]any{
		"model": map[string]any{"default": "claude-opus", "max_tokens": 4096},
		"added": "yes",
	}
	deepMerge(dst, src)
	modelMap := dst["model"].(map[string]any)
	if modelMap["provider"] != "anthropic" || modelMap["default"] != "claude-opus" || modelMap["max_tokens"] != 4096 {
		t.Fatalf("unexpected merged model: %#v", modelMap)
	}
	if dst["keep"] != true || dst["added"] != "yes" {
		t.Fatalf("unexpected top-level merge: %#v", dst)
	}

	dir := t.TempDir()
	if _, present, err := readYAMLMap(filepath.Join(dir, "missing.yaml")); present || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: present=%v err=%v", present, err)
	}
	emptyPath := filepath.Join(dir, "empty.yaml")
	if err := os.WriteFile(emptyPath, []byte(""), 0o600); err != nil {
		t.Fatalf("write empty: %v", err)
	}
	if m, present, err := readYAMLMap(emptyPath); !present || err != nil || len(m) != 0 {
		t.Fatalf("empty file: m=%v present=%v err=%v", m, present, err)
	}
	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte(":\n\t[invalid"), 0o600); err != nil {
		t.Fatalf("write bad: %v", err)
	}
	if _, present, err := readYAMLMap(badPath); !present || err == nil {
		t.Fatalf("bad yaml: present=%v err=%v", present, err)
	}
}

func TestDotenvEvidenceAndLiteralsP44(t *testing.T) {
	t.Parallel()

	if !dotenvValueAllowed("API_SERVER_ENABLED") || !dotenvValueAllowed("TELEGRAM_ALLOW_ALL_USERS") {
		t.Fatal("expected allowlisted dotenv keys to be allowed")
	}
	if dotenvValueAllowed("ANTHRO" + "PIC_API_KEY") {
		t.Fatal("expected secret env key value to be disallowed")
	}
	if got := normalizeDotenvValue(`  "hello world"  `); got != "hello world" {
		t.Fatalf("normalizeDotenvValue double-quoted = %q", got)
	}
	if got := normalizeDotenvValue(` 'single' `); got != "single" {
		t.Fatalf("normalizeDotenvValue single-quoted = %q", got)
	}

	stateDir := t.TempDir()
	managedDir := t.TempDir()
	stateEnv := "# comment\nexport API_SERVER_ENABLED=\"true\"\nANTHROPIC_API_KEY=secret-value\nBADLINE\n"
	managedEnv := "HERMES_MODEL='openai/gpt-5'\nDISCORD_ALLOW_ALL_USERS=yes\n"
	if err := os.WriteFile(filepath.Join(stateDir, ".env"), []byte(stateEnv), 0o600); err != nil {
		t.Fatalf("write state .env: %v", err)
	}
	if err := os.WriteFile(filepath.Join(managedDir, ".env"), []byte(managedEnv), 0o600); err != nil {
		t.Fatalf("write managed .env: %v", err)
	}

	keys, values := readEnvEvidence(stateDir, managedDir)
	for _, wantKey := range []string{"API_SERVER_ENABLED", "ANTHRO" + "PIC_API_KEY", "HERMES_MODEL", "DISCORD_ALLOW_ALL_USERS"} {
		if _, ok := keys[wantKey]; !ok {
			t.Errorf("expected key %q in envKeys", wantKey)
		}
	}
	if values["API_SERVER_ENABLED"] != "true" || values["HERMES_MODEL"] != "openai/gpt-5" || values["DISCORD_ALLOW_ALL_USERS"] != "yes" {
		t.Fatalf("unexpected envValues: %#v", values)
	}
	if _, leaked := values["ANTHRO"+"PIC_API_KEY"]; leaked {
		t.Fatal("secret value must not be captured in envValues")
	}

	root := map[string]any{
		"model": map[string]any{"api_key": "literal-secret"},
		"custom_providers": map[string]any{
			"corp":   map[string]any{"api_key": "corp-literal"},
			"envref": map[string]any{"api_key": "${CORP_KEY}"},
			"blank":  map[string]any{"api_key": "   "},
		},
	}
	count, sources := countLiteralCredentials(root)
	want := []string{"custom_providers.corp.api_key", "model." + "api_key"}
	if count != 2 || !reflect.DeepEqual(sources, want) {
		t.Fatalf("countLiteralCredentials = (%d, %v), want (2, %v)", count, sources, want)
	}
	if literalSecretAt(root, "missing", "api_key") {
		t.Fatal("expected false for missing path")
	}
	if literalSecretValue(123) {
		t.Fatal("expected false for non-string value")
	}
}

func TestConfigResolversAndBoolHelpersP44(t *testing.T) {
	t.Parallel()

	cfg := hermesConfig{
		Model: modelConfig{
			Default:  "claude-sonnet",
			Provider: "anthropic",
		},
		FallbackProviders: []string{"openrouter", "  "},
		CustomProviders: map[string]customProvider{
			"vllm":  {Model: "llama-3", Models: []string{"qwen-2", "openai/gpt-5"}, Default: "mistral-large"},
			"empty": {},
		},
		CommandAllowlist: []string{"ls", "git", " "},
		Approvals:        approvalsConfig{CommandAllowlist: []string{"git", "rg"}},
		Platforms: map[string]platformConfig{
			"Slack":      {Enabled: boolPtrHermesP44(true)},
			"Disabled":   {Enabled: boolPtrHermesP44(false)},
			"open_webui": {},
		},
		MCPServers: map[string]mcpServer{
			"fs":    {Command: "mcp-fs"},
			"empty": {},
		},
		envKeys: map[string]struct{}{
			"TELEGRAM_BOT_TOKEN": {},
			"WHATSAPP_SESSION":   {},
			"EMAIL_ADDRESS":      {},
		},
		envValues: map[string]string{
			"API_SERVER_ENABLED": "yes",
		},
	}

	if got := cfg.commandAllowlistCount(); got != 3 {
		t.Fatalf("commandAllowlistCount = %d, want 3", got)
	}
	wantModels := []string{
		"anthropic/claude-sonnet",
		"empty/claude-sonnet",
		"openai/gpt-5",
		"openrouter/claude-sonnet",
		"vllm/llama-3",
		"vllm/mistral-large",
		"vllm/qwen-2",
	}
	if got := cfg.modelRefs(); !reflect.DeepEqual(got, wantModels) {
		t.Fatalf("modelRefs = %v, want %v", got, wantModels)
	}
	if got := cfg.mcpServerNames(); !reflect.DeepEqual(got, []string{"fs"}) {
		t.Fatalf("mcpServerNames = %v, want [fs]", got)
	}
	if got := cfg.enabledChannels(); !reflect.DeepEqual(got, []string{"api_server", "email", "open_webui", "slack", "telegram", "whatsapp"}) {
		t.Fatalf("enabledChannels = %v", got)
	}
	if got := cfg.enabledMessagingChannels(); !reflect.DeepEqual(got, []string{"email", "slack", "telegram", "whatsapp"}) {
		t.Fatalf("enabledMessagingChannels = %v", got)
	}

	if !truthy("ENABLED") || truthy("false") {
		t.Fatal("truthy check failed")
	}
	if !explicitFalse("disabled") || explicitFalse("true") {
		t.Fatal("explicitFalse check failed")
	}
	if boolPtrState(nil) != "absent" || boolPtrState(boolPtrHermesP44(true)) != "true" || boolPtrState(boolPtrHermesP44(false)) != "false" {
		t.Fatal("boolPtrState check failed")
	}
	if boolStr(true) != "true" || boolStr(false) != "false" {
		t.Fatal("boolStr check failed")
	}
	if got := firstNonEmpty("", "  ", " win ", "lose"); got != "win" {
		t.Fatalf("firstNonEmpty = %q, want win", got)
	}
	if got := sortedKeys(map[string]struct{}{"b": {}, "a": {}}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("sortedKeys = %v", got)
	}
}
