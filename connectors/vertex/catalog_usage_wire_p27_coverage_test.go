// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vertex

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p27StaticToken string

func (t p27StaticToken) token(_ context.Context) (string, error) { return string(t), nil }

type p27CollectSink struct {
	obs []model.Observation
}

func (s *p27CollectSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestCatalogHelpers_P27Coverage(t *testing.T) {
	// pricingFor: longest-prefix match and unknown fallback.
	if p, ok := pricingFor("gemini-2.5-pro-002"); !ok || p.InputPerMTokUSD != 1.25 || p.OutputPerMTokUSD != 10.00 || p.CacheReadPerMTokUSD != 0.31 || p.AsOf != pricingAsOf {
		t.Fatalf("pricingFor(gemini-2.5-pro-002) = %+v, %v", p, ok)
	}
	if p, ok := pricingFor("claude-3-5-haiku-20241022"); !ok || p.InputPerMTokUSD != 0.80 || p.Source != modelprovider.PricingList {
		t.Fatalf("pricingFor(claude-3-5-haiku-20241022) = %+v, %v", p, ok)
	}
	if _, ok := pricingFor("unknown-foundation-model"); ok {
		t.Fatal("pricingFor(unknown-foundation-model) = true, want false")
	}

	// capabilitiesFor: anthropic vs google and defensive copy check.
	anth := capabilitiesFor("anthropic")
	goog := capabilitiesFor("google")
	hasThinking := func(caps []modelprovider.Capability) bool {
		for _, c := range caps {
			if c == modelprovider.CapExtendedThinking {
				return true
			}
		}
		return false
	}
	if !hasThinking(anth) {
		t.Fatalf("anthropic capabilities missing CapExtendedThinking: %v", anth)
	}
	if hasThinking(goog) {
		t.Fatalf("google capabilities unexpectedly include CapExtendedThinking: %v", goog)
	}
	if len(anth) > 0 {
		anth[0] = "mutated"
		if claudeCapabilities[0] == "mutated" {
			t.Fatal("capabilitiesFor returned aliased slice")
		}
	}

	// buildModel: known vs unknown pricing.
	known := buildModel(declaredModel{publisher: "google", id: "gemini-2.5-flash", displayName: "Gemini 2.5 Flash"})
	if known.Pricing == nil || known.CapabilitySource != "declared" || known.ProviderRef != providerRef {
		t.Fatalf("buildModel(known) = %+v", known)
	}
	unknown := buildModel(declaredModel{publisher: "google", id: "mystery-model", displayName: "Mystery"})
	if unknown.Pricing != nil {
		t.Fatalf("buildModel(unknown) expected nil Pricing, got %+v", unknown.Pricing)
	}

	// deprecatedStage cases.
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"DEPRECATED", true},
		{"  deprecated \t", true},
		{"GA", false},
		{"PUBLIC_PREVIEW", false},
		{"", false},
	} {
		if got := deprecatedStage(tc.in); got != tc.want {
			t.Errorf("deprecatedStage(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestSnapshotAndEnrichModel_P27Coverage(t *testing.T) {
	now := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)

	// Offline publisher filtering: only anthropic models returned.
	sOffline := &Source{
		cfg: config{
			aiplatformEndpoint: defaultAIPlatformEndpoint,
			publishers:         []string{"anthropic"},
		},
		now: func() time.Time { return now },
	}
	if sOffline.publisherEnabled("google") || !sOffline.publisherEnabled("anthropic") {
		t.Fatal("publisherEnabled mismatch")
	}
	cat, err := sOffline.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("offline Snapshot: %v", err)
	}
	if !cat.CapturedAt.Equal(now) || len(cat.Models) != 3 {
		t.Fatalf("offline Snapshot = %d models at %v", len(cat.Models), cat.CapturedAt)
	}
	for _, m := range cat.Models {
		if !strings.HasPrefix(m.Ref, "claude-") || m.CapabilitySource != "declared" {
			t.Errorf("unexpected offline model %+v", m)
		}
	}

	// Live enrichment: 200 GA, 200 VersionState deprecated, 404 tolerated.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/gemini-2.5-pro"):
			_ = json.NewEncoder(w).Encode(publisherModel{
				Name:         "publishers/google/models/gemini-2.5-pro",
				LaunchStage:  "GA",
				VersionState: "PUBLISHER_MODEL_VERSION_STATE_STABLE",
			})
		case strings.HasSuffix(r.URL.Path, "/gemini-2.5-flash"):
			_ = json.NewEncoder(w).Encode(publisherModel{
				Name:         "publishers/google/models/gemini-2.5-flash",
				LaunchStage:  "GA",
				VersionState: "PUBLISHER_MODEL_VERSION_STATE_DEPRECATED",
			})
		case strings.HasSuffix(r.URL.Path, "/gemini-2.0-flash"):
			http.Error(w, "not found", http.StatusNotFound)
		default:
			http.Error(w, "server error", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	sLive := &Source{
		cfg: config{
			tokens:             p27StaticToken("tok"),
			aiplatformEndpoint: srv.URL,
			publishers:         []string{"google"},
		},
		client: srv.Client(),
		now:    func() time.Time { return now },
	}
	liveCat, err := sLive.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("live Snapshot: %v", err)
	}
	byRef := map[string]modelprovider.Model{}
	for _, m := range liveCat.Models {
		byRef[m.Ref] = m
	}
	if byRef["gemini-2.5-pro"].CapabilitySource != "live" || byRef["gemini-2.5-pro"].Deprecated {
		t.Errorf("gemini-2.5-pro = %+v", byRef["gemini-2.5-pro"])
	}
	if !byRef["gemini-2.5-flash"].Deprecated || byRef["gemini-2.5-flash"].CapabilitySource != "live" {
		t.Errorf("gemini-2.5-flash should be live+deprecated: %+v", byRef["gemini-2.5-flash"])
	}
	if byRef["gemini-2.0-flash"].CapabilitySource != "declared" {
		t.Errorf("404 model should remain declared: %+v", byRef["gemini-2.0-flash"])
	}

	// Non-404 HTTP error aborts Snapshot.
	sErr := &Source{
		cfg: config{
			tokens:             p27StaticToken("tok"),
			aiplatformEndpoint: srv.URL,
			publishers:         []string{"anthropic"},
		},
		client: srv.Client(),
		now:    func() time.Time { return now },
	}
	if _, err := sErr.Snapshot(context.Background()); err == nil {
		t.Fatal("expected error from 500 publisher-model response")
	}

	// Canceled context aborts Snapshot before HTTP call.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := sLive.Snapshot(cctx); err == nil {
		t.Fatal("expected error on canceled context")
	}
}

