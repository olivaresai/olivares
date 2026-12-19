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

func TestTrimModelPrefixAndContainsMethodTable(t *testing.T) {
	trimCases := []struct {
		in   string
		want string
	}{
		{"models/gemini-2.5-pro", "gemini-2.5-pro"},
		{"gemini-2.5-flash", "gemini-2.5-flash"},
		{"models/models/nested", "models/nested"},
		{"", ""},
	}
	for _, tc := range trimCases {
		if got := trimModelPrefix(tc.in); got != tc.want {
			t.Errorf("trimModelPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	methodCases := []struct {
		name    string
		methods []string
		target  string
		want    bool
	}{
		{"nil-slice", nil, "streamGenerateContent", false},
		{"present", []string{"generateContent", "streamGenerateContent"}, "streamGenerateContent", true},
		{"absent", []string{"generateContent"}, "streamGenerateContent", false},
		{"case-sensitive", []string{"STREAMGENERATECONTENT"}, "streamGenerateContent", false},
	}
	for _, tc := range methodCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := containsMethod(tc.methods, tc.target); got != tc.want {
				t.Errorf("containsMethod(%v, %q) = %v, want %v", tc.methods, tc.target, got, tc.want)
			}
		})
	}
}

func TestBuildModelAndParseTimeTable(t *testing.T) {
	origBaseLen := len(geminiBaseCapabilities)

	m := buildModel("gemini-2.5-flash-001", "Gemini 2.5 Flash", 1048576, 65536, []string{"generateContent", "streamGenerateContent"})
	if m.ProviderRef != modelprovider.ProviderGoogle || m.Ref != "gemini-2.5-flash-001" {
		t.Fatalf("unexpected model identity: %+v", m)
	}
	if m.Pricing == nil || m.Pricing.InputPerMTokUSD != 0.30 || m.Pricing.OutputPerMTokUSD != 2.50 {
		t.Fatalf("unexpected flash pricing: %+v", m.Pricing)
	}
	if !m.HasCapability(modelprovider.CapStreaming) || !m.HasCapability(modelprovider.CapBatch) {
		t.Fatalf("missing expected capabilities: %+v", m.Capabilities)
	}
	if len(geminiBaseCapabilities) != origBaseLen {
		t.Fatal("buildModel mutated geminiBaseCapabilities")
	}

	timeCases := []struct {
		name     string
		in       string
		wantZero bool
		wantHour int
	}{
		{"empty", "", true, 0},
		{"malformed", "not-rfc3339", true, 0},
		{"offset-converted-to-utc", "2026-06-01T05:00:00+02:00", false, 3},
	}
	for _, tc := range timeCases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseTime(tc.in)
			if got.IsZero() != tc.wantZero {
				t.Fatalf("parseTime(%q).IsZero() = %v, want %v", tc.in, got.IsZero(), tc.wantZero)
			}
			if !tc.wantZero && (got.Location() != time.UTC || got.Hour() != tc.wantHour) {
				t.Errorf("parseTime(%q) = %v, want UTC hour %d", tc.in, got, tc.wantHour)
			}
		})
	}
}

func TestCostSamplePricingFamilies(t *testing.T) {
	s := New()
	occurred := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		row      usageResult
		wantCost int64
		wantIn   int64
		wantOut  int64
	}{
		{
			name:     "gemini-2.5-flash",
			row:      usageResult{Model: "gemini-2.5-flash", InputTokens: 1000, CachedInputTokens: 0, OutputTokens: 1000},
			wantCost: 2800, // 1000*0.30 + 1000*2.50
			wantIn:   1000,
			wantOut:  1000,
		},
		{
			name:     "gemini-2.0-flash",
			row:      usageResult{Model: "gemini-2.0-flash", InputTokens: 1000, CachedInputTokens: 0, OutputTokens: 1000},
			wantCost: 500, // 1000*0.10 + 1000*0.40
			wantIn:   1000,
			wantOut:  1000,
		},
		{
			name:     "unknown-model-zero-cost",
			row:      usageResult{Model: "gemini-unknown-9", InputTokens: 500, OutputTokens: 200},
			wantCost: 0,
			wantIn:   500,
			wantOut:  200,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cs := s.costSample(tc.row, occurred)
			if cs.CostMicroUSD != tc.wantCost || cs.InputTokens != tc.wantIn || cs.OutputTokens != tc.wantOut {
				t.Errorf("costSample = %+v, want cost=%d in=%d out=%d", cs, tc.wantCost, tc.wantIn, tc.wantOut)
			}
		})
	}
}

type stubDoerFunc func(*http.Request) (*http.Response, error)

func (f stubDoerFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

func TestSnapshotPaginationBoundAndError(t *testing.T) {
	t.Run("paginates-and-honors-max-pages", func(t *testing.T) {
		calls := 0
		s := New()
		s.now = fixedClock
		s.doer = stubDoerFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				body := `{"models":[{"name":"models/gemini-2.5-pro","displayName":"Pro"}],"nextPageToken":"tok-2"}`
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
			}
			if req.URL.Query().Get("pageToken") != "tok-2" {
				t.Errorf("expected pageToken=tok-2, got %q", req.URL.Query().Get("pageToken"))
			}
			body := `{"models":[{"name":"models/gemini-2.5-flash","displayName":"Flash"}],"nextPageToken":"tok-3"}`
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
		})
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"api_key":   "test-key",
			"base_url":  "https://custom.googleapis.invalid",
			"max_pages": "2",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		cat, err := s.Snapshot(context.Background())
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		if calls != 2 || len(cat.Models) != 2 || cat.Provider.BaseURL != "https://custom.googleapis.invalid" {
			t.Fatalf("calls=%d models=%d baseURL=%q", calls, len(cat.Models), cat.Provider.BaseURL)
		}
	})

	t.Run("propagates-http-error", func(t *testing.T) {
		s := New()
		s.doer = stubDoerFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader("err")), Header: http.Header{}}, nil
		})
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "test-key"}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, err := s.Snapshot(context.Background()); err == nil {
			t.Fatal("expected Snapshot error on HTTP 500")
		}
	})
}

type failingGeminiSink struct{ err error }

func (f failingGeminiSink) Emit(_ context.Context, _ model.Observation) error { return f.err }

func TestGatherEdgeCasesAndClose(t *testing.T) {
	s := New()
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Skips aggregate rows with empty model name.
	s.doer = stubDoerFunc(func(req *http.Request) (*http.Response, error) {
		body := `{"data":[{"occurred_at":"2026-06-01T00:00:00Z","results":[
			{"model":"","input_tokens":100,"output_tokens":50},
			{"model":"gemini-2.0-flash","input_tokens":1000,"output_tokens":1000}
		]}]}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":   "test-key",
		"usage_url": "/usage/export",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &captureSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("expected 1 observation (blank model skipped), got %d", len(sink.obs))
	}

	// Propagates sink Emit error.
	wantErr := errors.New("sink boom")
	if err := s.Gather(context.Background(), failingGeminiSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}

	// Propagates canceled context.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, sink); err == nil {
		t.Fatal("expected error for canceled context")
	}
}
