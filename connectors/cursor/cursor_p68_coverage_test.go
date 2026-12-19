// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cursor

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p68FuncDoer func(*http.Request) (*http.Response, error)

func (f p68FuncDoer) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

type p68Sink struct {
	obs []model.Observation
}

func (s *p68Sink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func p68HTTPResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestCentsToMicroUSDAndMillisTimeBoundariesP68(t *testing.T) {
	centsCases := []struct {
		name string
		in   float64
		want int64
	}{
		{name: "zero", in: 0, want: 0},
		{name: "negative", in: -4.25, want: 0},
		{name: "nan", in: math.NaN(), want: 0},
		{name: "one_cent", in: 1.0, want: 10_000},
		{name: "fractional_rounds_nearest", in: 20.18232, want: 201_823},
		{name: "half_step_rounds_up", in: 0.00005, want: 1},
	}
	for _, tc := range centsCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := centsToMicroUSD(tc.in); got != tc.want {
				t.Fatalf("centsToMicroUSD(%v) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}

	if got := millisTime(""); !got.IsZero() {
		t.Fatalf("empty millisTime = %v, want zero", got)
	}
	if got := millisTime("   "); !got.IsZero() {
		t.Fatalf("blank millisTime = %v, want zero", got)
	}
	if got := millisTime("not-a-number"); !got.IsZero() {
		t.Fatalf("invalid millisTime = %v, want zero", got)
	}
	if got := millisTime("0"); !got.IsZero() {
		t.Fatalf("zero millisTime = %v, want zero", got)
	}
	if got := millisTime("-100"); !got.IsZero() {
		t.Fatalf("negative millisTime = %v, want zero", got)
	}
	got := millisTime(" 1780272000000 ")
	want := time.UnixMilli(1780272000000).UTC()
	if !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("millisTime valid = %v (%v), want %v UTC", got, got.Location(), want)
	}
}

func TestActorRefAttributionModesP68(t *testing.T) {
	byEmail := map[string]memberEntry{
		"alice@example.com": {ID: "mem-42", Email: "alice@example.com"},
		"noid@example.com":  {ID: "", Email: "noid@example.com"},
	}

	s := New()
	if got := s.actorRef(usageEvent{ServiceAccountID: "sa-9", UserEmail: "alice@example.com"}, byEmail); got != "svc:sa-9" {
		t.Fatalf("service account actorRef = %q, want svc:sa-9", got)
	}
	if got := s.actorRef(usageEvent{}, byEmail); got != "" {
		t.Fatalf("empty actorRef = %q, want empty", got)
	}
	if got := s.actorRef(usageEvent{UserEmail: "  ALICE@Example.com "}, byEmail); got != "mem-42" {
		t.Fatalf("mapped member actorRef = %q, want mem-42", got)
	}
	unmappedWant := "u:" + redact.Hash("noid@example.com")
	if got := s.actorRef(usageEvent{UserEmail: "noid@example.com"}, byEmail); got != unmappedWant {
		t.Fatalf("member with empty ID actorRef = %q, want %q", got, unmappedWant)
	}

	s.attributeEmail = true
	if got := s.actorRef(usageEvent{UserEmail: "alice@example.com"}, byEmail); got != "alice@example.com" {
		t.Fatalf("attributeEmail actorRef = %q, want alice@example.com", got)
	}
}

func TestBudgetFindingThresholdsAndFallbacksP68(t *testing.T) {
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixedNow }

	zero := 0.0
	neg := -10.0
	hundred := 100.0

	if _, ok := s.budgetFinding(spendEntry{UserID: "u1", OverallSpendCents: 9000, MonthlyLimitDollars: nil}); ok {
		t.Fatal("expected nil MonthlyLimitDollars to skip finding")
	}
	if _, ok := s.budgetFinding(spendEntry{UserID: "u1", OverallSpendCents: 9000, MonthlyLimitDollars: &zero}); ok {
		t.Fatal("expected zero MonthlyLimitDollars to skip finding")
	}
	if _, ok := s.budgetFinding(spendEntry{UserID: "u1", OverallSpendCents: 9000, MonthlyLimitDollars: &neg}); ok {
		t.Fatal("expected negative MonthlyLimitDollars to skip finding")
	}
	if _, ok := s.budgetFinding(spendEntry{UserID: "u1", OverallSpendCents: 7999, MonthlyLimitDollars: &hundred}); ok {
		t.Fatal("expected below 80% spend to skip finding")
	}

	warn, ok := s.budgetFinding(spendEntry{
		UserID:              "",
		Email:               "dev@example.com",
		Role:                "member",
		SpendCents:          5000,
		OverallSpendCents:   8000,
		MonthlyLimitDollars: &hundred,
	})
	if !ok {
		t.Fatal("expected 80% spend to produce warning finding")
	}
	if warn.Severity != model.SeverityMedium || !strings.Contains(warn.Title, "approaching") {
		t.Fatalf("warn finding = %+v, want Medium approaching", warn)
	}
	if warn.SubjectRef != redact.Hash("dev@example.com") {
		t.Fatalf("warn SubjectRef = %q, want email hash", warn.SubjectRef)
	}

	over, ok := s.budgetFinding(spendEntry{
		UserID:              "u-over",
		Email:               "over@example.com",
		OverallSpendCents:   12500,
		MonthlyLimitDollars: &hundred,
	})
	if !ok {
		t.Fatal("expected 125% spend to produce high finding")
	}
	if over.Severity != model.SeverityHigh || !strings.Contains(over.Title, "over") || over.SubjectRef != "u-over" {
		t.Fatalf("over finding = %+v, want High over u-over", over)
	}
	if !over.OccurredAt.Equal(fixedNow) {
		t.Fatalf("OccurredAt = %v, want %v", over.OccurredAt, fixedNow)
	}
}

func TestGatherPaginationTruncationCoverageFindingsP68(t *testing.T) {
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixedNow }
	s.doer = p68FuncDoer(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case membersPath:
			return p68HTTPResp(200, `{"teamMembers":[]}`), nil
		case usagePath:
			return p68HTTPResp(200, `{"usageEvents":[{"timestamp":"1780272000000","model":"claude-3.7","isChargeable":false,"chargedCents":10}],"pagination":{"hasNextPage":true}}`), nil
		case spendPath:
			return p68HTTPResp(200, `{"teamMemberSpend":[{"userId":"u1","overallSpendCents":100,"monthlyLimitDollars":100}],"totalPages":3}`), nil
		case auditPath:
			return p68HTTPResp(200, `{"events":[{"event_id":"","event_type":"skip"},{"event_id":"ev-1","timestamp":"bad-ts","event_type":""}],"pagination":{"hasNextPage":true}}`), nil
		default:
			return p68HTTPResp(404, `{"error":"not found"}`), nil
		}
	})
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":   "cursor-test-key",
		"max_pages": "2",
		"page_size": "5",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p68Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}

	healthSurfaces := map[string]bool{}
	auditCount := 0
	for _, o := range sink.obs {
		f, ok := o.(model.FindingReport)
		if !ok {
			continue
		}
		if f.Kind == "health" && f.SubjectKind == subjectSurface && f.Severity == model.SeverityLow {
			healthSurfaces[f.SubjectRef] = true
		}
		if f.SubjectKind == subjectAudit {
			auditCount++
			if f.Title != "Cursor audit: event" {
				t.Fatalf("audit default title = %q, want Cursor audit: event", f.Title)
			}
			if !f.OccurredAt.Equal(fixedNow) {
				t.Fatalf("audit fallback OccurredAt = %v, want %v", f.OccurredAt, fixedNow)
			}
		}
	}
	for _, want := range []string{"Usage Events", "Spend", "Audit Logs"} {
		if !healthSurfaces[want] {
			t.Fatalf("missing partial coverage health finding for %q; got %v", want, healthSurfaces)
		}
	}
	if auditCount != 2 {
		t.Fatalf("audit findings = %d, want 2 (1 per page, empty event_id skipped)", auditCount)
	}
}

