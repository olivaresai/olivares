// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudecompliance

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type stubDoerP48 struct {
	fn func(*http.Request) (int, string)
}

func (d *stubDoerP48) Do(req *http.Request) (*http.Response, error) {
	status, body := d.fn(req)
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}, nil
}

type captureSinkP48 struct {
	obs []model.Observation
}

func (s *captureSinkP48) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestNewContentEnumeratorValidationAndDefaultsP48(t *testing.T) {
	if _, err := NewContentEnumerator("", "", "   ", nil); err == nil || !strings.Contains(err.Error(), "read:compliance_user_data") {
		t.Fatalf("NewContentEnumerator(empty key) err = %v", err)
	}

	src, err := NewContentEnumerator("https://api.example.com///", "2026-07-01", "  sk-"+"ant-read  ", nil)
	if err != nil {
		t.Fatalf("NewContentEnumerator(valid): %v", err)
	}
	if src.baseURL != "https://api.example.com" || src.version != "2026-07-01" || src.complianceAccessKey != "sk-"+"ant-read" || src.cakClient == nil {
		t.Fatalf("unexpected enumerator state: baseURL=%q version=%q key=%q client=%v", src.baseURL, src.version, src.complianceAccessKey, src.cakClient != nil)
	}

	defSrc, err := NewContentEnumerator("", "", "sk-"+"ant-read", nil)
	if err != nil {
		t.Fatalf("NewContentEnumerator(defaults): %v", err)
	}
	if defSrc.baseURL != defaultBaseURL || defSrc.version != defaultAnthropicVersion {
		t.Fatalf("defaults mismatch: baseURL=%q version=%q", defSrc.baseURL, defSrc.version)
	}
}

func TestEraseDecisionDualControlAndPlanHashP48(t *testing.T) {
	// Credentials in Approvers never satisfy dual-control; only distinct ApproverPersons do.
	d1 := EraseDecision{
		Status:          EraseApproved,
		Approvers:       []string{"cred-1", "cred-2"},
		ApproverPersons: []string{"alice", "  alice  ", ""},
	}
	if got := d1.distinctApprovers(); got != 1 {
		t.Fatalf("distinctApprovers = %d, want 1", got)
	}
	if d1.HasDualControl() || d1.Allowed() {
		t.Fatalf("single person with two credentials must not satisfy dual-control")
	}

	d2 := EraseDecision{
		Status:          EraseApproved,
		ApproverPersons: []string{"alice", "bob"},
	}
	if got := d2.distinctApprovers(); got != 2 || !d2.HasDualControl() || !d2.Allowed() {
		t.Fatalf("two distinct persons should satisfy dual-control: count=%d dual=%v allowed=%v", d2.distinctApprovers(), d2.HasDualControl(), d2.Allowed())
	}

	pathCases := []struct {
		target EraseTarget
		ref    string
		want   string
		ok     bool
	}{
		{EraseChat, "chat/1", "/v1/compliance/apps/chats/chat%2F1", true},
		{EraseFile, "file_2", "/v1/compliance/apps/chats/files/file_2", true},
		{EraseProject, "proj_3", "/v1/compliance/apps/projects/proj_3", true},
		{EraseProjectDocument, "doc_4", "/v1/compliance/apps/projects/documents/doc_4", true},
		{EraseChat, "   ", "", false},
		{EraseTarget("unknown"), "id_1", "", false},
	}
	for _, tc := range pathCases {
		got, ok := erasePath(tc.target, tc.ref)
		if ok != tc.ok || got != tc.want {
			t.Errorf("erasePath(%q, %q) = (%q, %v), want (%q, %v)", tc.target, tc.ref, got, ok, tc.want, tc.ok)
		}
	}

	c1 := hashCase("  CASE-123 ")
	c2 := hashCase("CASE-123")
	if c1 == "" || c1 != c2 {
		t.Fatalf("hashCase should be trim-invariant: %q vs %q", c1, c2)
	}

	p1 := ErasePlanHash(EraseChat, "chat_1", c1)
	p2 := ErasePlanHash(EraseChat, " chat_1 ", c2)
	p3 := ErasePlanHash(EraseProject, "chat_1", c1)
	if p1 != p2 {
		t.Fatalf("ErasePlanHash should be trim-invariant: %q vs %q", p1, p2)
	}
	if p1 == p3 {
		t.Fatalf("ErasePlanHash must differ when target changes")
	}
}

