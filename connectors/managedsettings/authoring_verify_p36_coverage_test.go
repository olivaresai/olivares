// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package managedsettings

import (
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func p36ContainsIssue(issues []string, substr string) bool {
	for _, iss := range issues {
		if strings.Contains(iss, substr) {
			return true
		}
	}
	return false
}

func TestValidateJSONP36(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantIssues  []string
		wantNoIssue bool
	}{
		{
			name:       "empty document",
			input:      "   \n\t ",
			wantIssues: []string{"document is empty"},
		},
		{
			name:       "not a json object",
			input:      `["not", "an", "object"]`,
			wantIssues: []string{"must be a JSON object"},
		},
		{
			name:       "invalid json syntax",
			input:      `{"permissions":`,
			wantIssues: []string{"must be a JSON object"},
		},
		{
			name:       "wrong type for known key",
			input:      `{"disableRemoteControl": "yes"}`,
			wantIssues: []string{"known key has the wrong type"},
		},
		{
			name:        "valid forward compatible unknown key",
			input:       `{"futureUnknownKey": {"nested": true}, "permissions": {"defaultMode": "plan", "disableBypassPermissionsMode": "disable", "disableAutoMode": "disable"}}`,
			wantNoIssue: true,
		},
		{
			name:  "invalid permission fields",
			input: `{"permissions": {"defaultMode": "turbo", "disableBypassPermissionsMode": "true", "disableAutoMode": "off"}}`,
			wantIssues: []string{
				`permissions.defaultMode "turbo"`,
				"disableBypassPermissionsMode must be the string",
				"disableAutoMode must be the string",
			},
		},
		{
			name:  "s327 sandbox credentials validation",
			input: `{"sandbox": {"credentials": {"files": [{"path": "", "mode": "mask"}], "envVars": [{"name": "", "mode": "allow"}]}}}`,
			wantIssues: []string{
				"sandbox.credentials.files[0].path is empty",
				`sandbox.credentials.files[0].mode = "mask" is not deny`,
				"sandbox.credentials.envVars[0].name is empty",
				`sandbox.credentials.envVars[0].mode = "allow" is not deny|mask`,
			},
		},
		{
			name:        "s327 valid sandbox credentials",
			input:       `{"sandbox": {"credentials": {"files": [{"path": "~/.aws/credentials", "mode": "deny"}], "envVars": [{"name": "AWS_SECRET_ACCESS_KEY", "mode": "mask"}, {"name": "GH_TOKEN", "mode": "deny"}]}}}`,
			wantNoIssue: true,
		},
		{
			name:  "2026 skillOverrides and hollow policyHelper",
			input: `{"skillOverrides": {"": "off", "my-skill": "bogus"}, "policyHelper": {"path": "   "}}`,
			wantIssues: []string{
				"skillOverrides has an empty skill-name key",
				`skillOverrides["my-skill"] = "bogus"`,
				"policyHelper must carry a non-empty",
			},
		},
		{
			name:  "s268 availableModels empty entry and hollow enforce",
			input: `{"availableModels": [""], "enforceAvailableModels": true}`,
			wantIssues: []string{
				"availableModels[0] is empty",
			},
		},
		{
			name:       "s268 enforceAvailableModels without allowlist",
			input:      `{"enforceAvailableModels": true}`,
			wantIssues: []string{"enforceAvailableModels is true but availableModels is empty"},
		},
		{
			name:  "2117x invalid login, orgs, parent behavior, fallback, versions, suggestions, allow globs",
			input: `{"forceLoginMethod": "sso", "forceLoginOrgUUID": [], "parentSettingsBehavior": "override", "fallbackModel": ["m1", "", "m3", "m4"], "requiredMinimumVersion": "2.1.200", "requiredMaximumVersion": "2.1.100", "pluginSuggestionMarketplaces": [""], "permissions": {"allow": ["Bash*", "mcp__*", "mcp__bad*__tool", "mcp__good__get_*"]}}`,
			wantIssues: []string{
				`forceLoginMethod "sso"`,
				"forceLoginOrgUUID is an EMPTY array",
				`parentSettingsBehavior "override"`,
				"fallbackModel has 4 entries",
				"fallbackModel[1] is empty",
				"requiredMinimumVersion",
				"pluginSuggestionMarketplaces[0] is empty",
				`permissions.allow rule "Bash*"`,
				`permissions.allow rule "mcp__*"`,
				`permissions.allow rule "mcp__bad*__tool"`,
			},
		},
		{
			name:  "2117x bad version formats and wrong types for org/fallback",
			input: `{"forceLoginOrgUUID": 123, "fallbackModel": 456, "requiredMinimumVersion": "v2.1", "requiredMaximumVersion": "latest"}`,
			wantIssues: []string{
				"forceLoginOrgUUID must be a UUID string or an array",
				"fallbackModel must be a model string or an array",
				`requiredMinimumVersion "v2.1" is not a version string`,
				`requiredMaximumVersion "latest" is not a version string`,
			},
		},
		{
			name:        "2117x valid gateway login and versions",
			input:       `{"forceLoginMethod": "gateway", "forceLoginOrgUUID": "org-123", "parentSettingsBehavior": "merge", "fallbackModel": ["m1", "m2"], "requiredMinimumVersion": "2.1.100", "requiredMaximumVersion": "2.2.0", "permissions": {"allow": ["Read(/tmp)", "mcp__github__get_*(repo:*)"]}}`,
			wantNoIssue: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			issues := ValidateJSON([]byte(tc.input))
			if tc.wantNoIssue {
				if len(issues) != 0 {
					t.Fatalf("expected no issues, got %v", issues)
				}
				return
			}
			for _, want := range tc.wantIssues {
				if !p36ContainsIssue(issues, want) {
					t.Errorf("issues %v missing expected substring %q", issues, want)
				}
			}
		})
	}
}

