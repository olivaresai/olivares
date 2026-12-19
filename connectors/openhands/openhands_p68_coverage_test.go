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

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p68OHSink struct {
	obs []model.Observation
}

func (s *p68OHSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestRenderPolicyQuotingAndOrderingP68(t *testing.T) {
	emptyBytes, err := Render(Policy{})
	if err != nil {
		t.Fatalf("Render(empty): %v", err)
	}
	emptyOut := string(emptyBytes)
	for _, section := range []string{"[llm]", "[sandbox]", "[core]", "[mcp]"} {
		if strings.Contains(emptyOut, section) {
			t.Fatalf("empty Policy should not emit %s; got:\n%s", section, emptyOut)
		}
	}

	outBytes, err := Render(Policy{
		SandboxType:   "docker",
		Model:         "claude-sonnet-4-20250514",
		Provider:      "anthropic",
		MaxIterations: 75,
		OTELEndpoint:  "https://otel.example.com:4318",
		MCPServers: map[string]string{
			"zeta":        "https://zeta.example.com/mcp",
			"alpha.tools": "https://alpha.example.com/mcp",
			"my server":   "https://space.example.com/mcp",
		},
	})
	if err != nil {
		t.Fatalf("Render(full): %v", err)
	}
	out := string(outBytes)
	for _, want := range []string{
		`model = "claude-sonnet-4-20250514"`,
		`provider = "anthropic"`,
		`sandbox_type = "docker"`,
		`max_iterations = 75`,
		`otel_exporter_otlp_endpoint = "https://otel.example.com:4318"`,
		`[mcp.servers."alpha.tools"]`,
		`[mcp.servers."my server"]`,
		`[mcp.servers.zeta]`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("Render output missing %q:\n%s", want, out)
		}
	}
	idxAlpha := strings.Index(out, `[mcp.servers."alpha.tools"]`)
	idxSpace := strings.Index(out, `[mcp.servers."my server"]`)
	idxZeta := strings.Index(out, `[mcp.servers.zeta]`)
	if idxAlpha >= idxSpace || idxSpace >= idxZeta {
		t.Fatalf("MCP servers not sorted deterministically: %d, %d, %d", idxAlpha, idxSpace, idxZeta)
	}
}

func TestConfigGettersAndEnvPrecedenceP68(t *testing.T) {
	c := config{
		present: true,
		raw: map[string]any{
			"llm": map[string]any{
				"model":   "toml-model",
				"api_key": "toml-key",
			},
			"sandbox": map[string]any{
				"sandbox_type":    "local",
				"browsergym_eval": true,
			},
			"core": map[string]any{
				"max_iterations": float64(120),
				"plugins":        []any{"shell", "", 42, "editor"},
			},
			"mcp": map[string]any{
				"servers": map[string]any{
					"httpSrv": map[string]any{"url": "https://mcp.example.com"},
					"cmdSrv":  map[string]any{"command": "/usr/bin/mcp-tool"},
					"bareSrv": map[string]any{},
				},
			},
		},
	}

	if got := c.getString("nodot"); got != "" {
		t.Fatalf("getString(nodot) = %q, want empty", got)
	}
	if n, ok := c.getInt("core.max_iterations"); !ok || n != 120 {
		t.Fatalf("getInt float64 = (%d, %v), want (120, true)", n, ok)
	}
	if b, ok := c.getBool("sandbox.browsergym_eval"); !ok || !b {
		t.Fatalf("getBool = (%v, %v), want (true, true)", b, ok)
	}
	plugins := c.actionPlugins()
	if len(plugins) != 2 || plugins[0] != "shell" || plugins[1] != "editor" {
		t.Fatalf("actionPlugins = %v, want [shell editor]", plugins)
	}
	srvs := c.mcpServers()
	if srvs["httpSrv"] != "https://mcp.example.com" || srvs["cmdSrv"] != "/usr/bin/mcp-tool" || srvs["bareSrv"] != "bareSrv" {
		t.Fatalf("mcpServers = %v", srvs)
	}

	t.Setenv("LLM_MODEL", "env-model")
	t.Setenv("LLM_PROVIDER", "env-provider")
	t.Setenv("LLM_API_KEY", "present")
	t.Setenv("SANDBOX_TYPE", "e2b")
	t.Setenv("MAX_ITERATIONS", "not-an-int")

	s := New()
	over := s.applyEnvOverrides(c)
	if over.effectiveModel() != "env-model" || over.effectiveSandboxType() != "e2b" || !over.envAPIKey {
		t.Fatalf("env overrides not applied: %+v", over)
	}
	if _, ok := over.effectiveMaxIterations(); ok {
		t.Fatal("invalid MAX_ITERATIONS env should return ok=false")
	}
	over.envMaxIter = "45"
	if n, ok := over.effectiveMaxIterations(); !ok || n != 45 {
		t.Fatalf("valid envMaxIter = (%d, %v), want (45, true)", n, ok)
	}
}

