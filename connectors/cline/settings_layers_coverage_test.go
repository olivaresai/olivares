// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func clineBoolPtr(v bool) *bool { return &v }

func TestParseSettingsNamespacesTable(t *testing.T) {
	cases := []struct {
		name         string
		prefix       string
		body         string
		wantErr      bool
		wantProvider string
		wantModel    string
		wantAPIKey   string
		wantTools    int
		wantMCP      int
	}{
		{
			name:   "cline namespace parses all supported keys",
			prefix: "cline.",
			body: `{
				"editor.fontSize": 14,
				"kilocode.apiProvider": "ignored",
				"cline.autoApprove": ["read_file"],
				"cline.autoApproveReadOnly": true,
				"cline.autoApproveWrite": false,
				"cline.apiProvider": "anthropic",
				"cline.apiModelId": "claude-` + `sonnet-4",
				"cline.apiKey": "sk-` + `test-value",
				"cline.customInstructions": "be concise",
				"cline.mcpServers": {"docs": {"url": "https://mcp.example.com"}},
				"cline.allowedTools": ["read_file", "search"]
			}`,
			wantProvider: "anthropic",
			wantModel:    "claude-sonnet-4",
			wantAPIKey:   "sk-" + "test-value",
			wantTools:    2,
			wantMCP:      1,
		},
		{
			name:   "kilocode namespace ignores cline keys",
			prefix: "kilocode.",
			body: `{
				"cline.apiProvider": "ignored",
				"kilocode.apiProvider": "vertex",
				"kilocode.apiModelId": "gemini-` + `2.5-pro",
				"kilocode.allowedTools": ["grep"]
			}`,
			wantProvider: "vertex",
			wantModel:    "gemini-2.5-pro",
			wantTools:    1,
		},
		{
			name:    "malformed json returns error",
			prefix:  "cline.",
			body:    `{"cline.apiProvider":`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseSettings([]byte(tc.body), tc.prefix)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.APIProvider != tc.wantProvider {
				t.Errorf("APIProvider = %q, want %q", got.APIProvider, tc.wantProvider)
			}
			if got.APIModelID != tc.wantModel {
				t.Errorf("APIModelID = %q, want %q", got.APIModelID, tc.wantModel)
			}
			if got.APIKey != tc.wantAPIKey {
				t.Errorf("APIKey = %q, want %q", got.APIKey, tc.wantAPIKey)
			}
			if len(got.AllowedTools) != tc.wantTools {
				t.Errorf("len(AllowedTools) = %d, want %d", len(got.AllowedTools), tc.wantTools)
			}
			if len(got.MCPServers) != tc.wantMCP {
				t.Errorf("len(MCPServers) = %d, want %d", len(got.MCPServers), tc.wantMCP)
			}
		})
	}
}

