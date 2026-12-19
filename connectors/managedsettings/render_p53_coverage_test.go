// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package managedsettings

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPermissionsHasAnyP53(t *testing.T) {
	if (Permissions{}).hasAny() {
		t.Fatalf("zero Permissions.hasAny() = true, want false")
	}
	cases := []struct {
		name string
		p    Permissions
	}{
		{"allow", Permissions{Allow: []string{"Read"}}},
		{"deny", Permissions{Deny: []string{"Bash"}}},
		{"ask", Permissions{Ask: []string{"Write"}}},
		{"default_mode", Permissions{DefaultMode: ModeDefault}},
		{"additional_directories", Permissions{AdditionalDirectories: []string{"/opt/work"}}},
		{"disable_bypass", Permissions{DisableBypassPermissionsMode: true}},
		{"disable_auto", Permissions{DisableAutoMode: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.p.hasAny() {
				t.Fatalf("Permissions(%s).hasAny() = false, want true", tc.name)
			}
		})
	}
}

func TestRenderEmptyAndMinimalLockdownPosturesP53(t *testing.T) {
	rawEmpty, err := Render(Policy{})
	if err != nil {
		t.Fatalf("Render(empty) unexpected error: %v", err)
	}
	if strings.TrimSpace(string(rawEmpty)) != "{}" {
		t.Fatalf("Render(empty) = %s, want {}", string(rawEmpty))
	}

	// Non-nil empty slices for StrictKnownMarketplaces and AllowedMCPServers must render as explicit `[]`.
	emptyMarketplaces := []Marketplace{}
	emptyMCP := []MCPServerRule{}
	rawLockdown, err := Render(Policy{
		StrictKnownMarketplaces:       &emptyMarketplaces,
		AllowedMCPServers:             &emptyMCP,
		StrictPluginOnlyCustomization: true,
	})
	if err != nil {
		t.Fatalf("Render(lockdown) unexpected error: %v", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(rawLockdown, &obj); err != nil {
		t.Fatalf("unmarshal rendered lockdown: %v", err)
	}
	if string(obj["strictKnownMarketplaces"]) != "[]" {
		t.Fatalf("strictKnownMarketplaces = %s, want []", string(obj["strictKnownMarketplaces"]))
	}
	if string(obj["allowedMcpServers"]) != "[]" {
		t.Fatalf("allowedMcpServers = %s, want []", string(obj["allowedMcpServers"]))
	}
	if string(obj["strictPluginOnlyCustomization"]) != "true" {
		t.Fatalf("strictPluginOnlyCustomization = %s, want true", string(obj["strictPluginOnlyCustomization"]))
	}
}

func TestPolicyToWireOrgUUIDAndPolicyHelperP53(t *testing.T) {
	// Single ForceLoginOrgUUID wins over ForceLoginOrgUUIDs and trims whitespace.
	w1 := (Policy{
		ForceLoginOrgUUID:  "  11111111-2222-3333-4444-555555555555  ",
		ForceLoginOrgUUIDs: []string{"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"},
	}).toWire()
	if string(w1.ForceLoginOrgUUID) != `"11111111-2222-3333-4444-555555555555"` {
		t.Fatalf("single ForceLoginOrgUUID = %s, want trimmed JSON string", string(w1.ForceLoginOrgUUID))
	}

	// Array form renders when single UUID is blank.
	w2 := (Policy{
		ForceLoginOrgUUID:  "   ",
		ForceLoginOrgUUIDs: []string{"org-1", "org-2"},
	}).toWire()
	if string(w2.ForceLoginOrgUUID) != `["org-1","org-2"]` {
		t.Fatalf("array ForceLoginOrgUUID = %s, want JSON array", string(w2.ForceLoginOrgUUID))
	}

	// PolicyHelper with blank path is omitted; non-blank path is trimmed.
	wBlankHelper := (Policy{PolicyHelper: &PolicyHelper{Path: "   "}}).toWire()
	if wBlankHelper.PolicyHelper != nil {
		t.Fatalf("blank PolicyHelper rendered %+v, want nil", wBlankHelper.PolicyHelper)
	}
	wSetHelper := (Policy{PolicyHelper: &PolicyHelper{Path: " /usr/local/bin/policy-helper "}}).toWire()
	if wSetHelper.PolicyHelper == nil || wSetHelper.PolicyHelper.Path != "/usr/local/bin/policy-helper" {
		t.Fatalf("PolicyHelper = %+v, want trimmed path", wSetHelper.PolicyHelper)
	}
}

func TestRenderFullPolicySectionsAndDisableMarkersP53(t *testing.T) {
	allowedMkt := []Marketplace{{Source: MarketplaceSourceGitHub, Repo: "org/plugins"}}
	allowedMCP := []MCPServerRule{{Name: "internal-mcp"}, {URL: "https://mcp.example.com/*"}}

	p := Policy{
		Permissions: Permissions{
			Allow:                        []string{"Read"},
			Deny:                         []string{"Bash(rm:*)"},
			Ask:                          []string{"Write"},
			DefaultMode:                  ModeDefault,
			AdditionalDirectories:        []string{"/srv/shared"},
			DisableBypassPermissionsMode: true,
			DisableAutoMode:              true,
		},
		AllowedMCPServers:               &allowedMCP,
		DeniedMCPServers:                []MCPServerRule{{URL: "https://blocked.example.com/*"}},
		AllowManagedMCPServersOnly:      true,
		AllowManagedPermissionRulesOnly: true,
		StrictKnownMarketplaces:         &allowedMkt,
		BlockedMarketplaces:             []Marketplace{{Source: MarketplaceSourceURL, URL: "https://bad.example.com/mkt.json"}},
		ForceLoginMethod:                "console",
		MinimumVersion:                  "2.1.100",
		RequiredMinimumVersion:          "2.1.163",
		RequiredMaximumVersion:          "2.1.999",
		FallbackModels:                  []string{"sonnet", "haiku"},
		PluginSuggestionMarketplaces:    []string{"official"},
		ChannelsEnabled:                 true,
		ParentSettingsBehavior:          ParentMerge,
		DisableBundledSkills:            true,
		ForceRemoteSettingsRefresh:      true,
		AllowManagedHooksOnly:           true,
		AllowManagedDomainsOnly:         true,
		AllowManagedReadPathsOnly:       true,
		SandboxCredentials: &SandboxCredentials{
			Files: []CredentialFileRule{{Path: "~/.ssh", Mode: "deny"}},
		},
		AutoMode: &AutoModePolicy{
			Environment: []string{"internal repo"},
			Allow:       []string{"run unit tests"},
			SoftDeny:    []string{"delete branches"},
			HardDeny:    []string{"exfiltrate secrets"},
		},
		Hooks: map[string][]HookMatcher{
			hookEventPreToolUse: {{
				Matcher: "Bash",
				Hooks:   []HookCommand{{Type: hookTypeCommand, Command: "/usr/local/bin/pep-hook", Timeout: 5}},
			}},
		},
		Env: map[string]string{
			EnvEnableTelemetry: "1",
		},
		DisableRemoteControl:       true,
		SkillOverrides:             map[string]string{"deploy": SkillUserInvocableOnly},
		AvailableModels:            []string{"sonnet", "haiku"},
		EnforceAvailableModels:     true,
		DisableClaudeAiConnectors:  true,
		DisableSideloadFlags:       true,
		PluginTrustMessage:         "Approved plugins only",
		DisableSkillShellExecution: true,
	}

	raw, err := Render(p)
	if err != nil {
		t.Fatalf("Render(full) unexpected error: %v", err)
	}
	var wire managedSettings
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("unmarshal rendered full policy: %v", err)
	}

	if wire.Permissions == nil {
		t.Fatalf("expected permissions block")
	}
	if wire.Permissions.DisableBypassPermissionsMode != disableMarker || wire.Permissions.DisableAutoMode != disableMarker {
		t.Fatalf("disable markers = (%q, %q), want (%q, %q)",
			wire.Permissions.DisableBypassPermissionsMode, wire.Permissions.DisableAutoMode, disableMarker, disableMarker)
	}
	if wire.Sandbox == nil || wire.Sandbox.Network == nil || !wire.Sandbox.Network.AllowManagedDomainsOnly {
		t.Fatalf("expected sandbox.network.allowManagedDomainsOnly=true, got %+v", wire.Sandbox)
	}
	if wire.Sandbox.Filesystem == nil || !wire.Sandbox.Filesystem.AllowManagedReadPathsOnly {
		t.Fatalf("expected sandbox.filesystem.allowManagedReadPathsOnly=true, got %+v", wire.Sandbox)
	}
	if wire.Sandbox.Credentials == nil || len(wire.Sandbox.Credentials.Files) != 1 {
		t.Fatalf("expected sandbox.credentials.files rendered, got %+v", wire.Sandbox.Credentials)
	}
	if wire.AutoMode == nil || len(wire.AutoMode.HardDeny) != 1 {
		t.Fatalf("expected autoMode rendered, got %+v", wire.AutoMode)
	}
	if !wire.EnforceAvailableModels || !wire.DisableClaudeAiConnectors || !wire.DisableSideloadFlags || !wire.DisableSkillShellExecution {
		t.Fatalf("expected boolean governance flags rendered true")
	}
	if wire.PluginTrustMessage != "Approved plugins only" || wire.SkillOverrides["deploy"] != SkillUserInvocableOnly {
		t.Fatalf("unexpected trust message or skillOverrides: %q / %+v", wire.PluginTrustMessage, wire.SkillOverrides)
	}
	if len(wire.DeniedMcpServers) != 1 || len(wire.AvailableModels) != 2 || len(wire.Hooks[hookEventPreToolUse]) != 1 {
		t.Fatalf("expected deniedMcpServers, availableModels, and hooks rendered")
	}
}
