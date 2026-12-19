// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gemini

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p34Sink struct {
	obs []model.Observation
	err error
}

func (s *p34Sink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func p34Clock() time.Time {
	return time.Date(2026, 7, 5, 9, 0, 0, 0, time.UTC)
}

func TestPricingForAndTrimPrefixP34(t *testing.T) {
	t.Parallel()

	cases := []struct {
		modelID   string
		wantOK    bool
		wantInput float64
	}{
		{modelID: "gemini-2.5-pro", wantOK: true, wantInput: 1.25},
		{modelID: "gemini-2.5-pro-preview-06-05", wantOK: true, wantInput: 1.25},
		{modelID: "gemini-2.5-flash-latest", wantOK: true, wantInput: 0.30},
		{modelID: "gemini-2.0-flash-001", wantOK: true, wantInput: 0.10},
		{modelID: "gemini-1.5-pro-002", wantOK: true, wantInput: 1.25},
		{modelID: "gemini-1.5-flash-8b", wantOK: true, wantInput: 0.075},
		{modelID: "unknown-model-x", wantOK: false},
	}

	for _, tc := range cases {
		p, ctxLim, outLim, ok := pricingFor(tc.modelID)
		if ok != tc.wantOK {
			t.Errorf("pricingFor(%q) ok = %v, want %v", tc.modelID, ok, tc.wantOK)
			continue
		}
		if ctxLim != 0 || outLim != 0 {
			t.Errorf("pricingFor(%q) limits = (%d, %d), want (0, 0)", tc.modelID, ctxLim, outLim)
		}
		if ok && p.InputPerMTokUSD != tc.wantInput {
			t.Errorf("pricingFor(%q) input = %v, want %v", tc.modelID, p.InputPerMTokUSD, tc.wantInput)
		}
	}

	if got := trimModelPrefix("models/gemini-2.5-pro"); got != "gemini-2.5-pro" {
		t.Errorf("trimModelPrefix(with prefix) = %q", got)
	}
	if got := trimModelPrefix("gemini-2.5-pro"); got != "gemini-2.5-pro" {
		t.Errorf("trimModelPrefix(bare) = %q", got)
	}
	if !containsMethod([]string{"generateContent", "streamGenerateContent"}, "streamGenerateContent") {
		t.Errorf("containsMethod expected true")
	}
	if containsMethod([]string{"embedContent"}, "streamGenerateContent") {
		t.Errorf("containsMethod expected false")
	}
}

func TestBuildModelAndDeclaredCatalogP34(t *testing.T) {
	t.Parallel()

	mStream := buildModel("gemini-2.5-pro", "Gemini 2.5 Pro", 1048576, 65536, []string{"generateContent", "streamGenerateContent"})
	if mStream.ProviderRef != modelprovider.ProviderGoogle || mStream.Pricing == nil {
		t.Fatalf("buildModel(known) = %+v", mStream)
	}
	if len(mStream.Capabilities) != len(geminiBaseCapabilities)+1 {
		t.Errorf("expected CapStreaming appended: caps=%v", mStream.Capabilities)
	}

	mUnknown := buildModel("custom-embed-001", "Custom Embed", 2048, 0, []string{"embedContent"})
	if mUnknown.Pricing != nil {
		t.Errorf("unknown model should have nil Pricing, got %+v", mUnknown.Pricing)
	}
	if len(mUnknown.Capabilities) != len(geminiBaseCapabilities) {
		t.Errorf("non-streaming model caps len = %d, want %d", len(mUnknown.Capabilities), len(geminiBaseCapabilities))
	}

	offline := declaredCatalogModels()
	if len(offline) != len(declaredModelIDs) {
		t.Fatalf("declaredCatalogModels() len = %d, want %d", len(offline), len(declaredModelIDs))
	}
}

func TestSnapshotPaginationAndErrorsP34(t *testing.T) {
	t.Parallel()

	// Offline mode (no api_key) returns declared catalog without HTTP calls.
	offlineSrc := New()
	offlineSrc.now = p34Clock
	if err := offlineSrc.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open(offline) error: %v", err)
	}
	cat, err := offlineSrc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot(offline) error: %v", err)
	}
	if len(cat.Models) != len(declaredModelIDs) || !cat.CapturedAt.Equal(p34Clock()) {
		t.Errorf("offline catalog = %+v", cat)
	}

	// Live multi-page pagination bounded by max_pages.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("pageToken") {
		case "":
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-pro","displayName":"Pro","inputTokenLimit":1000,"outputTokenLimit":500,"supportedGenerationMethods":["streamGenerateContent"]}],"nextPageToken":"p2"}`))
		case "p2":
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-flash","displayName":"Flash","inputTokenLimit":1000,"outputTokenLimit":500}],"nextPageToken":"p3"}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	liveSrc := New()
	liveSrc.doer = srv.Client()
	liveSrc.now = p34Clock
	if err := liveSrc.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":  srv.URL,
		"api_key":   "test-key-p34",
		"max_pages": "2",
	}}); err != nil {
		t.Fatalf("Open(live) error: %v", err)
	}
	liveCat, err := liveSrc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot(live) error: %v", err)
	}
	if len(liveCat.Models) != 2 || liveCat.Models[0].Ref != "gemini-2.5-pro" || liveCat.Models[1].Ref != "gemini-2.5-flash" {
		t.Errorf("liveCat.Models = %+v", liveCat.Models)
	}

	// Upstream error propagates from Snapshot.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer errSrv.Close()

	errSrc := New()
	errSrc.doer = errSrv.Client()
	if err := errSrc.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url": errSrv.URL,
		"api_key":  "bad-key",
	}}); err != nil {
		t.Fatalf("Open(err) error: %v", err)
	}
	if _, err := errSrc.Snapshot(context.Background()); err == nil {
		t.Errorf("expected Snapshot error on HTTP 401")
	}
}