func TestCompareVersionsAndHelpersP36(t *testing.T) {
	cmpTests := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0.0", 0},
		{"2.1.10", "2.1.2", 1},
		{"2.1.2", "2.1.10", -1},
		{"3", "2.9.9", 1},
		{"1.2.3", "1.2.3", 0},
	}
	for _, tc := range cmpTests {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}

	modeTests := []struct {
		mode string
		want bool
	}{
		{ModeDefault, true},
		{ModePlan, true},
		{ModeAcceptEdits, true},
		{ModeAuto, true},
		{ModeDontAsk, true},
		{ModeBypassPermissions, true},
		{"", false},
		{"custom", false},
	}
	for _, tc := range modeTests {
		if got := knownMode(tc.mode); got != tc.want {
			t.Errorf("knownMode(%q) = %v, want %v", tc.mode, got, tc.want)
		}
	}

	ruleTests := []struct {
		rule string
		want model.AccessMode
	}{
		{"Read(/etc/hosts)", model.ModeRead},
		{"Glob(**/*.go)", model.ModeRead},
		{"WebFetch(https://example.com)", model.ModeRead},
		{"Write(/tmp/out)", model.ModeWrite},
		{"MultiEdit(/tmp/out)", model.ModeWrite},
		{"Bash(ls)", model.ModeUnknown},
		{"", model.ModeUnknown},
	}
	for _, tc := range ruleTests {
		if got := inferRuleMode(tc.rule); got != tc.want {
			t.Errorf("inferRuleMode(%q) = %v, want %v", tc.rule, got, tc.want)
		}
	}
}

