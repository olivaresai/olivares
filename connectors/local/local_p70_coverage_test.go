// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package local

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
)

type roundTripFuncP70 func(*http.Request) (*http.Response, error)

func (f roundTripFuncP70) Do(req *http.Request) (*http.Response, error) { return f(req) }

func jsonResponseP70(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestNewWithClientAndOpenConfigVariantsP70(t *testing.T) {
	doer := roundTripFuncP70(func(req *http.Request) (*http.Response, error) {
		return jsonResponseP70(http.StatusOK, `{}`), nil
	})
	s := NewWithClient(doer)
	if s.ollamaURL != defaultOllamaURL {
		t.Errorf("default ollamaURL = %q, want %q", s.ollamaURL, defaultOllamaURL)
	}

	cfg := sdk.Config{Settings: map[string]string{
		"ollama_url":        "",
		"vllm_url":          "http://127.0.0.1:8000",
		"vllm_api_key":      "test-bearer-token",
		"cost_per_mtok_usd": "-5.0",
	}}
	if err := s.Open(context.Background(), cfg); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.ollamaClient != nil {
		t.Errorf("expected ollamaClient nil when ollama_url explicitly empty")
	}
	if s.vllmClient == nil {
		t.Errorf("expected vllmClient initialized")
	}
	if s.costPerMTok != 0 {
		t.Errorf("negative cost_per_mtok_usd should be ignored, got %v", s.costPerMTok)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestParseVLLMTokensMultiModelScientificAndTimestampsP70(t *testing.T) {
	body := strings.Join([]string{
		"# HELP vllm:prompt_tokens_total Prompt tokens",
		"# TYPE vllm:prompt_tokens_total counter",
		`vllm:prompt_tokens_total{env="prod",model_name="llama-3",shard="0"} 1.5e+03 1700000000`,
		`vllm:prompt_tokens_total{model_name="llama-3",shard="1"} 250.4`,
		`vllm:generation_tokens_total{model_name="llama-3"} 99.6`,
		`vllm:prompt_tokens_total{model_name="qwen-2"} 400`,
		`vllm:prompt_tokens_total{other="no-model"} 999`,
		`vllm:prompt_tokens_total 123`,
		`vllm:generation_tokens_total{model_name="qwen-2"} not-a-number`,
		`unrelated_metric{model_name="llama-3"} 500`,
	}, "\n")

	got := parseVLLMTokens(body)
	if len(got) != 2 {
		t.Fatalf("expected 2 models, got %d: %+v", len(got), got)
	}
	if got["llama-3"].prompt != 1750 || got["llama-3"].generation != 100 {
		t.Errorf("llama-3 = %+v, want prompt=1750 generation=100", got["llama-3"])
	}
	if got["qwen-2"].prompt != 400 || got["qwen-2"].generation != 0 {
		t.Errorf("qwen-2 = %+v, want prompt=400 generation=0", got["qwen-2"])
	}
}

func TestOllamaThinkValueAndPositiveWholeBoundariesP70(t *testing.T) {
	var tv ollamaThinkValue
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{raw: `true`, want: "true"},
		{raw: `false`, want: "false"},
		{raw: `"high"`, want: "high"},
	} {
		if err := json.Unmarshal([]byte(tc.raw), &tv); err != nil {
			t.Fatalf("Unmarshal(%s) err = %v", tc.raw, err)
		}
		if tv.Text != tc.want {
			t.Errorf("Unmarshal(%s) = %q, want %q", tc.raw, tv.Text, tc.want)
		}
	}
	for _, bad := range []string{`42`, `{}`, `[]`, `null`} {
		if err := json.Unmarshal([]byte(bad), &tv); err == nil {
			t.Errorf("Unmarshal(%s) succeeded, want error", bad)
		}
	}

	if v, ok := positiveWhole(float64(32768)); !ok || v != 32768 {
		t.Errorf("positiveWhole(32768) = (%d, %v), want (32768, true)", v, ok)
	}
	for _, bad := range []any{float64(0), float64(-1), float64(12.5), math.NaN(), math.Inf(1), "32768", 32768} {
		if v, ok := positiveWhole(bad); ok || v != 0 {
			t.Errorf("positiveWhole(%v) = (%d, %v), want (0, false)", bad, v, ok)
		}
	}
}

func TestOllamaContextWindowAmbiguityAndCapabilityMappingP70(t *testing.T) {
	if got := ollamaContextWindow(nil); got != 0 {
		t.Errorf("nil info context = %d, want 0", got)
	}
	single := map[string]any{
		"llama.context_length": float64(131072),
		".context_length":      float64(4096),
		"llama.other":          float64(1024),
	}
	if got := ollamaContextWindow(single); got != 131072 {
		t.Errorf("single arch context = %d, want 131072", got)
	}
	ambiguous := map[string]any{
		"llama.context_length": float64(8192),
		"qwen2.context_length": float64(32768),
	}
	if got := ollamaContextWindow(ambiguous); got != 0 {
		t.Errorf("ambiguous context = %d, want 0", got)
	}

	capsList := []string{"tools", "vision", "thinking"}
	withdrawn := ollamaShowResponse{
		Capabilities: &capsList,
		Thinking:     &ollamaThinking{Values: []ollamaThinkValue{{Text: "false"}}},
	}
	caps, api := mapOllamaCapabilities(withdrawn)
	if modelprovider.Has(caps, modelprovider.CapExtendedThinking) {
		t.Errorf("thinking.values=[false] must withdraw CapExtendedThinking")
	}
	if !modelprovider.Has(caps, modelprovider.CapToolUse) || !modelprovider.Has(caps, modelprovider.CapVision) {
		t.Errorf("expected tool use and vision capabilities, got %v", caps)
	}
	if api != nil {
		t.Errorf("expected nil ModelCapabilities when thinking is off, got %+v", api)
	}

	named := ollamaShowResponse{
		Capabilities: &capsList,
		Thinking:     &ollamaThinking{Values: []ollamaThinkValue{{Text: "low"}, {Text: "high"}}},
	}
	caps2, api2 := mapOllamaCapabilities(named)
	if !modelprovider.Has(caps2, modelprovider.CapExtendedThinking) {
		t.Errorf("expected CapExtendedThinking for named modes")
	}
	if api2 == nil || len(api2.ThinkingModes) != 2 || api2.ThinkingModes[0] != "low" || api2.ThinkingModes[1] != "high" {
		t.Errorf("unexpected ThinkingModes: %+v", api2)
	}
}

func TestSnapshotVLLMWithOperatorPricingAndOllamaCatalogLimitP70(t *testing.T) {
	fixed := time.Date(2026, time.September, 10, 12, 0, 0, 0, time.UTC)
	var authHeader string
	vllmDoer := roundTripFuncP70(func(req *http.Request) (*http.Response, error) {
		authHeader = req.Header.Get("Authorization")
		return jsonResponseP70(http.StatusOK, `{"data":[{"id":"meta-llama/Llama-3.1-8B"}]}`), nil
	})

	s := NewWithClient(vllmDoer)
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"ollama_url":        "",
		"vllm_url":          "http://127.0.0.1:8000",
		"vllm_api_key":      "secret-vllm-key",
		"cost_per_mtok_usd": "2.5",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	cat, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if authHeader != "Bearer secret-vllm-key" {
		t.Errorf("Authorization = %q, want Bearer token", authHeader)
	}
	if len(cat.Models) != 1 || cat.Models[0].ProviderRef != modelprovider.ProviderVLLM {
		t.Fatalf("unexpected catalog models: %+v", cat.Models)
	}
	if cat.Models[0].Pricing == nil || cat.Models[0].Pricing.InputPerMTokUSD != 2.5 || cat.Models[0].Pricing.AsOf != "2026-09-10" {
		t.Errorf("unexpected operator pricing: %+v", cat.Models[0].Pricing)
	}

	// Ollama catalog exceeding maxOllamaCatalogModels must return an error.
	var items []string
	for i := 0; i < maxOllamaCatalogModels+1; i++ {
		items = append(items, fmt.Sprintf(`{"name":"m-%d"}`, i))
	}
	tooManyBody := `{"models":[` + strings.Join(items, ",") + `]}`
	ollamaDoer := roundTripFuncP70(func(req *http.Request) (*http.Response, error) {
		return jsonResponseP70(http.StatusOK, tooManyBody), nil
	})
	s2 := NewWithClient(ollamaDoer)
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"ollama_url": "http://127.0.0.1:11434",
	}}); err != nil {
		t.Fatalf("Open s2: %v", err)
	}
	if _, err := s2.Snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("expected catalog size limit error, got %v", err)
	}
}
