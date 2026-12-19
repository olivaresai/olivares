// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package pricing

import (
	"errors"
	"sync"
	"testing"

	genai_prices "github.com/pydantic/genai-prices/packages/go"

	"github.com/olivaresai/olivares/connectors/modelprovider"
)

func TestRateRoundingPrecisionP66(t *testing.T) {
	cases := []struct {
		name  string
		total float64
		want  float64
	}{
		{"zero", 0, 0},
		{"whole", 0.5, 5},
		{"fractional", 0.08, 0.8},
		{"float noise trimmed", 0.30000000000000004, 3},
		{"high precision", 0.125, 1.25},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := rate(tc.total); got != tc.want {
				t.Fatalf("rate(%v) = %v, want %v", tc.total, got, tc.want)
			}
		})
	}
}

func TestForRetryAndNonRetryErrorPathsP66(t *testing.T) {
	t.Run("provider not found does not retry", func(t *testing.T) {
		orig := calculate
		t.Cleanup(func() { calculate = orig })
		calls := 0
		calculate = func(genai_prices.PriceRequest) (genai_prices.PriceCalculation, error) {
			calls++
			return genai_prices.PriceCalculation{}, genai_prices.ErrProviderNotFound
		}
		if p, ok := For("unknown-provider", "some-model"); ok || p != (modelprovider.ModelPricing{}) {
			t.Fatalf("For returned (%+v, %v), want zero and false", p, ok)
		}
		if calls != 1 {
			t.Fatalf("calls = %d, want 1", calls)
		}
	})

	t.Run("transient errors succeed on final attempt", func(t *testing.T) {
		orig := calculate
		t.Cleanup(func() { calculate = orig })
		inputAttempts := 0
		calculate = func(req genai_prices.PriceRequest) (genai_prices.PriceCalculation, error) {
			if _, hasOut := req.Usage[genai_prices.UsageOutputTokens]; !hasOut && len(req.Usage) == 1 {
				inputAttempts++
				if inputAttempts < lookupAttempts {
					return genai_prices.PriceCalculation{}, errors.New("transient stall")
				}
			}
			return genai_prices.PriceCalculation{TotalPrice: 0.4}, nil
		}
		p, ok := For(modelprovider.ProviderAnthropic, "synthetic-model")
		if !ok {
			t.Fatal("expected success on final allowed attempt")
		}
		if inputAttempts != lookupAttempts {
			t.Fatalf("inputAttempts = %d, want %d", inputAttempts, lookupAttempts)
		}
		if p.InputPerMTokUSD != 4 || p.OutputPerMTokUSD != 4 || p.Currency != "USD" || p.Source != modelprovider.PricingList {
			t.Fatalf("unexpected pricing: %+v", p)
		}
	})

	t.Run("later probe failures fail closed", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			fail func(genai_prices.Usage) bool
		}{
			{"output", func(u genai_prices.Usage) bool { _, ok := u[genai_prices.UsageOutputTokens]; return ok }},
			{"cacheWrite5m", func(u genai_prices.Usage) bool { _, ok := u[genai_prices.UsageCacheWrite5MTokens]; return ok }},
			{"cacheWrite1h", func(u genai_prices.Usage) bool { _, ok := u[genai_prices.UsageCacheWrite1HTokens]; return ok }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				orig := calculate
				t.Cleanup(func() { calculate = orig })
				calculate = func(req genai_prices.PriceRequest) (genai_prices.PriceCalculation, error) {
					if tc.fail(req.Usage) {
						return genai_prices.PriceCalculation{}, errors.New("probe failed")
					}
					return genai_prices.PriceCalculation{TotalPrice: 0.3}, nil
				}
				if p, ok := For(modelprovider.ProviderAnthropic, "synthetic-model"); ok || p != (modelprovider.ModelPricing{}) {
					t.Fatalf("expected not-found on %s probe error, got (%+v, %v)", tc.name, p, ok)
				}
			})
		}
	})
}

func TestForZeroTokenRatesReturnNotFoundP66(t *testing.T) {
	orig := calculate
	t.Cleanup(func() { calculate = orig })

	for _, price := range []float64{0, -0.1} {
		calculate = func(genai_prices.PriceRequest) (genai_prices.PriceCalculation, error) {
			return genai_prices.PriceCalculation{TotalPrice: price}, nil
		}
		if p, ok := For(modelprovider.ProviderAnthropic, "non-token-row"); ok || p != (modelprovider.ModelPricing{}) {
			t.Fatalf("price=%v returned (%+v, %v), want not-found", price, p, ok)
		}
	}
}

func TestClaudePricingForAliasFallbackAndEmptyInputsP66(t *testing.T) {
	aliased, okA := ClaudePricingFor("claude-haiku-3-5-20241022")
	direct, okD := For(modelprovider.ProviderAnthropic, "claude-3-5-haiku-20241022")
	if !okA || !okD || aliased != direct {
		t.Fatalf("alias lookup = (%+v, %v), direct = (%+v, %v); want identical", aliased, okA, direct, okD)
	}

	fb, okFB := ClaudePricingFor("claude-mythos-5")
	if !okFB || fb.Currency != "USD" || fb.Source != modelprovider.PricingList || fb.AsOf == "" {
		t.Fatalf("fallback pricing = (%+v, %v), want valid USD PricingList row", fb, okFB)
	}

	for _, id := range []string{"", " ", "unknown-claude-model-p66"} {
		if p, ok := ClaudePricingFor(id); ok || p != (modelprovider.ModelPricing{}) {
			t.Fatalf("ClaudePricingFor(%q) = (%+v, %v), want not-found", id, p, ok)
		}
	}
}

func TestForConcurrentDatasetAndBuiltFlagP66(t *testing.T) {
	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if p, ok := For(modelprovider.ProviderAnthropic, "claude-sonnet-4-5"); !ok || p.InputPerMTokUSD <= 0 {
					t.Errorf("unexpected sonnet-4-5 pricing: (%+v, %v)", p, ok)
				}
				if _, ok := For("", "claude-sonnet-4-5"); ok {
					t.Errorf("empty provider must not resolve")
				}
				if _, ok := For(modelprovider.ProviderAnthropic, ""); ok {
					t.Errorf("empty model must not resolve")
				}
			}
		}()
	}
	wg.Wait()

	if !DatasetBuilt() {
		t.Fatal("DatasetBuilt() = false after lookups, want true")
	}
}
