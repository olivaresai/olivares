// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureopenai

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestPricingForLongestPrefixP26(t *testing.T) {
	cases := []struct {
		name      string
		modelName string
		wantOK    bool
		wantIn    float64
		wantOut   float64
		wantCache float64
	}{
		{"gpt-4o-mini beats gpt-4o", "  GPT-4o-mini-2024-07-18  ", true, 0.15, 0.60, 0.075},
		{"gpt-4o base", "gpt-4o-2024-11-20", true, 2.50, 10.00, 1.25},
		{"gpt-4.1-mini beats gpt-4.1", "gpt-4.1-mini", true, 0.40, 1.60, 0.10},
		{"gpt-4.1 base", "gpt-4.1-2025-04-14", true, 2.00, 8.00, 0.50},
		{"gpt-4-turbo beats gpt-4", "gpt-4-turbo-preview", true, 10.00, 30.00, 0},
		{"gpt-4-32k beats gpt-4", "gpt-4-32k-0613", true, 60.00, 120.00, 0},
		{"o3-mini beats o3", "o3-mini-high", true, 1.10, 4.40, 0.55},
		{"o4-mini", "o4-mini", true, 1.10, 4.40, 0.275},
		{"claude-3-5-haiku", "claude-3-5-haiku-20241022", true, 0.80, 4.00, 0.08},
		{"unknown model", "llama-3-70b", false, 0, 0, 0},
		{"empty model", "   ", false, 0, 0, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := pricingFor(tc.modelName)
			if ok != tc.wantOK {
				t.Fatalf("pricingFor(%q) ok = %v, want %v", tc.modelName, ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if got.InputPerMTokUSD != tc.wantIn || got.OutputPerMTokUSD != tc.wantOut || got.CacheReadPerMTokUSD != tc.wantCache {
				t.Fatalf("pricingFor(%q) = %+v, want in=%v out=%v cache=%v", tc.modelName, got, tc.wantIn, tc.wantOut, tc.wantCache)
			}
			if got.Currency != "USD" || got.AsOf != pricingAsOf || got.Source != modelprovider.PricingList {
				t.Fatalf("unexpected pricing metadata: %+v", got)
			}
		})
	}
}

func TestCapabilitiesForP26(t *testing.T) {
	anthropic := capabilitiesFor("  anthropic ", "claude-sonnet-4")
	if len(anthropic) != len(claudeCaps) {
		t.Fatalf("anthropic caps len = %d, want %d", len(anthropic), len(claudeCaps))
	}
	anthropic[0] = "mutated"
	if claudeCaps[0] == "mutated" {
		t.Fatal("capabilitiesFor returned aliased slice for claudeCaps")
	}

	for _, reasoningModel := range []string{"o1", "O3-mini", " o4-mini "} {
		caps := capabilitiesFor("OpenAI", reasoningModel)
		if len(caps) != len(openAIReasoningCaps) {
			t.Fatalf("capabilitiesFor(OpenAI, %q) len = %d, want %d", reasoningModel, len(caps), len(openAIReasoningCaps))
		}
	}

	chat := capabilitiesFor("OpenAI", "gpt-4o")
	if len(chat) != len(openAIChatCaps) {
		t.Fatalf("chat caps len = %d, want %d", len(chat), len(openAIChatCaps))
	}
}

func TestWorkspaceDisplayNameLifecycleAndBuildModelP26(t *testing.T) {
	ws := workspaceFromAccount(account{
		ID:       "/subscriptions/sub-1/resourceGroups/rg/providers/Microsoft.CognitiveServices/accounts/acct1",
		Name:     "acct1",
		Location: "eastus2",
	})
	if ws.ID == "" || ws.Name != "acct1" || ws.Geo != "eastus2" {
		t.Fatalf("workspaceFromAccount = %+v", ws)
	}

	if got := modelKey(" GPT-4o ", " 2024-08-06 "); got != "gpt-4o@2024-08-06" {
		t.Fatalf("modelKey = %q, want gpt-4o@2024-08-06", got)
	}

	var dep deployment
	dep.Name = "dep-primary"
	dep.Sku.Name = "GlobalStandard"
	dep.Properties.Model.Format = "OpenAI"
	dep.Properties.Model.Name = "gpt-4o"
	dep.Properties.Model.Version = "2024-08-06"

	if got := displayName(dep); got != "gpt-4o 2024-08-06 (OpenAI/GlobalStandard)" {
		t.Fatalf("displayName(full) = %q", got)
	}

	emptyDep := deployment{Name: "fallback-dep"}
	if got := displayName(emptyDep); got != "fallback-dep" {
		t.Fatalf("displayName(empty) = %q, want fallback-dep", got)
	}

	var lc accountModel
	lc.Name = "gpt-4o"
	lc.Version = "2024-08-06"
	lc.LifecycleStatus = "Deprecating"
	lc.Deprecation.Inference = " 2027-01-15 "

	lifecycle := map[string]accountModel{
		modelKey(lc.Name, lc.Version): lc,
	}
	built := buildModel(dep, lifecycle, "2026-07-01")
	if built.ProviderRef != providerRef || built.Ref != "dep-primary" || built.CapabilitySource != "live" {
		t.Fatalf("unexpected built model identity: %+v", built)
	}
	if built.Pricing == nil || built.Pricing.InputPerMTokUSD != 2.50 {
		t.Fatalf("expected pricing for gpt-4o, got %+v", built.Pricing)
	}
	if !built.Deprecated {
		t.Fatal("expected Deprecated=true for Deprecating lifecycle status")
	}
	if len(built.Retirements) != 1 || built.Retirements[0].Surface != model.GatewayFoundry || built.Retirements[0].RetiresOn != "2027-01-15" || built.Retirements[0].AsOf != "2026-07-01" {
		t.Fatalf("unexpected retirements: %+v", built.Retirements)
	}

	var stable accountModel
	stable.LifecycleStatus = "Stable"
	mStable := modelprovider.Model{}
	applyLifecycle(&mStable, stable, "2026-07-01")
	if mStable.Deprecated || len(mStable.Retirements) != 0 {
		t.Fatalf("expected no deprecation/retirement for Stable, got %+v", mStable)
	}

	unknownBuilt := buildModel(emptyDep, nil, "2026-07-01")
	if unknownBuilt.Pricing != nil {
		t.Fatalf("expected nil pricing for unknown model, got %+v", unknownBuilt.Pricing)
	}
}

func TestUsageHelpersAndAccumulateMetricsP26(t *testing.T) {
	meta := []metricMetadataValue{
		{
			Name: struct {
				Value string `json:"value"`
			}{Value: "OtherDim"},
			Value: "ignored",
		},
		{
			Name: struct {
				Value string `json:"value"`
			}{Value: "ModelDeploymentName"},
			Value: "  dep-chat  ",
		},
	}
	if got := deploymentDimension(meta); got != "dep-chat" {
		t.Fatalf("deploymentDimension = %q, want dep-chat", got)
	}
	if got := deploymentDimension(nil); got != "" {
		t.Fatalf("deploymentDimension(nil) = %q, want empty", got)
	}

	tsStr := "2026-07-01T10:15:00Z"
	wantUnix := time.Date(2026, 7, 1, 10, 15, 0, 0, time.UTC).Unix()
	if got := bucketUnix(tsStr); got != wantUnix {
		t.Fatalf("bucketUnix(%q) = %d, want %d", tsStr, got, wantUnix)
	}
	if got := bucketUnix("not-a-timestamp"); got != 0 {
		t.Fatalf("bucketUnix(invalid) = %d, want 0", got)
	}
	if _, ok := parseRFC3339("   "); ok {
		t.Fatal("parseRFC3339(blank) should return false")
	}
	if parsed, ok := parseRFC3339("2026-07-01T10:15:00.123456Z"); !ok || parsed.Location() != time.UTC {
		t.Fatalf("parseRFC3339(nano) = (%v, %v)", parsed, ok)
	}

	fallback := time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC)
	if got := bucketTime(0, fallback); !got.Equal(fallback) {
		t.Fatalf("bucketTime(0) = %v, want %v", got, fallback)
	}
	if got := bucketTime(wantUnix, fallback); got.Unix() != wantUnix || got.Location() != time.UTC {
		t.Fatalf("bucketTime(%d) = %v", wantUnix, got)
	}

	inVal := 1200.4
	outVal := 350.6
	zeroVal := 0.0
	resp := metricsResponse{
		Value: []metricResult{
			{
				Name: struct {
					Value string `json:"value"`
				}{Value: metricInputTokens},
				Timeseries: []metricTimeseries{
					{
						Metadatavalues: nil, // skipped: no deployment dimension
						Data:           []metricDatapoint{{TimeStamp: tsStr, Total: &inVal}},
					},
					{
						Metadatavalues: meta,
						Data: []metricDatapoint{
							{TimeStamp: tsStr, Total: nil},      // skipped
							{TimeStamp: tsStr, Total: &zeroVal}, // skipped
							{TimeStamp: tsStr, Total: &inVal},   // rounds to 1200
						},
					},
				},
			},
			{
				Name: struct {
					Value string `json:"value"`
				}{Value: metricOutputTokens},
				Timeseries: []metricTimeseries{
					{
						Metadatavalues: meta,
						Data:           []metricDatapoint{{TimeStamp: tsStr, Total: &outVal}}, // rounds to 351
					},
				},
			},
		},
	}

	acc := map[usageKey]*inOut{}
	var keys []usageKey
	accumulateMetrics(resp, acc, &keys)
	if len(keys) != 1 {
		t.Fatalf("len(keys) = %d, want 1", len(keys))
	}
	gotIO := acc[keys[0]]
	if gotIO.in != 1200 || gotIO.out != 351 {
		t.Fatalf("accumulated = %+v, want in=1200 out=351", gotIO)
	}

	src := New()
	acct := account{ID: "/subscriptions/s1/accounts/a1", Location: "westeurope"}
	priced := src.usageSample(acct, keys[0], gotIO, "gpt-4o", fallback)
	if priced.ProviderRef != providerRef || priced.ModelRef != "dep-chat" || priced.Gateway != model.GatewayFoundry || priced.Provenance != model.ProvenanceEstimated {
		t.Fatalf("unexpected priced CostSample: %+v", priced)
	}
	if priced.InputTokens != 1200 || priced.OutputTokens != 351 || priced.CostMicroUSD <= 0 {
		t.Fatalf("expected non-zero derived cost for gpt-4o, got %+v", priced)
	}

	unpriced := src.usageSample(acct, usageKey{deployment: "dep-custom", bucket: 0}, gotIO, "unknown-model", fallback)
	if unpriced.CostMicroUSD != 0 || !unpriced.OccurredAt.Equal(fallback) {
		t.Fatalf("expected zero cost and fallback timestamp for unknown model, got %+v", unpriced)
	}
}
