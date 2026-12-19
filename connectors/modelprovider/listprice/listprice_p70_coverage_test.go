// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package listprice

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
)

func TestCostMicroUSDComponentLinearityAndAdditivityP70(t *testing.T) {
	parts := []modelprovider.Usage{
		{InputTokens: 4200},
		{OutputTokens: 1300},
		{CacheReadTokens: 8000},
		{CacheWriteTokens: 2000},
	}
	var sum int64
	for i, u := range parts {
		c, ok := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", u)
		if !ok {
			t.Fatalf("part %d: expected ok=true", i)
		}
		if c <= 0 {
			t.Errorf("part %d: cost = %d, want > 0", i, c)
		}
		sum += c
	}

	combined := modelprovider.Usage{
		InputTokens:      4200,
		OutputTokens:     1300,
		CacheReadTokens:  8000,
		CacheWriteTokens: 2000,
	}
	total, ok := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", combined)
	if !ok {
		t.Fatalf("combined: expected ok=true")
	}
	if total != sum {
		t.Errorf("combined cost = %d, sum of components = %d", total, sum)
	}
}

func TestCostMicroUSDAnthropicAndOpenAIModelsP70(t *testing.T) {
	u := modelprovider.Usage{InputTokens: 1_000_000, OutputTokens: 500_000}
	cases := []struct {
		provider string
		model    string
	}{
		{provider: modelprovider.ProviderAnthropic, model: "claude-sonnet-4-5"},
		{provider: modelprovider.ProviderAnthropic, model: "claude-sonnet-4-5-20250929"},
		{provider: modelprovider.ProviderOpenAI, model: "gpt-4o"},
		{provider: modelprovider.ProviderOpenAI, model: "gpt-6-astra"},
	}

	for _, tc := range cases {
		cost, ok := CostMicroUSD(tc.provider, tc.model, u)
		if !ok {
			t.Errorf("CostMicroUSD(%q, %q) ok = false, want true", tc.provider, tc.model)
			continue
		}
		if cost <= 0 {
			t.Errorf("CostMicroUSD(%q, %q) = %d, want > 0", tc.provider, tc.model, cost)
		}
	}
}

func TestCostMicroUSDScalingLargeTokenVolumesP70(t *testing.T) {
	base := modelprovider.Usage{InputTokens: 100_000, OutputTokens: 20_000}
	c1, ok1 := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", base)
	if !ok1 {
		t.Fatal("base lookup failed")
	}

	scaled := modelprovider.Usage{InputTokens: 10_000_000, OutputTokens: 2_000_000}
	c100, ok100 := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", scaled)
	if !ok100 {
		t.Fatal("scaled lookup failed")
	}
	if c100 != c1*100 {
		t.Errorf("100x scaled cost = %d, want %d", c100, c1*100)
	}
}

func TestCostMicroUSDUsageMetadataFieldsDoNotAlterPriceP70(t *testing.T) {
	plain := modelprovider.Usage{
		InputTokens:  5000,
		OutputTokens: 2500,
	}
	annotated := modelprovider.Usage{
		ProviderRef:  "other-provider",
		ModelRef:     "other-model",
		SessionRef:   "sess-p70-123",
		InputTokens:  5000,
		OutputTokens: 2500,
		OccurredAt:   time.Date(2026, time.May, 1, 9, 0, 0, 0, time.UTC),
	}

	cPlain, ok1 := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", plain)
	cAnn, ok2 := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", annotated)
	if !ok1 || !ok2 {
		t.Fatalf("expected both lookups to succeed: ok1=%v ok2=%v", ok1, ok2)
	}
	if cPlain != cAnn {
		t.Errorf("metadata changed price: plain=%d annotated=%d", cPlain, cAnn)
	}
}

func TestCostMicroUSDLocalAndCrossProviderMismatchesRejectedP70(t *testing.T) {
	u := modelprovider.Usage{InputTokens: 1000, OutputTokens: 500}
	cases := [][2]string{
		{modelprovider.ProviderOllama, "gpt-6-astra"},
		{modelprovider.ProviderVLLM, "gpt-4o"},
		{"local", "claude-sonnet-4-5"},
		{modelprovider.ProviderAnthropic, "gpt-6-astra"},
		{modelprovider.ProviderOpenAI, "claude-sonnet-4-5"},
	}

	for _, tc := range cases {
		cost, ok := CostMicroUSD(tc[0], tc[1], u)
		if ok || cost != 0 {
			t.Errorf("CostMicroUSD(%q, %q) = (%d, %v), want (0, false)", tc[0], tc[1], cost, ok)
		}
	}
}
