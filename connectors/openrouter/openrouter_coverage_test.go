// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openrouter

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestModelPolicyEvaluateCoverage(t *testing.T) {
	tests := []struct {
		name           string
		approvedCSV    string
		deniedCSV      string
		wantConfigured bool
		modelID        string
		wantVerdict    PolicyVerdict
	}{
		{
			name:           "unconfigured_allows_all",
			approvedCSV:    " , ",
			deniedCSV:      "",
			wantConfigured: false,
			modelID:        "openai/gpt-4o",
			wantVerdict:    VerdictApproved,
		},
		{
			name:           "deny_wins_over_allow_case_insensitive",
			approvedCSV:    "OpenAI/GPT-4o",
			deniedCSV:      "  openai/gpt-4o ",
			wantConfigured: true,
			modelID:        "OPENAI/GPT-4O",
			wantVerdict:    VerdictDenied,
		},
		{
			name:           "allowlist_only_approves_listed",
			approvedCSV:    "anthropic/claude-sonnet-4",
			deniedCSV:      "",
			wantConfigured: true,
			modelID:        "anthropic/claude-sonnet-4",
			wantVerdict:    VerdictApproved,
		},
		{
			name:           "allowlist_only_flags_unlisted",
			approvedCSV:    "anthropic/claude-sonnet-4",
			deniedCSV:      "",
			wantConfigured: true,
			modelID:        "google/gemini-2.5-pro",
			wantVerdict:    VerdictUnapproved,
		},
		{
			name:           "denylist_only_approves_non_denied",
			approvedCSV:    "",
			deniedCSV:      "openai/gpt-4o",
			wantConfigured: true,
			modelID:        "anthropic/claude-opus-4",
			wantVerdict:    VerdictApproved,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := newModelPolicy(tc.approvedCSV, tc.deniedCSV)
			if p.configured() != tc.wantConfigured {
				t.Fatalf("configured() = %v, want %v", p.configured(), tc.wantConfigured)
			}
			if got := p.evaluate(tc.modelID); got != tc.wantVerdict {
				t.Errorf("evaluate(%q) = %q, want %q", tc.modelID, got, tc.wantVerdict)
			}
		})
	}
}

func TestCapabilitiesForCoverage(t *testing.T) {
	tests := []struct {
		name   string
		params []string
		want   []modelprovider.Capability
	}{
		{
			name:   "empty_always_includes_streaming",
			params: nil,
			want:   []modelprovider.Capability{modelprovider.CapStreaming},
		},
		{
			name:   "tools_and_response_format_and_include_reasoning",
			params: []string{" Tools ", "RESPONSE_FORMAT", "include_reasoning"},
			want: []modelprovider.Capability{
				modelprovider.CapStreaming,
				modelprovider.CapToolUse,
				modelprovider.CapStructuredOutputs,
				modelprovider.CapExtendedThinking,
			},
		},
		{
			name:   "structured_outputs_and_reasoning_no_duplicates",
			params: []string{"structured_outputs", "response_format", "reasoning", "include_reasoning"},
			want: []modelprovider.Capability{
				modelprovider.CapStreaming,
				modelprovider.CapStructuredOutputs,
				modelprovider.CapExtendedThinking,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := capabilitiesFor(tc.params)
			if len(got) != len(tc.want) {
				t.Fatalf("capabilitiesFor(%v) = %v, want %v", tc.params, got, tc.want)
			}
			for _, w := range tc.want {
				if !hasCap(got, w) {
					t.Errorf("missing capability %q in %v", w, got)
				}
			}
		})
	}
}

func TestPricingFromAndHelpersCoverage(t *testing.T) {
	t.Run("pricingFrom", func(t *testing.T) {
		tests := []struct {
			name    string
			in      *pricing
			wantOK  bool
			wantIn  float64
			wantOut float64
		}{
			{"nil", nil, false, 0, 0},
			{"both_zero", &pricing{Prompt: "0", Completion: "0"}, false, 0, 0},
			{"prompt_only", &pricing{Prompt: "0.000002", Completion: "0"}, true, 2.0, 0},
			{"completion_only", &pricing{Prompt: "", Completion: "0.00001"}, true, 0, 10.0},
			{"both_positive", &pricing{Prompt: "0.000003", Completion: "0.000015"}, true, 3.0, 15.0},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				pc, ok := pricingFrom(tc.in, "2026-07-12")
				if ok != tc.wantOK {
					t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
				}
				if !ok {
					return
				}
				if pc.InputPerMTokUSD != tc.wantIn || pc.OutputPerMTokUSD != tc.wantOut || pc.Currency != "USD" || pc.AsOf != "2026-07-12" {
					t.Errorf("pricing = %+v", pc)
				}
			})
		}
	})

	t.Run("scalar_helpers", func(t *testing.T) {
		if !unixTime(0).IsZero() {
			t.Error("unixTime(0) should be zero")
		}
		if got := unixTime(1700000000); got.Unix() != 1700000000 || got.Location() != time.UTC {
			t.Errorf("unixTime(1700000000) = %v", got)
		}
		if got := firstNonEmpty(" ", "\t", " hello ", "world"); got != "hello" {
			t.Errorf("firstNonEmpty = %q, want hello", got)
		}
		if got := firstNonEmpty("", " "); got != "" {
			t.Errorf("firstNonEmpty(empty) = %q, want empty", got)
		}
		if got := clampNonNeg(-5); got != 0 {
			t.Errorf("clampNonNeg(-5) = %d, want 0", got)
		}
		if got := clampNonNeg(42); got != 42 {
			t.Errorf("clampNonNeg(42) = %d, want 42", got)
		}
		if got := floatPtr(nil); got != "unset" {
			t.Errorf("floatPtr(nil) = %q, want unset", got)
		}
		v := 12.5
		if got := floatPtr(&v); got != "12.5" {
			t.Errorf("floatPtr(12.5) = %q, want 12.5", got)
		}
		detail := accountDetail(keyData{
			IsFreeTier: true,
			Usage:      1.25,
			Limit:      &v,
			RateLimit:  &rateLimit{Requests: 100, Interval: "10s"},
		})
		for _, sub := range []string{"is_free_tier=true", "usage_usd=1.25", "limit_usd=12.5", "limit_remaining_usd=unset", "rate_limit=100/10s"} {
			if !strings.Contains(detail, sub) {
				t.Errorf("accountDetail missing %q in %q", sub, detail)
			}
		}
	})
}