func TestDirectoryAndSettingsFindingHelpersP48(t *testing.T) {
	at := time.Date(2026, 7, 3, 9, 0, 0, 0, time.UTC)
	src := New()
	src.orgRef = "org_parent"

	dirF := src.directoryFinding("claude_compliance_org", "org_1", "title", "detail", model.SeverityInfo, at)
	if dirF.Kind != findingKindDirectory || dirF.SubjectKind != "claude_compliance_org" || dirF.SubjectRef != "org_1" || dirF.DetailHash == "" {
		t.Fatalf("directoryFinding = %+v", dirF)
	}

	ssoWeak := src.settingFinding("org_1", settingRow{
		Name:  "sso_enabled",
		Type:  settingTypeBool,
		Value: json.RawMessage(`false`),
	}, at)
	if ssoWeak.Severity != model.SeverityLow || !strings.Contains(ssoWeak.Title, "resolves the claude-console sso_enforcement=unknown-by-api blind spot") {
		t.Fatalf("ssoWeak settingFinding = %+v", ssoWeak)
	}

	strong := src.settingFinding("org_1", settingRow{
		Name:  "content_redaction_enabled",
		Type:  settingTypeBool,
		Value: json.RawMessage(`true`),
	}, at)
	if strong.Severity != model.SeverityInfo || strong.SubjectRef != "org_1#content_redaction_enabled" {
		t.Fatalf("strong settingFinding = %+v", strong)
	}

	sink := &captureSinkP48{}
	if err := src.emitSettingsUnavailable(context.Background(), sink, "unavailable", "reason=scope_missing", at); err != nil {
		t.Fatalf("emitSettingsUnavailable: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("emitSettingsUnavailable emitted %d obs, want 1", len(sink.obs))
	}

	// Empty keys slice emits nothing.
	if err := src.emitComplianceKeys(context.Background(), sink, nil, at); err != nil {
		t.Fatalf("emitComplianceKeys(empty): %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("emitComplianceKeys(empty) should not emit")
	}

	// Non-empty keys slice emits active/deactivated summary.
	keys := []complianceAPIKey{
		{ID: "k1", Name: "Primary", IsActive: true, Scopes: []string{"read:compliance_org_data", "read:compliance_user_data"}},
		{ID: "k2", Name: "Old", IsActive: false, Scopes: []string{"read:compliance_org_data"}},
	}
	if err := src.emitComplianceKeys(context.Background(), sink, keys, at); err != nil {
		t.Fatalf("emitComplianceKeys(non-empty): %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("emitComplianceKeys emitted total %d obs, want 2", len(sink.obs))
	}
	f, ok := sink.obs[1].(model.FindingReport)
	if !ok || f.SubjectKind != subjectKindComplianceKey || !strings.Contains(f.Title, "2 total, 1 active, 1 deactivated") {
		t.Fatalf("compliance keys finding = %+v", sink.obs[1])
	}
}

func TestDirectoryCountRolesAndUsersPaginationP48(t *testing.T) {
	doer := &stubDoerP48{
		fn: func(req *http.Request) (int, string) {
			page := req.URL.Query().Get("page")
			switch {
			case strings.HasSuffix(req.URL.Path, "/roles"):
				if page == "" {
					return http.StatusOK, `{"data":[{"id":"r1","name":"admin"},{"id":"r2","name":"member"}],"has_more":true,"next_page":"p2"}`
				}
				return http.StatusOK, `{"data":[{"id":"r3","name":"auditor"}],"has_more":false}`
			case strings.HasSuffix(req.URL.Path, "/users"):
				if page == "" {
					return http.StatusOK, `{"data":[{"id":"u1"}],"has_more":true,"next_page":"u2"}`
				}
				return http.StatusOK, `{"data":[{"id":"u2"},{"id":"u3"}],"has_more":false}`
			default:
				return http.StatusNotFound, `{}`
			}
		},
	}

	src, err := NewContentEnumerator("https://api.example.com", "", "sk-"+"ant-read", doer)
	if err != nil {
		t.Fatalf("NewContentEnumerator: %v", err)
	}

	roles, err := src.countRoles(context.Background(), "org_42")
	if err != nil || roles != 3 {
		t.Fatalf("countRoles = (%d, %v), want (3, nil)", roles, err)
	}
	users, err := src.countUsers(context.Background(), "org_42")
	if err != nil || users != 3 {
		t.Fatalf("countUsers = (%d, %v), want (3, nil)", users, err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := src.countRoles(canceled, "org_42"); !strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("countRoles(canceled) err = %v", err)
	}
	if _, err := src.countUsers(canceled, "org_42"); !strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("countUsers(canceled) err = %v", err)
	}
}
