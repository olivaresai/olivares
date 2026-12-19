// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package modelrouter

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/modelprovider"
)

func p65Price(in, out float64) *modelprovider.ModelPricing {
	return &modelprovider.ModelPricing{InputPerMTokUSD: in, OutputPerMTokUSD: out, Currency: "USD"}
}

func TestPolicyValidAndFallbackToCostP65(t *testing.T) {
	for _, p := range []Policy{PolicyCost, PolicyLatency, PolicyCapability, PolicyPinned} {
		if !p.Valid() {
			t.Errorf("Policy(%q).Valid() = false, want true", p)
		}
	}
	for _, p := range []Policy{"", "random", "COST"} {
		if p.Valid() {
			t.Errorf("Policy(%q).Valid() = true, want false", p)
		}
	}

	cat := modelprovider.Catalog{Models: []modelprovider.Model{
		{ProviderRef: "p1", Ref: "expensive", Pricing: p65Price(10, 20)},
		{ProviderRef: "p1", Ref: "cheap", Pricing: p65Price(1, 2)},
	}}
	r := NewNativeRouter(cat, Policy("unknown"))
	d, err := r.Route(context.Background(), Requirement{})
	if err != nil {
		t.Fatalf("Route failed: %v", err)
	}
	if d.Policy != PolicyCost || d.Primary.ModelRef != "cheap" {
		t.Errorf("expected fallback to PolicyCost choosing cheap, got policy=%q primary=%+v", d.Policy, d.Primary)
	}
}

func TestFilterConstraintsAndAllowDeprecatedP65(t *testing.T) {
	cat := modelprovider.Catalog{Models: []modelprovider.Model{
		{ProviderRef: "anthropic", Ref: "dep-model", Deprecated: true, ContextWindow: 200000, Capabilities: []modelprovider.Capability{modelprovider.CapToolUse}},
		{ProviderRef: "openai", Ref: "small-ctx", ContextWindow: 8000, Capabilities: []modelprovider.Capability{modelprovider.CapToolUse}},
		{ProviderRef: "openai", Ref: "unknown-ctx", ContextWindow: 0, Capabilities: []modelprovider.Capability{modelprovider.CapToolUse}},
		{ProviderRef: "cohere", Ref: "large-ctx", ContextWindow: 128000, Capabilities: []modelprovider.Capability{modelprovider.CapStreaming}},
	}}

	r := NewNativeRouter(cat, PolicyCapability)

	// Deprecated excluded by default, small-ctx excluded by MinContextWindow, unknown-ctx kept.
	d, err := r.Route(context.Background(), Requirement{
		MinContextWindow:     32000,
		RequiredCapabilities: []modelprovider.Capability{modelprovider.CapToolUse},
	})
	if err != nil {
		t.Fatalf("Route failed: %v", err)
	}
	if d.Primary.ModelRef != "unknown-ctx" || len(d.Fallbacks) != 0 {
		t.Errorf("expected only unknown-ctx, got primary=%+v fallbacks=%+v", d.Primary, d.Fallbacks)
	}

	// AllowDeprecated includes dep-model; PreferredProviders narrows to anthropic.
	d2, err := r.Route(context.Background(), Requirement{
		AllowDeprecated:    true,
		PreferredProviders: []string{"anthropic"},
	})
	if err != nil {
		t.Fatalf("Route with AllowDeprecated failed: %v", err)
	}
	if d2.Primary.ModelRef != "dep-model" {
		t.Errorf("expected dep-model, got %+v", d2.Primary)
	}

	// Unsatisfiable requirement returns ErrNoCandidate.
	if _, err := r.Route(context.Background(), Requirement{PreferredProviders: []string{"none"}}); !errors.Is(err, ErrNoCandidate) {
		t.Errorf("expected ErrNoCandidate, got %v", err)
	}
}

