// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openrouter

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p63OpenRouterDoer func(*http.Request) (*http.Response, error)

func (f p63OpenRouterDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

type p63OpenRouterSink struct {
	findings []model.FindingReport
	err      error
}

func (s *p63OpenRouterSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if f, ok := obs.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func p63ORResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestOpenRouterPricingCapabilitiesAndHelpersP63(t *testing.T) {
	// perMTok guards against NaN, Inf, overflow, negative, zero, and blank
	for _, bad := range []string{"", "   ", "0", "-0.001", "NaN", "Inf", "+Infinity", "1e308", "abc"} {
		if got := perMTok(bad); got != 0 {
			t.Errorf("perMTok(%q) = %v, want 0", bad, got)
		}
	}
	if got := perMTok("0.000003"); got != 3 {
		t.Fatalf("perMTok(0.000003) = %v, want 3", got)
	}

	if _, ok := pricingFrom(nil, "2026-07-01"); ok {
		t.Fatal("pricingFrom(nil) = ok, want false")
	}
	if _, ok := pricingFrom(&pricing{Prompt: "0", Completion: "0"}, "2026-07-01"); ok {
		t.Fatal("pricingFrom(zero) = ok, want false")
	}
	pc, ok := pricingFrom(&pricing{Prompt: "0.000002", Completion: "0.000006"}, "2026-07-01")
	if !ok || pc.InputPerMTokUSD != 2 || pc.OutputPerMTokUSD != 6 || pc.Currency != "USD" || pc.AsOf != "2026-07-01" {
		t.Fatalf("pricingFrom(valid) = (%+v, %v)", pc, ok)
	}

	// capabilitiesFor fallback aliases (response_format, include_reasoning)
	caps := capabilitiesFor([]string{"TOOLS", " response_format ", "include_reasoning"})
	if len(caps) != 4 {
		t.Fatalf("capabilitiesFor = %v, want 4 capabilities", caps)
	}

	// accountDetail, floatPtr, unixTime, firstNonEmpty, isUnavailable
	lim := 100.0
	rem := 25.5
	detail := accountDetail(keyData{
		IsFreeTier:     false,
		Usage:          74.5,
		Limit:          &lim,
		LimitRemaining: &rem,
		RateLimit:      &rateLimit{Requests: 200, Interval: "10s"},
	})
	if !strings.Contains(detail, "limit_usd=100") || !strings.Contains(detail, "rate_limit=200/10s") {
		t.Fatalf("accountDetail = %q", detail)
	}
	if got := floatPtr(nil); got != "unset" {
		t.Fatalf("floatPtr(nil) = %q, want unset", got)
	}
	if !unixTime(0).IsZero() || unixTime(1700000000).Location() != time.UTC {
		t.Fatal("unixTime mismatch")
	}
	if got := firstNonEmpty("  ", "alpha", "beta"); got != "alpha" {
		t.Fatalf("firstNonEmpty = %q, want alpha", got)
	}
	if !isUnavailable(&modelprovider.APIError{Status: 401}) || !isUnavailable(errors.New("status 404")) || isUnavailable(errors.New("status 500")) {
		t.Fatal("isUnavailable mismatch")
	}
}

func TestOpenRouterModelPolicyEvaluationP63(t *testing.T) {
	// Empty policy approves everything and reports not configured
	empty := newModelPolicy("", "  ")
	if empty.configured() {
		t.Fatal("empty policy reported configured=true")
	}
	if got := empty.evaluate("any/model"); got != VerdictApproved {
		t.Fatalf("empty evaluate = %q, want approved", got)
	}

	// Deny wins over allow, case-insensitive and whitespace-trimmed
	pol := newModelPolicy("Anthropic/Claude-Sonnet-4, openai/gpt-4o", "openai/gpt-4o, bad/model")
	if !pol.configured() {
		t.Fatal("populated policy reported configured=false")
	}
	if got := pol.evaluate("  anthropic/claude-sonnet-4 "); got != VerdictApproved {
		t.Fatalf("approved model verdict = %q, want approved", got)
	}
	if got := pol.evaluate("OPENAI/GPT-4O"); got != VerdictDenied {
		t.Fatalf("deny-overrides-allow verdict = %q, want denied", got)
	}
	if got := pol.evaluate("google/gemini-2.5-pro"); got != VerdictUnapproved {
		t.Fatalf("unlisted model verdict = %q, want unapproved", got)
	}
}

func TestOpenRouterMeterCallAndClampingP63(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 14, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"approved_models": "anthropic/claude-sonnet-4",
		"denied_models":   "evil/model",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	cs, verdict := src.MeterCall("anthropic/claude-sonnet-4", "user:alice", -10, 250, 0.0042, time.Time{})
	if verdict != VerdictApproved {
		t.Fatalf("verdict = %q, want approved", verdict)
	}
	if cs.InputTokens != 0 || cs.OutputTokens != 250 || cs.CostMicroUSD != 4200 || cs.CostType != costTypeOpenRouter {
		t.Fatalf("unexpected CostSample: %+v", cs)
	}
	if cs.Provenance != model.ProvenanceBilled || !cs.OccurredAt.Equal(fixed) {
		t.Fatalf("unexpected provenance/time: %+v", cs)
	}

	csNeg, verdictNeg := src.MeterCall("evil/model", "", 100, -5, -1.5, fixed)
	if verdictNeg != VerdictDenied || csNeg.CostMicroUSD != 0 || csNeg.OutputTokens != 0 {
		t.Fatalf("negative clamp mismatch: cs=%+v verdict=%q", csNeg, verdictNeg)
	}
}

func TestOpenRouterSnapshotOfflineAndLiveCatalogP63(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 15, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }

	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 4 {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}

	// Offline Snapshot returns declared catalog with no pricing
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	cat, err := src.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot offline: %v", err)
	}
	if len(cat.Models) != len(declaredModels) || cat.Models[0].Pricing != nil {
		t.Fatalf("unexpected offline catalog: len=%d", len(cat.Models))
	}

	// Live Snapshot skips empty IDs, falls back to top_provider context length, sorts by Ref
	src.doer = p63OpenRouterDoer(func(r *http.Request) (*http.Response, error) {
		body := `{"data":[
			{"id":"","name":"ignored"},
			{"id":"z/model","name":"","created":1700000000,"context_length":0,"top_provider":{"context_length":64000,"max_completion_tokens":4096},"pricing":{"prompt":"0.000001","completion":"0.000002"},"supported_parameters":["tools","reasoning"]},
			{"id":"a/model","name":"Alpha","context_length":128000,"pricing":{"prompt":"0","completion":"0"}}
		]}`
		return p63ORResp(http.StatusOK, body), nil
	})
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":  "sk-" + "or-test",
		"base_url": "https://or.example.test/api/v1/",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}
	cat, err = src.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot live: %v", err)
	}
	if len(cat.Models) != 2 || cat.Models[0].Ref != "a/model" || cat.Models[1].Ref != "z/model" {
		t.Fatalf("unexpected sorted models: %+v", cat.Models)
	}
	if cat.Models[0].Pricing != nil {
		t.Fatalf("free model should have nil pricing: %+v", cat.Models[0].Pricing)
	}
	if cat.Models[1].DisplayName != "z/model" || cat.Models[1].ContextWindow != 64000 || cat.Models[1].MaxOutputTokens != 4096 || cat.Models[1].Pricing == nil {
		t.Fatalf("top_provider fallback / pricing mismatch: %+v", cat.Models[1])
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestOpenRouterGatherAccountPostureAndPolicyDriftP63(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }

	// Offline Gather emits nothing
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	sink := &p63OpenRouterSink{}
	if err := src.Gather(context.Background(), sink); err != nil || len(sink.findings) != 0 {
		t.Fatalf("offline Gather = (%v, %d findings)", err, len(sink.findings))
	}

	// Exhausted credit + denied-reachable + approved-missing + summary
	src.doer = p63OpenRouterDoer(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/v1/auth/key":
			return p63ORResp(http.StatusOK, `{"data":{"usage":10.0,"limit":10.0,"limit_remaining":0.0}}`), nil
		case "/api/v1/models":
			return p63ORResp(http.StatusOK, `{"data":[{"id":"bad/reachable","name":"Bad"}]}`), nil
		default:
			return p63ORResp(http.StatusNotFound, `{}`), nil
		}
	})
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":         "sk-" + "or-live",
		"approved_models": "missing/approved",
		"denied_models":   "bad/reachable",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}
	sink = &p63OpenRouterSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather live: %v", err)
	}
	// Expect: 1 account exhausted + 1 denied-reachable + 1 approved-missing + 1 summary = 4 findings
	if len(sink.findings) != 4 {
		t.Fatalf("len(findings) = %d, want 4: %+v", len(sink.findings), sink.findings)
	}
	if sink.findings[0].Severity != model.SeverityLow || !strings.Contains(sink.findings[0].Title, "exhausted") {
		t.Fatalf("finding[0] = %+v, want exhausted Low", sink.findings[0])
	}
	if sink.findings[1].Severity != model.SeverityHigh || sink.findings[1].SubjectRef != "denied/bad/reachable" {
		t.Fatalf("finding[1] = %+v, want denied High", sink.findings[1])
	}
	if sink.findings[2].Severity != model.SeverityLow || sink.findings[2].SubjectRef != "approved-missing/missing/approved" {
		t.Fatalf("finding[2] = %+v, want approved-missing Low", sink.findings[2])
	}
	if sink.findings[3].SubjectRef != "summary" {
		t.Fatalf("finding[3] = %+v, want summary", sink.findings[3])
	}

	// 403 on /auth/key degrades to medium posture finding without failing Gather
	src.doer = p63OpenRouterDoer(func(r *http.Request) (*http.Response, error) {
		return p63ORResp(http.StatusForbidden, `{}`), nil
	})
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "sk-" + "or-live"}}); err != nil {
		t.Fatalf("Open 403: %v", err)
	}
	sink = &p63OpenRouterSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather 403 degrade: %v", err)
	}
	if len(sink.findings) != 1 || sink.findings[0].Severity != model.SeverityMedium {
		t.Fatalf("expected 1 Medium unavailable finding, got %+v", sink.findings)
	}
}
