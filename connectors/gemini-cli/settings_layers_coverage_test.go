// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package geminicli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

func boolPtr(v bool) *bool { return &v }

func TestParseSettingsTable(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		wantErr   bool
		wantAuth  string
		wantMCP   int
		wantUsage *bool
	}{
		{
			name:  "empty body yields zero settings",
			input: "",
		},
		{
			name: "valid nested settings with unknown keys ignored",
			input: `{
				"security": {"disableYoloMode": true, "auth": {"enforcedType": "oauth-personal"}},
				"mcpServers": {"docs": {"httpUrl": "https://mcp.example.com"}},
				"privacy": {"usageStatisticsEnabled": false},
				"futureUnknownSection": {"enabled": true}
			}`,
			wantAuth:  "oauth-" + "personal",
			wantMCP:   1,
			wantUsage: boolPtr(false),
		},
		{
			name:    "malformed json returns error",
			input:   `{"security": {`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseSettings([]byte(tc.input))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantAuth != "" {
				if got.Security == nil || got.Security.Auth == nil || got.Security.Auth.EnforcedType != tc.wantAuth {
					t.Fatalf("EnforcedType mismatch: %#v", got.Security)
				}
			}
			if len(got.MCPServers) != tc.wantMCP {
				t.Errorf("len(MCPServers) = %d, want %d", len(got.MCPServers), tc.wantMCP)
			}
			if tc.wantUsage != nil {
				if got.Privacy == nil || got.Privacy.UsageStatisticsEnabled == nil || *got.Privacy.UsageStatisticsEnabled != *tc.wantUsage {
					t.Errorf("UsageStatisticsEnabled mismatch: %#v", got.Privacy)
				}
			}
		})
	}
}

func TestLayersHighToLowAndHasSystemLayerTable(t *testing.T) {
	cases := []struct {
		name       string
		ls         layers
		wantScopes []string
		wantSystem bool
	}{
		{
			name: "orders system workspace user system-defaults and filters invalid/absent",
			ls: layers{
				{scope: scopeSystemDefaults, present: true},
				{scope: scopeUser, present: true},
				{scope: scopeWorkspace, present: true, invalid: true},
				{scope: scopeSystem, present: true},
			},
			wantScopes: []string{scopeSystem, scopeUser, scopeSystemDefaults},
			wantSystem: true,
		},
		{
			name: "invalid system layer does not satisfy hasSystemLayer",
			ls: layers{
				{scope: scopeSystem, present: true, invalid: true},
				{scope: scopeUser, present: true},
			},
			wantScopes: []string{scopeUser},
			wantSystem: false,
		},
		{
			name: "absent system layer does not satisfy hasSystemLayer",
			ls: layers{
				{scope: scopeSystem, present: false},
				{scope: scopeWorkspace, present: true},
			},
			wantScopes: []string{scopeWorkspace},
			wantSystem: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.ls.highToLow()
			if len(got) != len(tc.wantScopes) {
				t.Fatalf("highToLow() len = %d, want %d", len(got), len(tc.wantScopes))
			}
			for i, wantScope := range tc.wantScopes {
				if got[i].scope != wantScope {
					t.Errorf("highToLow()[%d].scope = %q, want %q", i, got[i].scope, wantScope)
				}
			}
			if has := tc.ls.hasSystemLayer(); has != tc.wantSystem {
				t.Errorf("hasSystemLayer() = %v, want %v", has, tc.wantSystem)
			}
		})
	}
}

