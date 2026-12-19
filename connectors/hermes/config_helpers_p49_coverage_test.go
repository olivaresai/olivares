// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package hermes

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

func boolPtrP49(v bool) *bool { return &v }

func TestStringListUnmarshalYAMLP49(t *testing.T) {
	var seq struct {
		Items stringList `yaml:"items"`
	}
	if err := yaml.Unmarshal([]byte("items:\n  - ' alpha '\n  - ''\n  - beta\n"), &seq); err != nil {
		t.Fatalf("sequence unmarshal error: %v", err)
	}
	if !reflect.DeepEqual([]string(seq.Items), []string{"alpha", "beta"}) {
		t.Fatalf("sequence items = %v", seq.Items)
	}

	var scalar struct {
		Items stringList `yaml:"items"`
	}
	if err := yaml.Unmarshal([]byte("items: ' single '\n"), &scalar); err != nil {
		t.Fatalf("scalar unmarshal error: %v", err)
	}
	if !reflect.DeepEqual([]string(scalar.Items), []string{"single"}) {
		t.Fatalf("scalar items = %v", scalar.Items)
	}

	var blank struct {
		Items stringList `yaml:"items"`
	}
	if err := yaml.Unmarshal([]byte("items: '   '\n"), &blank); err != nil {
		t.Fatalf("blank scalar unmarshal error: %v", err)
	}
	if blank.Items != nil {
		t.Fatalf("blank scalar items = %v, want nil", blank.Items)
	}

	var mapping struct {
		Items stringList `yaml:"items"`
	}
	rawMap := "items:\n  zebra: true\n  alpha: '1'\n  skip_false: false\n  skip_zero: 0\n  skip_off: off\n"
	if err := yaml.Unmarshal([]byte(rawMap), &mapping); err != nil {
		t.Fatalf("mapping unmarshal error: %v", err)
	}
	if !reflect.DeepEqual([]string(mapping.Items), []string{"alpha", "zebra"}) {
		t.Fatalf("mapping items = %v, want [alpha zebra]", mapping.Items)
	}
}

func TestDeepMergeAndAsStringMapP49(t *testing.T) {
	if _, ok := asStringMap("scalar"); ok {
		t.Fatalf("scalar should not convert to string map")
	}
	if _, ok := asStringMap(map[any]any{1: "bad"}); ok {
		t.Fatalf("non-string key map should fail asStringMap")
	}
	m, ok := asStringMap(map[any]any{"k": "v"})
	if !ok || m["k"] != "v" {
		t.Fatalf("asStringMap(map[any]any) = (%v, %v)", m, ok)
	}

	dst := map[string]any{
		"model": map[string]any{
			"default":  "sonnet",
			"provider": "anthropic",
		},
		"keep": "base",
	}
	src := map[string]any{
		"model": map[any]any{
			"default": "opus",
		},
		"added": 42,
	}
	deepMerge(dst, src)
	mergedModel := dst["model"].(map[string]any)
	if mergedModel["default"] != "opus" || mergedModel["provider"] != "anthropic" || dst["keep"] != "base" || dst["added"] != 42 {
		t.Fatalf("unexpected deepMerge result: %+v", dst)
	}
}

func TestDotenvEvidenceAndNormalizeHelpersP49(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	content := "# comment\nexport HERMES_MODEL=\"claude-3-7-sonnet\"\nTELEGRAM_BOT_TOKEN='secret-not-stored'\nSLACK_ALLOW_ALL_USERS=true\ninvalid_line_without_equals\n=missing_key\n"
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	keys := map[string]struct{}{}
	values := map[string]string{}
	addDotenvEvidence(keys, values, envFile)

	if _, ok := keys["TELEGRAM_BOT_TOKEN"]; !ok {
		t.Fatalf("expected TELEGRAM_BOT_TOKEN in keys")
	}
	if _, ok := values["TELEGRAM_BOT_TOKEN"]; ok {
		t.Fatalf("secret TELEGRAM_BOT_TOKEN value must not be retained")
	}
	if values["HERMES_MODEL"] != "claude-3-7-sonnet" || values["SLACK_ALLOW_ALL_USERS"] != "true" {
		t.Fatalf("unexpected retained dotenv values: %+v", values)
	}

	if !dotenvValueAllowed("API_SERVER_ENABLED") || !dotenvValueAllowed("DISCORD_ALLOW_ALL_USERS") || dotenvValueAllowed("OPENAI_API_KEY") {
		t.Fatalf("unexpected dotenvValueAllowed behavior")
	}
	if normalizeDotenvValue(`  "quoted"  `) != "quoted" || normalizeDotenvValue(` 'single' `) != "single" {
		t.Fatalf("unexpected normalizeDotenvValue behavior")
	}

	root := map[string]any{
		"model": map[string]any{"api_key": "raw-literal"},
		"custom_providers": map[string]any{
			"corp/llm": map[string]any{"api_key": "inline-secret"},
			"safe":     map[string]any{"api_key": "${SAFE_ENV_VAR}"},
		},
	}
	count, sources := countLiteralCredentials(root)
	if count != 2 || !reflect.DeepEqual(sources, []string{"custom_providers.corp-llm.api_key", "model." + "api_key"}) {
		t.Fatalf("countLiteralCredentials = (%d, %v)", count, sources)
	}
	if literalSecretAt(root, "custom_providers", "safe", "api_key") {
		t.Fatalf("env placeholder should not count as literal secret")
	}
}