func TestOrderingPoliciesAndTieBreakingP65(t *testing.T) {
	cat := modelprovider.Catalog{Models: []modelprovider.Model{
		{ProviderRef: "p", Ref: "unpriced", ObservedLatencyMillis: 0},
		{ProviderRef: "p", Ref: "mid-a", Pricing: p65Price(2, 3), ObservedLatencyMillis: 250},
		{ProviderRef: "p", Ref: "mid-b", Pricing: p65Price(1, 4), ObservedLatencyMillis: 120},
		{ProviderRef: "p", Ref: "expensive", Pricing: p65Price(10, 10), ObservedLatencyMillis: -5},
	}}

	// PolicyCost: mid-a and mid-b tie at blended=5 -> stable catalog order keeps mid-a first; unpriced sorts last.
	dCost, err := NewNativeRouter(cat, PolicyCost).Route(context.Background(), Requirement{})
	if err != nil {
		t.Fatalf("PolicyCost Route: %v", err)
	}
	chainCost := dCost.Chain()
	wantCost := []string{"mid-a", "mid-b", "expensive", "unpriced"}
	for i, w := range wantCost {
		if chainCost[i].ModelRef != w {
			t.Fatalf("cost[%d] = %q, want %q", i, chainCost[i].ModelRef, w)
		}
	}

	// PolicyLatency: 120 < 250 < unknown (0 and -5 preserve catalog order: unpriced then expensive).
	dLat, err := NewNativeRouter(cat, PolicyLatency).Route(context.Background(), Requirement{})
	if err != nil {
		t.Fatalf("PolicyLatency Route: %v", err)
	}
	chainLat := dLat.Chain()
	wantLat := []string{"mid-b", "mid-a", "unpriced", "expensive"}
	for i, w := range wantLat {
		if chainLat[i].ModelRef != w {
			t.Fatalf("latency[%d] = %q, want %q", i, chainLat[i].ModelRef, w)
		}
	}

	// PolicyPinned: pinned "expensive" goes first, then remaining ordered by cost.
	dPin, err := NewNativeRouter(cat, PolicyPinned).Route(context.Background(), Requirement{PinnedModel: "expensive"})
	if err != nil {
		t.Fatalf("PolicyPinned Route: %v", err)
	}
	if dPin.Primary.ModelRef != "expensive" || dPin.Fallbacks[0].ModelRef != "mid-a" {
		t.Errorf("unexpected pinned ordering: primary=%+v fallbacks=%+v", dPin.Primary, dPin.Fallbacks)
	}

	// PolicyCapability preserves catalog order.
	dCap, err := NewNativeRouter(cat, PolicyCapability).Route(context.Background(), Requirement{})
	if err != nil {
		t.Fatalf("PolicyCapability Route: %v", err)
	}
	if dCap.Primary.ModelRef != "unpriced" {
		t.Errorf("PolicyCapability primary = %q, want unpriced", dCap.Primary.ModelRef)
	}
}

func TestDecisionChainAndGatewayRouterRewriteP65(t *testing.T) {
	cat := modelprovider.Catalog{Models: []modelprovider.Model{
		{ProviderRef: "openai", Ref: "m1", Pricing: p65Price(1, 1), Capabilities: []modelprovider.Capability{modelprovider.CapStreaming}},
		{ProviderRef: "anthropic", Ref: "m2", Pricing: p65Price(2, 2), Capabilities: []modelprovider.Capability{modelprovider.CapStreaming}},
	}}

	gw := NewGatewayRouter(cat, PolicyCost, "https://gw.example.test/v1")
	d, err := gw.Route(context.Background(), Requirement{RequiredCapabilities: []modelprovider.Capability{modelprovider.CapStreaming}})
	if err != nil {
		t.Fatalf("gateway Route: %v", err)
	}
	if !strings.HasPrefix(d.Reason, "via gateway https://gw.example.test/v1: ") {
		t.Errorf("unexpected gateway reason: %q", d.Reason)
	}
	chain := d.Chain()
	if len(chain) != 2 {
		t.Fatalf("expected chain len 2, got %d", len(chain))
	}
	for i, tgt := range chain {
		if !tgt.ViaGateway || tgt.Endpoint != "https://gw.example.test/v1" {
			t.Errorf("chain[%d] not rewritten for gateway: %+v", i, tgt)
		}
	}

	// Empty catalog propagates ErrNoCandidate through gatewayRouter.
	emptyGW := NewGatewayRouter(modelprovider.Catalog{}, PolicyCost, "https://gw.example.test/v1")
	if _, err := emptyGW.Route(context.Background(), Requirement{}); !errors.Is(err, ErrNoCandidate) {
		t.Errorf("expected ErrNoCandidate from empty gateway router, got %v", err)
	}
}

func TestLatencyRankBlendedPriceProviderAllowedHasAllP65(t *testing.T) {
	if latencyRank(modelprovider.Model{ObservedLatencyMillis: 0}) != 1<<62-1 {
		t.Errorf("zero latencyRank should be sentinel")
	}
	if latencyRank(modelprovider.Model{ObservedLatencyMillis: -10}) != 1<<62-1 {
		t.Errorf("negative latencyRank should be sentinel")
	}
	if latencyRank(modelprovider.Model{ObservedLatencyMillis: 75}) != 75 {
		t.Errorf("positive latencyRank should equal observed millis")
	}

	if blendedPrice(modelprovider.Model{}) != 1e18 {
		t.Errorf("nil pricing blendedPrice should be 1e18")
	}
	if blendedPrice(modelprovider.Model{Pricing: p65Price(1.5, 4.5)}) != 6.0 {
		t.Errorf("blendedPrice(1.5,4.5) should be 6.0")
	}

	if !providerAllowed("any", nil) {
		t.Errorf("empty allow list should permit any provider")
	}
	if !providerAllowed("cohere", []string{"openai", "cohere"}) || providerAllowed("gemini", []string{"openai", "cohere"}) {
		t.Errorf("unexpected providerAllowed result")
	}

	m := modelprovider.Model{Capabilities: []modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapToolUse}}
	if !hasAll(m, nil) || !hasAll(m, []modelprovider.Capability{modelprovider.CapStreaming}) {
		t.Errorf("hasAll should return true for empty/present caps")
	}
	if hasAll(m, []modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapStructuredOutputs}) {
		t.Errorf("hasAll should return false when a required cap is missing")
	}
}
