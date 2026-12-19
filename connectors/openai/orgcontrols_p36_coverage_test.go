// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p36Sink struct {
	findings []model.FindingReport
}

func (s *p36Sink) Emit(_ context.Context, obs model.Observation) error {
	if f, ok := obs.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func p36NewSource(t *testing.T, baseURL string) *Source {
	t.Helper()
	s := New()
	s.now = func() time.Time { return time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":   "test-admin-key",
		"base_url":  baseURL,
		"max_pages": "5",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func TestOrgControlsPureHelpersP36(t *testing.T) {
	projects := []modelprovider.WorkspaceRef{
		{ID: "p1", Name: "Active", Archived: false},
		{ID: "p2", Name: "Old", Archived: true},
		{ID: "p3", Name: "Active2", Archived: false},
	}
	got := nonArchivedProjects(projects)
	if len(got) != 2 || got[0].ID != "p1" || got[1].ID != "p3" {
		t.Errorf("nonArchivedProjects = %+v", got)
	}

	threshTests := []struct {
		cur   string
		cents int64
		want  string
	}{
		{"", 12345, "$123.45"},
		{"usd", 500, "$5.00"},
		{"USD", 0, "$0.00"},
		{"EUR", 25050, "250.50 EUR"},
	}
	for _, tc := range threshTests {
		if got := formatSpendThreshold(tc.cur, tc.cents); got != tc.want {
			t.Errorf("formatSpendThreshold(%q, %d) = %q, want %q", tc.cur, tc.cents, got, tc.want)
		}
	}

	if tools := enabledHostedTools(hostedToolPermissionsResponse{}); len(tools) != 1 || tools[0] != "none" {
		t.Errorf("empty hosted tools = %v, want [none]", tools)
	}
	allTools := enabledHostedTools(hostedToolPermissionsResponse{
		FileSearch:      hostedToolPermission{Enabled: true},
		WebSearch:       hostedToolPermission{Enabled: true},
		ImageGeneration: hostedToolPermission{Enabled: true},
		MCP:             hostedToolPermission{Enabled: true},
		CodeInterpreter: hostedToolPermission{Enabled: true},
	})
	if len(allTools) != 5 {
		t.Errorf("all hosted tools = %v, want 5 entries", allTools)
	}

	in := []string{"c", "a", "b"}
	sorted := sortedStrings(in)
	if strings.Join(sorted, ",") != "a,b,c" || in[0] != "c" {
		t.Errorf("sortedStrings mutated input or wrong order: in=%v out=%v", in, sorted)
	}

	statusTests := []struct {
		err  error
		want int
	}{
		{nil, 0},
		{&modelprovider.APIError{Status: 403}, 403},
		{&modelprovider.APIError{Status: 429}, 429},
		{errors.New("request failed with status 404"), 404},
		{errors.New("request failed with status 410"), 410},
		{errors.New("plain error"), 0},
	}
	for _, tc := range statusTests {
		if got := apiStatusCode(tc.err); got != tc.want {
			t.Errorf("apiStatusCode(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}

func TestGatherSpendAlertsForProjectsP36(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/organization/spend_alerts":
			if r.URL.Query().Get("after") == "" {
				_, _ = w.Write([]byte(`{"data":[{"id":"al_1","threshold_amount":10000,"currency":"USD","interval":"month"},{"id":""}],"has_more":true,"last_id":"al_1"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"al_2","threshold_amount":5000,"currency":"EUR"}],"has_more":false}`))
		case "/v1/organization/projects/p1/spend_alerts":
			_, _ = w.Write([]byte(`{"data":[{"id":"al_p1","threshold_amount":2500,"currency":"USD","interval":"week"}],"has_more":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := p36NewSource(t, srv.URL)
	sink := &p36Sink{}
	projects := []modelprovider.WorkspaceRef{{ID: "p1", Name: ""}}
	if err := s.gatherSpendAlertsForProjects(context.Background(), sink, projects, nil); err != nil {
		t.Fatalf("gatherSpendAlertsForProjects: %v", err)
	}
	// 2 org alerts (blank ID skipped) + 1 project alert + 1 summary = 4
	if len(sink.findings) != 4 {
		t.Fatalf("got %d findings, want 4", len(sink.findings))
	}
	if !strings.Contains(sink.findings[1].Title, "interval unknown") {
		t.Errorf("expected interval unknown fallback, got %q", sink.findings[1].Title)
	}
	if !strings.Contains(sink.findings[2].Title, "project p1") {
		t.Errorf("expected project ID fallback when Name empty, got %q", sink.findings[2].Title)
	}

	// Zero alerts -> Low severity posture gap.
	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[],"has_more":false}`))
	}))
	defer emptySrv.Close()
	sEmpty := p36NewSource(t, emptySrv.URL)
	sinkEmpty := &p36Sink{}
	if err := sEmpty.gatherSpendAlertsForProjects(context.Background(), sinkEmpty, nil, nil); err != nil {
		t.Fatalf("empty gatherSpendAlertsForProjects: %v", err)
	}
	if len(sinkEmpty.findings) != 1 || sinkEmpty.findings[0].Severity != model.SeverityLow {
		t.Errorf("expected 1 Low posture finding, got %+v", sinkEmpty.findings)
	}

	// Unavailable projectErr degrades to unavailable finding; hard error propagates.
	sinkUnavail := &p36Sink{}
	if err := sEmpty.gatherSpendAlertsForProjects(context.Background(), sinkUnavail, nil, &modelprovider.APIError{Status: 403}); err != nil {
		t.Fatalf("unexpected error on 403 projectErr: %v", err)
	}
	if len(sinkUnavail.findings) != 1 {
		t.Errorf("expected 1 unavailable finding, got %d", len(sinkUnavail.findings))
	}
	if err := sEmpty.gatherSpendAlertsForProjects(context.Background(), &p36Sink{}, nil, errors.New("boom")); err == nil {
		t.Error("expected hard projectErr to propagate")
	}
}

func TestGatherModelAndHostedToolPermissionsP36(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/organization/projects/p1/model_permissions":
			_, _ = w.Write([]byte(`{"mode":"","model_ids":["gpt-4o","gpt-4o-mini"]}`))
		case "/v1/organization/projects/p2/model_permissions":
			w.WriteHeader(http.StatusNotFound)
		case "/v1/organization/projects/p1/hosted_tool_permissions":
			_, _ = w.Write([]byte(`{"mcp":{"enabled":true},"web_search":{"enabled":true}}`))
		case "/v1/organization/projects/p2/hosted_tool_permissions":
			w.WriteHeader(http.StatusNotFound)
		case "/v1/organization/projects/p3/model_permissions", "/v1/organization/projects/p3/hosted_tool_permissions":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	s := p36NewSource(t, srv.URL)
	projects := []modelprovider.WorkspaceRef{{ID: "p1"}, {ID: "p2", Name: "Missing"}}

	sinkMP := &p36Sink{}
	if err := s.gatherModelPermissionsForProjects(context.Background(), sinkMP, projects, nil); err != nil {
		t.Fatalf("gatherModelPermissionsForProjects: %v", err)
	}
	if len(sinkMP.findings) != 2 {
		t.Fatalf("model permissions findings = %d, want 2", len(sinkMP.findings))
	}
	if !strings.Contains(sinkMP.findings[0].Title, "unknown") {
		t.Errorf("expected empty mode to default to unknown, got %q", sinkMP.findings[0].Title)
	}

	sinkHT := &p36Sink{}
	if err := s.gatherHostedToolPermissionsForProjects(context.Background(), sinkHT, projects, nil); err != nil {
		t.Fatalf("gatherHostedToolPermissionsForProjects: %v", err)
	}
	if len(sinkHT.findings) != 2 || !strings.Contains(sinkHT.findings[1].Title, "1 with MCP enabled") {
		t.Fatalf("unexpected hosted tool findings: %+v", sinkHT.findings)
	}

	// 403 on p3 emits unavailable finding and returns nil.
	sinkForb := &p36Sink{}
	if err := s.gatherModelPermissionsForProjects(context.Background(), sinkForb, []modelprovider.WorkspaceRef{{ID: "p3"}}, nil); err != nil {
		t.Fatalf("403 model permissions should not return error: %v", err)
	}
	if len(sinkForb.findings) != 1 {
		t.Errorf("expected 1 unavailable finding for 403, got %d", len(sinkForb.findings))
	}

	// 0 configured projects -> Low severity model permissions summary.
	sinkZero := &p36Sink{}
	if err := s.gatherModelPermissionsForProjects(context.Background(), sinkZero, []modelprovider.WorkspaceRef{{ID: "p2"}}, nil); err != nil {
		t.Fatalf("0 configured model permissions error: %v", err)
	}
	if len(sinkZero.findings) != 1 || sinkZero.findings[0].Severity != model.SeverityLow {
		t.Errorf("expected Low severity summary for 0 configured, got %+v", sinkZero.findings)
	}
}

func TestGatherGroupsAndRolesPaginationP36(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		after := r.URL.Query().Get("after")
		switch r.URL.Path {
		case "/v1/organization/groups":
			if after == "" {
				_, _ = w.Write([]byte(`{"data":[{"id":"g1","is_scim_managed":true,"group_type":"tenant_group"}],"has_more":true,"next":"cursor_2"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"g2","is_scim_managed":false,"group_type":"standard"}],"has_more":false}`))
		case "/v1/organization/roles":
			if after == "" {
				_, _ = w.Write([]byte(`{"data":[{"id":"r1","name":"Owner","predefined_role":true}],"has_more":true,"next":"rc_2"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"r2","name":"Auditor","resource_type":"organization","permissions":["read.b","read.a"],"predefined_role":false},{"id":"","name":"NoID","predefined_role":false}],"has_more":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := p36NewSource(t, srv.URL)

	sinkG := &p36Sink{}
	if err := s.gatherGroups(context.Background(), sinkG); err != nil {
		t.Fatalf("gatherGroups: %v", err)
	}
	if len(sinkG.findings) != 1 || !strings.Contains(sinkG.findings[0].Title, "2 total, 1 SCIM-managed, 1 tenant_group") {
		t.Errorf("unexpected groups findings: %+v", sinkG.findings)
	}

	sinkR := &p36Sink{}
	if err := s.gatherRoles(context.Background(), sinkR); err != nil {
		t.Fatalf("gatherRoles: %v", err)
	}
	// 1 summary + 1 custom role with non-empty ID = 2 findings
	if len(sinkR.findings) != 2 {
		t.Fatalf("roles findings = %d, want 2", len(sinkR.findings))
	}
	if !strings.Contains(sinkR.findings[0].Title, "3 total, 1 predefined, 2 custom") {
		t.Errorf("unexpected roles summary title: %q", sinkR.findings[0].Title)
	}
	if sinkR.findings[1].SubjectRef != "r2" || !strings.Contains(sinkR.findings[1].Title, `custom role "Auditor"`) {
		t.Errorf("unexpected custom role finding: %+v", sinkR.findings[1])
	}
}
