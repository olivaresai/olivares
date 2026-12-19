// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package managedsettings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestLoadDropinAndMergeEffectiveCoverage(t *testing.T) {
	at := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)

	// Empty or missing directory returns nil without error.
	if frags, findings, err := loadDropin("", "host-a", at); err != nil || len(frags) != 0 || len(findings) != 0 {
		t.Fatalf("loadDropin empty = (%v, %v, %v), want nil", frags, findings, err)
	}
	if frags, findings, err := loadDropin(filepath.Join(t.TempDir(), "absent"), "host-a", at); err != nil || len(frags) != 0 || len(findings) != 0 {
		t.Fatalf("loadDropin absent = (%v, %v, %v), want nil", frags, findings, err)
	}

	dir := t.TempDir()
	files := map[string]string{
		".hidden.json":  `{"ignored":true}`,
		"readme.txt":    `{"ignored":true}`,
		"10-base.json":  `{"model":"a","nested":{"x":1,"y":2},"list":["p","q"]}`,
		"20-over.json":  `{"model":"b","nested":{"y":3,"z":4},"list":["q","r"]}`,
		"30-empty.json": "",
		"40-bad.json":   `["not-an-object"]`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir.json"), 0o700); err != nil {
		t.Fatalf("mkdir subdir.json: %v", err)
	}

	frags, findings, err := loadDropin(dir, "host-a", at)
	if err != nil {
		t.Fatalf("loadDropin error: %v", err)
	}
	if len(frags) != 3 {
		t.Fatalf("len(frags) = %d, want 3 (10-base, 20-over, 30-empty)", len(frags))
	}
	if frags[0].name != "10-base.json" || frags[1].name != "20-over.json" || frags[2].name != "30-empty.json" {
		t.Errorf("fragment order = [%s, %s, %s]", frags[0].name, frags[1].name, frags[2].name)
	}
	if len(findings) != 1 {
		t.Fatalf("len(findings) = %d, want 1 for 40-bad.json", len(findings))
	}

	mergedBytes, err := mergeEffective(map[string]any{"baseOnly": true, "model": "base"}, frags)
	if err != nil {
		t.Fatalf("mergeEffective error: %v", err)
	}
	var merged map[string]any
	if err := json.Unmarshal(mergedBytes, &merged); err != nil {
		t.Fatalf("unmarshal merged: %v", err)
	}
	if merged["model"] != "b" || merged["baseOnly"] != true {
		t.Errorf("merged top-level = %+v", merged)
	}
	nested, _ := merged["nested"].(map[string]any)
	if nested["x"] != float64(1) || nested["y"] != float64(3) || nested["z"] != float64(4) {
		t.Errorf("merged nested = %+v", nested)
	}
	list, _ := merged["list"].([]any)
	wantList := []any{"p", "q", "r"}
	if !slices.Equal(list, wantList) {
		t.Errorf("merged list = %v, want %v", list, wantList)
	}
}

func TestJSONObjectAndConcatDedupCoverage(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		wantOK bool
	}{
		{name: "empty body", in: "   ", wantOK: true},
		{name: "valid object", in: `{"a":1}`, wantOK: true},
		{name: "array rejected", in: `[1,2]`, wantOK: false},
		{name: "scalar rejected", in: `"str"`, wantOK: false},
		{name: "malformed json rejected", in: `{bad`, wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := jsonObject([]byte(tc.in))
			if ok != tc.wantOK {
				t.Errorf("jsonObject(%q) ok = %v, want %v", tc.in, ok, tc.wantOK)
			}
		})
	}

	a := []any{map[string]any{"b": 2, "a": 1}, "x"}
	b := []any{map[string]any{"a": 1, "b": 2}, "y"}
	got := concatDedupJSON(a, b)
	if len(got) != 3 {
		t.Errorf("concatDedupJSON len = %d, want 3 (%+v)", len(got), got)
	}
}