func TestPostureFindingsAllBranchesP68(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	s := New()
	s.now = func() time.Time { return time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC) }

	hardened := config{
		present: true,
		raw: map[string]any{
			"sandbox": map[string]any{"sandbox_type": "docker", "browsergym_eval": false},
			"llm":     map[string]any{"model": "claude-sonnet-4-20250514"},
			"core":    map[string]any{"otel_exporter_otlp_endpoint": "https://otel.example.com", "max_iterations": int64(50)},
		},
	}
	if got := s.postureFindings(hardened); len(got) != 0 {
		t.Fatalf("hardened config produced %d posture findings, want 0: %+v", len(got), got)
	}

	risky := config{
		present: true,
		raw: map[string]any{
			"sandbox": map[string]any{"sandbox_type": "local", "browsergym_eval": true},
			"llm":     map[string]any{"api_key": "exposed-key"},
			"core":    map[string]any{"max_iterations": int64(250)},
		},
	}
	findings := s.postureFindings(risky)
	refs := map[string]model.Severity{}
	for _, f := range findings {
		refs[f.SubjectRef] = f.Severity
	}
	wantRefs := map[string]model.Severity{
		"sandbox.type":        model.SeverityHigh,
		"llm.model":           model.SeverityMedium,
		"llm.api_key":         model.SeverityHigh,
		"otel.exporter":       model.SeverityMedium,
		"sandbox.browsergym":  model.SeverityMedium,
		"core.max_iterations": model.SeverityLow,
	}
	for ref, sev := range wantRefs {
		if got, ok := refs[ref]; !ok || got != sev {
			t.Fatalf("finding %q = (%q, %v), want %q", ref, got, ok, sev)
		}
	}

	missing := s.postureFindings(config{present: false})
	foundUnsetIter := false
	for _, f := range missing {
		if f.SubjectRef == "core.max_iterations" && strings.Contains(f.Title, "not configured") {
			foundUnsetIter = true
		}
	}
	if !foundUnsetIter {
		t.Fatal("expected core.max_iterations not configured finding when config is absent")
	}
}

