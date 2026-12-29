// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"testing"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestPricingForGPT56Family(t *testing.T) {
	cases := []struct {
		id                            string
		wantInput, wantOutput         float64
		wantCacheWrite, wantCacheRead float64
		wantAsOf                      string
	}{
		{"gpt-5.6-sol", 5.00, 30.00, 6.25, 0.50, "2026-07-15"},
		{"gpt-5.6", 5.00, 30.00, 6.25, 0.50, "2026-07-15"},
		{"gpt-5.6-terra", 2.00, 12.00, 2.50, 0.20, "2026-12-28"},
		{"gpt-5.6-luna", 0.20, 1.20, 0.25, 0.02, "2026-12-28"},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			p, _, contextWindow, maxOutput, ok := pricingFor(tc.id)
			if !ok {
				t.Fatalf("pricingFor(%q) did not match", tc.id)
			}
			if p.InputPerMTokUSD != tc.wantInput || p.OutputPerMTokUSD != tc.wantOutput ||
				p.CacheWritePerMTokUSD != tc.wantCacheWrite || p.CacheReadPerMTokUSD != tc.wantCacheRead {
				t.Fatalf("pricingFor(%q) = %+v, want input/output/cache-write/cache-read %v/%v/%v/%v",
					tc.id, p, tc.wantInput, tc.wantOutput, tc.wantCacheWrite, tc.wantCacheRead)
			}
			if p.AsOf != tc.wantAsOf {
				t.Fatalf("pricingFor(%q) AsOf = %q, want %s", tc.id, p.AsOf, tc.wantAsOf)
			}
			if contextWindow != 1050000 || maxOutput != 128000 {
				t.Fatalf("pricingFor(%q) context/max output = %d/%d, want 1050000/128000",
					tc.id, contextWindow, maxOutput)
			}
		})
	}
}

func TestModelDeprecationsExactMatchOnly(t *testing.T) {
	deprecated := buildModel(modelprovider.ProviderOpenAI, "gpt-4-turbo", "gpt-4-turbo")
	if !deprecated.Deprecated || len(deprecated.Retirements) != 1 {
		t.Fatalf("exact gpt-4-turbo deprecation not applied: %+v", deprecated)
	}
	if deprecated.Retirements[0].Surface != model.GatewayDirect {
		t.Fatalf("surface = %q, want direct", deprecated.Retirements[0].Surface)
	}

	dated := buildModel(modelprovider.ProviderOpenAI, "gpt-4-turbo-2024-04-09", "gpt-4-turbo-2024-04-09")
	if dated.Deprecated || len(dated.Retirements) != 0 {
		t.Fatalf("dated gpt-4-turbo variant must not inherit exact-id schedule: %+v", dated)
	}
}
