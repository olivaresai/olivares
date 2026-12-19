// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openrouter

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

type p33Sink struct {
	obs     []model.Observation
	failAt  int
	failErr error
}

func (s *p33Sink) Emit(_ context.Context, o model.Observation) error {
	if s.failErr != nil && len(s.obs) >= s.failAt {
		return s.failErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestPerMTokPricingAndCapabilitiesP33(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{
		{"", 0},
		{"   ", 0},
		{"0", 0},
		{"-0.01", 0},
		{"NaN", 0},
		{"Inf", 0},
		{"+Infinity", 0},
		{"1e308", 0}, // overflows on *1e6
		{"not-a-number", 0},
		{"0.000003", 3},
	}
	for _, tc := range cases {
		if got := perMTok(tc.in); got != tc.want {
			t.Fatalf("perMTok(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	if _, ok := pricingFrom(nil, "2026-12-01"); ok {
		t.Fatal("nil pricing should return ok=false")
	}
	if _, ok := pricingFrom(&pricing{Prompt: "0", Completion: "0"}, "2026-12-01"); ok {
		t.Fatal("zero pricing should return ok=false")
	}
	pc, ok := pricingFrom(&pricing{Prompt: "0.000001", Completion: "0"}, "2026-12-01")
	if !ok || pc.InputPerMTokUSD != 1 || pc.OutputPerMTokUSD != 0 || pc.Currency != "USD" {
		t.Fatalf("pricingFrom prompt-only = %+v ok=%v", pc, ok)
	}

	caps := capabilitiesFor([]string{" TOOLS ", "response_format", "include_reasoning"})
	if len(caps) != 4 {
		t.Fatalf("capabilitiesFor fallback flags = %v, want 4 caps", caps)
	}
	caps2 := capabilitiesFor([]string{"structured_outputs", "reasoning"})
	if len(caps2) != 3 {
		t.Fatalf("capabilitiesFor primary flags = %v, want 3 caps", caps2)
	}
}

func TestIsUnavailableAccountDetailAndHelpersP33(t *testing.T) {
	if !isUnavailable(&modelprovider.APIError{Status: 401}) {
		t.Fatal("401 should be unavailable")
	}
	if !isUnavailable(&modelprovider.APIError{Status: 403}) {
		t.Fatal("403 should be unavailable")
	}
	if !isUnavailable(&modelprovider.APIError{Status: 404}) {
		t.Fatal("404 should be unavailable")
	}
	if isUnavailable(&modelprovider.APIError{Status: 500}) {
		t.Fatal("500 should not be unavailable")
	}
	if !isUnavailable(errors.New("upstream returned status 403 forbidden")) {
		t.Fatal("string status 403 should be unavailable")
	}
	if isUnavailable(errors.New("upstream returned status 502")) {
		t.Fatal("string status 502 should not be unavailable")
	}

	lim := 100.0
	rem := 5.0
	detail := accountDetail(keyData{
		IsFreeTier:     true,
		Usage:          95,
		Limit:          &lim,
		LimitRemaining: &rem,
		RateLimit:      &rateLimit{Requests: 60, Interval: "10s"},
	})
	for _, want := range []string{"is_free_tier=true", "usage_usd=95", "limit_usd=100", "limit_remaining_usd=5", "rate_limit=60/10s"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("accountDetail %q missing %q", detail, want)
		}
	}
	if got := floatPtr(nil); got != "unset" {
		t.Fatalf("floatPtr(nil) = %q, want unset", got)
	}
	if !unixTime(0).IsZero() || unixTime(1700000000).Unix() != 1700000000 {
		t.Fatal("unixTime mismatch")
	}
	if got := firstNonEmpty("  ", " ok ", "later"); got != "ok" {
		t.Fatalf("firstNonEmpty = %q, want ok", got)
	}
	if got := firstNonEmpty("", " "); got != "" {
		t.Fatalf("firstNonEmpty empty = %q", got)
	}
}

func TestAccountPostureAndPolicyGatherViaHTTPP33(t *testing.T) {
	var keyBody string
	var keyStatus int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/key":
			if keyStatus != 0 {
				w.WriteHeader(keyStatus)
				return
			}
			_, _ = w.Write([]byte(keyBody))
		case "/models":
			_, _ = w.Write([]byte(`{"data":[
				{"id":"","name":"SkipMe"},
				{"id":"openai/gpt-4o","name":"GPT-4o","created":1700000000,"context_length":0,"top_provider":{"context_length":128000,"max_completion_tokens":4096},"pricing":{"prompt":"0.000005","completion":"0.000015"},"supported_parameters":["tools"]},
				{"id":"bad/denied-model","name":"Denied"}
			]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Exhausted credit + denied-reachable + approved-missing.
	keyStatus = 0
	keyBody = `{"data":{"usage":50,"limit":50,"limit_remaining":0}}`
	s := New()
	s.now = func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":        srv.URL,
		"api_key":         "test-key",
		"approved_models": "openai/gpt-4o, stale/missing-model",
		"denied_models":   "bad/denied-model",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p33Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather exhausted: %v", err)
	}
	if len(sink.obs) != 4 {
		t.Fatalf("expected 4 findings (account + denied + approved-missing + summary), got %d", len(sink.obs))
	}
	acc, ok := sink.obs[0].(model.FindingReport)
	if !ok || acc.Severity != model.SeverityLow || !strings.Contains(acc.Title, "exhausted") {
		t.Fatalf("expected exhausted account finding, got %+v", sink.obs[0])
	}

	// Low credit (<=10% remaining).
	keyBody = `{"data":{"usage":95,"limit":100,"limit_remaining":5}}`
	sinkLow := &p33Sink{}
	if err := s.gatherAccount(context.Background(), sinkLow); err != nil {
		t.Fatalf("gatherAccount low: %v", err)
	}
	accLow := sinkLow.obs[0].(model.FindingReport)
	if accLow.Severity != model.SeverityLow || !strings.Contains(accLow.Title, "low") {
		t.Fatalf("expected low credit finding, got %+v", accLow)
	}

	// 403 emits unavailable finding instead of failing.
	keyStatus = http.StatusForbidden
	sink403 := &p33Sink{}
	if err := s.gatherAccount(context.Background(), sink403); err != nil {
		t.Fatalf("gatherAccount 403: %v", err)
	}
	if f := sink403.obs[0].(model.FindingReport); f.Severity != model.SeverityMedium {
		t.Fatalf("expected Medium unavailable finding, got %+v", f)
	}

	// 500 returns an error.
	keyStatus = http.StatusInternalServerError
	if err := s.gatherAccount(context.Background(), &p33Sink{}); err == nil {
		t.Fatal("expected error on HTTP 500")
	}

	// Live Snapshot populates TopProvider fallback ContextWindow and skips empty ID.
	cat, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot live: %v", err)
	}
	if len(cat.Models) != 2 || cat.Models[1].ContextWindow != 128000 || cat.Models[1].MaxOutputTokens != 4096 {
		t.Fatalf("Snapshot live models = %+v", cat.Models)
	}

	// Sink error propagation in gatherPolicy.
	wantErr := errors.New("sink boom")
	if err := s.gatherPolicy(context.Background(), &p33Sink{failAt: 0, failErr: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("gatherPolicy failAt=0 err = %v", err)
	}
	if err := s.gatherPolicy(context.Background(), &p33Sink{failAt: 1, failErr: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("gatherPolicy failAt=1 err = %v", err)
	}
}

func TestMeterCallOfflineSnapshotAndLifecycleP33(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource {
		t.Fatalf("Descriptor = %+v", d)
	}
	if s.clock().IsZero() {
		t.Fatal("default clock returned zero")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"approved_models": "openai/gpt-4o, both/model",
		"denied_models":   "both/model",
	}}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Offline Gather is a no-op; offline Snapshot returns declared models without pricing.
	sink := &p33Sink{}
	if err := s.Gather(context.Background(), sink); err != nil || len(sink.obs) != 0 {
		t.Fatalf("offline Gather = (%d obs, %v)", len(sink.obs), err)
	}
	cat, err := s.Snapshot(context.Background())
	if err != nil || len(cat.Models) != len(declaredModels) {
		t.Fatalf("offline Snapshot = (%d models, %v)", len(cat.Models), err)
	}
	for _, m := range cat.Models {
		if m.Pricing != nil {
			t.Fatalf("offline model %q should not carry pricing", m.Ref)
		}
	}

	// MeterCall: deny wins over allow, negative tokens clamped, negative cost -> 0, zero time -> clock.
	csDenied, vDenied := s.MeterCall("both/model", "user:alice", -10, -5, -1.5, time.Time{})
	if vDenied != VerdictDenied || csDenied.InputTokens != 0 || csDenied.OutputTokens != 0 || csDenied.CostMicroUSD != 0 {
		t.Fatalf("MeterCall denied = (%+v, %q)", csDenied, vDenied)
	}
	csUnapp, vUnapp := s.MeterCall("other/model", "", 100, 50, 0.0125, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if vUnapp != VerdictUnapproved || csUnapp.CostMicroUSD != 12500 {
		t.Fatalf("MeterCall unapproved = (%+v, %q)", csUnapp, vUnapp)
	}
	_, vApp := s.MeterCall("openai/gpt-4o", "user:bob", 10, 20, 0.001, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if vApp != VerdictApproved {
		t.Fatalf("expected VerdictApproved, got %q", vApp)
	}
}
