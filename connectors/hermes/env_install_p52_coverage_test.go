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

func TestEnvHelpersP52(t *testing.T) {
	t.Setenv("HERMES_MODEL", "claude-sonnet")
	t.Setenv("HERMES_YOLO_MODE", "yes")
	t.Setenv("HERMES_REDACT_SECRETS", "off")
	t.Setenv("NON_HERMES_FLAG", "true")

	cfg := hermesConfig{
		envKeys: map[string]struct{}{
			"API_SERVER_ENABLED": {},
			"CUSTOM_KEY":         {},
		},
		envValues: map[string]string{
			"API_SERVER_ENABLED": " 1 ",
			"HERMES_ALLOW_LOCAL": "false",
			"HERMES_OVERRIDE":    "  from-dotenv  ",
		},
	}

	if !cfg.hasEnvKey("CUSTOM_KEY") {
		t.Fatalf("hasEnvKey(CUSTOM_KEY) = false, want true")
	}
	if !cfg.hasEnvKey("HERMES_MODEL") {
		t.Fatalf("hasEnvKey(HERMES_MODEL from env) = false, want true")
	}
	if cfg.hasEnvKey("NON_HERMES_FLAG") {
		t.Fatalf("hasEnvKey(NON_HERMES_FLAG) = true, want false (non-HERMES_ should not fall back to os.LookupEnv)")
	}

	if got := cfg.envValue("HERMES_OVERRIDE"); got != "from-dotenv" {
		t.Fatalf("envValue(HERMES_OVERRIDE) = %q, want from-dotenv", got)
	}
	if got := cfg.hermesEnvValue("HERMES_OVERRIDE"); got != "from-dotenv" {
		t.Fatalf("hermesEnvValue(dotenv priority) = %q, want from-dotenv", got)
	}
	if got := cfg.hermesEnvValue("HERMES_MODEL"); got != "claude-sonnet" {
		t.Fatalf("hermesEnvValue(env fallback) = %q, want claude-sonnet", got)
	}
	if got := cfg.hermesEnvValue("NON_HERMES_FLAG"); got != "" {
		t.Fatalf("hermesEnvValue(NON_HERMES_FLAG) = %q, want empty", got)
	}

	if !cfg.envTruthy("API_SERVER_ENABLED") || cfg.envTruthy("HERMES_ALLOW_LOCAL") {
		t.Fatalf("unexpected envTruthy results")
	}
	if !cfg.envFalse("HERMES_ALLOW_LOCAL") || cfg.envFalse("API_SERVER_ENABLED") {
		t.Fatalf("unexpected envFalse results")
	}
	if !cfg.hermesEnvTruthy("HERMES_YOLO_MODE") || cfg.hermesEnvTruthy("NON_HERMES_FLAG") {
		t.Fatalf("unexpected hermesEnvTruthy results")
	}
	if !cfg.hermesEnvFalse("HERMES_REDACT_SECRETS") || !cfg.hermesEnvFalse("HERMES_ALLOW_LOCAL") {
		t.Fatalf("unexpected hermesEnvFalse results")
	}
}

func TestReadInstallMergeAndInvalidP52(t *testing.T) {
	stateDir := t.TempDir()
	managedDir := t.TempDir()

	userYAML := "model:\n  default: user-model\n  provider: openai\n  api_key: literal-test-value\n"
	managedYAML := "model:\n  default: managed-model\napprovals:\n  mode: strict\n"
	dotenv := "# comment\nexport API_SERVER_ENABLED=true\nHERMES_MODEL=\"env-model\"\n"

	userPath := filepath.Join(stateDir, configFileName)
	if err := os.WriteFile(userPath, []byte(userYAML), 0o600); err != nil {
		t.Fatalf("write user config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(managedDir, configFileName), []byte(managedYAML), 0o600); err != nil {
		t.Fatalf("write managed config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, ".env"), []byte(dotenv), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	s := &Source{}
	got := s.readInstall(hermesInstall{
		agentRef:   "hermes:default",
		stateDir:   stateDir,
		configPath: userPath,
		managedDir: managedDir,
		profile:    "default",
	})
	if !got.Present || got.Invalid {
		t.Fatalf("unexpected readInstall status: present=%v invalid=%v reason=%q", got.Present, got.Invalid, got.InvalidReason)
	}
	if !got.UserConfigPresent || !got.ManagedConfigPresent {
		t.Fatalf("expected both user and managed configs present")
	}
	if got.Model.Default != "managed-model" || got.Model.Provider != "openai" || got.Approvals.Mode != "strict" {
		t.Fatalf("unexpected merged config: model=%+v approvals=%+v", got.Model, got.Approvals)
	}
	if got.literalCredentialCount != 1 || got.envValue("HERMES_MODEL") != "env-model" {
		t.Fatalf("unexpected credentials/env: count=%d env=%q", got.literalCredentialCount, got.envValue("HERMES_MODEL"))
	}

	badDir := t.TempDir()
	badPath := filepath.Join(badDir, configFileName)
	if err := os.WriteFile(badPath, []byte("model: [unterminated\n"), 0o600); err != nil {
		t.Fatalf("write invalid yaml: %v", err)
	}
	bad := s.readInstall(hermesInstall{
		agentRef:   "hermes:bad",
		stateDir:   badDir,
		configPath: badPath,
		managedDir: filepath.Join(badDir, "no-managed"),
	})
	if !bad.Invalid || bad.InvalidReason == "" {
		t.Fatalf("expected Invalid=true for malformed YAML, got %+v", bad)
	}
}

func TestStringListUnmarshalYAMLP52(t *testing.T) {
	var seq stringList
	if err := yaml.Unmarshal([]byte("- alpha\n- '  '\n- beta\n"), &seq); err != nil {
		t.Fatalf("unmarshal sequence: %v", err)
	}
	if !reflect.DeepEqual([]string(seq), []string{"alpha", "beta"}) {
		t.Fatalf("sequence = %v, want [alpha beta]", seq)
	}

	var scalar stringList
	if err := yaml.Unmarshal([]byte("  solo  \n"), &scalar); err != nil {
		t.Fatalf("unmarshal scalar: %v", err)
	}
	if !reflect.DeepEqual([]string(scalar), []string{"solo"}) {
		t.Fatalf("scalar = %v, want [solo]", scalar)
	}

	var blank stringList
	if err := yaml.Unmarshal([]byte("\"   \"\n"), &blank); err != nil {
		t.Fatalf("unmarshal blank scalar: %v", err)
	}
	if len(blank) != 0 {
		t.Fatalf("blank scalar = %v, want empty", blank)
	}

	var mapping stringList
	if err := yaml.Unmarshal([]byte("z_cmd: true\na_cmd: 1\ndisabled_false: false\ndisabled_zero: 0\ndisabled_off: off\n"), &mapping); err != nil {
		t.Fatalf("unmarshal mapping: %v", err)
	}
	if !reflect.DeepEqual([]string(mapping), []string{"a_cmd", "z_cmd"}) {
		t.Fatalf("mapping = %v, want [a_cmd z_cmd]", mapping)
	}
}
