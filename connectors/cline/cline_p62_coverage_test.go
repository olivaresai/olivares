// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cline

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p62ClineSink struct {
	findings []model.FindingReport
	edges    []model.EdgeObservation
}

func (s *p62ClineSink) Emit(_ context.Context, obs model.Observation) error {
	switch v := obs.(type) {
	case model.FindingReport:
		s.findings = append(s.findings, v)
	case model.EdgeObservation:
		s.edges = append(s.edges, v)
	}
	return nil
}

func p62BoolPtr(b bool) *bool { return &b }

func TestParseSettingsNamespacesP62(t *testing.T) {
	raw := []byte(`{
		"editor.fontSize": 14,
		"kilocode.autoApprove": ["read_file"],
		"kilocode.autoApproveReadOnly": true,
		"kilocode.autoApproveWrite": false,
		"kilocode.apiProvider": "anthropic",
		"kilocode.apiModelId": "claude-` + `sonnet-4",
		"kilocode.apiKey": "sk-` + `test-placeholder",
		"kilocode.customInstructions": "always write tests",
		"kilocode.mcpServers": {
			"docs": {"url": "https://mcp.example.test/docs"},
			"local": {"command": "/usr/bin/mcp-local", "disabled": false},
			"off": {"command": "/usr/bin/off", "disabled": true}
		},
		"kilocode.allowedTools": ["read_file", "search"]
	}`)
	st, err := parseSettings(raw, "kilocode.")
	if err != nil {
		t.Fatalf("parseSettings: %v", err)
	}
	if len(st.AutoApprove) != 1 || st.AutoApproveReadOnly == nil || !*st.AutoApproveReadOnly || st.AutoApproveWrite == nil || *st.AutoApproveWrite {
		t.Errorf("autoApprove fields wrong: %+v", st)
	}
	if st.APIProvider != "anthropic" || st.APIModelID != "claude-sonnet-4" || st.APIKey == "" || st.CustomInstructions == "" {
		t.Errorf("scalar fields wrong: %+v", st)
	}
	if len(st.MCPServers) != 3 || len(st.AllowedTools) != 2 {
		t.Errorf("collections wrong: mcp=%d tools=%d", len(st.MCPServers), len(st.AllowedTools))
	}

	if _, err := parseSettings([]byte(`{not json`), "cline."); err == nil {
		t.Error("expected error on invalid JSON")
	}
}

func TestLayeredPrecedenceAndResolutionP62(t *testing.T) {
	ls := layers{
		{
			scope:   scopeUser,
			present: true,
			s: clineSettings{
				APIProvider:      "openai",
				APIModelID:       "gpt-4o",
				AutoApproveWrite: p62BoolPtr(true),
				MCPServers: map[string]mcpServerEntry{
					"shared":   {URL: "https://user.example.test"},
					"userOnly": {Command: "user-cmd"},
					"nameOnly": {},
					"disabled": {Command: "nope", Disabled: true},
				},
				AllowedTools: []string{"toolA", "toolB", ""},
			},
		},
		{
			scope:   scopeWorkspace,
			present: true,
			s: clineSettings{
				APIProvider: "anthropic",
				MCPServers: map[string]mcpServerEntry{
					"shared": {URL: "https://ws.example.test"},
				},
				AllowedTools: []string{"toolB", "toolC"},
			},
		},
		{
			scope:   scopeWorkspace,
			present: true,
			invalid: true,
			s:       clineSettings{APIProvider: "ignored"},
		},
	}

	if got := ls.effProvider(); got != "anthropic" {
		t.Errorf("effProvider = %q, want anthropic (workspace overrides user)", got)
	}
	if got := ls.effModel(); got != "gpt-4o" {
		t.Errorf("effModel = %q, want gpt-4o (falls back to user)", got)
	}
	if !ls.hasAutoApprove() {
		t.Error("hasAutoApprove should be true via AutoApproveWrite")
	}

	srvs := ls.mcpServers()
	if srvs["shared"] != "https://ws.example.test" || srvs["userOnly"] != "user-cmd" || srvs["nameOnly"] != "nameOnly" {
		t.Errorf("mcpServers = %+v", srvs)
	}
	if _, ok := srvs["disabled"]; ok {
		t.Error("disabled MCP server must be excluded")
	}

	tools := ls.allowedTools()
	if len(tools) != 3 {
		t.Errorf("allowedTools = %v, want 3 deduplicated non-empty tools", tools)
	}
}