func TestHermesModelChannelAndBoolHelpersP49(t *testing.T) {
	cfg := hermesConfig{
		Model:             modelConfig{Default: "claude-3-7-sonnet", Provider: ""},
		FallbackProviders: stringList{"openai"},
		CustomProviders: map[string]customProvider{
			"local": {Models: stringList{"llama3", "custom/qwen"}},
			"empty": {},
		},
		CommandAllowlist: stringList{"git", "ls", " "},
		Approvals:        approvalsConfig{CommandAllowlist: stringList{"ls", "rg"}},
		Skills:           skillsConfig{Config: map[string]map[string]any{"team/audit": {}}},
		stateFacts:       hermesStateFacts{SkillNames: []string{"lint"}},
		MCPServers: map[string]mcpServer{
			"ops/db": {Command: "mcp-db"},
			"blank":  {},
		},
		Platforms: map[string]platformConfig{
			"Slack":    {Enabled: boolPtrP49(true)},
			"disabled": {Enabled: boolPtrP49(false)},
			"webhooks": {},
		},
		envKeys: map[string]struct{}{
			"TELEGRAM_BOT_TOKEN": {},
			"WHATSAPP_SESSION":   {},
			"EMAIL_ADDRESS":      {},
		},
		envValues: map[string]string{
			"API_SERVER_ENABLED": "yes",
			"HERMES_MODEL":       "override-model",
		},
	}

	if got := cfg.modelName(); got != "override-model" {
		t.Fatalf("modelName() = %q, want override-model", got)
	}
	if got := cfg.providerName(); got != "anthropic" {
		t.Fatalf("providerName() = %q, want anthropic", got)
	}
	if got := cfg.commandAllowlistCount(); got != 3 {
		t.Fatalf("commandAllowlistCount() = %d, want 3", got)
	}
	if got := cfg.skillNames(); !reflect.DeepEqual(got, []string{"lint", "team-audit"}) {
		t.Fatalf("skillNames() = %v", got)
	}
	if got := cfg.mcpServerNames(); !reflect.DeepEqual(got, []string{"ops-db"}) {
		t.Fatalf("mcpServerNames() = %v", got)
	}
	if got := documentedChannelKeys(cfg.envKeys); !reflect.DeepEqual(got, []string{"email", "telegram", "whatsapp"}) {
		t.Fatalf("documentedChannelKeys() = %v", got)
	}
	if got := cfg.enabledChannels(); !reflect.DeepEqual(got, []string{"api_server", "email", "slack", "telegram", "webhooks", "whatsapp"}) {
		t.Fatalf("enabledChannels() = %v", got)
	}
	if got := cfg.enabledMessagingChannels(); !reflect.DeepEqual(got, []string{"email", "slack", "telegram", "whatsapp"}) {
		t.Fatalf("enabledMessagingChannels() = %v", got)
	}
	refs := cfg.modelRefs()
	if len(refs) < 4 {
		t.Fatalf("expected at least 4 modelRefs, got %v", refs)
	}

	if !truthy("ENABLED") || truthy("false") || !explicitFalse("DISABLED") || explicitFalse("yes") {
		t.Fatalf("unexpected truthy/explicitFalse behavior")
	}
	if boolPtrState(nil) != "absent" || boolPtrState(boolPtrP49(true)) != "true" || boolPtrState(boolPtrP49(false)) != "false" {
		t.Fatalf("unexpected boolPtrState behavior")
	}
	if boolStr(true) != "true" || boolStr(false) != "false" || firstNonEmpty("", "  ", " ok ") != "ok" {
		t.Fatalf("unexpected boolStr/firstNonEmpty behavior")
	}
}
