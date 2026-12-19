// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package opencode

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func strPtrP49(s string) *string { return &s }

func TestAuthoringRenderAndPolicyHelpersP49(t *testing.T) {
	if normalizePolicyAction("  DENY ") != "deny" {
		t.Fatalf("normalizePolicyAction failed")
	}
	if !validManagedAction("ask") || !validManagedAction("deny") || validManagedAction("allow") {
		t.Fatalf("validManagedAction unexpected result")
	}

	raw, err := Render(Policy{
		EditAction: "  DENY ",
		BashAction: "",
		MCPServers: map[string]PolicyMCPServer{
			"docs": {Type: "remote", URL: "https://mcp.example.test"},
		},
	})
	if err != nil {
		t.Fatalf("Render valid policy error: %v", err)
	}
	var doc renderedPolicy
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal rendered policy: %v", err)
	}
	if doc.Permission["edit"] != "deny" || doc.Permission["bash"] != "ask" || doc.Share != "disabled" || !doc.Experimental.OpenTelemetry {
		t.Fatalf("unexpected rendered policy: %+v", doc)
	}
	if doc.MCP["docs"].URL != "https://mcp.example.test" {
		t.Fatalf("unexpected rendered MCP: %+v", doc.MCP)
	}

	if _, err := Render(Policy{EditAction: "allow"}); err == nil {
		t.Fatalf("expected Render to reject edit=allow")
	}
	if _, err := Render(Policy{BashAction: "allow"}); err == nil {
		t.Fatalf("expected Render to reject bash=allow")
	}
}

func TestValidateConfigJSONAndMCPIssuesP49(t *testing.T) {
	if !knownAction("ask") || !knownAction("allow") || !knownAction("deny") || knownAction("prompt") {
		t.Fatalf("unexpected knownAction behavior")
	}

	if issues := ValidateConfigJSON([]byte("   ")); len(issues) != 1 || issues[0] != "document is empty" {
		t.Fatalf("empty doc issues = %v", issues)
	}
	if issues := ValidateConfigJSON([]byte(`[]`)); len(issues) != 1 || !strings.Contains(issues[0], "JSON object") {
		t.Fatalf("non-object issues = %v", issues)
	}

	badDoc := `{
		"permission": {"bash": "yolo", "edit": "ask"},
		"share": "public",
		"mcp": {
			"local_bad": {"type": "local"},
			"remote_bad": {"type": "remote"},
			"unknown_bad": {"type": "stdio"}
		}
	}`
	issues := ValidateConfigJSON([]byte(badDoc))
	wantSubstrings := []string{
		"permission.bash must be ask, allow or deny",
		"share must be manual, auto or disabled",
		"mcp.local_bad is local and needs a command",
		"mcp.remote_bad is remote and needs a url",
		"mcp.unknown_bad type must be local or remote",
	}
	if len(issues) != len(wantSubstrings) {
		t.Fatalf("got %d issues (%v), want %d", len(issues), issues, len(wantSubstrings))
	}
	for i, want := range wantSubstrings {
		if issues[i] != want {
			t.Fatalf("issue[%d] = %q, want %q", i, issues[i], want)
		}
	}

	goodDoc := `{
		"permission": {"bash": "deny", "edit": "ask"},
		"share": "disabled",
		"mcp": {
			"l": {"type": "local", "command": ["mcp-local"]},
			"r": {"type": "remote", "url": "https://mcp.example.test"}
		},
		"future_key": true
	}`
	if issues := ValidateConfigJSON([]byte(goodDoc)); len(issues) != 0 {
		t.Fatalf("valid doc returned issues: %v", issues)
	}
}

func TestSettingsUnmarshalVariantsP49(t *testing.T) {
	var pScalar permissionConfig
	if err := json.Unmarshal([]byte(`" DENY "`), &pScalar); err != nil {
		t.Fatalf("permissionConfig scalar error: %v", err)
	}
	if !pScalar.Set || pScalar.ObjectMode || pScalar.Scalar != "deny" {
		t.Fatalf("unexpected scalar permissionConfig: %+v", pScalar)
	}

	var pObj permissionConfig
	if err := json.Unmarshal([]byte(`{"edit":"ASK","bash":{"git status":"ALLOW","rm -rf *":"DENY"}}`), &pObj); err != nil {
		t.Fatalf("permissionConfig object error: %v", err)
	}
	if !pObj.Set || !pObj.ObjectMode || pObj.Object["edit"].Scalar != "ask" ||
		pObj.Object["bash"].PatternActions["git status"] != "allow" ||
		pObj.Object["bash"].PatternActions["rm -rf *"] != "deny" {
		t.Fatalf("unexpected object permissionConfig: %+v", pObj)
	}

	var cmdArr commandValue
	if err := json.Unmarshal([]byte(`["node", "  ", "server.js"]`), &cmdArr); err != nil ||
		!cmdArr.Set || !reflect.DeepEqual(cmdArr.Parts, []string{"node", "server.js"}) {
		t.Fatalf("commandValue array = (%+v, %v)", cmdArr, err)
	}
	var cmdStr commandValue
	if err := json.Unmarshal([]byte(`" /usr/bin/mcp "`), &cmdStr); err != nil ||
		!cmdStr.Set || !reflect.DeepEqual(cmdStr.Parts, []string{"/usr/bin/mcp"}) {
		t.Fatalf("commandValue string = (%+v, %v)", cmdStr, err)
	}
	var cmdBlank commandValue
	if err := json.Unmarshal([]byte(`"   "`), &cmdBlank); err != nil || !cmdBlank.Set || len(cmdBlank.Parts) != 0 {
		t.Fatalf("commandValue blank = (%+v, %v)", cmdBlank, err)
	}

	var auTrue autoUpdateConfig
	if err := json.Unmarshal([]byte(`true`), &auTrue); err != nil || !auTrue.Set || auTrue.Bool == nil || !*auTrue.Bool || auTrue.Value != "true" {
		t.Fatalf("autoUpdateConfig true = (%+v, %v)", auTrue, err)
	}
	var auStr autoUpdateConfig
	if err := json.Unmarshal([]byte(`" notify "`), &auStr); err != nil || !auStr.Set || auStr.Bool != nil || auStr.Value != "notify" {
		t.Fatalf("autoUpdateConfig string = (%+v, %v)", auStr, err)
	}
}

func TestFoldDeprecatedModeAndHelpersP49(t *testing.T) {
	c := config{
		Mode: map[string]agentConfig{
			"review": {Model: strPtrP49("anthropic/claude-sonnet")},
		},
	}
	c.foldDeprecatedMode()
	if c.Agent == nil || c.Agent["review"].Model == nil || *c.Agent["review"].Model != "anthropic/claude-sonnet" {
		t.Fatalf("foldDeprecatedMode did not fold mode into Agent: %+v", c.Agent)
	}

	if !isUnresolvedToken(" {env:API_KEY} ") || !isUnresolvedToken("{file:/etc/key}") || isUnresolvedToken("literal") {
		t.Fatalf("unexpected isUnresolvedToken behavior")
	}
	if !isBuiltinAgent("plan") || !isBuiltinAgent("compaction") || isBuiltinAgent("custom-agent") {
		t.Fatalf("unexpected isBuiltinAgent behavior")
	}
	keys := sortedAgentKeys(map[string]agentConfig{"zeta": {}, "alpha": {}, "mid": {}})
	if !reflect.DeepEqual(keys, []string{"alpha", "mid", "zeta"}) {
		t.Fatalf("sortedAgentKeys = %v", keys)
	}
}
