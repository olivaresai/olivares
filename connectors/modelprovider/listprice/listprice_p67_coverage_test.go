// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package listprice

import (
	"sync"
	"testing"

	"github.com/olivaresai/olivares/connectors/modelprovider"
)

func TestCostMicroUSDZeroUsageReturnsZeroWithFoundP67(t *testing.T) {
	cost, ok := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", modelprovider.Usage{})
	if !ok {
		t.Fatal("expected known model with zero usage to report ok=true")
	}
	if cost != 0 {
		t.Fatalf("zero usage cost = %d, want 0", cost)
	}

	missingCost, missingOK := CostMicroUSD(modelprovider.ProviderOpenAI, "nonexistent-model-p67", modelprovider.Usage{})
	if missingOK || missingCost != 0 {
		t.Fatalf("unknown model with zero usage = (%d, %v), want (0, false)", missingCost, missingOK)
	}
}

func TestCostMicroUSDNegativeTokensClampToZeroP67(t *testing.T) {
	u := modelprovider.Usage{
		InputTokens:  -1000,
		OutputTokens: -500,
	}
	cost, ok := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", u)
	if !ok {
		t.Fatal("expected ok=true for known model even with negative token counts")
	}
	if cost != 0 {
		t.Fatalf("negative token usage cost = %d, want 0", cost)
	}
}

func TestCostMicroUSDFractionalRoundingAndCacheTTLP67(t *testing.T) {
	// gpt-6-astra cache write rate is $12.50/MTok (12.5 micro-USD/token).
	singleWrite, ok := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", modelprovider.Usage{
		CacheWriteTokens: 1,
	})
	if !ok || singleWrite != 13 {
		t.Fatalf("single cache write token = (%d, %v), want (13, true)", singleWrite, ok)
	}

	twoWrites, ok := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", modelprovider.Usage{
		CacheWriteTokens: 2,
	})
	if !ok || twoWrites != 25 {
		t.Fatalf("two cache write tokens = (%d, %v), want (25, true)", twoWrites, ok)
	}

	fiveMin, ok := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", modelprovider.Usage{
		CacheCreation5mTokens: 2,
	})
	if !ok || fiveMin != twoWrites {
		t.Fatalf("5m cache write tokens = (%d, %v), want (%d, true)", fiveMin, ok, twoWrites)
	}

	oneHour, ok := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", modelprovider.Usage{
		CacheCreation1hTokens: 2,
	})
	if !ok || oneHour < fiveMin {
		t.Fatalf("1h cache write tokens = (%d, %v), want >= %d and ok=true", oneHour, ok, fiveMin)
	}
}

func TestCostMicroUSDUnknownAndWhitespaceIdentifiersRejectedP67(t *testing.T) {
	u := modelprovider.Usage{InputTokens: 1000, OutputTokens: 200}
	cases := []struct {
		provider string
		model    string
	}{
		{provider: "", model: ""},
		{provider: "   ", model: "   "},
		{provider: "unknown-provider-p67", model: "gpt-6-astra"},
		{provider: modelprovider.ProviderOpenAI, model: "unknown-model-p67"},
	}

	for _, tc := range cases {
		cost, ok := CostMicroUSD(tc.provider, tc.model, u)
		if ok || cost != 0 {
			t.Errorf("CostMicroUSD(%q, %q) = (%d, %v), want (0, false)", tc.provider, tc.model, cost, ok)
		}
	}
}

func TestCostMicroUSDConcurrentLookupsDeterministicP67(t *testing.T) {
	u := modelprovider.Usage{
		InputTokens:     500,
		CacheReadTokens: 200,
		OutputTokens:    100,
	}
	wantCost := int64(500*10 + 200*1 + 100*50)

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if (id+i)%2 == 0 {
					cost, ok := CostMicroUSD(modelprovider.ProviderOpenAI, "gpt-6-astra", u)
					if !ok || cost != wantCost {
						t.Errorf("known lookup = (%d, %v), want (%d, true)", cost, ok, wantCost)
						return
					}
				} else {
					cost, ok := CostMicroUSD("unknown-p67", "gpt-6-astra", u)
					if ok || cost != 0 {
						t.Errorf("unknown lookup = (%d, %v), want (0, false)", cost, ok)
						return
					}
				}
			}
		}(g)
	}
	wg.Wait()
}
