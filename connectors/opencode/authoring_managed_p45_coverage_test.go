// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package opencode

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRenderPolicyDefaultsAndValidationP45(t *testing.T) {
	t.Parallel()

	// Empty actions default to ask, share is disabled, and openTelemetry is enabled.
	enabled := true
	raw, err := Render(Policy{
		MCPServers: map[string]PolicyMCPServer{
			"docs": {Type: "remote", URL: "https://mcp.example.test", Enabled: &enabled},
		},
	})
	if err != nil {
		t.Fatalf("Render default policy: %v", err)
	}
	var doc renderedPolicy
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal rendered policy: %v", err)
	}
	if doc.Permission["edit"] != "ask" || doc.Permission["bash"] != "ask" {
		t.Fatalf("default permissions = %+v, want ask/ask", doc.Permission)
	}
	if doc.Share != "disabled" || !doc.Experimental.OpenTelemetry {
		t.Fatalf("share=%q otel=%v", doc.Share, doc.Experimental.OpenTelemetry)
	}
	if issues := ValidateConfigJSON(raw); len(issues) != 0 {
		t.Fatalf("rendered policy failed validation: %v", issues)
	}

	// Explicit deny actions succeed (case-insensitive normalization).
	rawDeny, err := Render(Policy{EditAction: " DENY ", BashAction: "deny"})
	if err != nil {
		t.Fatalf("Render deny policy: %v", err)
	}
	if !strings.Contains(string(rawDeny), `"edit": "deny"`) || !strings.Contains(string(rawDeny), `"bash": "deny"`) {
		t.Fatalf("unexpected deny output: %s", rawDeny)
	}

	// "allow" and unknown actions are rejected for managed hardening.
	if _, err := Render(Policy{EditAction: "allow"}); err == nil {
		t.Fatalf("expected error for EditAction=allow")
	}
	if _, err := Render(Policy{BashAction: "always"}); err == nil {
		t.Fatalf("expected error for BashAction=always")
	}
}

func TestValidateConfigJSONIssuesAndValidCasesP45(t *testing.T) {
	t.Parallel()

	if issues := ValidateConfigJSON([]byte("   ")); len(issues) != 1 || issues[0] != "document is empty" {
		t.Fatalf("empty doc issues = %v", issues)
	}
	if issues := ValidateConfigJSON([]byte(`[]`)); len(issues) != 1 || issues[0] != "opencode.json must be a JSON object" {
		t.Fatalf("array doc issues = %v", issues)
	}

	// Unknown top-level keys are allowed when known keys are valid.
	valid := []byte(`{
		"custom_future_key": 123,
		"permission": {"bash": "deny", "edit": "ask", "read": "allow"},
		"share": "manual",
		"mcp": {
			"local_srv": {"type": "local", "command": ["npx", "srv"]},
			"remote_srv": {"type": "remote", "url": "https://mcp.example.test"}
		}
	}`)
	if issues := ValidateConfigJSON(valid); len(issues) != 0 {
		t.Fatalf("valid config had issues: %v", issues)
	}

	// Bad permission action, bad share value, and malformed MCP entries are all reported deterministically.
	bad := []byte(`{
		"permission": {"bash": "permit", "edit": "deny"},
		"share": "public",
		"mcp": {
			"a_local": {"type": "local"},
			"b_remote": {"type": "remote"},
			"c_unknown": {"type": "stdio"}
		}
	}`)
	issues := ValidateConfigJSON(bad)
	wantSubstrings := []string{
		"permission.bash must be ask, allow or deny",
		"share must be manual, auto or disabled",
		"mcp.a_local is local and needs a command",
		"mcp.b_remote is remote and needs a url",
		"mcp.c_unknown type must be local or remote",
	}
	if len(issues) != len(wantSubstrings) {
		t.Fatalf("got %d issues (%v), want %d", len(issues), issues, len(wantSubstrings))
	}
	for i, want := range wantSubstrings {
		if issues[i] != want {
			t.Fatalf("issue[%d] = %q, want %q", i, issues[i], want)
		}
	}

	// Wrong container shapes for permission and mcp.
	badShapes := []byte(`{"permission": "deny", "mcp": []}`)
	shapeIssues := ValidateConfigJSON(badShapes)
	if len(shapeIssues) != 2 {
		t.Fatalf("wrong shape issues = %v, want 2", shapeIssues)
	}
}

func TestVerifyDriftJSONMatchesAndDetectsDriftP45(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	authored, err := Render(Policy{EditAction: "deny", BashAction: "ask"})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	// Identical document produces zero drift findings.
	findings, err := VerifyDriftJSON("host-1", authored, authored, at)
	if err != nil {
		t.Fatalf("VerifyDriftJSON identical: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("identical config produced findings: %+v", findings)
	}

	// Changing a governed permission key and widening permission produces drift findings.
	drifted := []byte(`{
		"permission": {"edit": "allow", "bash": "ask", "webfetch": "allow"},
		"share": "disabled",
		"experimental": {"openTelemetry": true}
	}`)
	findings, err = VerifyDriftJSON("host-1", authored, drifted, at)
	if err != nil {
		t.Fatalf("VerifyDriftJSON drifted: %v", err)
	}
	if len(findings) == 0 {
		t.Fatalf("expected drift findings for widened/changed permission")
	}

	// Malformed observed JSON is reported as a drift finding rather than crashing verification.
	badFindings, err := VerifyDriftJSON("host-1", authored, []byte("{bad"), at)
	if err != nil || len(badFindings) == 0 {
		t.Fatalf("VerifyDriftJSON(malformed) = (%d findings, %v), want drift finding", len(badFindings), err)
	}
}
