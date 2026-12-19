// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package local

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

type captureSinkP42 struct {
	obs []model.Observation
	err error
}

func (s *captureSinkP42) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestOpenConfigAndCloseP42(t *testing.T) {
	t.Parallel()

	// Explicit empty ollama_url disables Ollama; negative/invalid cost_per_mtok_usd stays 0.
	s := New()
	err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"ollama_url":        "",
		"vllm_url":          "http://127.0.0.1:8000",
		"vllm_api_key":      "tok-p42",
		"cost_per_mtok_usd": "-5.0",
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.ollamaClient != nil {
		t.Error("empty ollama_url should leave ollamaClient nil")
	}
	if s.vllmClient == nil {
		t.Error("vllm_url should initialize vllmClient")
	}
	if s.costPerMTok != 0 {
		t.Errorf("negative cost_per_mtok_usd = %v, want 0", s.costPerMTok)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}

	// Default NewWithClient(nil) retains defaultOllamaURL when ollama_url is omitted.
	s2 := NewWithClient(nil)
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"cost_per_mtok_usd": "2.5",
	}}); err != nil {
		t.Fatalf("Open s2: %v", err)
	}
	if s2.ollamaClient == nil || s2.ollamaURL != defaultOllamaURL {
		t.Errorf("omitted ollama_url should keep default %q", defaultOllamaURL)
	}
	if s2.costPerMTok != 2.5 {
		t.Errorf("costPerMTok = %v, want 2.5", s2.costPerMTok)
	}
}

func TestResidencyPosturePlacementsP42(t *testing.T) {
	t.Parallel()

	s := New()
	at := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)

	// Full GPU placement -> Info.
	gpu := s.residencyPosture("llama3:8b", ollamaLoadedModel{
		Name: "llama3:8b", Size: 4000, SizeVRAM: 4000, ExpiresAt: "2026-07-01T09:05:00Z",
	}, at)
	if gpu.Severity != model.SeverityInfo || gpu.Kind != "posture" || gpu.SubjectKind != subjectResidency {
		t.Errorf("gpu finding = %+v", gpu)
	}
	if !strings.Contains(gpu.Title, "resident on gpu:") {
		t.Errorf("gpu title = %q", gpu.Title)
	}

	// Split GPU/CPU placement -> Medium.
	split := s.residencyPosture("llama3:70b", ollamaLoadedModel{
		Name: "llama3:70b", Size: 40000, SizeVRAM: 20000, ExpiresAt: "2026-07-01T09:05:00Z",
	}, at)
	if split.Severity != model.SeverityMedium || !strings.Contains(split.Title, "resident on split gpu/cpu:") {
		t.Errorf("split finding = %+v", split)
	}

	// CPU-only placement -> Medium.
	cpu := s.residencyPosture("mistral:7b", ollamaLoadedModel{
		Name: "mistral:7b", Size: 4000, SizeVRAM: 0,
	}, at)
	if cpu.Severity != model.SeverityMedium || !strings.Contains(cpu.Title, "resident on cpu:") {
		t.Errorf("cpu finding = %+v", cpu)
	}
	if gpu.DetailHash == "" || split.DetailHash == "" || cpu.DetailHash == "" {
		t.Error("all residency findings must carry non-empty DetailHash")
	}
}

func TestUsageSampleAndOperatorPricingP42(t *testing.T) {
	t.Parallel()

	fixed := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	u := modelprovider.Usage{
		ProviderRef:  modelprovider.ProviderVLLM,
		ModelRef:     "meta-llama/Llama-3-8B",
		InputTokens:  500_000,
		OutputTokens: 500_000,
		OccurredAt:   fixed,
	}

	// Zero operator rate -> zero cost.
	sZero := &Source{now: func() time.Time { return fixed }}
	csZero := sZero.usageSample(u)
	if csZero.CostMicroUSD != 0 {
		t.Errorf("zero-rate CostMicroUSD = %d, want 0", csZero.CostMicroUSD)
	}

	// Positive operator rate -> derived cost and pricing metadata.
	sPaid := &Source{costPerMTok: 2.0, now: func() time.Time { return fixed }}
	p := sPaid.operatorPricing()
	if p.InputPerMTokUSD != 2.0 || p.OutputPerMTokUSD != 2.0 || p.Currency != "USD" || p.AsOf != "2026-07-02" || p.Source != modelprovider.PricingOperator {
		t.Errorf("operatorPricing = %+v", p)
	}
	csPaid := sPaid.usageSample(u)
	if csPaid.CostMicroUSD <= 0 {
		t.Errorf("positive-rate CostMicroUSD = %d, want > 0", csPaid.CostMicroUSD)
	}
}

func TestGatherOllamaResidencyFallbackAndErrorsP42(t *testing.T) {
	t.Parallel()

	// Offline Ollama emits nothing and returns nil.
	sOff := &Source{}
	if err := sOff.gatherOllamaResidency(context.Background(), &captureSinkP42{}); err != nil {
		t.Fatalf("offline gatherOllamaResidency: %v", err)
	}

	// Model with empty Name falls back to Model field.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ps" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"name":"","model":"qwen2.5:14b","size":1000,"size_vram":500}]}`))
	}))
	defer srv.Close()

	fixed := time.Date(2026, 7, 3, 8, 0, 0, 0, time.UTC)
	s := NewWithClient(srv.Client())
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"ollama_url": srv.URL,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &captureSinkP42{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("emitted %d observations, want 1", len(sink.obs))
	}
	fr, ok := sink.obs[0].(model.FindingReport)
	if !ok || fr.SubjectRef != "qwen2.5:14b" || fr.Severity != model.SeverityMedium {
		t.Errorf("residency finding = %+v", sink.obs[0])
	}

	// Sink error propagates.
	wantErr := errors.New("emit boom")
	if err := s.gatherOllamaResidency(context.Background(), &captureSinkP42{err: wantErr}); !errors.Is(err, wantErr) {
		t.Errorf("sink error = %v, want %v", err, wantErr)
	}
}