func TestGatherKiloCodeWithAgentsMDAndInvalidLayerP62(t *testing.T) {
	root := t.TempDir()
	vscodeDir := filepath.Join(root, ".vscode")
	if err := os.Mkdir(vscodeDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# instructions\n"), 0o600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
	wsPath := filepath.Join(vscodeDir, "settings.json")
	if err := os.WriteFile(wsPath, []byte(`{invalid json`), 0o600); err != nil {
		t.Fatalf("write workspace settings: %v", err)
	}
	userPath := filepath.Join(root, "user-settings.json")
	userJSON := `{
		"kilocode.autoApproveReadOnly": true,
		"kilocode.apiKey": "dummy-key-value",
		"kilocode.customInstructions": "be concise",
		"kilocode.mcpServers": {"repo": {"command": "mcp-repo"}},
		"kilocode.allowedTools": ["read_file"]
	}`
	if err := os.WriteFile(userPath, []byte(userJSON), 0o600); err != nil {
		t.Fatalf("write user settings: %v", err)
	}

	s := New()
	s.now = func() time.Time { return time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"agent_ref":               "kilo-dev",
		"variant":                 variantKiloCode,
		"workspace_settings_path": wsPath,
		"user_settings_path":      userPath,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p62ClineSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}

	if len(sink.edges) != 2 {
		t.Fatalf("edges = %d, want 2 (1 MCP server + 1 allowed tool)", len(sink.edges))
	}
	var sawInvalid, sawInventory, sawCoverage bool
	for _, f := range sink.findings {
		switch {
		case f.SubjectRef == "settings.invalid.workspace":
			sawInvalid = true
		case f.Kind == "inventory":
			sawInventory = true
			if !strings.Contains(f.Title, "agents_md=true") || !strings.Contains(f.Title, "variant=kilocode") {
				t.Errorf("unexpected inventory title: %q", f.Title)
			}
		case f.Kind == "coverage":
			sawCoverage = true
			if !strings.HasPrefix(f.Title, "Kilo Code:") {
				t.Errorf("unexpected coverage title: %q", f.Title)
			}
		}
	}
	if !sawInvalid || !sawInventory || !sawCoverage {
		t.Errorf("missing expected findings: invalid=%v inventory=%v coverage=%v", sawInvalid, sawInventory, sawCoverage)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestRenderPolicyVariantsAndHelpersP62(t *testing.T) {
	emptyOut, err := Render(Policy{})
	if err != nil {
		t.Fatalf("Render empty: %v", err)
	}
	if strings.TrimSpace(string(emptyOut)) != "{}" {
		t.Errorf("empty policy rendered %q, want {}", string(emptyOut))
	}

	out, err := Render(Policy{
		Variant:            variantKiloCode,
		Provider:           "anthropic",
		Model:              "claude-sonnet-4",
		DisableAutoApprove: true,
		MCPServers: map[string]PolicyMCPServer{
			"b": {URL: "https://b.example.test"},
			"a": {Command: "mcp-a", Args: []string{"--stdio"}},
		},
		AllowedTools: []string{"read_file"},
	})
	if err != nil {
		t.Fatalf("Render kilocode: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("unmarshal rendered JSON: %v", err)
	}
	for _, k := range []string{
		"kilocode.autoApproveReadOnly",
		"kilocode.autoApproveWrite",
		"kilocode.autoApprove",
		"kilocode.apiProvider",
		"kilocode.apiModelId",
		"kilocode.mcpServers",
		"kilocode.allowedTools",
	} {
		if _, ok := decoded[k]; !ok {
			t.Errorf("rendered policy missing key %q", k)
		}
	}

	if dirOf("/a/b/c") != "/a/b" || dirOf("noslash") != "" {
		t.Error("dirOf returned unexpected result")
	}
	if agentsMDPresent("") || agentsMDPresent("settings.json") {
		t.Error("agentsMDPresent should be false for empty or shallow paths")
	}
	if firstNonEmpty("", "second", "third") != "second" || firstNonEmpty("", "") != "" {
		t.Error("firstNonEmpty returned unexpected result")
	}
}
