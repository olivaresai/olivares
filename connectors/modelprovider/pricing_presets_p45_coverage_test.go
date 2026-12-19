// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package modelprovider

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestPricingDeriveCostAndCostSampleBuildersP45(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	u := Usage{
		ProviderRef:           "anthropic",
		ModelRef:              "claude-sonnet",
		SessionRef:            "sess-1",
		InputTokens:           1000,
		OutputTokens:          500,
		CacheWriteTokens:      100,
		CacheCreation5mTokens: 200,
		CacheCreation1hTokens: 300,
		CacheReadTokens:       400,
		OccurredAt:            at,
		WorkspaceRef:          "ws-1",
		APIKeyRef:             "key-1",
		Actor:                 "alice",
		ServiceTier:           "standard",
		ContextWindow:         "200k",
		InferenceGeo:          "us",
		Provenance:            model.ProvenanceEstimated,
		CostType:              "tokens",
	}

	if got := u.TotalInputTokens(); got != 2000 {
		t.Fatalf("TotalInputTokens = %d, want 2000", got)
	}

	// When CacheWrite1hPerMTokUSD is 0, 1h writes fall back to CacheWritePerMTokUSD.
	pFallback := ModelPricing{
		InputPerMTokUSD:      3.0,
		OutputPerMTokUSD:     15.0,
		CacheWritePerMTokUSD: 3.75,
		CacheReadPerMTokUSD:  0.30,
	}
	// 1000*3 + 500*15 + (100+200+300)*3.75 + 400*0.30 = 3000 + 7500 + 2250 + 120 = 12870
	if got := pFallback.DeriveCostMicroUSD(u); got != 12870 {
		t.Fatalf("DeriveCostMicroUSD (1h fallback) = %d, want 12870", got)
	}

	// Explicit 1h rate overrides fallback.
	pExplicit := pFallback
	pExplicit.CacheWrite1hPerMTokUSD = 6.0
	// +300*(6.0 - 3.75) = +675 => 13545
	cs := ToCostSample(u, pExplicit)
	if cs.CostMicroUSD != 13545 || cs.InputTokens != 2000 || cs.OutputTokens != 500 || cs.WorkspaceRef != "ws-1" || cs.Actor != "alice" {
		t.Fatalf("unexpected CostSample: %+v", cs)
	}

	// Negative derived cost clamps to 0.
	negPricing := ModelPricing{InputPerMTokUSD: -5.0}
	if got := negPricing.DeriveCostMicroUSD(Usage{InputTokens: 100}); got != 0 {
		t.Fatalf("negative derived cost = %d, want 0", got)
	}

	// ToCostSampleWithCost clamps negative authoritative cost to 0 and preserves positive cost.
	if got := ToCostSampleWithCost(u, -50).CostMicroUSD; got != 0 {
		t.Fatalf("negative authoritative cost = %d, want 0", got)
	}
	if got := ToCostSampleWithCost(u, 9999).CostMicroUSD; got != 9999 {
		t.Fatalf("positive authoritative cost = %d, want 9999", got)
	}
}

