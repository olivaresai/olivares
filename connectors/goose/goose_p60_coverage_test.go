// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package goose

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type sinkP60 struct {
	edges    []model.EdgeObservation
	findings []model.FindingReport
	err      error
}

func (s *sinkP60) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	switch v := o.(type) {
	case model.EdgeObservation:
		s.edges = append(s.edges, v)
	case model.FindingReport:
		s.findings = append(s.findings, v)
	}
	return nil
}

func boolPtrP60(b bool) *bool { return &b }

func TestRenderPolicyVariantsP60(t *testing.T) {
	minimal, err := Render(Policy{})
	if err != nil {
		t.Fatalf("Render empty: %v", err)
	}
	var parsed profilesFile
	if err := yaml.Unmarshal(minimal, &parsed); err != nil {
		t.Fatalf("unmarshal minimal: %v", err)
	}
	if _, ok := parsed["default"]; !ok {
		t.Fatalf("empty Policy should render default profile: %s", minimal)
	}

	full, err := Render(Policy{
		ProfileName:     "work",
		Provider:        "anthropic",
		Model:           "claude-sonnet-4",
		RequireApproval: boolPtrP60(true),
		AllowedTools:    []string{"read_file", "search"},
		Extensions: map[string]PolicyExtension{
			"docs": {Type: "sse", URL: "https://mcp.example.test/docs"},
		},
	})
	if err != nil {
		t.Fatalf("Render full: %v", err)
	}
	var fullParsed profilesFile
	if err := yaml.Unmarshal(full, &fullParsed); err != nil {
		t.Fatalf("unmarshal full: %v", err)
	}
	wp, ok := fullParsed["work"]
	if !ok || wp.Provider != "anthropic" || wp.Model != "claude-sonnet-4" ||
		wp.Toolshim == nil || wp.Toolshim.RequireApproval == nil || !*wp.Toolshim.RequireApproval ||
		len(wp.Toolshim.AllowedTools) != 2 || wp.Extensions["docs"].URL != "https://mcp.example.test/docs" {
		t.Fatalf("round-tripped profile wrong: %+v", wp)
	}
}

func TestProfileConfigHelpersP60(t *testing.T) {
	cfg := profileConfig{
		Provider: "openai",
		Model:    "gpt-4o",
		Extensions: map[string]extension{
			"url-ext":      {URL: "https://mcp.example.test/a", Enabled: boolPtrP60(true)},
			"cmd-ext":      {Command: "/usr/local/bin/mcp-tool"},
			"name-ext":     {},
			"disabled-ext": {URL: "https://disabled.example.test", Enabled: boolPtrP60(false)},
		},
		Toolshim: &toolshimConfig{
			RequireApproval: boolPtrP60(false),
			AllowedTools:    []string{"shell"},
		},
	}

	if cfg.effectiveProvider() != "openai" || cfg.effectiveModel() != "gpt-4o" {
		t.Fatalf("provider/model = (%q, %q)", cfg.effectiveProvider(), cfg.effectiveModel())
	}
	exts := cfg.enabledExtensions()
	if len(exts) != 3 {
		t.Fatalf("enabledExtensions count = %d, want 3: %+v", len(exts), exts)
	}
	if _, ok := exts["disabled-ext"]; ok {
		t.Error("disabled extension must be excluded")
	}
	if got := extensionRef("url-ext", exts["url-ext"]); got != "https://mcp.example.test/a" {
		t.Errorf("extensionRef URL = %q", got)
	}
	if got := extensionRef("cmd-ext", exts["cmd-ext"]); got != "/usr/local/bin/mcp-tool" {
		t.Errorf("extensionRef Command = %q", got)
	}
	if got := extensionRef("name-ext", exts["name-ext"]); got != "name-ext" {
		t.Errorf("extensionRef fallback = %q", got)
	}
	if req, conf := cfg.requiresApproval(); req || !conf {
		t.Errorf("requiresApproval = (%v, %v), want (false, true)", req, conf)
	}
	if !cfg.hasToolAllowlist() || len(cfg.allowedTools()) != 1 {
		t.Error("tool allowlist helpers mismatch")
	}

	empty := profileConfig{}
	if req, conf := empty.requiresApproval(); req || conf {
		t.Errorf("empty requiresApproval = (%v, %v), want (false, false)", req, conf)
	}
	if empty.hasToolAllowlist() || empty.allowedTools() != nil {
		t.Error("empty tool allowlist should be false/nil")
	}
}

