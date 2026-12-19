// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fal

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p33Sink struct {
	obs     []model.Observation
	failAt  int
	failErr error
}

func (s *p33Sink) Emit(_ context.Context, o model.Observation) error {
	if s.failErr != nil && len(s.obs) >= s.failAt {
		return s.failErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestPricingHelpersAndMeterBranchesP33(t *testing.T) {
	if u, p, ok := falPricingFor("fal-ai/fast-sdxl/v2"); !ok || u != unitSecond || p != 0.005 {
		t.Fatalf("falPricingFor prefix = (%q, %v, %v)", u, p, ok)
	}
	if _, _, ok := falPricingFor("fal-ai/unknown-model"); ok {
		t.Fatal("unknown model should return ok=false")
	}
	if hasPrefix("short", "longer-prefix") {
		t.Fatal("hasPrefix should be false when prefix is longer")
	}

	if got := dollarsToMicroUSD(-1); got != 0 {
		t.Fatalf("dollarsToMicroUSD(-1) = %d", got)
	}
	if got := dollarsToMicroUSD(0); got != 0 {
		t.Fatalf("dollarsToMicroUSD(0) = %d", got)
	}
	if got := dollarsToMicroUSD(math.NaN()); got != 0 {
		t.Fatalf("dollarsToMicroUSD(NaN) = %d", got)
	}
	if got := dollarsToMicroUSD(0.0125); got != 12500 {
		t.Fatalf("dollarsToMicroUSD(0.0125) = %d, want 12500", got)
	}

	if !parseTime("").IsZero() || !parseTime("not-rfc3339").IsZero() {
		t.Fatal("invalid timestamps should return zero time")
	}
	if parseTime("2026-01-02T03:04:05Z").Year() != 2026 {
		t.Fatal("valid timestamp failed to parse")
	}
	if parseFloat("-2") != 0 || parseFloat("bad") != 0 || parseFloat("0.25") != 0.25 {
		t.Fatal("parseFloat mismatch")
	}
	if got := splitCSV(" a , , b "); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("splitCSV = %v", got)
	}
	if isUnavailable(nil) || !isUnavailable(errors.New("status 403")) || !isUnavailable(errors.New("status 404")) || isUnavailable(errors.New("status 500")) {
		t.Fatal("isUnavailable mismatch")
	}

	s := New()
	fixed := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }

	// Compute-second model.
	csSec, ok := s.Meter("fal-ai/fast-sdxl", 4.0, 0, time.Time{})
	if !ok || csSec.CostType != unitSecond || csSec.CostMicroUSD != 20000 || !csSec.OccurredAt.Equal(fixed) {
		t.Fatalf("Meter second model = (%+v, %v)", csSec, ok)
	}
	// Per-image model.
	csImg, ok := s.Meter("fal-ai/flux/schnell", 0, 3, fixed)
	if !ok || csImg.CostType != unitImage || csImg.CostMicroUSD != 9000 {
		t.Fatalf("Meter image model = (%+v, %v)", csImg, ok)
	}
	// Uncataloged model without fallback -> unpriced, cost 0.
	csUnp, ok := s.Meter("fal-ai/custom", 5.0, 2, fixed)
	if ok || csUnp.CostMicroUSD != 0 || csUnp.CostType != unitSecond {
		t.Fatalf("Meter uncataloged no fallback = (%+v, %v)", csUnp, ok)
	}
	// Uncataloged model with fallback -> priced by compute-second.
	s.fallbackPerSec = 0.01
	csFb, ok := s.Meter("fal-ai/custom", 5.0, 2, fixed)
	if !ok || csFb.CostMicroUSD != 50000 {
		t.Fatalf("Meter uncataloged fallback = (%+v, %v)", csFb, ok)
	}
}

