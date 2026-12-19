// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openclaw

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
)

func boolPtrP49(v bool) *bool { return &v }

func TestConfigUnmarshalTypesP49(t *testing.T) {
	var ch channelsConfig
	raw := []byte(`{"defaults":{"groupPolicy":"allowlist","contextVisibility":"narrow"},"Slack":{"dmPolicy":"pairing"},"DISCORD":{"groupPolicy":"open"}}`)
	if err := json.Unmarshal(raw, &ch); err != nil {
		t.Fatalf("channelsConfig.UnmarshalJSON error: %v", err)
	}
	if ch.Defaults.GroupPolicy != "allowlist" || ch.Defaults.ContextVisibility != "narrow" {
		t.Fatalf("unexpected defaults: %+v", ch.Defaults)
	}
	if ch.Providers["slack"].DMPolicy != "pairing" || ch.Providers["discord"].GroupPolicy != "open" {
		t.Fatalf("unexpected providers: %+v", ch.Providers)
	}
	if err := json.Unmarshal([]byte(`"not-an-object"`), &ch); err == nil {
		t.Fatalf("expected error on non-object channelsConfig")
	}

	var mStr modelConfig
	if err := json.Unmarshal([]byte(`"openai/gpt-4.1"`), &mStr); err != nil || mStr.Primary != "openai/gpt-4.1" {
		t.Fatalf("modelConfig string form = (%+v, %v)", mStr, err)
	}
	var mObj modelConfig
	if err := json.Unmarshal([]byte(`{"primary":"claude-3-7-sonnet","fallbacks":["gpt-4o"]}`), &mObj); err != nil ||
		mObj.Primary != "claude-3-7-sonnet" || !reflect.DeepEqual([]string(mObj.Fallbacks), []string{"gpt-4o"}) {
		t.Fatalf("modelConfig object form = (%+v, %v)", mObj, err)
	}

	var sl stringList
	if err := json.Unmarshal([]byte(`null`), &sl); err != nil || sl != nil {
		t.Fatalf("stringList null = (%v, %v)", sl, err)
	}
	if err := json.Unmarshal([]byte(`"   "`), &sl); err != nil || sl != nil {
		t.Fatalf("stringList blank = (%v, %v)", sl, err)
	}
	if err := json.Unmarshal([]byte(`"single"`), &sl); err != nil || !reflect.DeepEqual([]string(sl), []string{"single"}) {
		t.Fatalf("stringList scalar = (%v, %v)", sl, err)
	}
	if err := json.Unmarshal([]byte(`{"beta":true,"alpha":1,"disabled":false}`), &sl); err != nil ||
		!reflect.DeepEqual([]string(sl), []string{"alpha", "beta"}) {
		t.Fatalf("stringList map = (%v, %v)", sl, err)
	}
	if err := json.Unmarshal([]byte(`123`), &sl); err == nil {
		t.Fatalf("expected error on numeric stringList")
	}
}

func TestOverlayToolsSandboxModelP49(t *testing.T) {
	baseTools := toolsConfig{
		Profile: "standard",
		Allow:   stringList{"read"},
		Deny:    stringList{"rm"},
		Exec: execConfig{
			Security:   "ask",
			Ask:        boolPtrP49(true),
			ApplyPatch: applyPatchConfig{WorkspaceOnly: boolPtrP49(true)},
		},
		FS:       fsConfig{WorkspaceOnly: boolPtrP49(true)},
		Elevated: elevatedConfig{Enabled: boolPtrP49(false), AllowFrom: []string{"ops"}},
	}
	overTools := toolsConfig{
		Profile: "strict",
		Allow:   stringList{"read", "grep"},
		Exec: execConfig{
			Security:   "deny",
			Ask:        boolPtrP49(false),
			ApplyPatch: applyPatchConfig{WorkspaceOnly: boolPtrP49(false)},
		},
		FS:       fsConfig{WorkspaceOnly: boolPtrP49(false)},
		Elevated: elevatedConfig{Enabled: boolPtrP49(true), AllowFrom: "*"},
	}
	mergedTools := overlayTools(baseTools, overTools)
	if mergedTools.Profile != "strict" || !reflect.DeepEqual([]string(mergedTools.Allow), []string{"read", "grep"}) ||
		!reflect.DeepEqual([]string(mergedTools.Deny), []string{"rm"}) ||
		mergedTools.Exec.Security != "deny" || *mergedTools.Exec.Ask ||
		*mergedTools.Exec.ApplyPatch.WorkspaceOnly || *mergedTools.FS.WorkspaceOnly ||
		!*mergedTools.Elevated.Enabled || mergedTools.Elevated.AllowFrom != "*" {
		t.Fatalf("unexpected overlayTools result: %+v", mergedTools)
	}

	sb := overlaySandbox(
		sandboxConfig{Mode: "strict", Scope: "workspace", WorkspaceAccess: "ro"},
		sandboxConfig{Scope: "container"},
	)
	if sb.Mode != "strict" || sb.Scope != "container" || sb.WorkspaceAccess != "ro" {
		t.Fatalf("unexpected overlaySandbox result: %+v", sb)
	}

	md := overlayModel(
		modelConfig{Primary: "anthropic/sonnet", Fallbacks: stringList{"openai/gpt-4o"}},
		modelConfig{Fallbacks: stringList{"google/gemini-2.5"}},
	)
	if md.Primary != "anthropic/sonnet" || !reflect.DeepEqual([]string(md.Fallbacks), []string{"google/gemini-2.5"}) {
		t.Fatalf("unexpected overlayModel result: %+v", md)
	}
}

