// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package goose

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func boolPtr(v bool) *bool { return &v }

func TestExtensionRefAndProfileConfigHelpers(t *testing.T) {
	extTests := []struct {
		name string
		ext  extension
		want string
	}{
		{name: "url takes priority", ext: extension{URL: "https://mcp.example", Command: "/bin/mcp"}, want: "https://mcp.example"},
		{name: "command fallback", ext: extension{Command: "/usr/local/bin/mcp"}, want: "/usr/local/bin/mcp"},
		{name: "name fallback", ext: extension{}, want: "fallback-ext"},
	}
	for _, tc := range extTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := extensionRef("fallback-ext", tc.ext); got != tc.want {
				t.Errorf("extensionRef() = %q, want %q", got, tc.want)
			}
		})
	}

	cfg := profileConfig{
		Provider: "openai",
		Model:    "gpt-4o",
		Extensions: map[string]extension{
			"enabled-default":  {Command: "cmd1"},
			"enabled-explicit": {URL: "https://e.example", Enabled: boolPtr(true)},
			"disabled":         {Command: "cmd2", Enabled: boolPtr(false)},
		},
		Toolshim: &toolshimConfig{
			RequireApproval: boolPtr(false),
			AllowedTools:    []string{"read_file", "  "},
		},
	}

	if cfg.effectiveProvider() != "openai" || cfg.effectiveModel() != "gpt-4o" {
		t.Errorf("effective provider/model = (%q, %q)", cfg.effectiveProvider(), cfg.effectiveModel())
	}
	enabled := cfg.enabledExtensions()
	if len(enabled) != 2 {
		t.Fatalf("enabledExtensions() len = %d, want 2", len(enabled))
	}
	if _, ok := enabled["disabled"]; ok {
		t.Error("disabled extension should be excluded")
	}
	req, configured := cfg.requiresApproval()
	if !configured || req {
		t.Errorf("requiresApproval() = (%v, %v), want (false, true)", req, configured)
	}
	if !cfg.hasToolAllowlist() || len(cfg.allowedTools()) != 2 {
		t.Errorf("tool allowlist helpers unexpected: has=%v tools=%v", cfg.hasToolAllowlist(), cfg.allowedTools())
	}

	var empty profileConfig
	if r, c := empty.requiresApproval(); r || c {
		t.Errorf("empty.requiresApproval() = (%v, %v), want (false, false)", r, c)
	}
	if empty.hasToolAllowlist() || empty.allowedTools() != nil {
		t.Errorf("empty tool allowlist unexpected: has=%v tools=%v", empty.hasToolAllowlist(), empty.allowedTools())
	}
}

func TestPostureAndCoverageFindingsWithEnvToggles(t *testing.T) {
	fixed := time.Date(2026, 8, 20, 8, 0, 0, 0, time.UTC)

	// Without OTEL endpoint, unpinned provider/model, disabled approval -> all gaps flagged.
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	s := New()
	s.now = func() time.Time { return fixed }
	cfg := profileConfig{
		profileName: "dev",
		Extensions:  map[string]extension{"ext1": {Command: "run-ext"}},
		Toolshim:    &toolshimConfig{RequireApproval: boolPtr(false)},
	}
	gaps := postureRefs(s.postureFindings(cfg))
	for _, wantRef := range []string{
		"admin_override",
		"provider.model",
		"extensions.allowlist",
		"telemetry",
		"toolshim.require_approval",
		"code_isolation",
	} {
		if _, ok := gaps[wantRef]; !ok {
			t.Errorf("missing expected posture finding %q", wantRef)
		}
	}
	covOff := s.coverageFinding(cfg)
	if covOff.Severity != model.SeverityMedium || !strings.Contains(covOff.Title, "no OTEL") {
		t.Errorf("coverageFinding(OTEL off) = %+v, want Medium no OTEL", covOff)
	}

	// With OTEL endpoint set -> telemetry posture finding omitted and coverage severity is Low.
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318")
	gapsWithOtel := postureRefs(s.postureFindings(cfg))
	if _, ok := gapsWithOtel["telemetry"]; ok {
		t.Error("telemetry posture finding should not be emitted when OTEL_EXPORTER_OTLP_ENDPOINT is set")
	}
	covOn := s.coverageFinding(cfg)
	if covOn.Severity != model.SeverityLow || !strings.Contains(covOn.Title, "OTEL endpoint set") {
		t.Errorf("coverageFinding(OTEL on) = %+v, want Low OTEL endpoint set", covOn)
	}
}

func TestActiveProfileNameAndUtilityHelpers(t *testing.T) {
	// Explicit config profile takes precedence over GOOSE_PROFILE env var.
	t.Setenv("GOOSE_PROFILE", "from-env")
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"agent_ref": "goose-ci",
		"profile":   "explicit-profile",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := s.activeProfileName(); got != "explicit-profile" {
		t.Errorf("activeProfileName(explicit) = %q, want explicit-profile", got)
	}

	// Env fallback when config profile is empty.
	s.profile = ""
	if got := s.activeProfileName(); got != "from-env" {
		t.Errorf("activeProfileName(env) = %q, want from-env", got)
	}

	// Default fallback when both are empty.
	t.Setenv("GOOSE_PROFILE", "")
	if got := s.activeProfileName(); got != "default" {
		t.Errorf("activeProfileName(default) = %q, want default", got)
	}

	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if s.clock().IsZero() {
		t.Error("default clock returned zero time")
	}

	// Utility helpers: dirOf, agentsMDPresent, sortedKeys, firstNonEmpty, expandHome.
	if got := dirOf("/a/b/profiles.yaml"); got != "/a/b" {
		t.Errorf("dirOf() = %q, want /a/b", got)
	}
	if got := dirOf("profiles.yaml"); got != "" {
		t.Errorf("dirOf(relative) = %q, want empty", got)
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "profiles.yaml")
	if agentsMDPresent(cfgPath) {
		t.Error("agentsMDPresent() = true before AGENTS.md exists")
	}
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# instructions"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !agentsMDPresent(cfgPath) {
		t.Error("agentsMDPresent() = false after creating AGENTS.md")
	}
	if agentsMDPresent("profiles.yaml") {
		t.Error("agentsMDPresent(no dir) = true, want false")
	}

	if got := sortedKeys(map[string]int{"c": 3, "a": 1, "b": 2}); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Errorf("sortedKeys() = %v, want [a b c]", got)
	}
	if got := firstNonEmpty("", "second", "third"); got != "second" {
		t.Errorf("firstNonEmpty() = %q, want second", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Errorf("firstNonEmpty(empty) = %q, want empty", got)
	}
	if got := expandHome("/abs/path"); got != "/abs/path" {
		t.Errorf("expandHome(/abs/path) = %q, want /abs/path", got)
	}
	if got := expandHome("~/profiles.yaml"); strings.HasPrefix(got, "~/") {
		t.Errorf("expandHome(~/profiles.yaml) did not expand tilde: %q", got)
	}
}