func TestPresetsLookupAndNativeServiceP45(t *testing.T) {
	t.Parallel()

	all := Presets()
	if len(all) == 0 {
		t.Fatalf("Presets() returned empty slice")
	}
	// Mutating returned slice must not mutate package table.
	origRef := all[0].Ref
	all[0].Ref = "mutated"
	if Presets()[0].Ref != origRef {
		t.Fatalf("Presets() did not return a defensive clone")
	}

	refs := PresetRefs()
	if !slices.IsSorted(refs) || len(refs) != len(all) {
		t.Fatalf("PresetRefs() not sorted or length mismatch: %v", refs)
	}

	ds, ok := LookupPreset(" " + ServiceDeepSeek + " ")
	if !ok || ds.BaseURL != DeepSeekBaseURL || ds.Kind != KindOpenAICompatible {
		t.Fatalf("LookupPreset(deepseek) = (%+v, %v)", ds, ok)
	}
	if _, ok := LookupPreset("nonexistent-preset-p45"); ok {
		t.Fatalf("expected unknown preset lookup to return false")
	}

	// LookupPresetByEndpoint trims trailing slash and ignores local rows.
	byEP, ok := LookupPresetByEndpoint(KindOpenAICompatible, DeepSeekBaseURL+"/")
	if !ok || byEP.Ref != ServiceDeepSeek {
		t.Fatalf("LookupPresetByEndpoint(deepseek/) = (%+v, %v)", byEP, ok)
	}
	if _, ok := LookupPresetByEndpoint(KindOpenAICompatible, "   "); ok {
		t.Fatalf("empty endpoint should not match")
	}
	if _, ok := LookupPresetByEndpoint(KindOpenAICompatible, "http://127.0.0.1:8000/v1"); ok {
		t.Fatalf("local vLLM preset must not match LookupPresetByEndpoint")
	}

	// NativeService allows empty ref and non-governed presets, and fails closed on unknown refs.
	if !NativeService("") || !NativeService(ServiceDeepSeek) {
		t.Fatalf("expected empty and deepseek to be native services")
	}
	if NativeService("unknown-ref-p45") {
		t.Fatalf("unknown ref must fail closed in NativeService")
	}
}

func TestPrepareDeepSeekTextRequestValidationAndPayloadP45(t *testing.T) {
	t.Parallel()

	// Valid request serializes non-streaming, thinking disabled, and matching SHA-256 digest.
	prep, err := PrepareDeepSeekTextRequest(ChatTextRequest{
		Model:               "deepseek-chat",
		Input:               "hello world",
		MaxCompletionTokens: 256,
	})
	if err != nil {
		t.Fatalf("PrepareDeepSeekTextRequest valid: %v", err)
	}
	if prep.IsZero() {
		t.Fatalf("prepared request should not be zero")
	}
	raw := prep.Bytes()
	if prep.Digest() != sha256.Sum256(raw) {
		t.Fatalf("digest mismatch")
	}
	var payload struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		MaxTokens int64 `json:"max_tokens"`
		Stream    bool  `json:"stream"`
		Thinking  struct {
			Type string `json:"type"`
		} `json:"thinking"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.Model != "deepseek-chat" || payload.MaxTokens != 256 || payload.Stream || payload.Thinking.Type != "disabled" {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if len(payload.Messages) != 1 || payload.Messages[0].Role != "user" || payload.Messages[0].Content != "hello world" {
		t.Fatalf("unexpected messages: %+v", payload.Messages)
	}

	// Invalid cases return ChatTextCodecError with expected field.
	badCases := []struct {
		req   ChatTextRequest
		field string
	}{
		{ChatTextRequest{Model: "", Input: "hi", MaxCompletionTokens: 10}, "model"},
		{ChatTextRequest{Model: "deepseek-chat", Input: "   ", MaxCompletionTokens: 10}, "input"},
		{ChatTextRequest{Model: "deepseek-chat", Input: string([]byte{0xff, 0xfe}), MaxCompletionTokens: 10}, "input"},
		{ChatTextRequest{Model: "deepseek-chat", Input: "hi", MaxCompletionTokens: 0}, "max_tokens"},
		{ChatTextRequest{Model: "deepseek-chat", Input: "hi", MaxCompletionTokens: 393217}, "max_tokens"},
	}
	for _, tc := range badCases {
		_, err := PrepareDeepSeekTextRequest(tc.req)
		var ce *ChatTextCodecError
		if !errors.As(err, &ce) || ce.Kind != ChatTextInvalidRequest || ce.Field != tc.field {
			t.Fatalf("PrepareDeepSeekTextRequest(%+v): got %v, want invalid_request (%s)", tc.req, err, tc.field)
		}
	}
}
