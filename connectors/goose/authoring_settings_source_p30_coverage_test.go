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

func p30BoolPtr(b bool) *bool { return &b }

func TestRenderPolicyP30(t *testing.T) {
	t.Run("empty policy defaults profile name to default", func(t *testing.T) {
		raw, err := Render(Policy{})
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		var parsed profilesFile
		if err := yaml.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("yaml.Unmarshal: %v\n%s", err, string(raw))
		}
		if _, ok := parsed["default"]; !ok {
			t.Fatalf("expected 'default' profile in output:\n%s", string(raw))
		}
	})

	t.Run("full policy round-trips through YAML", func(t *testing.T) {
		raw, err := Render(Policy{
			ProfileName:     "prod",
			Provider:        "anthropic",
			Model:           "claude-sonnet-4-6",
			RequireApproval: p30BoolPtr(true),
			AllowedTools:    []string{"read_file", "search"},
			Extensions: map[string]PolicyExtension{
				"docs": {Type: "sse", URL: "https://docs.example/mcp"},
				"git":  {Type: "stdio", Command: "mcp-git"},
			},
		})
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		var parsed profilesFile
		if err := yaml.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("yaml.Unmarshal: %v", err)
		}
		prof, ok := parsed["prod"]
		if !ok {
			t.Fatalf("missing 'prod' profile in %+v", parsed)
		}
		if prof.Provider != "anthropic" || prof.Model != "claude-sonnet-4-6" {
			t.Errorf("unexpected provider/model: %+v", prof)
		}
		req, cfg := prof.requiresApproval()
		if !cfg || !req {
			t.Errorf("requiresApproval = (%v,%v), want (true,true)", req, cfg)
		}
		if len(prof.allowedTools()) != 2 || len(prof.enabledExtensions()) != 2 {
			t.Errorf("unexpected tools/extensions: %+v", prof)
		}
	})
}

func TestProfileConfigHelpersP30(t *testing.T) {
	pc := profileConfig{
		Provider: "openai",
		Model:    "gpt-5",
		Extensions: map[string]extension{
			"url-ext":  {URL: "https://mcp.example/sse"},
			"cmd-ext":  {Command: "/usr/local/bin/mcp-srv", Enabled: p30BoolPtr(true)},
			"off-ext":  {Command: "disabled-srv", Enabled: p30BoolPtr(false)},
			"bare-ext": {},
		},
	}

	if pc.effectiveProvider() != "openai" || pc.effectiveModel() != "gpt-5" {
		t.Errorf("unexpected effective provider/model: %q / %q", pc.effectiveProvider(), pc.effectiveModel())
	}
	enabled := pc.enabledExtensions()
	if len(enabled) != 3 {
		t.Fatalf("enabledExtensions len = %d, want 3", len(enabled))
	}
	if _, exists := enabled["off-ext"]; exists {
		t.Error("disabled extension should not be in enabledExtensions")
	}

	if got := extensionRef("url-ext", pc.Extensions["url-ext"]); got != "https://mcp.example/sse" {
		t.Errorf("extensionRef url = %q", got)
	}
	if got := extensionRef("cmd-ext", pc.Extensions["cmd-ext"]); got != "/usr/local/bin/mcp-srv" {
		t.Errorf("extensionRef cmd = %q", got)
	}
	if got := extensionRef("bare-ext", pc.Extensions["bare-ext"]); got != "bare-ext" {
		t.Errorf("extensionRef bare = %q", got)
	}

	if req, cfg := pc.requiresApproval(); req || cfg {
		t.Errorf("nil toolshim requiresApproval = (%v,%v), want (false,false)", req, cfg)
	}
	if pc.hasToolAllowlist() || pc.allowedTools() != nil {
		t.Error("expected nil toolshim to have no allowlist")
	}

	pc.Toolshim = &toolshimConfig{RequireApproval: p30BoolPtr(false), AllowedTools: []string{"bash"}}
	if req, cfg := pc.requiresApproval(); req || !cfg {
		t.Errorf("false require_approval = (%v,%v), want (false,true)", req, cfg)
	}
	if !pc.hasToolAllowlist() || len(pc.allowedTools()) != 1 {
		t.Error("expected tool allowlist with 1 tool")
	}
}

