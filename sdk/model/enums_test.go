// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package model_test

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestCostProvenanceValid(t *testing.T) {
	cases := []struct {
		p    model.CostProvenance
		want bool
	}{
		{model.ProvenanceEstimated, true},
		{model.ProvenanceBilled, true},
		{"", false},
		{"BILLED", false},
		{"invoiced", false},
	}

	for _, tc := range cases {
		if got := tc.p.Valid(); got != tc.want {
			t.Errorf("CostProvenance(%q).Valid() = %v, want %v", tc.p, got, tc.want)
		}
	}
}

func TestGatewayValid(t *testing.T) {
	cases := []struct {
		g    model.Gateway
		want bool
	}{
		{model.GatewayDirect, true},
		{model.GatewayBedrockMantle, true},
		{model.GatewayBedrockLegacy, true},
		{model.GatewayVertex, true},
		{model.GatewayFoundry, true},
		{model.GatewayClaudePlatformAWS, true},
		{"", false},
		{"custom-gateway", false},
		{"DIRECT", false},
	}

	for _, tc := range cases {
		if got := tc.g.Valid(); got != tc.want {
			t.Errorf("Gateway(%q).Valid() = %v, want %v", tc.g, got, tc.want)
		}
	}
}

func TestSeverityAtLeastMatrix(t *testing.T) {
	ordered := []model.Severity{
		model.SeverityInfo,
		model.SeverityLow,
		model.SeverityMedium,
		model.SeverityHigh,
		model.SeverityCritical,
	}

	for i, s := range ordered {
		if !s.Valid() {
			t.Errorf("Severity(%q).Valid() = false, want true", s)
		}
		for j, floor := range ordered {
			want := i >= j
			if got := s.AtLeast(floor); got != want {
				t.Errorf("%q.AtLeast(%q) = %v, want %v", s, floor, got, want)
			}
		}
		// Unknown floor must fail closed even for critical severity.
		if s.AtLeast(model.Severity("unknown")) {
			t.Errorf("%q.AtLeast(unknown) = true, want false", s)
		}
		if s.AtLeast(model.Severity("")) {
			t.Errorf("%q.AtLeast(empty) = true, want false", s)
		}
	}

	if model.Severity("unknown").AtLeast(model.Severity("unknown")) {
		t.Error("unknown.AtLeast(unknown) must be false")
	}
}

func TestSignalSourceConstantsDistinctAndNonEmpty(t *testing.T) {
	sources := []model.SignalSource{
		model.SignalOTEL,
		model.SignalMCPAnnotation,
		model.SignalPGAudit,
		model.SignalCloudTrail,
		model.SignalEBPF,
		model.SignalPolicy,
		model.SignalA2A,
		model.SignalConfig,
		model.SignalCMA,
		model.SignalScopedGrant,
		model.SignalGitHub,
		model.SignalGitLab,
		model.SignalAgentCore,
		model.SignalCoT,
		model.SignalSessionLaunch,
	}

	seen := make(map[model.SignalSource]struct{}, len(sources))
	for _, s := range sources {
		if s == "" {
			t.Fatal("seeded SignalSource constant must not be empty")
		}
		if _, dup := seen[s]; dup {
			t.Fatalf("duplicate SignalSource constant %q", s)
		}
		seen[s] = struct{}{}
	}
}

func TestInventoryCoverageValidationEdgeCases(t *testing.T) {
	resultCases := []struct {
		state  string
		reason string
		want   bool
	}{
		{"complete", "", true},
		{"complete", "exhausted", true},
		{"partial", "page_limit", true},
		{"partial", "member_limit", true},
		{"unavailable", "provider_error", true},
		{"unsupported", "disabled", true},
		{"unknown", "commit_outcome_unknown", true},
		{"", "exhausted", false},
		{"finished", "exhausted", false},
		{"complete", "unbounded free text", false},
	}
	for _, tc := range resultCases {
		if got := model.ValidInventoryResult(tc.state, tc.reason); got != tc.want {
			t.Errorf("ValidInventoryResult(%q, %q) = %v, want %v", tc.state, tc.reason, got, tc.want)
		}
	}

	fpCases := []struct {
		name string
		fp   string
		want bool
	}{
		{"empty allowed", "", true},
		{"valid sha256", strings.Repeat("a", 64), true},
		{"mixed digits and hex", strings.Repeat("09af", 16), true},
		{"too short", strings.Repeat("a", 63), false},
		{"too long", strings.Repeat("a", 65), false},
		{"uppercase rejected", strings.Repeat("A", 64), false},
		{"non-hex rejected", strings.Repeat("g", 64), false},
	}
	for _, tc := range fpCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := model.ValidInventoryFingerprint(tc.fp); got != tc.want {
				t.Fatalf("ValidInventoryFingerprint(%q) = %v, want %v", tc.fp, got, tc.want)
			}
		})
	}

	obsCases := []struct {
		obs  model.Observation
		want model.ObservationType
	}{
		{model.InventoryCollectionStart{}, "inventory_collection_start"},
		{model.InventoryCollectionMember{}, "inventory_collection_member"},
		{model.InventoryCollectionReport{}, "inventory_collection_report"},
	}
	for _, tc := range obsCases {
		if got := tc.obs.ObservationType(); got != tc.want {
			t.Errorf("%T.ObservationType() = %q, want %q", tc.obs, got, tc.want)
		}
	}
}
