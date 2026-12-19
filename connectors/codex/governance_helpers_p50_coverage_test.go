// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package codex

import (
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestAnalyticsCostSampleAndActorAttributionP50(t *testing.T) {
	at := time.Date(2026, 7, 25, 10, 0, 0, 0, time.UTC)

	s := &Source{attributeEmail: false}
	if _, ok := s.analyticsCostSample(analyticsResult{UserID: "u_1"}, at); ok {
		t.Fatal("row with zero cost and zero tokens must return ok=false")
	}

	row := analyticsResult{
		UserID:            "u_42",
		UserEmail:         "dev@example.com",
		WorkspaceID:       "ws_1",
		Model:             "codex-mini",
		InputTokens:       1200,
		OutputTokens:      300,
		CachedInputTokens: 200,
		EstimatedCost:     &money{Value: 0.25, Currency: "usd"},
	}
	cs, ok := s.analyticsCostSample(row, at)
	if !ok {
		t.Fatal("non-zero analytics row must return ok=true")
	}
	if cs.Actor != "u_42" || cs.CostMicroUSD != 250000 || cs.CostType != costTypeCodex {
		t.Fatalf("unexpected cost sample (user_id mode): %+v", cs)
	}

	sEmail := &Source{attributeEmail: true}
	csEmail, ok := sEmail.analyticsCostSample(row, at)
	if !ok || csEmail.Actor != "dev@example.com" {
		t.Fatalf("attributeEmail=true should attribute to email, got %+v (%v)", csEmail, ok)
	}
}

func TestAdoptionFindingP50(t *testing.T) {
	fixed := time.Date(2026, 7, 25, 11, 0, 0, 0, time.UTC)
	s := &Source{now: func() time.Time { return fixed }}

	if _, ok := s.adoptionFinding(analyticsResult{UserID: "u_1"}, time.Time{}); ok {
		t.Fatal("row with zero adoption activity must return ok=false")
	}

	f, ok := s.adoptionFinding(analyticsResult{
		UserID:              "u_1",
		WorkspaceID:         "ws_9",
		CodeReviews:         3,
		SuggestionsAccepted: 7,
		LinesAccepted:       42,
	}, time.Time{})
	if !ok {
		t.Fatal("active adoption row must return ok=true")
	}
	if f.Kind != "inventory" || f.Severity != model.SeverityInfo || f.SubjectRef != "ws_9" || !f.OccurredAt.Equal(fixed) {
		t.Fatalf("unexpected adoption finding: %+v", f)
	}
	if !strings.Contains(f.Title, "3 code review(s), 7 suggestion(s) accepted, 42 line(s) accepted") {
		t.Fatalf("unexpected adoption title: %q", f.Title)
	}
}

func TestComplianceFindingAndDownloadPathP50(t *testing.T) {
	fixed := time.Date(2026, 7, 25, 12, 0, 0, 0, time.UTC)
	s := &Source{now: func() time.Time { return fixed }}

	if got := complianceDownloadPath("/v1/compliance/ws/logs/", " file/123 "); got != "/v1/compliance/ws/logs/file%2F123" {
		t.Fatalf("complianceDownloadPath = %q, want escaped path", got)
	}

	rec := complianceRecord{
		ID:          "rec_100",
		LogType:     "CODEX_LOG",
		Type:        "tool.exec",
		Timestamp:   "not-a-timestamp",
		WorkspaceID: "ws_1",
		Actor:       complianceActor{ID: "u_1", Email: "dev@example.com", IPAddress: "198.51.100.7"},
	}
	f := s.complianceFinding(rec, "")
	if f.Kind != findingKindActivity || f.Severity != model.SeverityInfo || f.SubjectRef != "rec_100" {
		t.Fatalf("unexpected complianceFinding: %+v", f)
	}
	if !f.OccurredAt.Equal(fixed) || f.Title != "Codex compliance (CODEX_LOG): tool.exec" {
		t.Fatalf("unexpected complianceFinding title/time: %+v", f)
	}
	if strings.Contains(f.Title, "dev@example.com") || strings.Contains(f.Title, "198.51.100.7") {
		t.Fatalf("complianceFinding title must never leak actor PII: %q", f.Title)
	}
}

func TestComplianceContentFindingAndSurfaceFindingsP50(t *testing.T) {
	fixed := time.Date(2026, 7, 25, 13, 0, 0, 0, time.UTC)
	s := &Source{now: func() time.Time { return fixed }}

	rec := complianceRecord{ID: "rec_200"}
	if _, ok := s.complianceContentFinding(rec, `{"id":"rec_200","event":"normal"}`); ok {
		t.Fatal("clean compliance line must return ok=false")
	}

	// Invisible Unicode rune triggers a Low posture finding.
	invisLine := "{\"id\":\"rec_200\",\"note\":\"hidden\u200btext\"}"
	f, ok := s.complianceContentFinding(rec, invisLine)
	if !ok {
		t.Fatal("line with invisible rune must be flagged")
	}
	if f.Severity != model.SeverityLow || f.SubjectKind != subjectComplianceContent || !strings.Contains(f.Title, "invisible-runes=1") {
		t.Fatalf("unexpected complianceContentFinding: %+v", f)
	}

	missingWS := s.workspaceIDMissingFinding()
	if missingWS.Severity != model.SeverityMedium || missingWS.SubjectKind != subjectSurface || !missingWS.OccurredAt.Equal(fixed) {
		t.Fatalf("unexpected workspaceIDMissingFinding: %+v", missingWS)
	}

	unavail := s.unavailableFinding("Analytics API", "/v1/analytics/test")
	if unavail.Severity != model.SeverityMedium || unavail.SubjectRef != "Analytics API" || !strings.Contains(unavail.Title, "403/404") {
		t.Fatalf("unexpected unavailableFinding: %+v", unavail)
	}
}
