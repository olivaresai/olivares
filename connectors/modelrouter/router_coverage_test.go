// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package modelrouter

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/modelprovider"
)

func TestPolicyValidTable(t *testing.T) {
	cases := []struct {
		p    Policy
		want bool
	}{
		{PolicyCost, true},
		{PolicyLatency, true},
		{PolicyCapability, true},
		{PolicyPinned, true},
		{Policy(""), false},
		{Policy("random"), false},
	}
	for _, tc := range cases {
		if got := tc.p.Valid(); got != tc.want {
			t.Errorf("Policy(%q).Valid() = %v, want %v", tc.p, got, tc.want)
		}
	}
}

func TestNative_PolicyCapabilityPreservesCatalogOrder(t *testing.T) {
	cat := modelprovider.Catalog{
		Models: []modelprovider.Model{
			{ProviderRef: modelprovider.ProviderAnthropic, Ref: "opus", Pricing: price(15, 75), Capabilities: []modelprovider.Capability{modelprovider.CapVision}},
			{ProviderRef: modelprovider.ProviderAnthropic, Ref: "sonnet", Pricing: price(3, 15), Capabilities: []modelprovider.Capability{modelprovider.CapVision}},
			{ProviderRef: modelprovider.ProviderAnthropic, Ref: "haiku", Pricing: price(0.8, 4), Capabilities: []modelprovider.Capability{modelprovider.CapToolUse}},
		},
	}
	r := NewNativeRouter(cat, PolicyCapability)
	d, err := r.Route(context.Background(), Requirement{RequiredCapabilities: []modelprovider.Capability{modelprovider.CapVision}})
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	want := []string{"opus", "sonnet"}
	if got := refs(d.Chain()); !reflect.DeepEqual(got, want) {
		t.Fatalf("PolicyCapability order = %v, want %v", got, want)
	}
	if d.Policy != PolicyCapability {
		t.Fatalf("Policy = %q, want %q", d.Policy, PolicyCapability)
	}
}

func TestNative_AllowDeprecatedAndMinContextExclusion(t *testing.T) {
	cat := modelprovider.Catalog{
		Models: []modelprovider.Model{
			{ProviderRef: modelprovider.ProviderAnthropic, Ref: "small-ctx", Pricing: price(0.5, 1), ContextWindow: 8000},
			{ProviderRef: modelprovider.ProviderAnthropic, Ref: "large-ctx", Pricing: price(2, 6), ContextWindow: 128000},
			{ProviderRef: modelprovider.ProviderAnthropic, Ref: "unknown-ctx", Pricing: price(5, 10), ContextWindow: 0},
			{ProviderRef: modelprovider.ProviderAnthropic, Ref: "deprecated-cheap", Pricing: price(0.1, 0.1), ContextWindow: 128000, Deprecated: true},
		},
	}

	r := NewNativeRouter(cat, PolicyCost)

	// MinContextWindow excludes known smaller window (small-ctx) but retains unknown (0) window.
	d, err := r.Route(context.Background(), Requirement{MinContextWindow: 64000})
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	want := []string{"large-ctx", "unknown-ctx"}
	if got := refs(d.Chain()); !reflect.DeepEqual(got, want) {
		t.Fatalf("MinContextWindow chain = %v, want %v", got, want)
	}

	// AllowDeprecated includes deprecated-cheap and selects it first by cost.
	dDep, err := r.Route(context.Background(), Requirement{MinContextWindow: 64000, AllowDeprecated: true})
	if err != nil {
		t.Fatalf("Route AllowDeprecated: %v", err)
	}
	if dDep.Primary.ModelRef != "deprecated-cheap" {
		t.Fatalf("AllowDeprecated primary = %q, want deprecated-cheap", dDep.Primary.ModelRef)
	}
}

