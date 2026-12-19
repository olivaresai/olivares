// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mistral

import (
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestFamilyForLongestPrefixCoverage(t *testing.T) {
	tests := []struct {
		name       string
		modelID    string
		wantOK     bool
		wantPrefix string
		wantInput  float64
		wantOutput float64
	}{
		{
			name:       "codestral-embed beats codestral",
			modelID:    "codestral-embed-2505",
			wantOK:     true,
			wantPrefix: "codestral-embed",
			wantInput:  0.15,
			wantOutput: 0,
		},
		{
			name:       "codestral matches chat codestral",
			modelID:    "codestral-latest",
			wantOK:     true,
			wantPrefix: "codestral",
			wantInput:  0.3,
			wantOutput: 0.9,
		},
		{
			name:       "mistral-large dated id",
			modelID:    "mistral-large-2411",
			wantOK:     true,
			wantPrefix: "mistral-large",
			wantInput:  0.5,
			wantOutput: 1.5,
		},
		{
			name:       "magistral-medium reasoning model",
			modelID:    "magistral-medium-latest",
			wantOK:     true,
			wantPrefix: "magistral-medium",
			wantInput:  2,
			wantOutput: 5,
		},
		{
			name:    "unknown model returns false",
			modelID: "custom-finetune-1",
			wantOK:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, ok := familyFor(tc.modelID)
			if ok != tc.wantOK {
				t.Fatalf("familyFor(%q) ok = %v, want %v", tc.modelID, ok, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if f.prefix != tc.wantPrefix || f.pricing.InputPerMTokUSD != tc.wantInput || f.pricing.OutputPerMTokUSD != tc.wantOutput {
				t.Errorf("familyFor(%q) = %+v, want prefix=%q in=%v out=%v", tc.modelID, f, tc.wantPrefix, tc.wantInput, tc.wantOutput)
			}
		})
	}
}

func TestCapabilitiesAndCatalogHelpersCoverage(t *testing.T) {
	capTests := []struct {
		name string
		in   modelCapabilities
		want []modelprovider.Capability
	}{
		{
			name: "empty capabilities",
			in:   modelCapabilities{},
			want: nil,
		},
		{
			name: "chat and tool use and vision",
			in:   modelCapabilities{CompletionChat: true, FunctionCalling: true, Vision: true},
			want: []modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapToolUse, modelprovider.CapVision},
		},
		{
			name: "non-mapped flags only",
			in:   modelCapabilities{CompletionFIM: true, FineTuning: true, Classification: true},
			want: nil,
		},
	}

	for _, tc := range capTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := liveCapabilities(tc.in); !slices.Equal(got, tc.want) {
				t.Errorf("liveCapabilities() = %v, want %v", got, tc.want)
			}
		})
	}

	merged := mergeCaps(
		[]modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapVision},
		[]modelprovider.Capability{modelprovider.CapVision, modelprovider.CapBatch, modelprovider.CapStreaming},
	)
	wantMerged := []modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapVision, modelprovider.CapBatch}
	if !slices.Equal(merged, wantMerged) {
		t.Errorf("mergeCaps() = %v, want %v", merged, wantMerged)
	}

	known := buildDeclaredModel("mistral-large-latest", "Mistral Large")
	if known.Pricing == nil || known.CapabilitySource != "declared" || known.ContextWindow != 131072 {
		t.Errorf("buildDeclaredModel(known) = %+v", known)
	}
	unknown := buildDeclaredModel("unknown-model", "Unknown")
	if unknown.Pricing != nil || unknown.ContextWindow != 0 {
		t.Errorf("buildDeclaredModel(unknown) = %+v, want nil pricing", unknown)
	}
	if all := declaredCatalogModels(); len(all) != len(declaredModelIDs) {
		t.Errorf("declaredCatalogModels() len = %d, want %d", len(all), len(declaredModelIDs))
	}

	if got := firstNonEmpty("", "second", "third"); got != "second" {
		t.Errorf("firstNonEmpty() = %q, want second", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Errorf("firstNonEmpty(empty) = %q, want empty", got)
	}
	if !hasPrefix("mistral-small", "mistral") || hasPrefix("mi", "mistral") {
		t.Error("hasPrefix mismatch")
	}
}

func TestMeterAndMaxInt64Coverage(t *testing.T) {
	fixed := time.Date(2026, 7, 2, 15, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }

	tests := []struct {
		name        string
		modelID     string
		promptT     int64
		completionT int64
		at          time.Time
		wantPriced  bool
		wantIn      int64
		wantOut     int64
		wantAt      time.Time
	}{
		{
			name:        "priced model with explicit timestamp",
			modelID:     "mistral-large-latest",
			promptT:     1000,
			completionT: 500,
			at:          fixed.Add(-time.Hour),
			wantPriced:  true,
			wantIn:      1000,
			wantOut:     500,
			wantAt:      fixed.Add(-time.Hour),
		},
		{
			name:        "negative tokens clamped and zero time uses clock",
			modelID:     "mistral-small-latest",
			promptT:     -10,
			completionT: -5,
			at:          time.Time{},
			wantPriced:  true,
			wantIn:      0,
			wantOut:     0,
			wantAt:      fixed,
		},
		{
			name:        "uncataloged model returns unpriced zero-cost sample",
			modelID:     "ft:custom-org-model",
			promptT:     200,
			completionT: 100,
			at:          fixed,
			wantPriced:  false,
			wantIn:      200,
			wantOut:     100,
			wantAt:      fixed,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sample, ok := src.Meter(tc.modelID, tc.promptT, tc.completionT, tc.at)
			if ok != tc.wantPriced {
				t.Fatalf("Meter() priced = %v, want %v", ok, tc.wantPriced)
			}
			if sample.InputTokens != tc.wantIn || sample.OutputTokens != tc.wantOut {
				t.Errorf("tokens = (%d, %d), want (%d, %d)", sample.InputTokens, sample.OutputTokens, tc.wantIn, tc.wantOut)
			}
			if !sample.OccurredAt.Equal(tc.wantAt) {
				t.Errorf("OccurredAt = %v, want %v", sample.OccurredAt, tc.wantAt)
			}
			if sample.Provenance != model.ProvenanceEstimated || sample.CostType != costTypeMistral {
				t.Errorf("provenance/costType = (%q, %q)", sample.Provenance, sample.CostType)
			}
			if !tc.wantPriced && sample.CostMicroUSD != 0 {
				t.Errorf("uncataloged model CostMicroUSD = %d, want 0", sample.CostMicroUSD)
			}
		})
	}

	if got := maxInt64(-1, 0); got != 0 {
		t.Errorf("maxInt64(-1, 0) = %d, want 0", got)
	}
	if got := maxInt64(42, 0); got != 42 {
		t.Errorf("maxInt64(42, 0) = %d, want 42", got)
	}
}
