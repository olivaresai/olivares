// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cohere

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestFamilyForLongestPrefixAndHelpers(t *testing.T) {
	cases := []struct {
		name       string
		wantOK     bool
		wantPrefix string
		wantIn     float64
		wantOut    float64
	}{
		{"command-r-plus-08-2024", true, "command-r-plus", 2.5, 10.0},
		{"command-r-08-2024", true, "command-r", 0.15, 0.60},
		{"command-a-03-2025", true, "command-a", 2.5, 10.0},
		{"embed-english-v3.0", true, "embed-english-v3.0", 0.10, 0},
		{"embed-multilingual-v3.0", true, "embed-multilingual-v3.0", 0.10, 0},
		{"embed-v4.0", true, "embed-v4.0", 0.10, 0},
		{"rerank-v3.5", true, "rerank-v3.5", 2.0, 0},
		{"unknown-custom-model", false, "", 0, 0},
		{"", false, "", 0, 0},
	}
	for _, tc := range cases {
		f, ok := familyFor(tc.name)
		if ok != tc.wantOK {
			t.Errorf("familyFor(%q) ok = %v, want %v", tc.name, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if f.prefix != tc.wantPrefix || f.pricing.InputPerMTokUSD != tc.wantIn || f.pricing.OutputPerMTokUSD != tc.wantOut {
			t.Errorf("familyFor(%q) = prefix=%q in=%v out=%v, want %q %v %v",
				tc.name, f.prefix, f.pricing.InputPerMTokUSD, f.pricing.OutputPerMTokUSD, tc.wantPrefix, tc.wantIn, tc.wantOut)
		}
	}

	if !hasPrefix("command-r", "command") || hasPrefix("cmd", "command") || !hasPrefix("abc", "") {
		t.Fatal("hasPrefix returned unexpected result")
	}
}

func TestCapabilitiesAndDeclaredCatalogHelpers(t *testing.T) {
	t.Run("liveCapabilities", func(t *testing.T) {
		gotChat := liveCapabilities([]string{"chat", "embed"})
		wantChat := []modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapToolUse}
		if !reflect.DeepEqual(gotChat, wantChat) {
			t.Fatalf("liveCapabilities(chat,embed) = %v, want %v", gotChat, wantChat)
		}
		if got := liveCapabilities([]string{"embed", "rerank"}); len(got) != 0 {
			t.Fatalf("liveCapabilities(embed,rerank) = %v, want empty", got)
		}
	})

	t.Run("mergeCaps_deduplicates_preserving_order", func(t *testing.T) {
		got := mergeCaps(
			[]modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapToolUse},
			[]modelprovider.Capability{modelprovider.CapToolUse, modelprovider.CapStructuredOutputs},
		)
		want := []modelprovider.Capability{
			modelprovider.CapStreaming,
			modelprovider.CapToolUse,
			modelprovider.CapStructuredOutputs,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("mergeCaps = %v, want %v", got, want)
		}
	})

	t.Run("buildDeclaredModel_unknown_leaves_nil_pricing", func(t *testing.T) {
		m := buildDeclaredModel("custom-unlisted", "Custom")
		if m.ProviderRef != modelprovider.ProviderCohere || m.CapabilitySource != "declared" || m.Pricing != nil {
			t.Fatalf("unexpected unknown declared model: %+v", m)
		}
	})

	t.Run("declaredCatalogModels_matches_declared_list", func(t *testing.T) {
		models := declaredCatalogModels()
		if len(models) != len(declaredModelIDs) {
			t.Fatalf("len(declaredCatalogModels) = %d, want %d", len(models), len(declaredModelIDs))
		}
		for _, m := range models {
			if m.Pricing == nil || m.Pricing.Source != modelprovider.PricingList || m.Pricing.AsOf != pricingAsOf {
				t.Fatalf("model %q missing list pricing metadata: %+v", m.Ref, m.Pricing)
			}
		}
	})
}

func TestMeterPricingAndClamping(t *testing.T) {
	fixed := time.Date(2026, 7, 2, 15, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	// Priced model with zero time uses connector clock and clamps negative token counts.
	sample, ok := s.Meter("command-r-plus-08-2024", 1_000_000, -50, time.Time{})
	if !ok {
		t.Fatal("expected command-r-plus to be priced")
	}
	if !sample.OccurredAt.Equal(fixed) {
		t.Fatalf("OccurredAt = %v, want %v", sample.OccurredAt, fixed)
	}
	if sample.InputTokens != 1_000_000 || sample.OutputTokens != 0 {
		t.Fatalf("tokens = %d/%d, want 1000000/0", sample.InputTokens, sample.OutputTokens)
	}
	if sample.CostMicroUSD != 2_500_000 {
		t.Fatalf("CostMicroUSD = %d, want 2500000", sample.CostMicroUSD)
	}
	if sample.Provenance != model.ProvenanceEstimated || sample.CostType != costTypeCohere {
		t.Fatalf("provenance/costType = %q/%q, want estimated/%q", sample.Provenance, sample.CostType, costTypeCohere)
	}

	// Uncataloged model returns ok=false and zero cost.
	explicitAt := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	unpriced, ok := s.Meter("unknown-model", 500, 200, explicitAt)
	if ok {
		t.Fatal("expected unknown model to return ok=false")
	}
	if unpriced.CostMicroUSD != 0 || !unpriced.OccurredAt.Equal(explicitAt) {
		t.Fatalf("unexpected unpriced sample: %+v", unpriced)
	}

	if maxInt64(-10, 0) != 0 || maxInt64(42, 0) != 42 {
		t.Fatal("maxInt64 returned unexpected value")
	}
}

func TestSourceDescriptorOpenCloseAndClock(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":  "https://cohere.example.test///",
		"max_pages": "-5",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.baseURL != "https://cohere.example.test" {
		t.Fatalf("baseURL = %q, want trimmed URL", s.baseURL)
	}
	if s.maxPages != defaultMaxPages {
		t.Fatalf("maxPages = %d, want default %d", s.maxPages, defaultMaxPages)
	}
	if s.clock().IsZero() {
		t.Fatal("default clock returned zero time")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	caveat := s.coverageCaveat()
	if caveat.Kind != "posture" || caveat.SubjectKind != subjectCoverage || !strings.Contains(caveat.Title, "Model Vault") {
		t.Fatalf("unexpected coverageCaveat: %+v", caveat)
	}
}
