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

func p40Price(in, out float64) *modelprovider.ModelPricing {
	return &modelprovider.ModelPricing{InputPerMTokUSD: in, OutputPerMTokUSD: out, Currency: "USD"}
}

func p40Catalog() modelprovider.Catalog {
	return modelprovider.Catalog{
		Models: []modelprovider.Model{
			{
				ProviderRef:           modelprovider.ProviderAnthropic,
				Ref:                   "expensive-fast",
				Pricing:               p40Price(10, 30),
				ObservedLatencyMillis: 25,
				ContextWindow:         128000,
				Capabilities:          []modelprovider.Capability{modelprovider.CapToolUse, modelprovider.CapVision, modelprovider.CapComputerUse},
			},
			{
				ProviderRef:           modelprovider.ProviderOpenAI,
				Ref:                   "cheap-slow",
				Pricing:               p40Price(0.5, 1.5),
				ObservedLatencyMillis: 180,
				ContextWindow:         64000,
				Capabilities:          []modelprovider.Capability{modelprovider.CapToolUse, modelprovider.CapVision},
			},
			{
				ProviderRef:           modelprovider.ProviderOllama,
				Ref:                   "unpriced-unmeasured",
				Pricing:               nil,
				ObservedLatencyMillis: 0,
				ContextWindow:         0, // unknown context window -> never excluded by MinContextWindow
				Capabilities:          []modelprovider.Capability{modelprovider.CapToolUse},
			},
			{
				ProviderRef:           modelprovider.ProviderAnthropic,
				Ref:                   "deprecated-cheapest",
				Pricing:               p40Price(0.05, 0.05),
				ObservedLatencyMillis: 10,
				ContextWindow:         200000,
				Deprecated:            true,
				Capabilities:          []modelprovider.Capability{modelprovider.CapToolUse},
			},
		},
	}
}

func TestPolicyValidAndFallbackP40(t *testing.T) {
	cases := []struct {
		policy Policy
		valid  bool
	}{
		{PolicyCost, true},
		{PolicyLatency, true},
		{PolicyCapability, true},
		{PolicyPinned, true},
		{Policy(""), false},
		{Policy("random"), false},
	}
	for _, tc := range cases {
		if got := tc.policy.Valid(); got != tc.valid {
			t.Errorf("Policy(%q).Valid() = %v, want %v", tc.policy, got, tc.valid)
		}
	}

	r := NewNativeRouter(p40Catalog(), Policy("unknown"))
	d, err := r.Route(context.Background(), Requirement{})
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	if d.Policy != PolicyCost {
		t.Errorf("fallback policy = %q, want %q", d.Policy, PolicyCost)
	}
	if d.Primary.ModelRef != "cheap-slow" {
		t.Errorf("primary = %q, want cheap-slow", d.Primary.ModelRef)
	}
}