func TestPermittedEdgesAndLiveAllowRulesP36(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	edges := permittedEdges("host-1", []string{"  Read(/a)  ", "", "   ", "Write(/b)", "Bash(git status)"}, now)
	if len(edges) != 3 {
		t.Fatalf("permittedEdges len = %d, want 3", len(edges))
	}
	if edges[0].OriginKind != originManagedPolicy || edges[0].OriginRef != "host-1" ||
		edges[0].ResourceKind != resPermission || edges[0].ResourceRef != "Read(/a)" ||
		edges[0].Mode != model.ModeRead || edges[0].Source != model.SignalPolicy {
		t.Errorf("unexpected edge[0]: %+v", edges[0])
	}
	if edges[1].Mode != model.ModeWrite || edges[2].Mode != model.ModeUnknown {
		t.Errorf("unexpected modes: %v, %v", edges[1].Mode, edges[2].Mode)
	}

	var emptyMS managedSettings
	if got := emptyMS.liveAllowRules(); got != nil {
		t.Errorf("empty liveAllowRules = %v, want nil", got)
	}
	ms := managedSettings{Permissions: &msPermissions{Allow: []string{"Read(/x)"}}}
	if got := ms.liveAllowRules(); len(got) != 1 || got[0] != "Read(/x)" {
		t.Errorf("liveAllowRules = %v, want [Read(/x)]", got)
	}
	if !containsRule([]string{"a", "b"}, "b") || containsRule([]string{"a", "b"}, "c") {
		t.Errorf("containsRule returned unexpected result")
	}
}

func TestHasAnyKeysCanonicalAndDeliveryPreviewP36(t *testing.T) {
	if HasAnyKeys([]byte(`not json`)) {
		t.Error("HasAnyKeys should be false for invalid JSON")
	}
	if HasAnyKeys([]byte(`{}`)) {
		t.Error("HasAnyKeys should be false for empty object")
	}
	if HasAnyKeys([]byte(`{"unknownOnly": true}`)) {
		t.Error("HasAnyKeys should be false for unknown-only object")
	}
	for _, doc := range []string{
		`{"disableRemoteControl": true}`,
		`{"disableSideloadFlags": true}`,
		`{"pluginTrustMessage": "Verified org plugins only"}`,
		`{"disableSkillShellExecution": true}`,
		`{"availableModels": ["sonnet"]}`,
		`{"policyHelper": {"path": "/usr/local/bin/policy"}}`,
		`{"allowedMcpServers": []}`,
		`{"strictKnownMarketplaces": []}`,
	} {
		if !HasAnyKeys([]byte(doc)) {
			t.Errorf("HasAnyKeys(%s) = false, want true", doc)
		}
	}

	if _, err := CanonicalJSON([]byte(`{bad`)); err == nil {
		t.Error("CanonicalJSON expected error on invalid JSON")
	}
	canon, err := CanonicalJSON([]byte(`{"forceLoginMethod": "console", "disableRemoteControl": true}`))
	if err != nil {
		t.Fatalf("CanonicalJSON error: %v", err)
	}
	if !strings.Contains(string(canon), `"forceLoginMethod"`) || !strings.Contains(string(canon), `"disableRemoteControl"`) {
		t.Errorf("unexpected canonical JSON: %s", string(canon))
	}

	linesTrue := DeliveryPreview(true)
	linesFalse := DeliveryPreview(false)
	if len(linesTrue) < 6 || len(linesFalse) < 6 {
		t.Fatalf("DeliveryPreview returned too few lines: %d / %d", len(linesTrue), len(linesFalse))
	}
	if linesTrue[0].Scope != "managed-tier" {
		t.Errorf("first line scope = %q, want managed-tier", linesTrue[0].Scope)
	}
}