func TestGatherInvalidTOMLAndMCPURLSanitizationP68(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("LLM_MODEL", "")
	t.Setenv("SANDBOX_TYPE", "")
	t.Setenv("MAX_ITERATIONS", "")

	dir := t.TempDir()
	badPath := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(badPath, []byte("[llm\nbroken = "), 0o600); err != nil {
		t.Fatalf("write bad toml: %v", err)
	}

	sBad := New()
	if err := sBad.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"agent_ref":   "oh-bad",
		"config_path": badPath,
	}}); err != nil {
		t.Fatalf("Open bad: %v", err)
	}
	badSink := &p68OHSink{}
	if err := sBad.Gather(context.Background(), badSink); err != nil {
		t.Fatalf("Gather bad: %v", err)
	}
	hasInvalid := false
	for _, o := range badSink.obs {
		if f, ok := o.(model.FindingReport); ok && f.SubjectRef == "config.invalid" {
			hasInvalid = true
		}
	}
	if !hasInvalid {
		t.Fatal("expected config.invalid finding for malformed TOML")
	}

	goodDir := t.TempDir()
	goodPath := filepath.Join(goodDir, "config.toml")
	if err := os.WriteFile(filepath.Join(goodDir, "AGENTS.md"), []byte("# instructions\n"), 0o600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
	tomlContent := `
[sandbox]
sandbox_type = "remote"
[llm]
model = "claude-sonnet-4-20250514"
[core]
otel_exporter_otlp_endpoint = "https://collector.example.com/v1/traces"
max_iterations = 40
plugins = ["bash"]
[mcp.servers.cred]
url = "https://user:topsecret@mcp.example.com/sse?token=abc"
[mcp.servers.hostless]
url = "not-a-host-url"
`
	if err := os.WriteFile(goodPath, []byte(tomlContent), 0o600); err != nil {
		t.Fatalf("write good toml: %v", err)
	}

	sGood := New()
	sGood.now = func() time.Time { return time.Date(2026, 6, 15, 8, 0, 0, 0, time.UTC) }
	if err := sGood.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"agent_ref":   "oh-good",
		"config_path": goodPath,
	}}); err != nil {
		t.Fatalf("Open good: %v", err)
	}
	goodSink := &p68OHSink{}
	if err := sGood.Gather(context.Background(), goodSink); err != nil {
		t.Fatalf("Gather good: %v", err)
	}

	var credRef, hostlessRef string
	var sawInventoryWithAgentsMD, sawCoverageInfo bool
	for _, o := range goodSink.obs {
		switch v := o.(type) {
		case model.EdgeObservation:
			if v.ToolRef == "cred" {
				credRef = v.ResourceRef
			}
			if v.ToolRef == "hostless" {
				hostlessRef = v.ResourceRef
			}
		case model.FindingReport:
			if v.Kind == "inventory" && strings.Contains(v.Title, "agents_md=true") {
				sawInventoryWithAgentsMD = true
			}
			if v.Kind == "coverage" && v.Severity == model.SeverityInfo {
				sawCoverageInfo = true
			}
		}
	}
	if credRef == "" || strings.Contains(credRef, "topsecret") || strings.Contains(credRef, "token=abc") {
		t.Fatalf("cred MCP URL was not sanitized: %q", credRef)
	}
	if hostlessRef != "hostless" {
		t.Fatalf("hostless MCP URL ResourceRef = %q, want hostless", hostlessRef)
	}
	if !sawInventoryWithAgentsMD {
		t.Fatal("expected inventory finding to report agents_md=true")
	}
	if !sawCoverageInfo {
		t.Fatal("expected Info coverage finding when OTEL endpoint is configured")
	}
}

func TestMeterNegativeClampingAndUnknownModelP68(t *testing.T) {
	fixed := time.Date(2026, 6, 20, 14, 30, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	cs, ok := s.Meter("claude-sonnet-4-20250514", -500, -100, -50, time.Time{})
	if !ok {
		t.Fatal("expected known Claude model to resolve pricing")
	}
	if cs.InputTokens != 0 || cs.OutputTokens != 0 || cs.CacheReadTokens != 0 || cs.CostMicroUSD != 0 {
		t.Fatalf("negative tokens not clamped to 0: %+v", cs)
	}
	if !cs.OccurredAt.Equal(fixed) || cs.Provenance != model.ProvenanceEstimated {
		t.Fatalf("OccurredAt=%v Provenance=%q, want %v %q", cs.OccurredAt, cs.Provenance, fixed, model.ProvenanceEstimated)
	}

	explicit := time.Date(2026, 6, 21, 9, 0, 0, 0, time.UTC)
	unk, ok := s.Meter("nonexistent-model-p68", 1200, 300, 100, explicit)
	if ok {
		t.Fatal("expected unknown model to return ok=false")
	}
	if unk.CostMicroUSD != 0 || unk.InputTokens != 1300 || !unk.OccurredAt.Equal(explicit) {
		t.Fatalf("unknown model sample unexpected: %+v", unk)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
