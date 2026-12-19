// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package codex

import (
	"testing"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestChatGPTAuthenticatedCodexRetirementP51(t *testing.T) {
	ret, ok := chatGPTAuthenticatedCodexRetirement("gpt-5.5")
	if !ok {
		t.Fatal("expected retirement metadata for gpt-5.5")
	}
	if ret.Channel != "chatgpt-authenticated-codex" || ret.RetiresOn != "2026-10-14" || ret.AsOf != "2026-09-27" {
		t.Fatalf("unexpected retirement metadata: %+v", ret)
	}
	if _, ok := chatGPTAuthenticatedCodexRetirement("gpt-6-sol"); ok {
		t.Fatal("did not expect ChatGPT-only retirement for gpt-6-sol")
	}
}

func TestDatedSnapshotFamilyAndHasPrefixP51(t *testing.T) {
	if !hasPrefix("gpt-5-codex-mini", "gpt-5-codex") {
		t.Fatal("hasPrefix should return true for valid prefix")
	}
	if hasPrefix("gpt", "gpt-5") {
		t.Fatal("hasPrefix should return false when s is shorter than prefix")
	}
	if hasPrefix("claude-4", "gpt-") {
		t.Fatal("hasPrefix should return false for non-matching prefix")
	}

	f, ok, blocked := datedSnapshotFamily(codexFamilies, "gpt-6-astra-2026-09-27")
	if !ok || blocked || f.prefix != "gpt-6-astra" {
		t.Fatalf("datedSnapshotFamily(YYYY-MM-DD) = (%q, ok=%v, blocked=%v), want (gpt-6-astra, true, false)", f.prefix, ok, blocked)
	}

	f2, ok2, blocked2 := datedSnapshotFamily(codexFamilies, "gpt-6-sol-20260927")
	if !ok2 || blocked2 || f2.prefix != "gpt-6-sol" {
		t.Fatalf("datedSnapshotFamily(YYYYMMDD) = (%q, ok=%v, blocked=%v), want (gpt-6-sol, true, false)", f2.prefix, ok2, blocked2)
	}

	_, ok3, blocked3 := datedSnapshotFamily(codexFamilies, "gpt-6-luna-preview")
	if ok3 || !blocked3 {
		t.Fatalf("datedSnapshotFamily(non-date suffix) = (ok=%v, blocked=%v), want (false, true)", ok3, blocked3)
	}

	_, ok4, blocked4 := datedSnapshotFamily(codexFamilies, "gpt-5-codex-mini")
	if ok4 || blocked4 {
		t.Fatalf("datedSnapshotFamily(non-dated family) = (ok=%v, blocked=%v), want (false, false)", ok4, blocked4)
	}
}

func TestPricingForAndBuildModelP51(t *testing.T) {
	// Longest-prefix-first: gpt-5-codex-mini must beat gpt-5-codex.
	miniPrice, miniCaps, ok := pricingFor("gpt-5-codex-mini-2026-06-01")
	if !ok || miniPrice.InputPerMTokUSD != 0.25 || len(miniCaps) != len(codexCapabilities) {
		t.Fatalf("pricingFor(gpt-5-codex-mini-*) = (%+v, caps=%d, ok=%v)", miniPrice, len(miniCaps), ok)
	}

	// Dated snapshot on datedSnapshotOnly family succeeds; non-date suffix is blocked.
	if p, _, ok := pricingFor("gpt-6-astra-2026-09-27"); !ok || p.InputPerMTokUSD != 10 {
		t.Fatalf("pricingFor(gpt-6-astra dated) = (%+v, ok=%v)", p, ok)
	}
	if _, _, ok := pricingFor("gpt-6-astra-custom"); ok {
		t.Fatal("pricingFor(gpt-6-astra-custom) should be rejected")
	}
	if _, _, ok := pricingFor("unknown-model-xyz"); ok {
		t.Fatal("pricingFor(unknown) should return false")
	}

	deprecated := buildModel("gpt-5-codex", "GPT-5 Codex")
	if !deprecated.Deprecated || len(deprecated.Retirements) != 1 || deprecated.Retirements[0].Surface != model.GatewayDirect || deprecated.Retirements[0].ReplacementRef != "gpt-5.6" {
		t.Fatalf("unexpected deprecated buildModel: %+v", deprecated)
	}

	chatgptRet := buildModel("gpt-5.5", "GPT-5.5")
	if chatgptRet.Deprecated || len(chatgptRet.Retirements) != 1 || chatgptRet.Retirements[0].Surface != model.Gateway("chatgpt-authenticated-codex") {
		t.Fatalf("unexpected ChatGPT-only retirement buildModel: %+v", chatgptRet)
	}
}

func TestDeclaredCatalogModelsP51(t *testing.T) {
	models := declaredCatalogModels()
	if len(models) != len(declaredModelIDs) {
		t.Fatalf("declaredCatalogModels count = %d, want %d", len(models), len(declaredModelIDs))
	}
	for _, m := range models {
		if m.ProviderRef != modelprovider.ProviderOpenAICodex {
			t.Errorf("model %q ProviderRef = %q, want %q", m.Ref, m.ProviderRef, modelprovider.ProviderOpenAICodex)
		}
		if m.CapabilitySource != "declared" {
			t.Errorf("model %q CapabilitySource = %q, want declared", m.Ref, m.CapabilitySource)
		}
		if m.Ref == "" || m.DisplayName == "" {
			t.Errorf("model missing Ref or DisplayName: %+v", m)
		}
		if m.Pricing == nil {
			t.Errorf("model %q expected non-nil declared Pricing", m.Ref)
		}
	}
}