func TestVerifyDriftJSONP36(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	if _, err := VerifyDriftJSON("scope-a", []byte(`{bad`), []byte(`{}`), now); err == nil {
		t.Fatal("expected error for malformed authored JSON")
	}

	// Absent observed document -> single high-severity absence finding.
	absent, err := VerifyDriftJSON("scope-a", []byte(`{"disableRemoteControl": true}`), []byte("  "), now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(absent) != 1 || absent[0].Severity != model.SeverityHigh || !strings.Contains(absent[0].Title, "is absent") {
		t.Fatalf("unexpected absent findings: %+v", absent)
	}

	// Invalid observed JSON -> single high-severity absence finding.
	badObs, err := VerifyDriftJSON("scope-a", []byte(`{"disableRemoteControl": true}`), []byte(`{not-json`), now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(badObs) != 1 || badObs[0].Severity != model.SeverityHigh || !strings.Contains(badObs[0].Title, "invalid JSON") {
		t.Fatalf("unexpected bad-observed findings: %+v", badObs)
	}

	// Authored with many asserted controls vs empty live document -> multiple drift findings.
	authored := `{
		"permissions": {
			"defaultMode": "plan",
			"disableBypassPermissionsMode": "disable",
			"disableAutoMode": "disable",
			"deny": ["Bash(rm -rf *)"]
		},
		"forceLoginMethod": "console",
		"forceLoginOrgUUID": "org-uuid-1",
		"allowManagedMcpServersOnly": true,
		"allowedMcpServers": [],
		"deniedMcpServers": [{"serverName": "blocked-mcp"}],
		"allowManagedPermissionRulesOnly": true,
		"strictKnownMarketplaces": [],
		"forceRemoteSettingsRefresh": true,
		"allowManagedHooksOnly": true,
		"disableRemoteControl": true,
		"disableBundledSkills": true,
		"channelsEnabled": true,
		"minimumVersion": "2.1.0",
		"requiredMinimumVersion": "2.1.100",
		"requiredMaximumVersion": "2.2.0",
		"fallbackModel": ["claude-sonnet"],
		"parentSettingsBehavior": "merge",
		"availableModels": ["claude-sonnet"],
		"enforceAvailableModels": true,
		"disableClaudeAiConnectors": true,
		"disableSkillShellExecution": true,
		"skillOverrides": {"deploy": "off"},
		"policyHelper": {"path": "/usr/local/bin/helper"},
		"env": {
			"CLAUDE_CODE_ENABLE_TELEMETRY": "1",
			"OTEL_EXPORTER_OTLP_ENDPOINT": "https://otel.internal.example",
			"ANTHROPIC_BASE_URL": "https://gw.internal.example"
		}
	}`
	liveDivergent := `{
		"env": {
			"CLAUDE_CODE_ENABLE_TELEMETRY": "1",
			"OTEL_EXPORTER_OTLP_ENDPOINT": "https://other.example",
			"ANTHROPIC_BASE_URL": "https://unauthorized.example"
		}
	}`
	findings, err := VerifyDriftJSON("scope-a", []byte(authored), []byte(liveDivergent), now)
	if err != nil {
		t.Fatalf("VerifyDriftJSON error: %v", err)
	}
	if len(findings) < 15 {
		t.Fatalf("expected >= 15 drift findings, got %d", len(findings))
	}
	var sawHigh, sawMedium, sawLow bool
	for _, f := range findings {
		if f.Kind != findingKindDrift || f.SubjectKind != originManagedPolicy || f.SubjectRef != "scope-a" {
			t.Errorf("unexpected finding metadata: %+v", f)
		}
		if f.DetailHash == "" || !f.OccurredAt.Equal(now) {
			t.Errorf("missing hash or timestamp on finding: %+v", f)
		}
		switch f.Severity {
		case model.SeverityHigh:
			sawHigh = true
		case model.SeverityMedium:
			sawMedium = true
		case model.SeverityLow:
			sawLow = true
		}
	}
	if !sawHigh || !sawMedium || !sawLow {
		t.Errorf("expected High, Medium, and Low severities; got high=%v med=%v low=%v", sawHigh, sawMedium, sawLow)
	}

	// Identical authored and live (with disableSideloadFlags set so lockdown doesn't trigger sideload warning).
	cleanDoc := `{"forceLoginMethod": "console", "disableRemoteControl": true, "disableSideloadFlags": true}`
	cleanFindings, err := VerifyDriftJSON("scope-a", []byte(cleanDoc), []byte(cleanDoc), now)
	if err != nil {
		t.Fatalf("clean VerifyDriftJSON error: %v", err)
	}
	if len(cleanFindings) != 0 {
		t.Errorf("expected 0 findings for matching doc, got %+v", cleanFindings)
	}
}
