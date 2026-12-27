// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package coworkanalytics

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p65Doer struct {
	handler func(*http.Request) (*http.Response, error)
}

func (d *p65Doer) Do(req *http.Request) (*http.Response, error) {
	return d.handler(req)
}

type p65Sink struct {
	obs      []model.Observation
	failAt   int // 1-indexed emission to fail; 0 means never fail
	failWith error
}

func (s *p65Sink) Emit(_ context.Context, o model.Observation) error {
	if s.failAt > 0 && len(s.obs)+1 == s.failAt {
		return s.failWith
	}
	s.obs = append(s.obs, o)
	return nil
}

func p65JSONResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestOpenConfigNormalizationAndDefaultsP65(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 6 {
		t.Fatalf("unexpected descriptor: name=%q type=%q fields=%d", desc.Name, desc.Type, len(desc.ConfigFields))
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":          "https://analytics.example.test///",
		"anthropic_version": "2026-01-01",
		"org_ref":           "  acme-org  ",
		"date":              "  2026-06-15  ",
		"max_pages":         "0",
	}}); err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	if s.baseURL != "https://analytics.example.test" {
		t.Errorf("baseURL = %q, want trimmed URL", s.baseURL)
	}
	if s.version != "2026-01-01" {
		t.Errorf("version = %q, want 2026-01-01", s.version)
	}
	if s.orgRef != "acme-org" {
		t.Errorf("orgRef = %q, want acme-org", s.orgRef)
	}
	if s.date != "2026-06-15" {
		t.Errorf("date = %q, want 2026-06-15", s.date)
	}
	if s.maxPages != defaultMaxPages {
		t.Errorf("maxPages = %d, want default %d", s.maxPages, defaultMaxPages)
	}
	if s.client != nil {
		t.Errorf("expected nil client without api_key")
	}

	// Negative max_pages also falls back to defaultMaxPages.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"max_pages": "-7"}}); err != nil {
		t.Fatalf("Open with negative max_pages failed: %v", err)
	}
	if s.maxPages != defaultMaxPages {
		t.Errorf("maxPages = %d, want default %d", s.maxPages, defaultMaxPages)
	}

	sink := &p65Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("offline Gather failed: %v", err)
	}
	if len(sink.obs) != 0 {
		t.Errorf("expected 0 observations offline, got %d", len(sink.obs))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

func TestNextDayCalendarBoundariesP65(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"2024-02-28", "2024-02-29"},
		{"2024-02-29", "2024-03-01"},
		{"2026-02-28", "2026-03-01"},
		{"2026-12-31", "2027-01-01"},
		{"", ""},
		{"not-a-date", "not-a-date"},
		{"2026/06/09", "2026/06/09"},
	}
	for _, tc := range cases {
		if got := nextDay(tc.in); got != tc.want {
			t.Errorf("nextDay(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCoworkMetricsActiveAndUserAggregateP65(t *testing.T) {
	if (coworkMetrics{}).active() {
		t.Errorf("zero coworkMetrics should not be active")
	}
	if (coworkMetrics{DistinctSessionCount: -1, MessageCount: -2}).active() {
		t.Errorf("negative coworkMetrics should not be active")
	}

	singles := []coworkMetrics{
		{DistinctSessionCount: 1},
		{MessageCount: 1},
		{ActionCount: 1},
		{DispatchTurnCount: 1},
		{SkillsUsedCount: 1},
		{DistinctSkillsUsedCount: 1},
		{ConnectorsUsedCount: 1},
		{DistinctConnectorsUsedCount: 1},
	}
	for i, m := range singles {
		if !m.active() {
			t.Errorf("single-field metric[%d] %+v should be active", i, m)
		}
	}

	var agg userAggregate
	agg.add([]userRow{
		{CoworkMetrics: coworkMetrics{}},
		{CoworkMetrics: coworkMetrics{DistinctSessionCount: 2, MessageCount: 5, ActionCount: 3, DispatchTurnCount: 1}},
		{CoworkMetrics: coworkMetrics{SkillsUsedCount: 4, DistinctSkillsUsedCount: 2, ConnectorsUsedCount: 6, DistinctConnectorsUsedCount: 3}},
	})
	if agg.ActiveUsers != 2 || agg.Sessions != 2 || agg.Messages != 5 || agg.Actions != 3 ||
		agg.DispatchTurns != 1 || agg.SkillInvocations != 4 || agg.DistinctSkills != 2 ||
		agg.ConnectorInvocations != 6 || agg.DistinctConnectors != 3 {
		t.Errorf("unexpected aggregate: %+v", agg)
	}
}

func TestBreakdownAggregateSortingAndFindingP65(t *testing.T) {
	at := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	// Empty breakdown omits "; top: ".
	emptyFinding := breakdownFinding("org-1", "2026-06-15", "skills", breakdownAggregate{}, "2026-06-15T10:00:00Z", at)
	if strings.Contains(emptyFinding.Title, "; top:") {
		t.Errorf("empty breakdown title should omit top list: %q", emptyFinding.Title)
	}
	if emptyFinding.DetailHash != redact.Hash("org-1|2026-06-15|2026-06-15T10:00:00Z") {
		t.Errorf("unexpected empty DetailHash: %q", emptyFinding.DetailHash)
	}

	var agg breakdownAggregate
	agg.add("zero-skill", 0)
	agg.add("neg-skill", -3)
	agg.add("zeta", 5)
	agg.add("alpha", 5)
	agg.add("beta", 10)
	agg.add("gamma", 3)
	agg.add("delta", 2)
	agg.add("epsilon", 1)

	if agg.RowsWithCoworkUse != 6 || agg.TotalCoworkSessions != 26 {
		t.Fatalf("unexpected breakdown totals: %+v", agg)
	}

	ordered := agg.sorted()
	wantOrder := []string{"beta", "alpha", "zeta", "gamma", "delta", "epsilon"}
	for i, w := range wantOrder {
		if ordered[i].Name != w {
			t.Fatalf("sorted[%d] = %q, want %q", i, ordered[i].Name, w)
		}
	}

	f := breakdownFinding("org-1", "2026-06-15", "skills", agg, "2026-06-15T10:00:00Z", at)
	if !strings.HasSuffix(f.Title, "; top: beta, alpha, zeta, gamma, delta") {
		t.Errorf("title should cap top list at 5 names: %q", f.Title)
	}
	wantHash := redact.Hash("org-1|2026-06-15|2026-06-15T10:00:00Z|beta:10|alpha:5|zeta:5|gamma:3|delta:2|epsilon:1")
	if f.DetailHash != wantHash {
		t.Errorf("DetailHash = %q, want %q", f.DetailHash, wantHash)
	}
}

func TestGatherRefreshedAtFallbackAndErrorPropagationP65(t *testing.T) {
	// Defensive copy check on AnalyticsGaps.
	gaps1 := AnalyticsGaps()
	if len(gaps1) == 0 {
		t.Fatal("expected non-empty AnalyticsGaps")
	}
	origID := gaps1[0].ID
	gaps1[0].ID = "mutated"
	gaps2 := AnalyticsGaps()
	if gaps2[0].ID != origID {
		t.Errorf("AnalyticsGaps mutated package state: got %q want %q", gaps2[0].ID, origID)
	}

	// Empty summaries + users watermark fallback + date-field fallback in summary row.
	at := time.Date(2026, 6, 20, 14, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return at }
	s.doer = &p65Doer{handler: func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case summariesPath:
			return p65JSONResp(http.StatusOK, `{"data":[{"date":"2026-06-20","cowork_daily_active_user_count":7}]}`), nil
		case usersPath:
			return p65JSONResp(http.StatusOK, `{"data":[],"has_more":false,"data_refreshed_at":"2026-06-20T13:30:00Z"}`), nil
		case skillsPath:
			return p65JSONResp(http.StatusOK, `{"data":[]}`), nil
		case connectorsPath:
			return p65JSONResp(http.StatusOK, `{"data":[]}`), nil
		default:
			return p65JSONResp(http.StatusNotFound, `{}`), nil
		}
	}}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "test-key", "org_ref": "org-fallback"}}); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	sink := &p65Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather failed: %v", err)
	}
	if len(sink.obs) != 4 {
		t.Fatalf("expected 4 findings, got %d", len(sink.obs))
	}
	eng, ok := sink.obs[1].(model.FindingReport)
	if !ok {
		t.Fatalf("expected FindingReport at index 1, got %T", sink.obs[1])
	}
	wantEng := engagementFinding("org-fallback", "2026-06-20", summaryRow{Date: "2026-06-20", CoworkDailyActiveUserCount: 7}, userAggregate{}, "2026-06-20T13:30:00Z", at)
	if eng.DetailHash != wantEng.DetailHash {
		t.Errorf("engagement DetailHash = %q, want %q (users refreshedAt fallback)", eng.DetailHash, wantEng.DetailHash)
	}

	// Sink emission error on first finding aborts immediately.
	sinkErr := errors.New("sink unavailable")
	failSink := &p65Sink{failAt: 1, failWith: sinkErr}
	if err := s.Gather(context.Background(), failSink); !errors.Is(err, sinkErr) {
		t.Errorf("expected sink error, got %v", err)
	}

	// Transport error on skills endpoint aborts Gather.
	transportErr := errors.New("network reset")
	s.doer = &p65Doer{handler: func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == skillsPath {
			return nil, transportErr
		}
		return p65JSONResp(http.StatusOK, `{"data":[]}`), nil
	}}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "test-key", "date": "2026-06-20"}}); err != nil {
		t.Fatalf("re-Open failed: %v", err)
	}
	if err := s.Gather(context.Background(), &p65Sink{}); !errors.Is(err, transportErr) {
		t.Errorf("expected transport error, got %v", err)
	}
}
