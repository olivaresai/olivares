// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package xai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
)

func p36HasCap(caps []modelprovider.Capability, want modelprovider.Capability) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}

func TestFamilyForAndDeclaredCatalogP36(t *testing.T) {
	// Exact-only grok-4.7 matches "grok-4.7" but NOT "grok-4.7-fast".
	f47, ok := familyFor("grok-4.7")
	if !ok || f47.defaultEffort != "high" || f47.context != 500_000 {
		t.Fatalf("familyFor(grok-4.7) = (%+v, %v)", f47, ok)
	}
	if _, ok := familyFor("grok-4.7-fast"); ok {
		t.Error("familyFor(grok-4.7-fast) matched exact-only grok-4.7 row")
	}

	// Longest-prefix match: grok-4.20-0309-reasoning beats grok-4.20.
	fReason, ok := familyFor("grok-4.20-0309-reasoning-preview")
	if !ok || !p36HasCap(fReason.capabilities, modelprovider.CapExtendedThinking) {
		t.Errorf("expected extended thinking on reasoning family, got (%+v, %v)", fReason, ok)
	}
	fGen, ok := familyFor("grok-4.20-custom")
	if !ok || p36HasCap(fGen.capabilities, modelprovider.CapExtendedThinking) {
		t.Errorf("generic grok-4.20 should not inherit reasoning cap, got (%+v, %v)", fGen, ok)
	}
	if _, ok := familyFor("unknown-model-x"); ok {
		t.Error("unknown model should not match any family")
	}

	models := declaredCatalogModels()
	if len(models) != len(declaredModelIDs) {
		t.Fatalf("declaredCatalogModels len = %d, want %d", len(models), len(declaredModelIDs))
	}
	for _, m := range models {
		if m.ProviderRef != modelprovider.ProviderXAI || m.CapabilitySource != "declared" || m.Pricing == nil {
			t.Errorf("unexpected declared model: %+v", m)
		}
	}
}

func TestPricingFromAPICapsAndUnixTimeP36(t *testing.T) {
	if _, ok := pricingFromAPI(languageModel{ID: "embed", PromptTextTokenPrice: 0}); ok {
		t.Error("zero prompt price should return ok=false")
	}
	if _, ok := pricingFromAPI(languageModel{ID: "neg", PromptTextTokenPrice: -10}); ok {
		t.Error("negative prompt price should return ok=false")
	}
	p, ok := pricingFromAPI(languageModel{
		ID:                       "grok-custom",
		PromptTextTokenPrice:     20000, // $2.00 / MTok
		CompletionTextTokenPrice: 60000, // $6.00 / MTok
		CachedPromptTextPrice:    5000,  // $0.50 / MTok
	})
	if !ok || p.InputPerMTokUSD != 2.0 || p.OutputPerMTokUSD != 6.0 || p.CacheReadPerMTokUSD != 0.5 || p.Currency != "USD" {
		t.Errorf("pricingFromAPI = (%+v, %v)", p, ok)
	}

	// liveCapabilities: image modality adds vision; unknown family gets tool use + structured outputs; no duplicates.
	capsUnknown := liveCapabilities(languageModel{ID: "grok-next", InputModalities: []string{"text", "image"}})
	for _, want := range []modelprovider.Capability{
		modelprovider.CapStreaming,
		modelprovider.CapVision,
		modelprovider.CapToolUse,
		modelprovider.CapStructuredOutputs,
	} {
		if !p36HasCap(capsUnknown, want) {
			t.Errorf("capsUnknown missing %q: %v", want, capsUnknown)
		}
	}

	capsKnown := liveCapabilities(languageModel{ID: "grok-4.3-beta", InputModalities: []string{"image"}})
	visionCount := 0
	for _, c := range capsKnown {
		if c == modelprovider.CapVision {
			visionCount++
		}
	}
	if visionCount != 1 {
		t.Errorf("expected deduplicated CapVision count=1, got %d in %v", visionCount, capsKnown)
	}

	if !unixTime(0).IsZero() {
		t.Error("unixTime(0) should be zero time")
	}
	if got := unixTime(1700000000); got.Unix() != 1700000000 || got.Location() != time.UTC {
		t.Errorf("unixTime(1700000000) = %v", got)
	}
}