func TestSourceOpenActiveProfileAndExpandHomeP60(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) != 3 {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	t.Setenv("GOOSE_PROFILE", "env-prof")
	if got := s.activeProfileName(); got != "env-prof" {
		t.Errorf("activeProfileName env = %q, want env-prof", got)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"agent_ref":   " goose-ci ",
		"config_path": " /tmp/profiles.yaml ",
		"profile":     " explicit ",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.agentRef != "goose-ci" || s.configPath != "/tmp/profiles.yaml" || s.activeProfileName() != "explicit" {
		t.Fatalf("Open state wrong: ref=%q path=%q prof=%q", s.agentRef, s.configPath, s.activeProfileName())
	}

	s.profile = ""
	t.Setenv("GOOSE_PROFILE", "")
	if got := s.activeProfileName(); got != "default" {
		t.Errorf("activeProfileName default = %q, want default", got)
	}

	if got := expandHome("/abs/path"); got != "/abs/path" {
		t.Errorf("expandHome abs = %q", got)
	}
	if got := expandHome("~/sub/file"); strings.HasPrefix(got, "~/") {
		if _, err := os.UserHomeDir(); err == nil {
			t.Errorf("expandHome did not expand tilde: %q", got)
		}
	}
	if got := dirOf("/a/b/c.yaml"); got != "/a/b" {
		t.Errorf("dirOf = %q, want /a/b", got)
	}
	if got := dirOf("plain.yaml"); got != "" {
		t.Errorf("dirOf no slash = %q, want empty", got)
	}
	if got := firstNonEmpty("", "second", "third"); got != "second" {
		t.Errorf("firstNonEmpty = %q, want second", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Errorf("firstNonEmpty all empty = %q, want empty", got)
	}
}

func TestGatherPostureEdgesInventoryAndCoverageP60(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "profiles.yaml")
	yamlBody := `
default:
  provider: anthropic
  model: claude-sonnet-4
  extensions:
    alpha:
      url: https://mcp.example.test/alpha
    beta:
      command: /bin/beta-mcp
      enabled: true
    disabled:
      url: https://mcp.example.test/disabled
      enabled: false
  toolshim:
    require_approval: false
    allowed_tools:
      - read_file
      - "   "
`
	if err := os.WriteFile(cfgPath, []byte(yamlBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# rules\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	fixed := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"agent_ref":   "goose-dev",
		"config_path": cfgPath,
	}}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	sink := &sinkP60{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather (no OTEL): %v", err)
	}
	// 2 enabled extensions + 1 non-blank tool = 3 edges.
	if len(sink.edges) != 3 {
		t.Fatalf("edges = %d (%+v), want 3", len(sink.edges), sink.edges)
	}
	var hasApproval, hasInvAgentsMD, hasMedCoverage bool
	for _, f := range sink.findings {
		if f.SubjectRef == "toolshim.require_approval" {
			hasApproval = true
		}
		if f.Kind == "inventory" && strings.Contains(f.Title, "agents_md=true") {
			hasInvAgentsMD = true
		}
		if f.Kind == "coverage" && f.Severity == model.SeverityMedium {
			hasMedCoverage = true
		}
	}
	if !hasApproval || !hasInvAgentsMD || !hasMedCoverage {
		t.Fatalf("expected approval=%v invAgentsMD=%v medCoverage=%v", hasApproval, hasInvAgentsMD, hasMedCoverage)
	}

	// With OTEL_EXPORTER_OTLP_ENDPOINT set: telemetry posture finding disappears, coverage drops to Low.
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318")
	sink2 := &sinkP60{}
	if err := s.Gather(context.Background(), sink2); err != nil {
		t.Fatalf("Gather (with OTEL): %v", err)
	}
	var hasLowCoverage, hasTelemetryPosture bool
	for _, f := range sink2.findings {
		if f.Kind == "coverage" && f.Severity == model.SeverityLow {
			hasLowCoverage = true
		}
		if f.SubjectRef == "telemetry" {
			hasTelemetryPosture = true
		}
	}
	if !hasLowCoverage || hasTelemetryPosture {
		t.Fatalf("with OTEL: lowCoverage=%v telemetryPosture=%v", hasLowCoverage, hasTelemetryPosture)
	}
}

func TestGatherMissingInvalidYAMLAndSinkErrorP60(t *testing.T) {
	dir := t.TempDir()
	s := New()

	// Missing profiles.yaml: succeeds and emits posture/inventory/coverage findings.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"config_path": filepath.Join(dir, "nonexistent.yaml"),
	}}); err != nil {
		t.Fatal(err)
	}
	sink := &sinkP60{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather missing file: %v", err)
	}
	if len(sink.findings) == 0 {
		t.Fatal("missing file should still emit posture/inventory/coverage findings")
	}

	// Invalid YAML emits config.invalid finding.
	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte(":\t[invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"config_path": badPath}}); err != nil {
		t.Fatal(err)
	}
	sinkBad := &sinkP60{}
	if err := s.Gather(context.Background(), sinkBad); err != nil {
		t.Fatalf("Gather invalid YAML: %v", err)
	}
	var sawInvalid bool
	for _, f := range sinkBad.findings {
		if f.SubjectRef == "config.invalid" {
			sawInvalid = true
		}
	}
	if !sawInvalid {
		t.Fatalf("expected config.invalid finding, got %+v", sinkBad.findings)
	}

	// Profile name absent from YAML.
	otherPath := filepath.Join(dir, "other.yaml")
	if err := os.WriteFile(otherPath, []byte("other:\n  provider: openai\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"config_path": otherPath,
		"profile":     "missing-profile",
	}}); err != nil {
		t.Fatal(err)
	}
	sinkOther := &sinkP60{}
	if err := s.Gather(context.Background(), sinkOther); err != nil {
		t.Fatalf("Gather absent profile: %v", err)
	}
	var sawMissingProf bool
	for _, f := range sinkOther.findings {
		if f.Kind == "inventory" && strings.Contains(f.Title, "profile=missing-profile") {
			sawMissingProf = true
		}
	}
	if !sawMissingProf {
		t.Fatalf("expected inventory finding for missing-profile, got %+v", sinkOther.findings)
	}

	// Sink error propagation.
	wantErr := errors.New("emit failed")
	if err := s.Gather(context.Background(), &sinkP60{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("sink err = %v, want %v", err, wantErr)
	}
}
