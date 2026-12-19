// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type sliceSinkCoverage struct{ obs []model.Observation }

func (s *sliceSinkCoverage) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestOpenAIUtilityHelpersCoverage(t *testing.T) {
	for _, tc := range []struct {
		width string
		want  int
	}{
		{"1h", 168},
		{"1m", 1440},
		{"1d", 31},
		{"unknown", 31},
	} {
		if got := usageLimitFor(tc.width); got != tc.want {
			t.Errorf("usageLimitFor(%q) = %d, want %d", tc.width, got, tc.want)
		}
	}

	if got := splitCSV(""); got != nil {
		t.Fatalf("splitCSV empty = %v, want nil", got)
	}
	if got := splitCSV(" , , "); got != nil {
		t.Fatalf("splitCSV blanks = %v, want nil", got)
	}
	if got := splitCSV(" gpt-4o , , o3-mini "); len(got) != 2 || got[0] != "gpt-4o" || got[1] != "o3-mini" {
		t.Fatalf("splitCSV = %v", got)
	}

	if p := parseAssistantsPolicy(sdk.Config{Settings: map[string]string{}}); p != nil {
		t.Fatalf("empty assistants policy = %+v, want nil", p)
	}
	p := parseAssistantsPolicy(sdk.Config{Settings: map[string]string{
		"assistants_allowed_models": "gpt-4o, o3-mini",
		"assistants_allowed_tools":  "file_search",
	}})
	if p == nil || len(p.AllowedModels) != 2 || len(p.AllowedTools) != 1 || p.AllowedTools[0] != "file_search" {
		t.Fatalf("parseAssistantsPolicy = %+v", p)
	}

	if got := truncateName("short", 10); got != "short" {
		t.Fatalf("truncateName short = %q", got)
	}
	if got := truncateName("12345", 5); got != "12345" {
		t.Fatalf("truncateName exact = %q", got)
	}
	if got := truncateName("abcdef", 4); got != "abcd…" {
		t.Fatalf("truncateName long = %q, want abcd…", got)
	}

	if !unixTime(0).IsZero() {
		t.Fatal("unixTime(0) must be zero")
	}
	if got := unixTime(1700000000); got.Location() != time.UTC || got.Unix() != 1700000000 {
		t.Fatalf("unixTime = %v", got)
	}

	s := New()
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if s.clock().IsZero() {
		t.Fatal("default clock returned zero")
	}
	if s.providerTitle() != "OpenAI" {
		t.Fatalf("default providerTitle = %q", s.providerTitle())
	}
	s.providerRef = modelprovider.ProviderAzureOpenAI
	if s.providerTitle() != "Azure OpenAI" {
		t.Fatalf("azure providerTitle = %q", s.providerTitle())
	}
}

func TestOpenAISunsetSeverityAndDeprecationFindingsCoverage(t *testing.T) {
	deadline := time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		now      time.Time
		wantDays int
		wantSev  model.Severity
	}{
		{deadline.Add(-91 * 24 * time.Hour), 91, model.SeverityLow},
		{deadline.Add(-90 * 24 * time.Hour), 90, model.SeverityMedium},
		{deadline.Add(-31 * 24 * time.Hour), 31, model.SeverityMedium},
		{deadline.Add(-30 * 24 * time.Hour), 30, model.SeverityHigh},
		{deadline, 0, model.SeverityHigh},
		{deadline.Add(48 * time.Hour), -2, model.SeverityHigh},
	} {
		if got := sunsetDaysLeft(tc.now, deadline); got != tc.wantDays {
			t.Errorf("sunsetDaysLeft(%v) = %d, want %d", tc.now, got, tc.wantDays)
		}
		if got := sunsetSeverity(tc.now, deadline); got != tc.wantSev {
			t.Errorf("sunsetSeverity(%v) = %v, want %v", tc.now, got, tc.wantSev)
		}
	}

	// Pre-sunset vs post-sunset titles.
	s := New()
	s.now = func() time.Time { return assistantsSunset.Add(-40 * 24 * time.Hour) }
	a := assistantEntry{ID: "asst_1", Name: "Research Helper", Model: "gpt-4o"}
	pre := s.assistantDeprecationFinding(a)
	if pre.Kind != "deprecation_risk" || pre.Severity != model.SeverityMedium || !strings.Contains(pre.Title, "40 day(s) left") {
		t.Fatalf("pre-sunset finding = %+v", pre)
	}
	preSum := s.assistantsDeprecationSummary(2)
	if preSum.Kind != "posture" || preSum.Severity != model.SeverityMedium || !strings.Contains(preSum.Title, "2 assistant(s)") {
		t.Fatalf("pre-sunset summary = %+v", preSum)
	}

	s.now = func() time.Time { return assistantsSunset.Add(24 * time.Hour) }
	post := s.assistantDeprecationFinding(a)
	if post.Severity != model.SeverityHigh || !strings.Contains(post.Title, "has passed") {
		t.Fatalf("post-sunset finding = %+v", post)
	}
	postSum := s.assistantsDeprecationSummary(1)
	if postSum.Severity != model.SeverityHigh || !strings.Contains(postSum.Title, "has passed") {
		t.Fatalf("post-sunset summary = %+v", postSum)
	}

	removed := s.assistantsRemovedFinding()
	if removed.Kind != "posture" || removed.Severity != model.SeverityInfo || removed.SubjectRef != "assistants" {
		t.Fatalf("removed finding = %+v", removed)
	}

	// emitAssistantsDeprecation: empty slice emits nothing; non-empty emits N+1 findings.
	sink := &sliceSinkCoverage{}
	if err := s.emitAssistantsDeprecation(context.Background(), sink, nil); err != nil {
		t.Fatalf("empty emitAssistantsDeprecation = %v", err)
	}
	if len(sink.obs) != 0 {
		t.Fatalf("empty emit emitted %d observations", len(sink.obs))
	}
	if err := s.emitAssistantsDeprecation(context.Background(), sink, []assistantEntry{a}); err != nil {
		t.Fatalf("non-empty emitAssistantsDeprecation = %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("emitted %d observations, want 2 (1 per-assistant + 1 summary)", len(sink.obs))
	}
}

func TestOpenAISafetyFindingBuildersCoverage(t *testing.T) {
	s := New()
	fixed := time.Date(2026, 7, 5, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }

	absent := s.moderationPostureFinding(0)
	if absent.Kind != safetyPostureKind || absent.Severity != model.SeverityLow || absent.SubjectKind != subjectModeration || !absent.OccurredAt.Equal(fixed) {
		t.Fatalf("absent moderation finding = %+v", absent)
	}
	present := s.moderationPostureFinding(12)
	if present.Severity != model.SeverityInfo || present.DetailHash == absent.DetailHash {
		t.Fatalf("present moderation finding = %+v", present)
	}
	unreadable := s.moderationUnreadableFinding()
	if unreadable.Severity != model.SeverityMedium || unreadable.SubjectKind != subjectModeration {
		t.Fatalf("unreadable moderation finding = %+v", unreadable)
	}
	dash := s.safetyDashboardCoverageFinding()
	if dash.Severity != model.SeverityInfo || dash.SubjectKind != subjectSafetyDashboard {
		t.Fatalf("safety dashboard finding = %+v", dash)
	}
}