func TestClientErrorAndContextCancellationPathsP68(t *testing.T) {
	if isUnavailable(nil) {
		t.Fatal("isUnavailable(nil) = true, want false")
	}
	if !isUnavailable(errors.New("cursor: GET /teams/members: status 403: forbidden")) {
		t.Fatal("expected status 403 to be unavailable")
	}
	if !isUnavailable(errors.New("cursor: GET /teams/audit-logs: status 404: not found")) {
		t.Fatal("expected status 404 to be unavailable")
	}
	if isUnavailable(errors.New("cursor: POST /teams/spend: status 500: boom")) {
		t.Fatal("expected status 500 not to be unavailable")
	}

	c := newClient("https://api.cursor.com/", "secret-key-p68", p68FuncDoer(func(req *http.Request) (*http.Response, error) {
		user, pass, ok := req.BasicAuth()
		if !ok || user != "secret-key-p68" || pass != "" {
			t.Fatalf("BasicAuth = (%q, %q, %v), want key username and empty password", user, pass, ok)
		}
		switch req.URL.Path {
		case "/drain":
			return p68HTTPResp(200, `{"ignored":true}`), nil
		case "/badjson":
			return p68HTTPResp(200, `{invalid`), nil
		default:
			return p68HTTPResp(502, `upstream error echoing secret-key-p68`), nil
		}
	}))

	if err := c.getJSON(context.Background(), "/drain", nil, nil); err != nil {
		t.Fatalf("nil out drain returned error: %v", err)
	}
	var decoded map[string]any
	if err := c.getJSON(context.Background(), "/badjson", nil, &decoded); err == nil || !strings.Contains(err.Error(), "decode /badjson") {
		t.Fatalf("bad JSON err = %v, want decode error", err)
	}
	err := c.postJSON(context.Background(), "/fail", map[string]string{"k": "v"}, &decoded)
	if err == nil || !strings.Contains(err.Error(), "status 502") || strings.Contains(err.Error(), "secret-key-p68") {
		t.Fatalf("502 error = %v, want status 502 without secret", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	s := New()
	s.client = c
	sink := &p68Sink{}
	if err := s.gatherUsage(canceled, sink, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("gatherUsage canceled = %v, want context.Canceled", err)
	}
	if err := s.gatherSpend(canceled, sink); !errors.Is(err, context.Canceled) {
		t.Fatalf("gatherSpend canceled = %v, want context.Canceled", err)
	}
	if err := s.gatherAudit(canceled, sink); !errors.Is(err, context.Canceled) {
		t.Fatalf("gatherAudit canceled = %v, want context.Canceled", err)
	}
}