func TestLayersAutoApproveTable(t *testing.T) {
	cases := []struct {
		name string
		ls   layers
		want bool
	}{
		{
			name: "autoApprove slice enables",
			ls:   layers{{scope: scopeUser, present: true, s: clineSettings{AutoApprove: []string{"read"}}}},
			want: true,
		},
		{
			name: "autoApproveReadOnly true enables",
			ls:   layers{{scope: scopeUser, present: true, s: clineSettings{AutoApproveReadOnly: clineBoolPtr(true)}}},
			want: true,
		},
		{
			name: "autoApproveWrite true enables",
			ls:   layers{{scope: scopeWorkspace, present: true, s: clineSettings{AutoApproveWrite: clineBoolPtr(true)}}},
			want: true,
		},
		{
			name: "explicit false flags stay disabled",
			ls: layers{{
				scope:   scopeUser,
				present: true,
				s: clineSettings{
					AutoApproveReadOnly: clineBoolPtr(false),
					AutoApproveWrite:    clineBoolPtr(false),
				},
			}},
			want: false,
		},
		{
			name: "invalid and absent layers ignored",
			ls: layers{
				{scope: scopeWorkspace, present: true, invalid: true, s: clineSettings{AutoApprove: []string{"all"}}},
				{scope: scopeUser, present: false, s: clineSettings{AutoApproveWrite: clineBoolPtr(true)}},
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.ls.hasAutoApprove(); got != tc.want {
				t.Fatalf("hasAutoApprove() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLayersPrecedenceProviderModelToolsAndFlags(t *testing.T) {
	ls := layers{
		{
			scope:   scopeUser,
			present: true,
			s: clineSettings{
				APIProvider:        "openai",
				APIModelID:         "gpt-4.1",
				APIKey:             "user-key",
				CustomInstructions: "user instructions",
				AllowedTools:       []string{"read_file", "", "grep"},
			},
		},
		{
			scope:   scopeWorkspace,
			present: true,
			s: clineSettings{
				APIProvider:  "anthropic",
				AllowedTools: []string{"grep", "glob"},
			},
		},
	}

	if got := ls.effProvider(); got != "anthropic" {
		t.Errorf("effProvider() = %q, want anthropic", got)
	}
	if got := ls.effModel(); got != "gpt-4.1" {
		t.Errorf("effModel() = %q, want gpt-4.1", got)
	}
	if !ls.hasAPIKeyInSettings() {
		t.Errorf("hasAPIKeyInSettings() = false, want true")
	}
	if !ls.hasCustomInstructions() {
		t.Errorf("hasCustomInstructions() = false, want true")
	}

	tools := ls.allowedTools()
	wantTools := []string{"grep", "glob", "read_file"}
	if len(tools) != len(wantTools) {
		t.Fatalf("allowedTools() = %v, want %v", tools, wantTools)
	}
	for i := range wantTools {
		if tools[i] != wantTools[i] {
			t.Errorf("allowedTools()[%d] = %q, want %q", i, tools[i], wantTools[i])
		}
	}

	empty := layers{{scope: scopeUser, present: true, invalid: true, s: clineSettings{APIKey: "x", CustomInstructions: "y"}}}
	if empty.effProvider() != "" || empty.effModel() != "" || empty.hasAPIKeyInSettings() || empty.hasCustomInstructions() {
		t.Fatalf("invalid layer should not contribute effective values")
	}
}

func TestLayersMCPServersFilteringTable(t *testing.T) {
	ls := layers{
		{
			scope:   scopeUser,
			present: true,
			s: clineSettings{
				MCPServers: map[string]mcpServerEntry{
					"shared":   {URL: "https://user.example.com"},
					"cmdonly":  {Command: "uvx"},
					"nameonly": {},
					"off":      {URL: "https://disabled.example.com", Disabled: true},
				},
			},
		},
		{
			scope:   scopeWorkspace,
			present: true,
			s: clineSettings{
				MCPServers: map[string]mcpServerEntry{
					"shared": {URL: "https://workspace.example.com", Command: "npx"},
				},
			},
		},
	}

	got := ls.mcpServers()
	want := map[string]string{
		"shared":   "https://workspace.example.com",
		"cmdonly":  "uvx",
		"nameonly": "nameonly",
	}
	if len(got) != len(want) {
		t.Fatalf("mcpServers() = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("mcpServers()[%q] = %q, want %q", k, got[k], v)
		}
	}
}

func TestSourcePrefixCloseAndReadFileCapped(t *testing.T) {
	prefixCases := []struct {
		variant string
		want    string
	}{
		{variant: variantCline, want: "cline."},
		{variant: variantKiloCode, want: "kilocode."},
		{variant: "other", want: "cline."},
	}
	for _, tc := range prefixCases {
		t.Run(tc.variant, func(t *testing.T) {
			s := New()
			s.variant = tc.variant
			if got := s.prefix(); got != tc.want {
				t.Fatalf("prefix() = %q, want %q", got, tc.want)
			}
		})
	}

	s := New()
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	missing := filepath.Join(t.TempDir(), "missing.json")
	if _, err := readFileCapped(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("readFileCapped(missing) = %v, want os.ErrNotExist", err)
	}
}
