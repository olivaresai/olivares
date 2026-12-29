// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// Package listprice prices token usage at the declared list prices of
// connectors/internal/pricing: the release-embedded genai-prices dataset, and the
// curated rows for what it lacks. It is the
// door for callers outside connectors: the composition root uses it to price an
// operated session's turn when the tool reported tokens and no money.
package listprice

import (
	"github.com/olivaresai/olivares/connectors/internal/pricing"
	"github.com/olivaresai/olivares/connectors/modelprovider"
)

// CostMicroUSD is u at provider's list price for model, in micro-USD. ok is false
// when there is no price for that provider and model, or a lookup keeps failing:
// never a guess, never
// a zero that would read as free.
func CostMicroUSD(provider, model string, u modelprovider.Usage) (int64, bool) {
	price := pricing.For
	if provider == modelprovider.ProviderAnthropic {
		price = func(_, model string) (modelprovider.ModelPricing, bool) { return pricing.ClaudePricingFor(model) }
	}
	p, ok := price(provider, model)
	if !ok {
		return 0, false
	}
	return p.DeriveCostMicroUSD(u), true
}
