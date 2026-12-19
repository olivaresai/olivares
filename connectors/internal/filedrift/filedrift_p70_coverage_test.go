// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package filedrift

import (
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestJSONCleanMatchAndExtraHostKeysAllowedP70(t *testing.T) {
	sp := Spec{Origin: "opencode", Tool: "OpenCode"}
	authored := []byte(`{"model":"claude-sonnet","permissions":{"bash":"deny"}}`)
	observed := []byte(`{
		// Host comments and trailing commas are valid JSONC
		"model": "claude-sonnet",
		"permissions": {
			"bash": "deny",
			"user_extra": "allow",
		},
		"theme": "dark",
	}`)
	at := time.Date(2026, time.October, 1, 10, 0, 0, 0, time.UTC)

	findings, err := JSON(sp, "host-1", authored, observed, at)
	if err != nil {
		t.Fatalf("JSON() error = %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("expected 0 findings, got %d: %+v", len(findings), findings)
	}
}

func TestJSONMissingNestedKeyAndScalarVsObjectMismatchP70(t *testing.T) {
	sp := Spec{Origin: "gemini", Tool: "Gemini CLI"}
	authored := []byte(`{"policy":{"mode":"strict","nested":{"a":true}},"flag":false}`)
	observed := []byte(`{"policy":{"mode":{"nested":1}},"flag":false}`)
	at := time.Date(2026, time.October, 2, 11, 0, 0, 0, time.UTC)

	findings, err := JSON(sp, "host-2", authored, observed, at)
	if err != nil {
		t.Fatalf("JSON() error = %v", err)
	}
	if len(findings) != 2 {
		t.Fatalf("got %d findings, want 2: %+v", len(findings), findings)
	}

	var sawDiff, sawMissing bool
	for _, f := range findings {
		if f.Kind != findingKindDrift || f.Severity != model.SeverityHigh {
			t.Errorf("unexpected kind/severity: %s/%s", f.Kind, f.Severity)
		}
		if f.SubjectKind != "gemini" || f.SubjectRef != "host-2" {
			t.Errorf("unexpected subject: %s/%s", f.SubjectKind, f.SubjectRef)
		}
		if !f.OccurredAt.Equal(at) || f.DetailHash == "" {
			t.Errorf("expected OccurredAt=%v and non-empty DetailHash, got %v / %q", at, f.OccurredAt, f.DetailHash)
		}
		if strings.Contains(f.Title, "policy.mode differs from the published policy") {
			sawDiff = true
		}
		if strings.Contains(f.Title, "policy.nested.a is NOT set on the host") {
			sawMissing = true
		}
	}
	if !sawDiff || !sawMissing {
		t.Errorf("expected diff and missing findings, got sawDiff=%v sawMissing=%v", sawDiff, sawMissing)
	}
}

func TestTOMLSetArrayOrderInsensitiveAndOrderedArrayStrictP70(t *testing.T) {
	sp := Spec{
		Origin:    "grok",
		Tool:      "Grok Build",
		SetArrays: []string{"allowlist"},
	}
	authored := []byte("allowlist = [\"b\", \"a\", \"c\"]\nargv = [\"--safe\", \"--quiet\"]\n")
	observedReorderedSet := []byte("allowlist = [\"c\", \"b\", \"a\"]\nargv = [\"--safe\", \"--quiet\"]\n")
	at := time.Date(2026, time.October, 3, 12, 0, 0, 0, time.UTC)

	findings, err := TOML(sp, "host-3", authored, observedReorderedSet, at)
	if err != nil {
		t.Fatalf("TOML(reordered set) error = %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("expected 0 findings for reordered SetArrays, got %d", len(findings))
	}

	observedReorderedArgv := []byte("allowlist = [\"c\", \"b\", \"a\"]\nargv = [\"--quiet\", \"--safe\"]\n")
	findings, err = TOML(sp, "host-3", authored, observedReorderedArgv, at)
	if err != nil {
		t.Fatalf("TOML(reordered argv) error = %v", err)
	}
	if len(findings) != 1 || !strings.Contains(findings[0].Title, "argv differs from the published policy") {
		t.Fatalf("expected 1 argv drift finding, got %+v", findings)
	}
}

func TestJSONEmptyObservedWhitespaceAndInvalidTOMLP70(t *testing.T) {
	sp := Spec{Origin: "tool", Tool: "ManagedTool"}
	at := time.Date(2026, time.October, 4, 13, 0, 0, 0, time.UTC)

	jsonFindings, err := JSON(sp, "host-4", []byte(`{"a":1}`), []byte(" \n\t  "), at)
	if err != nil {
		t.Fatalf("JSON() error = %v", err)
	}
	if len(jsonFindings) != 1 || !strings.Contains(jsonFindings[0].Title, "absent on the host") {
		t.Errorf("JSON whitespace observed = %+v, want absent finding", jsonFindings)
	}

	tomlAbsent, err := TOML(sp, "host-4", []byte("a = 1\n"), []byte("   \n"), at)
	if err != nil {
		t.Fatalf("TOML(absent) error = %v", err)
	}
	if len(tomlAbsent) != 1 || !strings.Contains(tomlAbsent[0].Title, "absent on the host") {
		t.Errorf("TOML whitespace observed = %+v, want absent finding", tomlAbsent)
	}

	tomlInvalid, err := TOML(sp, "host-4", []byte("a = 1\n"), []byte("a = [unterminated"), at)
	if err != nil {
		t.Fatalf("TOML(invalid) error = %v", err)
	}
	if len(tomlInvalid) != 1 || !strings.Contains(tomlInvalid[0].Title, "present but invalid") {
		t.Errorf("TOML invalid observed = %+v, want invalid finding", tomlInvalid)
	}
}

func TestJSONNestedDottedKeysAndWildcardPatternTableP70(t *testing.T) {
	sp := Spec{
		Origin:        "opencode",
		Tool:          "OpenCode",
		ExactTables:   []string{"permission.*"},
		PatternTables: []string{"permission.*"},
	}
	authored := []byte(`{"mcp":{"svc.v1":{"enabled":true}},"permission":{"bash":{"curl https://secret.example":"deny"}}}`)
	observed := []byte(`{"mcp":{"svc.v1":{"enabled":true}},"permission":{"bash":{"curl https://secret.example":"deny","rm -rf /tmp/token=abc":"allow"}}}`)
	at := time.Date(2026, time.October, 5, 14, 0, 0, 0, time.UTC)

	findings, err := JSON(sp, "host-5", authored, observed, at)
	if err != nil {
		t.Fatalf("JSON() error = %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("got %d findings, want 1: %+v", len(findings), findings)
	}
	title := findings[0].Title
	if strings.Contains(title, "rm -rf") || strings.Contains(title, "token=abc") {
		t.Errorf("pattern table entry leaked into title: %q", title)
	}
	if !strings.Contains(title, "permission.bash entry ") {
		t.Errorf("expected hashed pattern title, got %q", title)
	}
}
