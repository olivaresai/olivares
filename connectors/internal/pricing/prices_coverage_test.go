// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package pricing

import (
	"errors"
	"testing"

	genai_prices "github.com/pydantic/genai-prices/packages/go"

	"github.com/olivaresai/olivares/connectors/modelprovider"
)

func TestRateRescaleAndRoundingCoverage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		total float64
		want  float64
	}{
		{"zero", 0, 0},
		{"whole dollar", 0.3, 3},
		{"fractional", 0.375, 3.75},
		{"float noise shed", 0.1 + 0.2, 3},
		{"small rate", 0.008, 0.08},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := rate(tc.total); got != tc.want {
				t.Fatalf("rate(%v) = %v, want %v", tc.total, got, tc.want)
			}
		})
	}
}

func TestDatasetBuiltAfterForCoverage(t *testing.T) {
	p, ok := For(modelprovider.ProviderAnthropic, "claude-opus-5-5")
	if !ok || p.InputPerMTokUSD <= 0 {
		t.Fatalf("For(anthropic, claude-opus-5-5) = %+v, ok=%v; want priced row", p, ok)
	}
	if !DatasetBuilt() {
		t.Fatal("DatasetBuilt() = false after For lookup, want true")
	}
}

func TestForOutputAndCacheWriteProbeFailuresCoverage(t *testing.T) {
	cases := []struct {
		name  string
		match func(genai_prices.Usage) bool
	}{
		{
			name: "output probe fails",
			match: func(u genai_prices.Usage) bool {
				_, ok := u[genai_prices.UsageOutputTokens]
				return ok
			},
		},
		{
			name: "cache write 5m probe fails",
			match: func(u genai_prices.Usage) bool {
				_, ok := u[genai_prices.UsageCacheWrite5MTokens]
				return ok
			},
		},
		{
			name: "cache write 1h probe fails",
			match: func(u genai_prices.Usage) bool {
				_, ok := u[genai_prices.UsageCacheWrite1HTokens]
				return ok
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			original := calculate
			t.Cleanup(func() { calculate = original })
			calculate = func(request genai_prices.PriceRequest) (genai_prices.PriceCalculation, error) {
				if tc.match(request.Usage) {
					return genai_prices.PriceCalculation{}, errors.New("probe failure")
				}
				return original(request)
			}
			if p, ok := For(modelprovider.ProviderAnthropic, "claude-opus-5-5"); ok || p != (modelprovider.ModelPricing{}) {
				t.Fatalf("For() = %+v, ok=%v; want zero pricing when %s", p, ok, tc.name)
			}
		})
	}
}

func TestForZeroTokenRatesRejectedCoverage(t *testing.T) {
	original := calculate
	t.Cleanup(func() { calculate = original })
	calculate = func(genai_prices.PriceRequest) (genai_prices.PriceCalculation, error) {
		return genai_prices.PriceCalculation{TotalPrice: 0}, nil
	}
	if p, ok := For(modelprovider.ProviderAnthropic, "claude-opus-5-5"); ok || p != (modelprovider.ModelPricing{}) {
		t.Fatalf("For() = %+v, ok=%v; want not-found for zero input and output rates", p, ok)
	}
}

func TestForProviderNotFoundDoesNotRetryCoverage(t *testing.T) {
	original := calculate
	t.Cleanup(func() { calculate = original })
	calls := 0
	calculate = func(genai_prices.PriceRequest) (genai_prices.PriceCalculation, error) {
		calls++
		return genai_prices.PriceCalculation{}, genai_prices.ErrProviderNotFound
	}
	if p, ok := For("nonexistent-provider", "any-model"); ok || p != (modelprovider.ModelPricing{}) {
		t.Fatalf("For() = %+v, ok=%v; want not-found", p, ok)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1 (no retry on ErrProviderNotFound)", calls)
	}
}

func TestForSucceedsOnFinalRetryAttemptCoverage(t *testing.T) {
	original := calculate
	t.Cleanup(func() { calculate = original })
	remainingFailures := lookupAttempts - 1
	calculate = func(request genai_prices.PriceRequest) (genai_prices.PriceCalculation, error) {
		if remainingFailures > 0 {
			remainingFailures--
			return genai_prices.PriceCalculation{}, errors.New("transient stall")
		}
		return original(request)
	}
	p, ok := For(modelprovider.ProviderAnthropic, "claude-opus-5-5")
	if !ok || p.InputPerMTokUSD != 4 || p.OutputPerMTokUSD != 20 {
		t.Fatalf("For() = %+v, ok=%v; want opus-5-5 tariff on final retry", p, ok)
	}
}