func TestGatherUsageExportAndEdgeCasesP34(t *testing.T) {
	t.Parallel()

	// Descriptor & Close sanity check.
	src := New()
	if desc := src.Descriptor(); desc.Name != Name || len(desc.ConfigFields) != 4 {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	// Gather with no usage_url is a no-op.
	if err := src.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	if err := src.Gather(context.Background(), &p34Sink{}); err != nil {
		t.Errorf("Gather(empty usage_url) error: %v", err)
	}

	// parseTime edge cases.
	if !parseTime("").IsZero() || !parseTime("not-a-time").IsZero() {
		t.Errorf("parseTime invalid input should return zero time")
	}
	if got := parseTime("2026-07-05T09:00:00Z"); !got.Equal(p34Clock()) {
		t.Errorf("parseTime(valid) = %v, want %v", got, p34Clock())
	}

	// Live Gather with known model, unknown model (0 cost), and empty model (skipped).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"occurred_at":"2026-07-05T09:00:00Z","results":[{"model":"","input_tokens":10},{"model":"gemini-2.5-pro","input_tokens":1000,"output_tokens":500,"cached_input_tokens":200},{"model":"unlisted-model","input_tokens":100,"output_tokens":50}]}]}`))
	}))
	defer srv.Close()

	gSrc := New()
	gSrc.doer = srv.Client()
	if err := gSrc.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":  srv.URL,
		"usage_url": "/export",
	}}); err != nil {
		t.Fatalf("Open(gather) error: %v", err)
	}

	sink := &p34Sink{}
	if err := gSrc.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather() error: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("len(obs) = %d, want 2 (empty model skipped)", len(sink.obs))
	}
	knownSample, ok := sink.obs[0].(model.CostSample)
	if !ok || knownSample.CostMicroUSD <= 0 {
		t.Errorf("known model CostSample = %#v, want positive CostMicroUSD", sink.obs[0])
	}
	unknownSample, ok := sink.obs[1].(model.CostSample)
	if !ok || unknownSample.CostMicroUSD != 0 {
		t.Errorf("unknown model CostSample = %#v, want CostMicroUSD=0", sink.obs[1])
	}

	// Sink error propagation.
	wantErr := errors.New("sink failed")
	if err := gSrc.Gather(context.Background(), &p34Sink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Errorf("Gather(sink err) = %v, want %v", err, wantErr)
	}
}