func TestIsUnavailableCoverage(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"api_401", &modelprovider.APIError{Status: 401}, true},
		{"api_403", &modelprovider.APIError{Status: 403}, true},
		{"api_404", &modelprovider.APIError{Status: 404}, true},
		{"api_500", &modelprovider.APIError{Status: 500}, false},
		{"msg_401", errors.New("GET /auth/key: status 401"), true},
		{"msg_403", errors.New("GET /auth/key: status 403"), true},
		{"msg_404", errors.New("GET /auth/key: status 404"), true},
		{"msg_502", errors.New("GET /auth/key: status 502"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isUnavailable(tc.err); got != tc.want {
				t.Errorf("isUnavailable(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestMeterCallEdgeCasesCoverage(t *testing.T) {
	fixed := time.Date(2026, 7, 12, 8, 0, 0, 0, time.UTC)
	explicit := time.Date(2026, 7, 10, 4, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	tests := []struct {
		name      string
		inTok     int64
		outTok    int64
		costUSD   float64
		at        time.Time
		wantIn    int64
		wantOut   int64
		wantMicro int64
		wantAt    time.Time
	}{
		{"negative_tokens_and_cost_clamped", -10, -20, -1.5, time.Time{}, 0, 0, 0, fixed},
		{"zero_cost_explicit_time", 500, 250, 0, explicit, 500, 250, 0, explicit},
		{"fractional_cost_rounded", 100, 50, 0.0001236, explicit, 100, 50, 124, explicit},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cs, verdict := s.MeterCall("openai/gpt-4o", "", tc.inTok, tc.outTok, tc.costUSD, tc.at)
			if verdict != VerdictApproved {
				t.Errorf("verdict = %q, want approved", verdict)
			}
			if cs.InputTokens != tc.wantIn || cs.OutputTokens != tc.wantOut {
				t.Errorf("tokens = (%d,%d), want (%d,%d)", cs.InputTokens, cs.OutputTokens, tc.wantIn, tc.wantOut)
			}
			if cs.CostMicroUSD != tc.wantMicro {
				t.Errorf("CostMicroUSD = %d, want %d", cs.CostMicroUSD, tc.wantMicro)
			}
			if !cs.OccurredAt.Equal(tc.wantAt) {
				t.Errorf("OccurredAt = %v, want %v", cs.OccurredAt, tc.wantAt)
			}
		})
	}
}

func TestGatherAccountLowCreditAndErrorsCoverage(t *testing.T) {
	t.Run("low_credit_warning", func(t *testing.T) {
		doer := &fixtureDoer{t: t, bodyOverride: map[string]string{
			"/auth/key": `{"data":{"label":"k","usage":95.0,"limit":100.0,"limit_remaining":5.0,"is_free_tier":false}}`,
		}}
		s := newSource(t, map[string]string{"api_key": "sk-" + "or-test"}, doer)
		sink := &captureSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		f, ok := findWithSubject(sink.findings(), "account")
		if !ok || f.Severity != model.SeverityLow || !strings.Contains(f.Title, "credit low") {
			t.Fatalf("expected Low credit-low finding, got %+v ok=%v", f, ok)
		}
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	})

	t.Run("server_500_propagates_error", func(t *testing.T) {
		doer := &fixtureDoer{t: t, unavailable: map[string]int{"/auth/key": 500}}
		s := newSource(t, map[string]string{"api_key": "sk-" + "or-test"}, doer)
		if err := s.Gather(context.Background(), &captureSink{}); err == nil {
			t.Fatal("expected error on HTTP 500")
		}
	})
}

func TestFetchModelsTopProviderFallbackAndEmptyIDCoverage(t *testing.T) {
	body := `{"data":[
		{"id":"","name":"Ignored Empty"},
		{"id":"z/model","name":"","context_length":0,"top_provider":{"context_length":32768,"max_completion_tokens":4096}},
		{"id":"a/model","name":"Alpha","context_length":8192,"created":1700000000}
	]}`
	doer := &fixtureDoer{t: t, bodyOverride: map[string]string{"/models": body}}
	s := newSource(t, map[string]string{"api_key": "sk-" + "or-test", "base_url": "https://or.internal///"}, doer)
	if s.baseURL != "https://or.internal" {
		t.Fatalf("baseURL = %q, want https://or.internal", s.baseURL)
	}
	cat, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(cat.Models) != 2 {
		t.Fatalf("got %d models, want 2 (empty ID skipped)", len(cat.Models))
	}
	if cat.Models[0].Ref != "a/model" || cat.Models[1].Ref != "z/model" {
		t.Fatalf("models not sorted by Ref: %q, %q", cat.Models[0].Ref, cat.Models[1].Ref)
	}
	z := cat.Models[1]
	if z.DisplayName != "z/model" || z.ContextWindow != 32768 || z.MaxOutputTokens != 4096 {
		t.Errorf("top_provider fallback wrong: %+v", z)
	}
	// Verify all requests were GET.
	for _, r := range doer.reqs {
		if r.Method != http.MethodGet {
			t.Errorf("non-GET method %s", r.Method)
		}
	}
}
