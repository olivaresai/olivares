// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gemini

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

type p65GemDoer struct {
	fn func(*http.Request) (*http.Response, error)
}

func (d *p65GemDoer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

type p65GemSink struct {
	obs      []model.Observation
	failAt   int
	failWith error
}

func (s *p65GemSink) Emit(_ context.Context, o model.Observation) error {
	if s.failAt > 0 && len(s.obs)+1 == s.failAt {
		return s.failWith
	}
	s.obs = append(s.obs, o)
	return nil
}

func p65GemResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestOpenDefaultsOfflineSnapshotAndGatherNoOpP65(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 4 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	at := time.Date(2026, 6, 15, 8, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at }

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":  "https://gemini.example.test",
		"max_pages": "3",
	}}); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if s.baseURL != "https://gemini.example.test" || s.maxPages != 3 {
		t.Errorf("unexpected config: baseURL=%q maxPages=%d", s.baseURL, s.maxPages)
	}

	sink := &p65GemSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather without usage_url failed: %v", err)
	}
	if len(sink.obs) != 0 {
		t.Errorf("expected 0 observations without usage_url, got %d", len(sink.obs))
	}

	cat, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("offline Snapshot failed: %v", err)
	}
	if cat.Provider.Ref != modelprovider.ProviderGoogle || !cat.CapturedAt.Equal(at) {
		t.Errorf("unexpected catalog header: %+v", cat)
	}
	if len(cat.Models) != len(declaredModelIDs) {
		t.Errorf("expected %d declared models, got %d", len(declaredModelIDs), len(cat.Models))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

func TestPricingForTrimPrefixBuildModelAndContainsMethodP65(t *testing.T) {
	if got := trimModelPrefix("models/gemini-2.5-pro"); got != "gemini-2.5-pro" {
		t.Errorf("trimModelPrefix = %q", got)
	}
	if got := trimModelPrefix("gemini-2.5-flash"); got != "gemini-2.5-flash" {
		t.Errorf("trimModelPrefix no-prefix = %q", got)
	}
	if !containsMethod([]string{"generateContent", "streamGenerateContent"}, "streamGenerateContent") {
		t.Errorf("expected containsMethod true")
	}
	if containsMethod([]string{"generateContent"}, "streamGenerateContent") {
		t.Errorf("expected containsMethod false")
	}

	cases := []struct {
		id     string
		wantIn float64
		wantOK bool
	}{
		{"gemini-2.5-pro-preview-06-05", 1.25, true},
		{"gemini-2.5-flash", 0.30, true},
		{"gemini-2.5-flash-lite", 0.10, true},
		{"gemini-2.0-flash-001", 0.10, true},
		{"gemini-1.5-pro-002", 1.25, true},
		{"gemini-1.5-flash-8b", 0.075, true},
		{"gemma-3-27b", 0, false},
	}
	for _, tc := range cases {
		p, _, _, ok := pricingFor(tc.id)
		if ok != tc.wantOK || (ok && p.InputPerMTokUSD != tc.wantIn) {
			t.Errorf("pricingFor(%q) = (in=%v, ok=%v), want (in=%v, ok=%v)", tc.id, p.InputPerMTokUSD, ok, tc.wantIn, tc.wantOK)
		}
	}

	withStream := buildModel("gemini-2.5-pro", "Gemini 2.5 Pro", 1048576, 65536, []string{"generateContent", "streamGenerateContent"})
	if withStream.Pricing == nil || !withStream.HasCapability(modelprovider.CapStreaming) || withStream.ContextWindow != 1048576 || withStream.MaxOutputTokens != 65536 {
		t.Errorf("unexpected streaming buildModel: %+v", withStream)
	}

	noStreamUnknown := buildModel("custom-experimental", "Custom", 8192, 2048, []string{"generateContent"})
	if noStreamUnknown.Pricing != nil || noStreamUnknown.HasCapability(modelprovider.CapStreaming) {
		t.Errorf("unexpected unknown non-streaming buildModel: %+v", noStreamUnknown)
	}
}

func TestParseTimeAndCostSampleP65(t *testing.T) {
	if !parseTime("").IsZero() {
		t.Errorf("expected zero time for empty string")
	}
	if !parseTime("not-rfc3339").IsZero() {
		t.Errorf("expected zero time for invalid string")
	}
	parsed := parseTime("2026-06-15T10:30:00+02:00")
	want := time.Date(2026, 6, 15, 8, 30, 0, 0, time.UTC)
	if !parsed.Equal(want) || parsed.Location() != time.UTC {
		t.Errorf("parseTime = %v (%v), want %v UTC", parsed, parsed.Location(), want)
	}

	s := New()
	// gemini-2.5-flash: input $0.30/M, output $2.50/M, cache read $0.075/M.
	// 1M in + 1M out + 1M cached = $0.30 + $2.50 + $0.075 = $2.875 = 2_875_000 micro-USD.
	cs := s.costSample(usageResult{
		Model:             "gemini-2.5-flash",
		InputTokens:       1_000_000,
		OutputTokens:      1_000_000,
		CachedInputTokens: 1_000_000,
	}, want)
	if cs.ProviderRef != modelprovider.ProviderGoogle || cs.CostMicroUSD != 2_875_000 || !cs.OccurredAt.Equal(want) {
		t.Errorf("unexpected priced CostSample: %+v", cs)
	}

	unpriced := s.costSample(usageResult{
		Model:        "unknown-gemini-variant",
		InputTokens:  500_000,
		OutputTokens: 500_000,
	}, want)
	if unpriced.CostMicroUSD != 0 {
		t.Errorf("expected 0 cost for unknown model, got %d", unpriced.CostMicroUSD)
	}
}

func TestGatherUsageExportSkipsEmptyAndHandlesErrorsP65(t *testing.T) {
	s := New()
	s.doer = &p65GemDoer{fn: func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/exports/usage" {
			return p65GemResp(http.StatusNotFound, `{}`), nil
		}
		return p65GemResp(http.StatusOK, `{"data":[
			{"occurred_at":"2026-06-15T12:00:00Z","results":[
				{"model":"","input_tokens":100},
				{"model":"gemini-2.0-flash","input_tokens":1000000,"output_tokens":1000000,"cached_input_tokens":0},
				{"model":"unmapped-model","input_tokens":500,"output_tokens":200}
			]}
		]}`), nil
	}}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":   "gem-key",
		"usage_url": "/exports/usage",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p65GemSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("expected 2 CostSamples (empty model skipped), got %d", len(sink.obs))
	}
	cs0, ok := sink.obs[0].(model.CostSample)
	if !ok || cs0.CostMicroUSD != 500_000 {
		t.Errorf("unexpected first CostSample: %+v", sink.obs[0])
	}
	cs1, ok := sink.obs[1].(model.CostSample)
	if !ok || cs1.CostMicroUSD != 0 {
		t.Errorf("unexpected second CostSample: %+v", sink.obs[1])
	}

	// Sink failure propagates.
	sinkErr := errors.New("sink broken")
	if err := s.Gather(context.Background(), &p65GemSink{failAt: 2, failWith: sinkErr}); !errors.Is(err, sinkErr) {
		t.Errorf("expected sink error, got %v", err)
	}

	// Transport error propagates.
	netErr := errors.New("usage endpoint down")
	s.doer = &p65GemDoer{fn: func(*http.Request) (*http.Response, error) {
		return nil, netErr
	}}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":   "gem-key",
		"usage_url": "/exports/usage",
	}}); err != nil {
		t.Fatalf("re-Open: %v", err)
	}
	if err := s.Gather(context.Background(), &p65GemSink{}); !errors.Is(err, netErr) {
		t.Errorf("expected transport error, got %v", err)
	}
}