func TestMCPServerAndSkillNameResolutionP49(t *testing.T) {
	if (mcpServer{}).configured() {
		t.Fatalf("empty mcpServer should not be configured")
	}
	if !(mcpServer{URL: "https://mcp.example.test"}).configured() {
		t.Fatalf("mcpServer with URL should be configured")
	}

	cfg := clawConfig{
		MCP: mcpConfig{
			Servers: map[string]mcpServer{
				"team/git": {Command: "mcp-git"},
				"empty":    {},
				"   ":      {Command: "ignored"},
				"search":   {URL: "https://search.example.test"},
			},
		},
		skillSources: []skillSource{
			{Source: "workspace", Names: []string{"lint", "deploy"}},
		},
	}

	if got := cfg.mcpServerNames(); !reflect.DeepEqual(got, []string{"search", "team-git"}) {
		t.Fatalf("mcpServerNames() = %v, want [search team-git]", got)
	}
	if got := cfg.resolveAgentMCP(nil); !reflect.DeepEqual(got, []string{"search", "team-git"}) {
		t.Fatalf("resolveAgentMCP(nil) = %v", got)
	}
	if got := cfg.resolveAgentMCP([]string{" team/git ", "empty", "unknown", ""}); !reflect.DeepEqual(got, []string{"team-git"}) {
		t.Fatalf("resolveAgentMCP(override) = %v, want [team-git]", got)
	}

	explicit := effectiveAgent{Skills: []string{" review ", "", "audit"}}
	if got := cfg.skillNamesForAgent(explicit); !reflect.DeepEqual(got, []string{"audit", "review"}) {
		t.Fatalf("skillNamesForAgent(explicit) = %v", got)
	}
	inherited := effectiveAgent{}
	if got := cfg.skillNamesForAgent(inherited); !reflect.DeepEqual(got, []string{"deploy", "lint"}) {
		t.Fatalf("skillNamesForAgent(inherited) = %v", got)
	}

	refs := cfg.modelRefsForAgent(effectiveAgent{
		Model: modelConfig{
			Primary:   "Claude-3-7-Sonnet",
			Fallbacks: stringList{"OPENAI/gpt-4.1", "claude-3-7-sonnet", "  "},
		},
	})
	if !reflect.DeepEqual(refs, []string{"anthropic/claude-3-7-sonnet", "openai/gpt-4.1"}) {
		t.Fatalf("modelRefsForAgent = %v", refs)
	}
}

func TestCredentialAndAllowListHelpersP49(t *testing.T) {
	if !credentialLiteral("raw-token") || credentialLiteral("${ENV_TOKEN}") || credentialLiteral("  ") || credentialLiteral(42) {
		t.Fatalf("unexpected credentialLiteral behavior")
	}
	if !credentialPresent("${ENV_TOKEN}") || !credentialPresent(map[string]any{"source": "ENV"}) ||
		credentialPresent(map[string]any{"source": "unknown"}) || credentialPresent("") {
		t.Fatalf("unexpected credentialPresent behavior")
	}

	root := map[string]any{
		"gateway": map[string]any{
			"auth": map[string]any{"token": map[string]any{"source": "file"}},
		},
	}
	if !credentialPresentAt(root, "gateway", "auth", "token") || credentialPresentAt(root) || credentialPresentAt(root, "gateway", "missing") {
		t.Fatalf("unexpected credentialPresentAt behavior")
	}

	if providerForEnvKey("GEMINI_API_KEY") != "google" || providerForEnvKey("XAI_API_KEY") != "xai" || providerForEnvKey("OTHER_KEY") != "" {
		t.Fatalf("unexpected providerForEnvKey mapping")
	}

	if allowListCount([]any{"a", "b"}) != 2 || allowListCount([]string{"x"}) != 1 || allowListCount(" solo ") != 1 || allowListCount("  ") != 0 || allowListCount(123) != 0 {
		t.Fatalf("unexpected allowListCount behavior")
	}
	if !includesStar([]any{"a", " * "}) || !includesStar([]string{"*"}) || !includesStar(" * ") || includesStar([]string{"ops"}) {
		t.Fatalf("unexpected includesStar behavior")
	}

	cfgPath := filepath.Join("/opt", "openclaw", "openclaw.json")
	if got := resolveConfigPath(cfgPath, "/var/state", "skills/local"); got != filepath.Clean("/opt/openclaw/skills/local") {
		t.Fatalf("resolveConfigPath relative to config = %q", got)
	}
	if got := resolveConfigPath("", "/var/state", "skills/local"); got != filepath.Clean("/var/state/skills/local") {
		t.Fatalf("resolveConfigPath relative to state = %q", got)
	}
	if got := resolveConfigPath(cfgPath, "/var/state", "   "); got != "" {
		t.Fatalf("resolveConfigPath blank = %q, want empty", got)
	}
}