func TestKeysPaginationSnapshotAndPostureViaHTTPP33(t *testing.T) {
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "404":
			w.WriteHeader(http.StatusNotFound)
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			if r.URL.Query().Get("after_id") == "k1" {
				_, _ = w.Write([]byte(`{"data":[{"id":"k2","alias":"fresh","scope":"API","status":"active","masked":"fal_***2","created_at":"2026-11-20T00:00:00Z"},{"id":"k3","alias":"notime","created_at":""}],"has_more":false}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"k1","alias":"stale","scope":"API","status":"active","masked":"fal_***1","created_at":"2026-01-01T00:00:00Z"}],"has_more":true,"last_id":"k1"}`))
		}
	}))
	defer srv.Close()

	s := New()
	s.now = func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":       "id:sec",
		"keys_base_url": srv.URL + "/",
		"keys_path":     "/custom-keys",
		"max_pages":     "0", // resets to defaultMaxPages
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.maxPages != defaultMaxPages {
		t.Fatalf("maxPages = %d, want %d", s.maxPages, defaultMaxPages)
	}

	// Snapshot paginates both pages.
	cat, err := s.Snapshot(context.Background())
	if err != nil || len(cat.Keys) != 3 || len(cat.Models) != len(falModels) {
		t.Fatalf("Snapshot paginated = (keys=%d models=%d err=%v)", len(cat.Keys), len(cat.Models), err)
	}

	// gatherKeyPosture emits finding only for stale k1 (skips fresh k2 and empty-date k3).
	sink := &p33Sink{}
	if err := s.gatherKeyPosture(context.Background(), sink); err != nil {
		t.Fatalf("gatherKeyPosture: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("expected 1 stale key finding, got %d", len(sink.obs))
	}
	if f := sink.obs[0].(model.FindingReport); f.SubjectRef != "k1" || f.Severity != model.SeverityMedium {
		t.Fatalf("unexpected stale key finding: %+v", f)
	}

	// 404 degrades to empty key inventory in Snapshot and unavailable finding in gatherKeyPosture.
	mode = "404"
	cat404, err := s.Snapshot(context.Background())
	if err != nil || len(cat404.Keys) != 0 {
		t.Fatalf("Snapshot 404 = (keys=%d err=%v)", len(cat404.Keys), err)
	}
	sink404 := &p33Sink{}
	if err := s.gatherKeyPosture(context.Background(), sink404); err != nil {
		t.Fatalf("gatherKeyPosture 404: %v", err)
	}
	if len(sink404.obs) != 1 || sink404.obs[0].(model.FindingReport).SubjectKind != subjectKeySurface {
		t.Fatalf("expected key_management unavailable finding, got %+v", sink404.obs)
	}

	// 500 returns error in both Snapshot and gatherKeyPosture.
	mode = "500"
	if _, err := s.Snapshot(context.Background()); err == nil {
		t.Fatal("expected Snapshot error on 500")
	}
	if err := s.gatherKeyPosture(context.Background(), &p33Sink{}); err == nil {
		t.Fatal("expected gatherKeyPosture error on 500")
	}
}

func TestGatherMeteredRequestsAndLifecycleP33(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/req-done/status"):
			_, _ = w.Write([]byte(`{"status":"COMPLETED","request_id":"req-done","metrics":{"inference_time":2.5}}`))
		case strings.Contains(r.URL.Path, "/req-nometrics/status"):
			_, _ = w.Write([]byte(`{"status":"COMPLETED","request_id":"req-nometrics"}`))
		case strings.Contains(r.URL.Path, "/req-running/status"):
			_, _ = w.Write([]byte(`{"status":"IN_PROGRESS","request_id":"req-running"}`))
		case strings.Contains(r.URL.Path, "/req-404/status"):
			w.WriteHeader(http.StatusNotFound)
		case strings.Contains(r.URL.Path, "/req-500/status"):
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := New()
	if s.Descriptor().Name != Name || s.clock().IsZero() {
		t.Fatal("descriptor or default clock invalid")
	}
	s.now = func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":        "id:sec",
		"queue_base_url": srv.URL,
		"manage_keys":    "false",
		"model":          "fal-ai/fast-sdxl",
		"request_ids":    "req-done, req-nometrics, req-running, req-404",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p33Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	// Expect 1 salesGatedCaveat + 2 completed CostSamples (req-done + req-nometrics).
	if len(sink.obs) != 3 {
		t.Fatalf("expected 3 observations, got %d: %+v", len(sink.obs), sink.obs)
	}
	cs1, ok := sink.obs[1].(model.CostSample)
	if !ok || cs1.SessionRef != "req-done" || cs1.CostMicroUSD != 12500 {
		t.Fatalf("unexpected req-done CostSample: %+v", sink.obs[1])
	}
	cs2, ok := sink.obs[2].(model.CostSample)
	if !ok || cs2.SessionRef != "req-nometrics" || cs2.CostMicroUSD != 0 {
		t.Fatalf("unexpected req-nometrics CostSample: %+v", sink.obs[2])
	}

	// Offline Snapshot when manage_keys=false returns declared models only.
	cat, err := s.Snapshot(context.Background())
	if err != nil || len(cat.Keys) != 0 {
		t.Fatalf("Snapshot manage_keys=false = (keys=%d err=%v)", len(cat.Keys), err)
	}

	// 500 request returns error.
	s.requestIDs = []string{"req-500"}
	if err := s.gatherMeteredRequests(context.Background(), &p33Sink{}); err == nil {
		t.Fatal("expected error for req-500")
	}

	// Canceled context short-circuits gatherMeteredRequests.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.gatherMeteredRequests(cctx, &p33Sink{}); err == nil {
		t.Fatal("expected error on canceled context")
	}

	// Sink error propagation on caveat emit.
	wantErr := errors.New("sink err")
	if err := s.Gather(context.Background(), &p33Sink{failAt: 0, failErr: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Offline Gather (no credential) is a no-op.
	offline := New()
	_ = offline.Open(context.Background(), sdk.Config{Settings: map[string]string{}})
	emptySink := &p33Sink{}
	if err := offline.Gather(context.Background(), emptySink); err != nil || len(emptySink.obs) != 0 {
		t.Fatalf("offline Gather = (%d obs, %v)", len(emptySink.obs), err)
	}
}
