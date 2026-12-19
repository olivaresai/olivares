// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package local

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
)

type covLocalDoer func(*http.Request) (*http.Response, error)

func (f covLocalDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestCoverage_LocalParseVLLMTokensAndHelpers(t *testing.T) {
	body := strings.Join([]string{
		"# HELP vllm:prompt_tokens_total Number of prefill tokens processed.",
		"# TYPE vllm:prompt_tokens_total counter",
		"",
		`vllm:prompt_tokens_total{engine="0",model_name="meta-llama/Llama-3.1-8B"} 1234.6 1710000000`,
		`vllm:prompt_tokens_total{model_name="meta-llama/Llama-3.1-8B"} 10`,
		`vllm:generation_tokens_total{model_name="meta-llama/Llama-3.1-8B"} 2.5e+02`,
		`vllm:prompt_tokens_total{other="no-model"} 99`,
		`vllm:prompt_tokens_total 42`,
		`vllm:generation_tokens_total{model_name="broken"} not-a-float`,
		`other_metric{model_name="ignored"} 500`,
	}, "\n")

	got := parseVLLMTokens(body)
	if len(got) != 1 {
		t.Fatalf("expected 1 model entry, got %d: %+v", len(got), got)
	}
	mt := got["meta-llama/Llama-3.1-8B"]
	if mt == nil {
		t.Fatal("missing meta-llama/Llama-3.1-8B entry")
	}
	if mt.prompt != 1245 || mt.generation != 250 {
		t.Errorf("tokens = prompt:%d gen:%d, want 1245 / 250", mt.prompt, mt.generation)
	}

	if _, _, ok := parseSample("vllm:prompt_tokens_total"); ok {
		t.Error("line with no value must fail parseSample")
	}
	if v := labelValue(`a="1", badpart, model_name="qwen2.5"`, "model_name"); v != "qwen2.5" {
		t.Errorf("labelValue = %q, want qwen2.5", v)
	}
	if v := labelValue(`a="1"`, "missing"); v != "" {
		t.Errorf("missing labelValue = %q, want empty", v)
	}
}

func TestCoverage_LocalOllamaThinkValueAndCapabilities(t *testing.T) {
	var tv ollamaThinkValue
	if err := json.Unmarshal([]byte(`true`), &tv); err != nil || tv.Text != "true" {
		t.Fatalf("unmarshal true: err=%v text=%q", err, tv.Text)
	}
	if err := json.Unmarshal([]byte(`false`), &tv); err != nil || tv.Text != "false" {
		t.Fatalf("unmarshal false: err=%v text=%q", err, tv.Text)
	}
	if err := json.Unmarshal([]byte(`"high"`), &tv); err != nil || tv.Text != "high" {
		t.Fatalf("unmarshal string: err=%v text=%q", err, tv.Text)
	}
	if err := json.Unmarshal([]byte(`123`), &tv); err == nil {
		t.Error("numeric thinking value must be rejected")
	}

	if !thinkingIsOff(&ollamaThinking{Values: []ollamaThinkValue{{Text: "false"}}}) {
		t.Error("values=[false] must report thinkingIsOff=true")
	}
	if thinkingIsOff(nil) || thinkingIsOff(&ollamaThinking{}) {
		t.Error("nil/empty thinking must report thinkingIsOff=false")
	}
	if thinkingSupported(nil) || thinkingSupported(&ollamaThinking{Values: []ollamaThinkValue{{Text: "false"}}}) {
		t.Error("nil or false-only must not report thinkingSupported")
	}
	if !thinkingSupported(&ollamaThinking{Values: []ollamaThinkValue{{Text: "medium"}}}) {
		t.Error("named level must report thinkingSupported=true")
	}
	modes := namedThinkingModes(&ollamaThinking{Values: []ollamaThinkValue{{Text: "true"}, {Text: "low"}, {Text: "false"}, {Text: "high"}}})
	if len(modes) != 2 || modes[0] != "low" || modes[1] != "high" {
		t.Errorf("namedThinkingModes = %v, want [low high]", modes)
	}

	// Thinking explicitly off withdraws thinking even when listed in capabilities.
	rawCaps := []string{"completion", "tools", "vision", "thinking"}
	capsOff, apiOff := mapOllamaCapabilities(ollamaShowResponse{
		Capabilities: &rawCaps,
		Thinking:     &ollamaThinking{Values: []ollamaThinkValue{{Text: "false"}}},
	})
	if modelprovider.Has(capsOff, modelprovider.CapExtendedThinking) || apiOff != nil {
		t.Errorf("thinking=off must withdraw CapExtendedThinking and api: caps=%v api=%+v", capsOff, apiOff)
	}
	if !modelprovider.Has(capsOff, modelprovider.CapToolUse) || !modelprovider.Has(capsOff, modelprovider.CapVision) {
		t.Errorf("expected tool_use and vision, got %v", capsOff)
	}

	// Named levels add CapExtendedThinking and populate ThinkingModes.
	capsOn, apiOn := mapOllamaCapabilities(ollamaShowResponse{
		Capabilities: &[]string{"tools"},
		Thinking:     &ollamaThinking{Values: []ollamaThinkValue{{Text: "low"}, {Text: "high"}}},
	})
	if !modelprovider.Has(capsOn, modelprovider.CapExtendedThinking) || apiOn == nil || len(apiOn.ThinkingModes) != 2 {
		t.Errorf("expected extended thinking with 2 modes: caps=%v api=%+v", capsOn, apiOn)
	}
	if !capabilityListed(rawCaps, "completion") || capabilityListed(rawCaps, "absent") {
		t.Error("capabilityListed mismatch")
	}
	dedup := addCapability([]modelprovider.Capability{modelprovider.CapVision}, modelprovider.CapVision)
	if len(dedup) != 1 {
		t.Errorf("addCapability should not duplicate: %v", dedup)
	}
}

func TestCoverage_LocalOllamaContextWindowAndShow(t *testing.T) {
	if got := ollamaContextWindow(map[string]any{"llama.context_length": float64(131072)}); got != 131072 {
		t.Errorf("ollamaContextWindow = %d, want 131072", got)
	}
	// Ambiguous multiple architectures => 0.
	if got := ollamaContextWindow(map[string]any{
		"llama.context_length": float64(8192),
		"qwen2.context_length": float64(32768),
	}); got != 0 {
		t.Errorf("ambiguous context_length = %d, want 0", got)
	}
	// Fractional, negative, NaN, Inf, non-float => rejected.
	for _, bad := range []any{float64(0), float64(-10), 12.5, math.NaN(), math.Inf(1), "8192"} {
		if _, ok := positiveWhole(bad); ok {
			t.Errorf("positiveWhole(%v) should be false", bad)
		}
	}

	fixed := time.Date(2026, 7, 20, 10, 0, 0, 0, time.UTC)
	s := NewWithClient(covLocalDoer(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/api/show") {
			t.Errorf("unexpected show request: %s %s", r.Method, r.URL.Path)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{
				"capabilities": ["completion", "tools"],
				"thinking": {"values": ["low", "high"]},
				"model_info": {"llama.context_length": 65536}
			}`)),
		}, nil
	}))
	s.now = func() time.Time { return fixed }

	sem := make(chan struct{}, 1)
	ev := s.ollamaEvidence(context.Background(), sem, "llama3:latest")
	if ev.source != capabilitySourceLive || ev.context != 65536 || ev.api == nil || ev.api.AsOf != "2026-07-20" {
		t.Fatalf("unexpected evidence: %+v", ev)
	}
	if !modelprovider.Has(ev.caps, modelprovider.CapStreaming) || !modelprovider.Has(ev.caps, modelprovider.CapToolUse) {
		t.Errorf("expected streaming and tool_use in caps: %v", ev.caps)
	}

	// Non-2xx status degrades to unknown evidence.
	sFail := NewWithClient(covLocalDoer(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Body:       io.NopCloser(strings.NewReader(`{"error":"not found"}`)),
		}, nil
	}))
	evFail := sFail.ollamaEvidence(context.Background(), sem, "missing:latest")
	if evFail.source != capabilitySourceUnknown || evFail.caps != nil {
		t.Errorf("failed show must yield unknown evidence, got %+v", evFail)
	}
}