func TestNative_PolicyPinnedFilteredOutFallsBackToCost(t *testing.T) {
	r := NewNativeRouter(sampleCatalog(), PolicyPinned)
	// Pinned model "haiku" lacks CapVision, so correctness wins and sonnet leads before opus.
	d, err := r.Route(context.Background(), Requirement{
		RequiredCapabilities: []modelprovider.Capability{modelprovider.CapVision},
		PinnedModel:          "haiku",
	})
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	want := []string{"sonnet", "opus"}
	if got := refs(d.Chain()); !reflect.DeepEqual(got, want) {
		t.Fatalf("chain = %v, want %v", got, want)
	}
}

func TestNative_PolicyLatencyOrderingAndRankHelper(t *testing.T) {
	cat := modelprovider.Catalog{
		Models: []modelprovider.Model{
			{ProviderRef: modelprovider.ProviderAnthropic, Ref: "unmeasured", ObservedLatencyMillis: 0},
			{ProviderRef: modelprovider.ProviderAnthropic, Ref: "slow", ObservedLatencyMillis: 250},
			{ProviderRef: modelprovider.ProviderAnthropic, Ref: "fast-a", ObservedLatencyMillis: 50},
			{ProviderRef: modelprovider.ProviderAnthropic, Ref: "fast-b", ObservedLatencyMillis: 50},
		},
	}
	r := NewNativeRouter(cat, PolicyLatency)
	d, err := r.Route(context.Background(), Requirement{})
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	want := []string{"fast-a", "fast-b", "slow", "unmeasured"}
	if got := refs(d.Chain()); !reflect.DeepEqual(got, want) {
		t.Fatalf("PolicyLatency chain = %v, want %v", got, want)
	}

	if latencyRank(modelprovider.Model{ObservedLatencyMillis: -5}) != (1<<62 - 1) {
		t.Fatal("negative latency should sort last")
	}
	if blendedPrice(modelprovider.Model{}) != 1e18 {
		t.Fatal("nil pricing should return 1e18")
	}
	if blendedPrice(modelprovider.Model{Pricing: price(1.5, 2.5)}) != 4.0 {
		t.Fatal("blendedPrice did not sum input and output")
	}
}

func TestFilterHelperFunctionsAndGatewayReason(t *testing.T) {
	if !providerAllowed("anthropic", nil) {
		t.Fatal("empty allowlist must allow any provider")
	}
	if !providerAllowed("ollama", []string{"anthropic", "ollama"}) {
		t.Fatal("expected matching provider to be allowed")
	}
	if providerAllowed("openai", []string{"anthropic", "ollama"}) {
		t.Fatal("expected non-matching provider to be rejected")
	}

	m := modelprovider.Model{Capabilities: []modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapToolUse}}
	if !hasAll(m, nil) || !hasAll(m, []modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapToolUse}) {
		t.Fatal("hasAll failed for satisfied capabilities")
	}
	if hasAll(m, []modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapVision}) {
		t.Fatal("hasAll should return false when a capability is missing")
	}

	// GatewayRouter prefixes Reason and leaves caller's original catalog capabilities intact.
	cat := claudeToolCatalog()
	origCapCount := len(cat.Models[0].Capabilities)
	gw := NewGatewayRouter(cat, PolicyCost, "https://gw.example.test")
	if len(cat.Models[0].Capabilities) != origCapCount {
		t.Fatal("NewGatewayRouter mutated caller catalog")
	}
	d, err := gw.Route(context.Background(), Requirement{})
	if err != nil {
		t.Fatalf("gw.Route: %v", err)
	}
	if !strings.HasPrefix(d.Reason, "via gateway https://gw.example.test: ") {
		t.Fatalf("unexpected gateway reason: %q", d.Reason)
	}
	if _, err := gw.Route(context.Background(), Requirement{PreferredProviders: []string{"nonexistent"}}); !errors.Is(err, ErrNoCandidate) {
		t.Fatalf("err = %v, want ErrNoCandidate", err)
	}
}
