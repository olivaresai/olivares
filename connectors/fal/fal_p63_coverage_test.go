// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fal

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p63FalDoer func(*http.Request) (*http.Response, error)

func (f p63FalDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

type p63FalSink struct {
	obs []model.Observation
	err error
}

func (s *p63FalSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, obs)
	return nil
}

func p63FalResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestFalDescriptorOpenAndHelpersP63(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}
	if len(desc.ConfigFields) != 10 {
		t.Fatalf("len(ConfigFields) = %d, want 10", len(desc.ConfigFields))
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"keys_base_url":       "https://keys.example.test///",
		"queue_base_url":      "https://queue.example.test/",
		"keys_path":           " /v2/keys ",
		"manage_keys":         "false",
		"max_pages":           "0",
		"model":               " fal-ai/fast-sdxl ",
		"request_ids":         " req-1, , req-2 ",
		"fallback_second_usd": "0.0125",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src.keysBaseURL != "https://keys.example.test" || src.queueBaseURL != "https://queue.example.test" {
		t.Fatalf("trimmed URLs: keys=%q queue=%q", src.keysBaseURL, src.queueBaseURL)
	}
	if src.keysPath != "/v2/keys" || src.manageKeys || src.maxPages != defaultMaxPages {
		t.Fatalf("unexpected parsed config: keysPath=%q manageKeys=%v maxPages=%d", src.keysPath, src.manageKeys, src.maxPages)
	}
	if len(src.requestIDs) != 2 || src.requestIDs[0] != "req-1" || src.requestIDs[1] != "req-2" {
		t.Fatalf("requestIDs = %v", src.requestIDs)
	}
	if src.fallbackPerSec != 0.0125 {
		t.Fatalf("fallbackPerSec = %v, want 0.0125", src.fallbackPerSec)
	}

	// Scalar helpers
	if got := dollarsToMicroUSD(-1); got != 0 {
		t.Fatalf("dollarsToMicroUSD(-1) = %d, want 0", got)
	}
	if got := dollarsToMicroUSD(math.NaN()); got != 0 {
		t.Fatalf("dollarsToMicroUSD(NaN) = %d, want 0", got)
	}
	if got := dollarsToMicroUSD(0.003); got != 3000 {
		t.Fatalf("dollarsToMicroUSD(0.003) = %d, want 3000", got)
	}
	if got := parseFloat("-2.5"); got != 0 {
		t.Fatalf("parseFloat(-2.5) = %v, want 0", got)
	}
	if got := parseFloat("not-a-float"); got != 0 {
		t.Fatalf("parseFloat(bad) = %v, want 0", got)
	}
	if got := parseTime("not-a-time"); !got.IsZero() {
		t.Fatalf("parseTime(bad) = %v, want zero", got)
	}
	if isUnavailable(nil) || isUnavailable(errors.New("status 500")) || !isUnavailable(errors.New("status 403")) || !isUnavailable(errors.New("status 404")) {
		t.Fatal("isUnavailable classification mismatch")
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestFalPricingAndMeterAllBranchesP63(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }
	src.fallbackPerSec = 0.02

	// Prefix match on second-billed model
	cs, priced := src.Meter("fal-ai/fast-sdxl/v2", 10.0, 99, time.Time{})
	if !priced || cs.CostType != unitSecond || cs.CostMicroUSD != 50000 || !cs.OccurredAt.Equal(fixed) {
		t.Fatalf("Meter(second-billed) = (%+v, %v)", cs, priced)
	}
	if cs.ProviderRef != modelprovider.ProviderFal || cs.Provenance != model.ProvenanceEstimated {
		t.Fatalf("unexpected sample metadata: %+v", cs)
	}

	// Per-image model uses outputs count
	csImg, priced := src.Meter("fal-ai/flux/schnell", 5.0, 4, fixed)
	if !priced || csImg.CostType != unitImage || csImg.CostMicroUSD != 12000 {
		t.Fatalf("Meter(image) = (%+v, %v)", csImg, priced)
	}

	// Uncataloged model with fallback_second_usd
	csFB, priced := src.Meter("fal-ai/custom-model", 3.0, 1, fixed)
	if !priced || csFB.CostType != unitSecond || csFB.CostMicroUSD != 60000 {
		t.Fatalf("Meter(fallback) = (%+v, %v)", csFB, priced)
	}

	// Uncataloged model with no fallback stays unpriced (cost 0)
	src.fallbackPerSec = 0
	csUnpriced, priced := src.Meter("fal-ai/custom-model", 3.0, 1, fixed)
	if priced || csUnpriced.CostMicroUSD != 0 || csUnpriced.CostType != unitSecond {
		t.Fatalf("Meter(unpriced) = (%+v, %v)", csUnpriced, priced)
	}
}

func TestFalSnapshotOfflineAndDegradeP63(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }

	// Offline Snapshot (no api_key) returns declared catalog and empty keys
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	cat, err := src.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot offline: %v", err)
	}
	if len(cat.Models) != len(falModels) || len(cat.Keys) != 0 || !cat.CapturedAt.Equal(fixed) {
		t.Fatalf("unexpected offline catalog: models=%d keys=%d at=%v", len(cat.Models), len(cat.Keys), cat.CapturedAt)
	}

	// 403/404 on keys endpoint degrades honestly to empty keys (no error)
	src.doer = p63FalDoer(func(r *http.Request) (*http.Response, error) {
		return p63FalResp(http.StatusForbidden, `{"error":"forbidden"}`), nil
	})
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "k:s"}}); err != nil {
		t.Fatalf("Open online: %v", err)
	}
	cat, err = src.Snapshot(context.Background())
	if err != nil || len(cat.Keys) != 0 {
		t.Fatalf("Snapshot 403 degrade = (%+v, %v), want empty keys and nil err", cat.Keys, err)
	}

	// Non-403/404 error (500) surfaces as an error
	src.doer = p63FalDoer(func(r *http.Request) (*http.Response, error) {
		return p63FalResp(http.StatusInternalServerError, `{"error":"boom"}`), nil
	})
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "k:s"}}); err != nil {
		t.Fatalf("Open 500: %v", err)
	}
	if _, err := src.Snapshot(context.Background()); err == nil {
		t.Fatal("Snapshot 500: got nil, want error")
	}
}

