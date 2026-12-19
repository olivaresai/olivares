// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openhands

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p30Sink struct {
	items []model.Observation
	err   error
}

func (s *p30Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.items = append(s.items, obs)
	return nil
}

func TestRenderPolicyP30(t *testing.T) {
	t.Run("empty policy emits header only", func(t *testing.T) {
		out, err := Render(Policy{})
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		text := string(out)
		if !strings.Contains(text, "Managed by Olivares AI") {
			t.Errorf("missing managed header: %q", text)
		}
		for _, sec := range []string{"[llm]", "[sandbox]", "[core]", "[mcp]"} {
			if strings.Contains(text, sec) {
				t.Errorf("unexpected section %s in empty policy: %q", sec, text)
			}
		}
	})

	t.Run("full policy renders valid TOML with sorted MCP servers", func(t *testing.T) {
		out, err := Render(Policy{
			SandboxType:   "docker",
			Model:         "claude-sonnet-4-6",
			Provider:      "anthropic",
			MaxIterations: 50,
			OTELEndpoint:  "https://otel.internal:4318",
			MCPServers: map[string]string{
				"zeta.server": "https://zeta.example/mcp",
				"alpha":       "https://alpha.example/mcp",
			},
		})
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		text := string(out)
		if strings.Index(text, "[mcp.servers.alpha]") > strings.Index(text, `[mcp.servers."zeta.server"]`) {
			t.Errorf("expected sorted MCP servers in output:\n%s", text)
		}
		var decoded map[string]any
		if err := toml.Unmarshal(out, &decoded); err != nil {
			t.Fatalf("rendered TOML invalid: %v\n%s", err, text)
		}
		if _, ok := decoded["llm"]; !ok {
			t.Error("missing [llm] table")
		}
		if _, ok := decoded["sandbox"]; !ok {
			t.Error("missing [sandbox] table")
		}
		if _, ok := decoded["core"]; !ok {
			t.Error("missing [core] table")
		}
		if _, ok := decoded["mcp"]; !ok {
			t.Error("missing [mcp] table")
		}
	})
}

func TestMeterP30(t *testing.T) {
	fixed := time.Date(2026, 6, 15, 14, 30, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }

	t.Run("known model prices tokens and clamps negatives", func(t *testing.T) {
		sample, ok := src.Meter("claude-mythos-5", 1000, -50, 500, time.Time{})
		if !ok {
			t.Fatal("Meter(claude-mythos-5) ok=false, want true")
		}
		if sample.CostType != costType || sample.Provenance != model.ProvenanceEstimated {
			t.Errorf("unexpected sample metadata: %+v", sample)
		}
		if sample.InputTokens != 1500 || sample.OutputTokens != 0 {
			t.Errorf("unexpected token counts: in=%d out=%d", sample.InputTokens, sample.OutputTokens)
		}
		if !sample.OccurredAt.Equal(fixed) {
			t.Errorf("OccurredAt = %v, want %v", sample.OccurredAt, fixed)
		}
		if sample.CostMicroUSD <= 0 {
			t.Errorf("expected positive CostMicroUSD, got %d", sample.CostMicroUSD)
		}
	})

	t.Run("unknown model returns ok=false and zero cost", func(t *testing.T) {
		at := fixed.Add(time.Hour)
		sample, ok := src.Meter("unknown-model-xyz", 100, 200, 0, at)
		if ok {
			t.Fatal("Meter(unknown-model-xyz) ok=true, want false")
		}
		if sample.CostMicroUSD != 0 {
			t.Errorf("CostMicroUSD = %d, want 0", sample.CostMicroUSD)
		}
		if !sample.OccurredAt.Equal(at) {
			t.Errorf("OccurredAt = %v, want %v", sample.OccurredAt, at)
		}
	})
}

func TestSourceLifecycleAndGatherP30(t *testing.T) {
	t.Setenv("LLM_MODEL", "")
	t.Setenv("SANDBOX_TYPE", "")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	fixed := time.Date(2026, 6, 15, 15, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }

	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	t.Run("missing config file gathers posture inventory and coverage", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist.toml")
		if err := src.Open(context.Background(), sdk.Config{
			Settings: map[string]string{
				"agent_ref":   "oh-agent-1",
				"config_path": missing,
			},
		}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p30Sink{}
		if err := src.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		if len(sink.items) == 0 {
			t.Fatal("expected findings for missing config")
		}
	})

	t.Run("invalid TOML emits invalid config finding", func(t *testing.T) {
		badPath := filepath.Join(t.TempDir(), "bad.toml")
		if err := os.WriteFile(badPath, []byte("[llm\nbroken = "), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"config_path": badPath}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p30Sink{}
		if err := src.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		var sawInvalid bool
		for _, obs := range sink.items {
			if f, ok := obs.(model.FindingReport); ok && strings.Contains(strings.ToLower(f.Title), "invalid") {
				sawInvalid = true
			}
		}
		if !sawInvalid {
			t.Fatalf("expected invalid config finding, got %d items", len(sink.items))
		}
	})

	t.Run("valid TOML sanitizes MCP URLs and falls back on hostless URL", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.toml")
		tomlBody := `
[llm]
model = "claude-sonnet-4-6"
[sandbox]
sandbox_type = "docker"
[core]
max_iterations = 40
otel_exporter_otlp_endpoint = "https://otel.example:4318"
[mcp.servers.docs]
url = "https://user:secretpass@mcp.example.com/sse?token=abc"
[mcp.servers.local]
url = "not-a-host-url"
`
		if err := os.WriteFile(cfgPath, []byte(tomlBody), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if err := src.Open(context.Background(), sdk.Config{
			Settings: map[string]string{"agent_ref": "oh-agent-2", "config_path": cfgPath},
		}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p30Sink{}
		if err := src.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		edges := map[string]model.EdgeObservation{}
		for _, obs := range sink.items {
			if e, ok := obs.(model.EdgeObservation); ok && e.ResourceKind == resourceMCPServer {
				edges[e.ToolRef] = e
			}
		}
		docsEdge, ok := edges["docs"]
		if !ok {
			t.Fatal("missing docs MCP edge")
		}
		if strings.Contains(docsEdge.ResourceRef, "secretpass") {
			t.Errorf("credentials leaked in MCP ResourceRef: %q", docsEdge.ResourceRef)
		}
		localEdge, ok := edges["local"]
		if !ok || localEdge.ResourceRef != "local" {
			t.Errorf("expected hostless URL to fall back to ToolRef 'local', got %+v", localEdge)
		}
	})

	t.Run("sink error propagates and Close succeeds", func(t *testing.T) {
		wantErr := errors.New("sink closed")
		if err := src.Gather(context.Background(), &p30Sink{err: wantErr}); !errors.Is(err, wantErr) {
			t.Fatalf("Gather error = %v, want %v", err, wantErr)
		}
		if err := src.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

func TestExpandHomeAndClampP30(t *testing.T) {
	if got := expandHome("/etc/openhands/config.toml"); got != "/etc/openhands/config.toml" {
		t.Errorf("expandHome absolute = %q", got)
	}
	if got := expandHome("~/config.toml"); strings.HasPrefix(got, "~/") {
		t.Errorf("expandHome ~/ not expanded: %q", got)
	}
	if clamp(-10) != 0 || clamp(0) != 0 || clamp(42) != 42 {
		t.Errorf("unexpected clamp results")
	}
}