func TestLayersEffectiveResolversTable(t *testing.T) {
	ls := layers{
		{
			scope:   scopeSystemDefaults,
			present: true,
			s: settings{
				Security: &securityCfg{DisableYoloMode: boolPtr(false)},
				General:  &generalCfg{DefaultApprovalMode: "auto_edit"},
				Tools:    &toolsCfg{Allowed: []string{"read_file"}},
			},
		},
		{
			scope:   scopeUser,
			present: true,
			s: settings{
				Security: &securityCfg{DisableYoloMode: boolPtr(true)},
				General:  &generalCfg{DefaultApprovalMode: "default"},
			},
		},
		{
			scope:   scopeSystem,
			present: true,
			s: settings{
				Security: &securityCfg{DisableYoloMode: boolPtr(false)},
				Tools:    &toolsCfg{Allowed: []string{"grep", "glob"}},
			},
		},
	}

	val, set, scope := ls.effBool(func(s settings) *bool {
		if s.Security == nil {
			return nil
		}
		return s.Security.DisableYoloMode
	})
	if !set || val != false || scope != scopeSystem {
		t.Fatalf("effBool = (%v, %v, %q), want (false, true, %q)", val, set, scope, scopeSystem)
	}

	_, unset, unsetScope := ls.effBool(func(s settings) *bool {
		if s.Privacy == nil {
			return nil
		}
		return s.Privacy.UsageStatisticsEnabled
	})
	if unset || unsetScope != "" {
		t.Fatalf("unset effBool = (set=%v, scope=%q), want (false, \"\")", unset, unsetScope)
	}

	mode, modeScope := ls.effStr(func(s settings) string {
		if s.General == nil {
			return ""
		}
		return s.General.DefaultApprovalMode
	})
	if mode != "default" || modeScope != scopeUser {
		t.Fatalf("effStr = (%q, %q), want (default, %q)", mode, modeScope, scopeUser)
	}

	allowed, allowedScope := ls.effStrs(func(s settings) []string {
		if s.Tools == nil {
			return nil
		}
		return s.Tools.Allowed
	})
	if len(allowed) != 2 || allowed[0] != "grep" || allowedScope != scopeSystem {
		t.Fatalf("effStrs = (%v, %q), want ([grep glob], %q)", allowed, allowedScope, scopeSystem)
	}

	excluded, exclScope := ls.effStrs(func(s settings) []string {
		if s.MCP == nil {
			return nil
		}
		return s.MCP.Excluded
	})
	if excluded != nil || exclScope != "" {
		t.Fatalf("unset effStrs = (%v, %q), want (nil, \"\")", excluded, exclScope)
	}
}

func TestLayersMCPServersMergeTable(t *testing.T) {
	ls := layers{
		{
			scope:   scopeUser,
			present: true,
			s: settings{
				MCPServers: map[string]mcpServerCfg{
					"shared": {URL: "https://user.example.com"},
					"stdio":  {Command: "npx"},
					"bare":   {},
				},
			},
		},
		{
			scope:   scopeWorkspace,
			present: true,
			invalid: true,
			s: settings{
				MCPServers: map[string]mcpServerCfg{
					"untrusted": {HTTPURL: "https://evil.example.com"},
				},
			},
		},
		{
			scope:   scopeSystem,
			present: true,
			s: settings{
				MCPServers: map[string]mcpServerCfg{
					"shared": {HTTPURL: "https://system.example.com", URL: "https://fallback.example.com"},
				},
			},
		},
	}

	got := ls.mcpServers()
	want := map[string]string{
		"shared": "https://system.example.com",
		"stdio":  "npx",
		"bare":   "bare",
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

func TestFirstNonEmptyAndDescriptorClose(t *testing.T) {
	cases := []struct {
		name string
		vals []string
		want string
	}{
		{name: "first non-empty wins", vals: []string{"", "second", "third"}, want: "second"},
		{name: "all empty returns empty", vals: []string{"", ""}, want: ""},
		{name: "no args returns empty", vals: nil, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := firstNonEmpty(tc.vals...); got != tc.want {
				t.Fatalf("firstNonEmpty(%v) = %q, want %q", tc.vals, got, tc.want)
			}
		})
	}

	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) == 0 {
		t.Fatalf("unexpected Descriptor: %#v", desc)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	missing := filepath.Join(t.TempDir(), "absent.json")
	if _, err := readFileCapped(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("readFileCapped(missing) err = %v, want os.ErrNotExist", err)
	}
}