func TestFalGatherKeyPaginationRotationAndDegradeP63(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }

	// Offline Gather is a no-op
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	sink := &p63FalSink{}
	if err := src.Gather(context.Background(), sink); err != nil || len(sink.obs) != 0 {
		t.Fatalf("Gather offline = (%v, %d obs), want nil and 0", err, len(sink.obs))
	}

	// Multi-page key listing: one stale key (>90d), one fresh key, one invalid timestamp
	pages := 0
	src.doer = p63FalDoer(func(r *http.Request) (*http.Response, error) {
		pages++
		if pages == 1 {
			return p63FalResp(http.StatusOK, `{"data":[{"id":"k-old","alias":"old","scope":"all","status":"active","masked":"fal_***1","created_at":"2026-01-01T00:00:00Z"}],"has_more":true,"last_id":"k-old"}`), nil
		}
		if r.URL.Query().Get("after_id") != "k-old" {
			t.Errorf("page 2 missing after_id=k-old: %s", r.URL.RawQuery)
		}
		return p63FalResp(http.StatusOK, `{"data":[{"id":"k-new","alias":"new","created_at":"2026-06-20T00:00:00Z"},{"id":"k-notime","alias":"x","created_at":""}],"has_more":false,"last_id":"k-notime"}`), nil
	})
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "id:sec"}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink = &p63FalSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather paginated keys: %v", err)
	}
	if pages != 2 || len(sink.obs) != 2 {
		t.Fatalf("pages=%d obs=%d, want 2 pages and 2 findings (1 rotation + 1 sales-gated caveat)", pages, len(sink.obs))
	}
	f0 := sink.obs[0].(model.FindingReport)
	f1 := sink.obs[1].(model.FindingReport)
	if f0.SubjectKind != subjectAPIKey || f0.SubjectRef != "k-old" || f1.SubjectKind != subjectGovernance {
		t.Fatalf("unexpected findings: first=%+v second=%+v", f0, f1)
	}

	// 404 on keys endpoint emits unavailable posture finding + sales-gated caveat
	src.doer = p63FalDoer(func(r *http.Request) (*http.Response, error) {
		return p63FalResp(http.StatusNotFound, `{}`), nil
	})
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "id:sec"}}); err != nil {
		t.Fatalf("Open 404: %v", err)
	}
	sink = &p63FalSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather 404 degrade: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("len(obs) = %d, want 2", len(sink.obs))
	}
	if sink.obs[0].(model.FindingReport).SubjectKind != subjectKeySurface {
		t.Fatalf("expected subjectKeySurface finding, got %+v", sink.obs[0])
	}
}

func TestFalGatherMeteredRequestsBranchesP63(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }
	src.doer = p63FalDoer(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.Contains(r.URL.Path, "req-done"):
			return p63FalResp(http.StatusOK, `{"status":"COMPLETED","request_id":"req-done","metrics":{"inference_time":4.0}}`), nil
		case strings.Contains(r.URL.Path, "req-pending"):
			return p63FalResp(http.StatusOK, `{"status":"IN_PROGRESS","request_id":"req-pending"}`), nil
		case strings.Contains(r.URL.Path, "req-gone"):
			return p63FalResp(http.StatusNotFound, `{}`), nil
		default:
			return p63FalResp(http.StatusInternalServerError, `{}`), nil
		}
	})

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":     "id:sec",
		"manage_keys": "false",
		"model":       "fal-ai/fast-sdxl",
		"request_ids": "req-done,req-pending,req-gone",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p63FalSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather metered: %v", err)
	}
	// Expect 1 sales-gated caveat + 1 CostSample for req-done
	if len(sink.obs) != 2 {
		t.Fatalf("len(obs) = %d, want 2", len(sink.obs))
	}
	cs, ok := sink.obs[1].(model.CostSample)
	if !ok || cs.SessionRef != "req-done" || cs.CostMicroUSD != 20000 {
		t.Fatalf("unexpected CostSample: %+v", sink.obs[1])
	}

	// Non-404 status error fails Gather
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":     "id:sec",
		"manage_keys": "false",
		"model":       "fal-ai/fast-sdxl",
		"request_ids": "req-boom",
	}}); err != nil {
		t.Fatalf("Open boom: %v", err)
	}
	if err := src.Gather(context.Background(), &p63FalSink{}); err == nil {
		t.Fatal("Gather with 500 queue status: got nil, want error")
	}
}
