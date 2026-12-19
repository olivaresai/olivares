// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudecompliance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestClaudeComplianceHelpersAndLifecycleCoverage(t *testing.T) {
	s := New()
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if s.clock().IsZero() {
		t.Fatal("default clock returned zero")
	}

	s.SetTestTransport(nil)
	wantFixed := time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC)
	if !s.clock().Equal(wantFixed) {
		t.Fatalf("SetTestTransport clock = %v, want %v", s.clock(), wantFixed)
	}

	// Open trims base_url, applies defaults on non-positive max_pages.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":          "https://api.example.test///",
		"anthropic_version": "2024-01-01",
		"org_ref":           "  parent-org-1  ",
		"max_pages":         "0",
	}}); err != nil {
		t.Fatalf("Open = %v", err)
	}
	if s.baseURL != "https://api.example.test" || s.version != "2024-01-01" || s.orgRef != "parent-org-1" || s.maxPages != defaultMaxPages {
		t.Fatalf("unexpected Open state: baseURL=%q version=%q orgRef=%q maxPages=%d", s.baseURL, s.version, s.orgRef, s.maxPages)
	}

	// activityTime parses valid RFC3339 and falls back to clock on invalid input.
	parsed := s.activityTime(" 2026-07-01T12:30:00+02:00 ")
	wantParsed := time.Date(2026, 7, 1, 10, 30, 0, 0, time.UTC)
	if !parsed.Equal(wantParsed) {
		t.Fatalf("activityTime valid = %v, want %v", parsed, wantParsed)
	}
	fallback := s.activityTime("not-a-date")
	if !fallback.Equal(wantFixed) {
		t.Fatalf("activityTime fallback = %v, want %v", fallback, wantFixed)
	}

	if got := nonEmpty("a", "b"); got != "a" {
		t.Errorf("nonEmpty(a, b) = %q", got)
	}
	if got := nonEmpty("", "b"); got != "b" {
		t.Errorf("nonEmpty('', b) = %q", got)
	}
}

func TestClaudeComplianceSettingPostureAndHelpersCoverage(t *testing.T) {
	for _, tc := range []struct {
		name, summary string
		want          model.Severity
	}{
		{"content_redaction_enabled", "false", model.SeverityLow},
		{"content_redaction_enabled", "true", model.SeverityInfo},
		{"ip_allowlist_enabled", "false", model.SeverityLow},
		{"sso_enabled", "false", model.SeverityLow},
		{"sso_claude_ai_enforced", "false", model.SeverityLow},
		{"sso_console_enforced", "false", model.SeverityLow},
		{"code_execution_network_egress_enabled", "true", model.SeverityLow},
		{"code_execution_network_egress_enabled", "false", model.SeverityInfo},
		{"sso_provisioning_mode", "login_only", model.SeverityLow},
		{"sso_provisioning_mode", "scim", model.SeverityInfo},
		{"unlisted_control", "false", model.SeverityInfo},
	} {
		if got := settingPosture(tc.name, tc.summary); got != tc.want {
			t.Errorf("settingPosture(%q, %q) = %v, want %v", tc.name, tc.summary, got, tc.want)
		}
	}

	for _, name := range []string{"sso_enabled", "sso_claude_ai_enforced", "sso_console_enforced", "sso_provisioning_mode"} {
		if !isSSOControl(name) {
			t.Errorf("isSSOControl(%q) = false", name)
		}
	}
	if isSSOControl("ip_allowlist_enabled") {
		t.Error("ip_allowlist_enabled is not an SSO control")
	}

	if !isJSONNull(json.RawMessage(" null ")) || isJSONNull(json.RawMessage("false")) {
		t.Error("unexpected isJSONNull result")
	}
	if plural(1, "y", "ies") != "y" || plural(0, "y", "ies") != "ies" || plural(2, "y", "ies") != "ies" {
		t.Error("unexpected plural result")
	}
	if !isStatus(&modelprovider.APIError{Status: http.StatusForbidden}, http.StatusForbidden) {
		t.Error("isStatus 403 must match")
	}
	if isStatus(&modelprovider.APIError{Status: http.StatusNotFound}, http.StatusForbidden) {
		t.Error("isStatus 404 must not match 403")
	}
	if isStatus(errors.New("plain"), http.StatusForbidden) {
		t.Error("isStatus non-APIError must not match")
	}
}