func TestUsageParsingAndAccumulationHelpers_P27Coverage(t *testing.T) {
	if got := workspaceRef(" projects/999 ", "my-proj"); got != "projects/999" {
		t.Errorf("workspaceRef container = %q", got)
	}
	if got := workspaceRef("  ", "my-proj"); got != "projects/my-proj" {
		t.Errorf("workspaceRef project fallback = %q", got)
	}
	if got := workspaceRef("", ""); got != "" {
		t.Errorf("workspaceRef empty = %q", got)
	}

	if got := trimPublisherPath("publishers/google/models/gemini-2.0-flash"); got != "gemini-2.0-flash" {
		t.Errorf("trimPublisherPath full = %q", got)
	}
	if got := trimPublisherPath("  gemini-2.5-pro  "); got != "gemini-2.5-pro" {
		t.Errorf("trimPublisherPath bare = %q", got)
	}

	if v, ok := parseInt64(" 4200 "); !ok || v != 4200 {
		t.Errorf("parseInt64 valid = %d, %v", v, ok)
	}
	for _, bad := range []string{"", "   ", "not-a-number", "12.34"} {
		if _, ok := parseInt64(bad); ok {
			t.Errorf("parseInt64(%q) = ok, want false", bad)
		}
	}

	fallback := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	if !bucketTime(0, fallback).Equal(fallback) {
		t.Fatal("bucketTime(0) did not return fallback")
	}
	if got := bucketTime(1700000000, fallback); got.Unix() != 1700000000 || got.Location() != time.UTC {
		t.Errorf("bucketTime(1700000000) = %v", got)
	}

	var pStart, pEnd, pNone monPoint
	pStart.Interval.StartTime = "2026-07-01T08:00:00Z"
	pStart.Interval.EndTime = "2026-07-01T09:00:00Z"
	pEnd.Interval.EndTime = "2026-07-01T09:00:00.500Z"
	if got := bucketUnix(pStart); got != time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketUnix(start) = %d", got)
	}
	if got := bucketUnix(pEnd); got != time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketUnix(end fallback) = %d", got)
	}
	if got := bucketUnix(pNone); got != 0 {
		t.Errorf("bucketUnix(none) = %d, want 0", got)
	}
	if _, ok := parseRFC3339("   "); ok {
		t.Error("parseRFC3339 blank = true")
	}
	if _, ok := parseRFC3339("not-a-time"); ok {
		t.Error("parseRFC3339 invalid = true")
	}

	// accumulateSeries: merges input/output/unknown-type into same bucket, skips blank model & zero/bad points.
	var tsIn, tsOut, tsNoModel monTimeSeries
	tsIn.Metric.Labels = map[string]string{"type": "INPUT"}
	tsIn.Resource.Labels = map[string]string{
		"model_user_id":      "publishers/google/models/gemini-2.5-pro",
		"model_version_id":   "001",
		"publisher":          "google",
		"location":           "us-central1",
		"resource_container": "projects/123",
	}
	p1 := pStart
	p1.Value.Int64Value = "1000"
	pZero := pStart
	pZero.Value.Int64Value = "0"
	pBad := pStart
	pBad.Value.Int64Value = "bad"
	tsIn.Points = []monPoint{p1, pZero, pBad}

	tsOut.Metric.Labels = map[string]string{"type": "output"}
	tsOut.Resource.Labels = tsIn.Resource.Labels
	p2 := pStart
	p2.Value.Int64Value = "250"
	tsOut.Points = []monPoint{p2}

	tsNoModel.Metric.Labels = map[string]string{"type": "input"}
	tsNoModel.Resource.Labels = map[string]string{}
	tsNoModel.Points = []monPoint{p1}

	acc := map[usageKey]*inOut{}
	var keys []usageKey
	accumulateSeries([]monTimeSeries{tsNoModel, tsIn, tsOut}, acc, &keys)
	if len(keys) != 1 {
		t.Fatalf("len(keys) = %d, want 1", len(keys))
	}
	gotIO := acc[keys[0]]
	if gotIO.in != 1000 || gotIO.out != 250 {
		t.Fatalf("accumulated = %+v, want in=1000 out=250", gotIO)
	}

	// usageSample: known model derives non-zero cost; unknown model records zero cost.
	s := &Source{cfg: config{project: "p-fallback"}}
	knownSample := s.usageSample(keys[0], gotIO, fallback)
	if knownSample.CostMicroUSD <= 0 || knownSample.WorkspaceRef != "projects/123" || knownSample.Gateway != model.GatewayVertex {
		t.Fatalf("known usageSample = %+v", knownSample)
	}
	unknownKey := usageKey{model: "unlisted-model-v1", location: "europe-west4"}
	unknownSample := s.usageSample(unknownKey, &inOut{in: 500, out: 100}, fallback)
	if unknownSample.CostMicroUSD != 0 || unknownSample.WorkspaceRef != "projects/p-fallback" || !unknownSample.OccurredAt.Equal(fallback) {
		t.Fatalf("unknown usageSample = %+v", unknownSample)
	}
}