func TestMCPRulesWireAndValidationCoverage(t *testing.T) {
	if got := string(mcpRulesToRaw(nil)); got != "[]" {
		t.Errorf("mcpRulesToRaw(nil) = %s, want []", got)
	}
	if got := string(mcpRuleToRaw(MCPServerRule{Name: " github "})); got != `{"serverName":"github"}` {
		t.Errorf("mcpRuleToRaw(name) = %s", got)
	}
	if got := string(mcpRuleToRaw(MCPServerRule{URL: " https://*.example.com "})); got != `{"serverUrl":"https://*.example.com"}` {
		t.Errorf("mcpRuleToRaw(url) = %s", got)
	}

	// liveMCPRules cases
	liveTests := []struct {
		name        string
		raw         string
		wantPresent bool
		wantCount   int
	}{
		{name: "absent", raw: "", wantPresent: false, wantCount: 0},
		{name: "non-array fail-closed", raw: `true`, wantPresent: false, wantCount: 0},
		{name: "empty array lockdown", raw: `[]`, wantPresent: true, wantCount: 0},
		{name: "mixed valid and serverCommand", raw: `[{"serverName":"gh"},{"serverUrl":"https://mcp.example"},{"serverCommand":"npx foo"}]`, wantPresent: true, wantCount: 2},
	}
	for _, tc := range liveTests {
		t.Run(tc.name, func(t *testing.T) {
			rules, present := liveMCPRules(json.RawMessage(tc.raw))
			if present != tc.wantPresent || len(rules) != tc.wantCount {
				t.Errorf("liveMCPRules(%s) = (%d rules, %v), want (%d, %v)", tc.raw, len(rules), present, tc.wantCount, tc.wantPresent)
			}
		})
	}

	// Set comparison & missing rules
	a := []MCPServerRule{{Name: "gh"}, {URL: "https://a.example"}}
	b := []MCPServerRule{{URL: "https://a.example"}, {Name: "gh"}, {Name: "gh"}}
	if !sameMCPRuleSet(a, b) {
		t.Error("sameMCPRuleSet should be order-independent and duplicate-insensitive")
	}
	missing := missingMCPRules(a, []MCPServerRule{{Name: "gh"}})
	if len(missing) != 1 || describeMCPRule(missing[0]) != "serverUrl:https://a.example" {
		t.Errorf("missingMCPRules = %+v", missing)
	}
	if got := describeMCPRule(MCPServerRule{Name: "gh"}); got != "serverName:gh" {
		t.Errorf("describeMCPRule(name) = %q", got)
	}

	// Validation cases
	valTests := []struct {
		name       string
		rule       wireMCPRule
		wantIssues int
	}{
		{name: "valid serverName", rule: wireMCPRule{ServerName: "github"}, wantIssues: 0},
		{name: "valid serverUrl wildcard", rule: wireMCPRule{ServerURL: "https://*.example.com"}, wantIssues: 0},
		{name: "empty predicate rejected", rule: wireMCPRule{}, wantIssues: 1},
		{name: "both name and url rejected", rule: wireMCPRule{ServerName: "gh", ServerURL: "https://a"}, wantIssues: 1},
		{name: "wildcard in serverName rejected", rule: wireMCPRule{ServerName: "git*"}, wantIssues: 1},
	}
	for _, tc := range valTests {
		t.Run(tc.name, func(t *testing.T) {
			issues := validateMCPRule(tc.rule, "allowedMcpServers[0]")
			if len(issues) != tc.wantIssues {
				t.Errorf("validateMCPRule(%+v) issues = %v, want %d", tc.rule, issues, tc.wantIssues)
			}
		})
	}

	if issues := validateMCPAllowRaw(json.RawMessage(`"bad"`), "allowedMcpServers"); len(issues) != 1 {
		t.Errorf("validateMCPAllowRaw non-array = %v, want 1 issue", issues)
	}
	if issues := validateMCPDenyList([]json.RawMessage{json.RawMessage(`123`), json.RawMessage(`{"serverName":"bad*"}`)}, "deniedMcpServers"); len(issues) != 2 {
		t.Errorf("validateMCPDenyList = %v, want 2 issues", issues)
	}
}
