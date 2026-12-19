// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openhands

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestConfigAccessorsCoverage(t *testing.T) {
	c := config{
		raw: map[string]any{
			"llm": map[string]any{
				"model":   "claude-sonnet-4-6",
				"api_key": "sk-" + "test-placeholder",
				"bad_str": 123,
			},
			"core": map[string]any{
				"max_iterations": int64(50),
				"float_iter":     float64(75),
				"str_iter":       "not-a-number",
				"plugins":        []any{"bash", "", 42, "git"},
				"bad_plugins":    "not-a-slice",
			},
			"sandbox": map[string]any{
				"sandbox_type":    "docker",
				"browsergym_eval": true,
				"bad_bool":        "true",
			},
			"not_a_table": "scalar",
		},
	}

	strCases := []struct {
		key  string
		want string
	}{
		{"llm.model", "claude-sonnet-4-6"},
		{"llm.bad_str", ""},
		{"llm.missing", ""},
		{"missing.key", ""},
		{"not_a_table.key", ""},
		{"nodot", ""},
	}
	for _, tc := range strCases {
		t.Run("getString/"+tc.key, func(t *testing.T) {
			if got := c.getString(tc.key); got != tc.want {
				t.Fatalf("getString(%q) = %q, want %q", tc.key, got, tc.want)
			}
		})
	}

	intCases := []struct {
		key    string
		want   int64
		wantOK bool
	}{
		{"core.max_iterations", 50, true},
		{"core.float_iter", 75, true},
		{"core.str_iter", 0, false},
		{"core.missing", 0, false},
		{"not_a_table.k", 0, false},
		{"nodot", 0, false},
	}
	for _, tc := range intCases {
		t.Run("getInt/"+tc.key, func(t *testing.T) {
			got, ok := c.getInt(tc.key)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("getInt(%q) = (%d, %v), want (%d, %v)", tc.key, got, ok, tc.want, tc.wantOK)
			}
		})
	}

	boolCases := []struct {
		key    string
		want   bool
		wantOK bool
	}{
		{"sandbox.browsergym_eval", true, true},
		{"sandbox.bad_bool", false, false},
		{"sandbox.missing", false, false},
		{"not_a_table.k", false, false},
		{"nodot", false, false},
	}
	for _, tc := range boolCases {
		t.Run("getBool/"+tc.key, func(t *testing.T) {
			got, ok := c.getBool(tc.key)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("getBool(%q) = (%v, %v), want (%v, %v)", tc.key, got, ok, tc.want, tc.wantOK)
			}
		})
	}

	plugins := c.actionPlugins()
	if len(plugins) != 2 || plugins[0] != "bash" || plugins[1] != "git" {
		t.Fatalf("actionPlugins() = %v, want [bash git]", plugins)
	}
	if got := c.getStringSlice("core.bad_plugins"); got != nil {
		t.Fatalf("getStringSlice(non-slice) = %v, want nil", got)
	}
	if got := c.getSubMap("not_a_table"); got != nil {
		t.Fatalf("getSubMap(scalar) = %v, want nil", got)
	}
	if got := (config{}).getSubMap("llm"); got != nil {
		t.Fatalf("nil raw getSubMap = %v, want nil", got)
	}
}