func TestSourceLifecycleAndGatherP30(t *testing.T) {
	fixed := time.Date(2026, 6, 15, 16, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }

	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	t.Run("activeProfileName precedence", func(t *testing.T) {
		t.Setenv("GOOSE_PROFILE", "")
		s := New()
		if got := s.activeProfileName(); got != "default" {
			t.Errorf("default profile = %q, want default", got)
		}
		t.Setenv("GOOSE_PROFILE", "staging")
		if got := s.activeProfileName(); got != "staging" {
			t.Errorf("env profile = %q, want staging", got)
		}
		s.profile = "override"
		if got := s.activeProfileName(); got != "override" {
			t.Errorf("explicit profile = %q, want override", got)
		}
	})

	t.Run("missing profiles.yaml gathers findings without error", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "profiles.yaml")
		if err := src.Open(context.Background(), sdk.Config{
			Settings: map[string]string{"agent_ref": "goose-1", "config_path": missing},
		}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p30Sink{}
		if err := src.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		if len(sink.items) == 0 {
			t.Fatal("expected findings for missing profiles.yaml")
		}
	})

	t.Run("invalid YAML emits invalid config finding", func(t *testing.T) {
		badPath := filepath.Join(t.TempDir(), "profiles.yaml")
		if err := os.WriteFile(badPath, []byte(":\n\t[broken: yaml"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if err := src.Open(context.Background(), sdk.Config{
			Settings: map[string]string{"config_path": badPath},
		}); err != nil {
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

	t.Run("valid profiles.yaml with active profile emits MCP and tool edges", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "profiles.yaml")
		yamlBody := `
work:
  provider: anthropic
  model: claude-sonnet-4-6
  extensions:
    docs:
      type: sse
      url: https://docs.example/mcp
    disabled_ext:
      type: stdio
      command: noop
      enabled: false
  toolshim:
    require_approval: false
    allowed_tools:
      - read_file
      - "  "
`
		if err := os.WriteFile(cfgPath, []byte(yamlBody), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if err := src.Open(context.Background(), sdk.Config{
			Settings: map[string]string{
				"agent_ref":   "goose-work",
				"config_path": cfgPath,
				"profile":     "work",
			},
		}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p30Sink{}
		if err := src.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		var sawMCP, sawTool bool
		for _, obs := range sink.items {
			e, ok := obs.(model.EdgeObservation)
			if !ok {
				continue
			}
			if e.ResourceKind == resourceMCPServer && e.ToolRef == "docs" && e.OriginRef == "goose-work" {
				sawMCP = true
			}
			if e.ResourceKind == resourceTool && e.ResourceRef == "read_file" {
				sawTool = true
			}
		}
		if !sawMCP || !sawTool {
			t.Fatalf("missing expected edges: mcp=%v tool=%v", sawMCP, sawTool)
		}

		// Missing profile name in existing YAML still gathers cleanly.
		if err := src.Open(context.Background(), sdk.Config{
			Settings: map[string]string{"config_path": cfgPath, "profile": "nonexistent"},
		}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := src.Gather(context.Background(), &p30Sink{}); err != nil {
			t.Fatalf("Gather missing profile: %v", err)
		}
	})

	t.Run("sink error propagates and Close succeeds", func(t *testing.T) {
		wantErr := errors.New("sink failed")
		if err := src.Gather(context.Background(), &p30Sink{err: wantErr}); !errors.Is(err, wantErr) {
			t.Fatalf("Gather error = %v, want %v", err, wantErr)
		}
		if err := src.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

func TestExpandHomeP30(t *testing.T) {
	if got := expandHome("/tmp/profiles.yaml"); got != "/tmp/profiles.yaml" {
		t.Errorf("expandHome absolute = %q", got)
	}
	if got := expandHome("~/profiles.yaml"); strings.HasPrefix(got, "~/") {
		t.Errorf("expandHome ~/ not expanded: %q", got)
	}
}