func TestSnapshotOfflineLiveAndBestEffortMgmtP36(t *testing.T) {
	fixedNow := time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC)

	// 1. Offline mode (no keys): returns declared catalog.
	sOffline := New()
	sOffline.now = func() time.Time { return fixedNow }
	if err := sOffline.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("offline Open: %v", err)
	}
	catOff, err := sOffline.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("offline Snapshot: %v", err)
	}
	if len(catOff.Models) != len(declaredModelIDs) || !catOff.CapturedAt.Equal(fixedNow) {
		t.Errorf("unexpected offline catalog: models=%d captured=%v", len(catOff.Models), catOff.CapturedAt)
	}

	// 2. Live inference + working management plane.
	infSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != languageModelsPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"models":[
			{"id":"","prompt_text_token_price":10000},
			{"id":"grok-4.3","created":1750000000,"input_modalities":["text","image"],"prompt_text_token_price":12500,"completion_text_token_price":25000,"cached_prompt_text_token_price":2000},
			{"id":"grok-build-0.1","prompt_text_token_price":0},
			{"id":"grok-unlisted","prompt_text_token_price":0}
		]}`))
	}))
	defer infSrv.Close()

	mgmtOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case validationPath:
			_, _ = w.Write([]byte(`{"teamId":"team_1"}`))
		case "/auth/teams/team_1/api-keys":
			_, _ = w.Write([]byte(`{"apiKeys":[{"apiKeyId":"key_1","redactedApiKey":"xai-a**z","name":"ci"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mgmtOK.Close()

	sLive := New()
	sLive.now = func() time.Time { return fixedNow }
	if err := sLive.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":             "test-inf-key",
		"inference_base_url":  infSrv.URL,
		"management_key":      "test-mgmt-key",
		"management_base_url": mgmtOK.URL,
	}}); err != nil {
		t.Fatalf("live Open: %v", err)
	}
	catLive, err := sLive.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("live Snapshot: %v", err)
	}
	// Blank ID skipped -> 3 models: API-priced grok-4.3, family-fallback grok-build-0.1, nil-priced grok-unlisted.
	if len(catLive.Models) != 3 {
		t.Fatalf("live models len = %d, want 3", len(catLive.Models))
	}
	if catLive.Models[0].Pricing == nil || catLive.Models[0].Pricing.InputPerMTokUSD != 1.25 {
		t.Errorf("grok-4.3 pricing = %+v", catLive.Models[0].Pricing)
	}
	if catLive.Models[1].Pricing == nil || catLive.Models[1].Pricing.InputPerMTokUSD != 1.00 {
		t.Errorf("grok-build-0.1 fallback pricing = %+v", catLive.Models[1].Pricing)
	}
	if catLive.Models[2].Pricing != nil {
		t.Errorf("grok-unlisted should have nil pricing, got %+v", catLive.Models[2].Pricing)
	}
	if len(catLive.Keys) != 1 || len(catLive.Workspaces) != 1 || catLive.Workspaces[0].ID != "team_1" {
		t.Errorf("expected mgmt keys/workspaces, got keys=%d ws=%+v", len(catLive.Keys), catLive.Workspaces)
	}

	// 3. Management-plane fault is best-effort and preserves live models.
	mgmtFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer mgmtFail.Close()

	sDegraded := New()
	sDegraded.now = func() time.Time { return fixedNow }
	if err := sDegraded.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":             "test-inf-key",
		"inference_base_url":  infSrv.URL,
		"management_key":      "test-mgmt-key",
		"management_base_url": mgmtFail.URL,
	}}); err != nil {
		t.Fatalf("degraded Open: %v", err)
	}
	catDeg, err := sDegraded.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("degraded Snapshot should succeed despite mgmt 500: %v", err)
	}
	if len(catDeg.Models) != 3 || len(catDeg.Keys) != 0 {
		t.Errorf("degraded catalog models=%d keys=%d, want 3/0", len(catDeg.Models), len(catDeg.Keys))
	}

	// 4. Inference-plane fault returns error.
	sInfErr := New()
	if err := sInfErr.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":            "test-inf-key",
		"inference_base_url": mgmtFail.URL,
	}}); err != nil {
		t.Fatalf("infErr Open: %v", err)
	}
	if _, err := sInfErr.Snapshot(context.Background()); err == nil {
		t.Error("expected error when inference plane returns 500")
	}
}