func TestConfigMCPServersAndEnvOverridesCoverage(t *testing.T) {
	c := config{
		raw: map[string]any{
			"mcp": map[string]any{
				"servers": map[string]any{
					"remote": map[string]any{"url": "https://mcp.example/sse"},
					"local":  map[string]any{"command": "npx mcp-server"},
					"bare":   map[string]any{},
					"scalar": "ignored-shape",
				},
			},
		},
	}
	got := c.mcpServers()
	want := map[string]string{
		"remote": "https://mcp.example/sse",
		"local":  "npx mcp-server",
		"bare":   "bare",
		"scalar": "scalar",
	}
	for k, w := range want {
		if got[k] != w {
			t.Fatalf("mcpServers()[%q] = %q, want %q", k, got[k], w)
		}
	}

	if (config{raw: map[string]any{"mcp": map[string]any{}}}).mcpServers() != nil {
		t.Fatal("expected nil when mcp.servers absent")
	}
	if (config{raw: map[string]any{"mcp": map[string]any{"servers": "bad"}}}).mcpServers() != nil {
		t.Fatal("expected nil when mcp.servers is not a map")
	}

	t.Setenv("LLM_MODEL", "gpt-5")
	t.Setenv("LLM_PROVIDER", "openai")
	t.Setenv("LLM_API_KEY", "present")
	t.Setenv("SANDBOX_TYPE", "remote")
	t.Setenv("MAX_ITERATIONS", "42")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "https://otel.example:4318")

	s := New()
	overridden := s.applyEnvOverrides(config{})
	if overridden.effectiveModel() != "gpt-5" {
		t.Fatalf("effectiveModel() = %q, want gpt-5", overridden.effectiveModel())
	}
	if overridden.envProvider != "openai" || !overridden.envAPIKey {
		t.Fatalf("env overrides not applied: %+v", overridden)
	}
	if overridden.effectiveSandboxType() != "remote" {
		t.Fatalf("effectiveSandboxType() = %q, want remote", overridden.effectiveSandboxType())
	}
	if n, ok := overridden.effectiveMaxIterations(); !ok || n != 42 {
		t.Fatalf("effectiveMaxIterations() = (%d, %v), want (42, true)", n, ok)
	}
	if !overridden.otelEnabled() || overridden.otelEndpoint() != "https://otel.example:4318" {
		t.Fatalf("otel env fallback wrong: enabled=%v ep=%q", overridden.otelEnabled(), overridden.otelEndpoint())
	}
}

func TestPostureCoverageAndHelpersCoverage(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	c := config{
		present: true,
		raw: map[string]any{
			"sandbox": map[string]any{
				"sandbox_type":    "e2b",
				"browsergym_eval": true,
			},
			"llm": map[string]any{
				"model": "claude-sonnet-4-6",
			},
			"core": map[string]any{
				"max_iterations":              int64(250),
				"otel_exporter_otlp_endpoint": "https://collector.example:4318",
			},
		},
	}

	findings := s.postureFindings(c)
	var hasBrowser, hasMaxIter bool
	for _, f := range findings {
		if f.SubjectRef == "sandbox.browsergym" && f.Severity == model.SeverityMedium {
			hasBrowser = true
		}
		if f.SubjectRef == "core.max_iterations" && f.Severity == model.SeverityLow && strings.Contains(f.Title, "250") {
			hasMaxIter = true
		}
	}
	if !hasBrowser || !hasMaxIter {
		t.Fatalf("expected browsergym and high max_iterations findings, got %+v", findings)
	}

	covEnabled := s.coverageFinding(c)
	if covEnabled.Severity != model.SeverityInfo || covEnabled.Kind != "coverage" {
		t.Fatalf("coverageFinding(enabled) = %+v", covEnabled)
	}
	covDisabled := s.coverageFinding(config{})
	if covDisabled.Severity != model.SeverityMedium {
		t.Fatalf("coverageFinding(disabled) severity = %v, want medium", covDisabled.Severity)
	}

	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	if agentsMDPresent(cfgPath) {
		t.Fatal("expected agentsMDPresent = false when missing")
	}
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !agentsMDPresent(cfgPath) {
		t.Fatal("expected agentsMDPresent = true when file exists")
	}
	if agentsMDPresent("config.toml") {
		t.Fatal("expected agentsMDPresent = false for bare filename without dir")
	}

	if got := dirOf("/a/b/c.toml"); got != "/a/b" {
		t.Fatalf("dirOf() = %q, want /a/b", got)
	}
	if got := dirOf("plain.toml"); got != "" {
		t.Fatalf("dirOf(plain) = %q, want empty", got)
	}
	if got := expandHome("/abs/path"); got != "/abs/path" {
		t.Fatalf("expandHome(/abs/path) = %q", got)
	}
	if got := firstNonEmpty("", "x", "y"); got != "x" {
		t.Fatalf("firstNonEmpty = %q", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty(empty) = %q", got)
	}
	if boolStr(true) != "true" || boolStr(false) != "false" {
		t.Fatal("boolStr mismatch")
	}
	if got := join(" ", "a", "", "b", "c"); got != "a b c" {
		t.Fatalf("join() = %q, want %q", got, "a b c")
	}
	keys := sortedKeys(map[string]string{"b": "1", "a": "2"})
	if len(keys) != 2 || keys[0] != "a" || keys[1] != "b" {
		t.Fatalf("sortedKeys() = %v, want [a b]", keys)
	}
}