func TestClaudeComplianceSummarizeRetentionAndCanonicalJSONCoverage(t *testing.T) {
	raw := json.RawMessage(`{"project":{"type":"indefinite"},"chat":{"type":"fixed","duration":90,"timescale":"day"},"custom":{"type":"rolling"}}`)
	got := summarizeRetention(raw)
	want := "chat=90day(fixed);custom=rolling;project=indefinite"
	if got != want {
		t.Fatalf("summarizeRetention = %q, want %q", got, want)
	}
	if got := summarizeRetention(json.RawMessage(`{}`)); got != "" {
		t.Fatalf("empty retention map = %q, want empty", got)
	}
	if got := summarizeRetention(json.RawMessage(`not-json`)); got != "" {
		t.Fatalf("invalid retention = %q, want empty", got)
	}

	if got := canonicalJSON(nil); got != "" {
		t.Fatalf("canonicalJSON(nil) = %q", got)
	}
	if got := canonicalJSON(json.RawMessage("  not-json  ")); got != "not-json" {
		t.Fatalf("canonicalJSON invalid = %q", got)
	}
	if got := canonicalJSON(json.RawMessage(`{"b":1,"a":2}`)); got != `{"a":2,"b":1}` {
		t.Fatalf("canonicalJSON sorted = %q", got)
	}
}

func TestClaudeComplianceClassifyAndAbsentFindingCoverage(t *testing.T) {
	for _, tc := range []struct {
		ev       string
		cat      ActivityCategory
		security bool
	}{
		{"", CategoryOther, false},
		{"  ", CategoryOther, false},
		{"completely_novel_event", CategoryOther, false},
		{"compliance_api_accessed", CategoryAudit, true},
		{"user_invited", CategoryMembership, true},
		{"member_removed", CategoryMembership, true},
		{"apikey_rotated", CategoryCredential, true},
		{"token_minted", CategoryCredential, true},
		{"ediscovery_bundle_created", CategoryData, true},
		{"user_sign_in", CategoryAuthn, true},
		{"user_signed_out", CategoryAuthn, false},
		{"user_sign_out", CategoryAuthn, false},
		{"login_failed", CategoryAuthn, true},
		{"conversation_started", CategoryChat, false},
		{"workspace_renamed", CategoryWorkspace, false},
		{"policy_updated", CategoryAdmin, true},
		{"org_billing_changed", CategoryAdmin, true},
	} {
		got := ClassifyActivity(tc.ev)
		if got.Category != tc.cat || got.SecurityRelevant != tc.security {
			t.Errorf("ClassifyActivity(%q) = %+v, want {%v %v}", tc.ev, got, tc.cat, tc.security)
		}
	}

	s := New()
	at := time.Date(2026, 7, 3, 0, 0, 0, 0, time.UTC)
	nonSSO := s.settingAbsentFinding("org-1", "ip_allowlist_enabled", "ip_allowlist", at)
	if nonSSO.SubjectRef != "org-1#ip_allowlist_enabled" || strings.Contains(nonSSO.Title, "sso_enforcement") {
		t.Fatalf("unexpected non-SSO absent finding: %+v", nonSSO)
	}
	sso := s.settingAbsentFinding("org-1", "sso_enabled", "sso_enforcement", at)
	if !strings.Contains(sso.Title, "sso_enforcement=unknown-by-api") {
		t.Fatalf("SSO absent finding missing blind-spot note: %q", sso.Title)
	}
	cak := s.cakAbsentFinding(at)
	if cak.Severity != model.SeverityLow || !strings.Contains(cak.Title, "read:compliance_org_data") {
		t.Fatalf("unexpected cakAbsentFinding: %+v", cak)
	}
}