func TestNativeRoutingPoliciesAndFiltersP40(t *testing.T) {
	cat := p40Catalog()

	t.Run("PolicyLatency orders measured ascending and unknown last", func(t *testing.T) {
		d, err := NewNativeRouter(cat, PolicyLatency).Route(context.Background(), Requirement{})
		if err != nil {
			t.Fatalf("Route: %v", err)
		}
		chain := d.Chain()
		if len(chain) != 3 {
			t.Fatalf("chain len = %d, want 3", len(chain))
		}
		want := []string{"expensive-fast", "cheap-slow", "unpriced-unmeasured"}
		for i, w := range want {
			if chain[i].ModelRef != w {
				t.Errorf("chain[%d] = %q, want %q", i, chain[i].ModelRef, w)
			}
		}
	})

	t.Run("PolicyCapability preserves catalog order", func(t *testing.T) {
		d, err := NewNativeRouter(cat, PolicyCapability).Route(context.Background(), Requirement{
			RequiredCapabilities: []modelprovider.Capability{modelprovider.CapVision},
		})
		if err != nil {
			t.Fatalf("Route: %v", err)
		}
		chain := d.Chain()
		if len(chain) != 2 || chain[0].ModelRef != "expensive-fast" || chain[1].ModelRef != "cheap-slow" {
			t.Fatalf("unexpected capability chain: %+v", chain)
		}
	})

	t.Run("PolicyPinned ignored when pinned model filtered out", func(t *testing.T) {
		d, err := NewNativeRouter(cat, PolicyPinned).Route(context.Background(), Requirement{
			PinnedModel:        "expensive-fast",
			PreferredProviders: []string{modelprovider.ProviderOpenAI, modelprovider.ProviderOllama},
		})
		if err != nil {
			t.Fatalf("Route: %v", err)
		}
		if d.Primary.ModelRef != "cheap-slow" {
			t.Fatalf("primary = %q, want cheap-slow", d.Primary.ModelRef)
		}
	})

	t.Run("AllowDeprecated includes deprecated model and MinContextWindow excludes smaller known windows", func(t *testing.T) {
		d, err := NewNativeRouter(cat, PolicyCost).Route(context.Background(), Requirement{
			AllowDeprecated:  true,
			MinContextWindow: 100000,
		})
		if err != nil {
			t.Fatalf("Route: %v", err)
		}
		chain := d.Chain()
		if len(chain) != 3 {
			t.Fatalf("chain len = %d, want 3 (deprecated-cheapest, expensive-fast, unpriced-unmeasured)", len(chain))
		}
		if chain[0].ModelRef != "deprecated-cheapest" {
			t.Errorf("primary = %q, want deprecated-cheapest", chain[0].ModelRef)
		}
		for _, tgt := range chain {
			if tgt.ModelRef == "cheap-slow" {
				t.Error("cheap-slow (64k context) should have been excluded by MinContextWindow=100000")
			}
		}
	})

	t.Run("empty catalog returns ErrNoCandidate", func(t *testing.T) {
		_, err := NewNativeRouter(modelprovider.Catalog{}, PolicyCost).Route(context.Background(), Requirement{})
		if !errors.Is(err, ErrNoCandidate) {
			t.Fatalf("err = %v, want ErrNoCandidate", err)
		}
	})
}

func TestGatewayRouterRewritesAndMasksP40(t *testing.T) {
	const ep = "https://gateway.internal.example/v1"
	r := NewGatewayRouter(p40Catalog(), PolicyCost, ep)

	// Gateway masks non-streaming capabilities such as CapToolUse.
	if _, err := r.Route(context.Background(), Requirement{
		RequiredCapabilities: []modelprovider.Capability{modelprovider.CapToolUse},
	}); !errors.Is(err, ErrNoCandidate) {
		t.Fatalf("Route(CapToolUse via gateway) err = %v, want ErrNoCandidate", err)
	}
	d, err := r.Route(context.Background(), Requirement{})
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	if !strings.HasPrefix(d.Reason, "via gateway "+ep+": ") {
		t.Errorf("Reason = %q, want prefix %q", d.Reason, "via gateway "+ep+": ")
	}
	for i, tgt := range d.Chain() {
		if !tgt.ViaGateway || tgt.Endpoint != ep {
			t.Errorf("chain[%d] = %+v, want ViaGateway=true Endpoint=%q", i, tgt, ep)
		}
	}

	// Error propagation when no candidate matches through gateway.
	_, err = r.Route(context.Background(), Requirement{
		PreferredProviders: []string{"nonexistent-provider"},
	})
	if !errors.Is(err, ErrNoCandidate) {
		t.Fatalf("err = %v, want ErrNoCandidate", err)
	}
}

func TestInternalHelpersP40(t *testing.T) {
	if got := latencyRank(modelprovider.Model{ObservedLatencyMillis: 0}); got != 1<<62-1 {
		t.Errorf("latencyRank(0) = %d, want max", got)
	}
	if got := latencyRank(modelprovider.Model{ObservedLatencyMillis: -5}); got != 1<<62-1 {
		t.Errorf("latencyRank(-5) = %d, want max", got)
	}
	if got := latencyRank(modelprovider.Model{ObservedLatencyMillis: 42}); got != 42 {
		t.Errorf("latencyRank(42) = %d, want 42", got)
	}
	if got := blendedPrice(modelprovider.Model{Pricing: nil}); got != 1e18 {
		t.Errorf("blendedPrice(nil) = %v, want 1e18", got)
	}
	if got := blendedPrice(modelprovider.Model{Pricing: p40Price(1.5, 2.5)}); got != 4.0 {
		t.Errorf("blendedPrice(1.5, 2.5) = %v, want 4.0", got)
	}
	if !providerAllowed("anything", nil) {
		t.Error("providerAllowed with empty allow-list should be true")
	}
	if providerAllowed("a", []string{"b", "c"}) {
		t.Error("providerAllowed should be false when absent")
	}
	if !hasAll(modelprovider.Model{}, nil) {
		t.Error("hasAll(empty) should be true")
	}
}