func TestGatherUsagePaginationAndBounds_P27Coverage(t *testing.T) {
	var pages atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := pages.Add(1)
		var resp timeSeriesResponse
		var ts monTimeSeries
		ts.Metric.Labels = map[string]string{"type": "input"}
		ts.Resource.Labels = map[string]string{
			"model_user_id": "gemini-2.5-flash",
			"location":      "us-central1",
		}
		var pt monPoint
		pt.Interval.StartTime = "2026-07-01T08:00:00Z"
		pt.Value.Int64Value = "500"
		ts.Points = []monPoint{pt}
		resp.TimeSeries = []monTimeSeries{ts}
		if n == 1 {
			resp.NextPageToken = "page-2"
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	s := &Source{
		cfg: config{
			tokens:             p27StaticToken("tok"),
			project:            "proj-1",
			monitoringEndpoint: srv.URL,
			usageLookback:      time.Hour,
			usageAlignment:     time.Hour,
			maxPages:           5,
		},
		client: srv.Client(),
	}
	var sink p27CollectSink
	at := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)
	if err := s.gatherUsage(context.Background(), &sink, at); err != nil {
		t.Fatalf("gatherUsage: %v", err)
	}
	if pages.Load() != 2 {
		t.Fatalf("pages fetched = %d, want 2", pages.Load())
	}
	if len(sink.obs) != 1 {
		t.Fatalf("emitted observations = %d, want 1", len(sink.obs))
	}
	cs, ok := sink.obs[0].(model.CostSample)
	if !ok || cs.InputTokens != 1000 {
		t.Fatalf("unexpected CostSample: %+v", sink.obs[0])
	}

	// Verify Open with invalid JSON credentials returns error.
	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{cfgCredentialsJSON: "{invalid"}}); err == nil {
		t.Fatal("Open with malformed credentials_json should fail")
	}
}