func TestLiveSnapshotPaginationAndTransportErrorP65(t *testing.T) {
	var tokens []string
	s := New()
	s.now = func() time.Time { return time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC) }
	s.doer = &p65GemDoer{fn: func(req *http.Request) (*http.Response, error) {
		tok := req.URL.Query().Get("pageToken")
		tokens = append(tokens, tok)
		if tok == "" {
			return p65GemResp(http.StatusOK, `{"models":[
				{"name":"models/gemini-2.5-pro","displayName":"Gemini 2.5 Pro","inputTokenLimit":1000000,"outputTokenLimit":65536,"supportedGenerationMethods":["generateContent","streamGenerateContent"]}
			],"nextPageToken":"page-2"}`), nil
		}
		return p65GemResp(http.StatusOK, `{"models":[
			{"name":"models/gemini-1.5-flash","displayName":"Gemini 1.5 Flash","inputTokenLimit":1000000,"outputTokenLimit":8192,"supportedGenerationMethods":["generateContent"]}
		],"nextPageToken":""}`), nil
	}}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":   "gem-live-key",
		"max_pages": "4",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	cat, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("live Snapshot: %v", err)
	}
	if len(tokens) != 2 || tokens[0] != "" || tokens[1] != "page-2" {
		t.Errorf("unexpected pageTokens: %v", tokens)
	}
	if len(cat.Models) != 2 {
		t.Fatalf("expected 2 models, got %d", len(cat.Models))
	}
	if cat.Models[0].Ref != "gemini-2.5-pro" || !cat.Models[0].HasCapability(modelprovider.CapStreaming) {
		t.Errorf("unexpected model[0]: %+v", cat.Models[0])
	}
	if cat.Models[1].Ref != "gemini-1.5-flash" || cat.Models[1].HasCapability(modelprovider.CapStreaming) {
		t.Errorf("unexpected model[1]: %+v", cat.Models[1])
	}

	// Transport error propagates from Snapshot.
	netErr := errors.New("models API unreachable")
	s.doer = &p65GemDoer{fn: func(*http.Request) (*http.Response, error) {
		return nil, netErr
	}}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "gem-live-key"}}); err != nil {
		t.Fatalf("re-Open: %v", err)
	}
	if _, err := s.Snapshot(context.Background()); !errors.Is(err, netErr) {
		t.Errorf("expected transport error, got %v", err)
	}
}
