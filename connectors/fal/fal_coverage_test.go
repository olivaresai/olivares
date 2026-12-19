// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fal

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestDollarsToMicroUSDCoverage(t *testing.T) {
	tests := []struct {
		name string
		val  float64
		want int64
	}{
		{"zero", 0, 0},
		{"negative", -0.25, 0},
		{"nan", math.NaN(), 0},
		{"flux_schnell_image", 0.003, 3_000},
		{"flux_dev_megapixel", 0.025, 25_000},
		{"fractional_rounding", 0.0000016, 2},
		{"one_dollar", 1.0, 1_000_000},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := dollarsToMicroUSD(tc.val); got != tc.want {
				t.Errorf("dollarsToMicroUSD(%v) = %d, want %d", tc.val, got, tc.want)
			}
		})
	}
}

func TestParseHelpersAndIsUnavailableCoverage(t *testing.T) {
	t.Run("parseTime", func(t *testing.T) {
		tests := []struct {
			in       string
			wantZero bool
		}{
			{"", true},
			{"not-a-time", true},
			{"2026-06-01T12:30:00Z", false},
			{"  2026-06-01T12:30:00+02:00 ", false},
		}
		for _, tc := range tests {
			got := parseTime(tc.in)
			if got.IsZero() != tc.wantZero {
				t.Errorf("parseTime(%q).IsZero() = %v, want %v", tc.in, got.IsZero(), tc.wantZero)
			}
			if !tc.wantZero && got.Location() != time.UTC {
				t.Errorf("parseTime(%q) not UTC: %v", tc.in, got.Location())
			}
		}
	})

	t.Run("parseFloat", func(t *testing.T) {
		tests := []struct {
			in   string
			want float64
		}{
			{"", 0},
			{"abc", 0},
			{"-0.01", 0},
			{"0", 0},
			{" 0.015 ", 0.015},
		}
		for _, tc := range tests {
			if got := parseFloat(tc.in); got != tc.want {
				t.Errorf("parseFloat(%q) = %v, want %v", tc.in, got, tc.want)
			}
		}
	})

	t.Run("splitCSV", func(t *testing.T) {
		got := splitCSV(" a , , b ,c, ")
		if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
			t.Errorf("splitCSV = %v, want [a b c]", got)
		}
		if empty := splitCSV(" , "); len(empty) != 0 {
			t.Errorf("splitCSV empty = %v, want []", empty)
		}
	})

	t.Run("isUnavailable", func(t *testing.T) {
		tests := []struct {
			err  error
			want bool
		}{
			{nil, false},
			{errors.New("status 403 forbidden"), true},
			{errors.New("status 404 not found"), true},
			{errors.New("status 500 internal"), false},
			{errors.New("connection reset"), false},
		}
		for _, tc := range tests {
			if got := isUnavailable(tc.err); got != tc.want {
				t.Errorf("isUnavailable(%v) = %v, want %v", tc.err, got, tc.want)
			}
		}
	})

	t.Run("hasPrefix", func(t *testing.T) {
		if !hasPrefix("fal-ai/flux/dev/v2", "fal-ai/flux/dev") {
			t.Error("expected prefix match")
		}
		if hasPrefix("short", "longer-prefix") {
			t.Error("short string must not match longer prefix")
		}
	})
}

func TestFalPricingForAllDeclaredAndPrefixCoverage(t *testing.T) {
	tests := []struct {
		modelID  string
		wantUnit string
		wantOK   bool
	}{
		{"fal-ai/flux/schnell", unitImage, true},
		{"fal-ai/flux/dev/v2", unitMegapixel, true},
		{"fal-ai/flux-pro/v1.1", unitImage, true},
		{"fal-ai/stable-diffusion-v35-large", unitImage, true},
		{"fal-ai/fast-sdxl/turbo", unitSecond, true},
		{"fal-ai/whisper/large-v3", unitAudioMin, true},
		{"fal-ai/wan-t2v", unitVideoSec, true},
		{"other/unknown", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.modelID, func(t *testing.T) {
			unit, price, ok := falPricingFor(tc.modelID)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && (unit != tc.wantUnit || price <= 0) {
				t.Errorf("got (%q, %v), want unit %q and positive price", unit, price, tc.wantUnit)
			}
		})
	}
}

func TestOpenConfigAndCloseCoverage(t *testing.T) {
	s := New()
	err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":             "kid:sec",
		"keys_base_url":       "https://keys.internal///",
		"queue_base_url":      "https://queue.internal///",
		"keys_path":           "  /v2/keys  ",
		"manage_keys":         "false",
		"key_max_age":         "720h",
		"max_pages":           "0",
		"model":               "  fal-ai/flux/dev ",
		"request_ids":         "r1, , r2",
		"fallback_second_usd": "0.02",
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.keysBaseURL != "https://keys.internal" || s.queueBaseURL != "https://queue.internal" || s.keysPath != "/v2/keys" {
		t.Errorf("URLs/path wrong: %q %q %q", s.keysBaseURL, s.queueBaseURL, s.keysPath)
	}
	if s.manageKeys || s.keyMaxAge != 720*time.Hour || s.maxPages != defaultMaxPages {
		t.Errorf("settings wrong: manage=%v age=%v pages=%d", s.manageKeys, s.keyMaxAge, s.maxPages)
	}
	if s.model != "fal-ai/flux/dev" || len(s.requestIDs) != 2 || s.fallbackPerSec != 0.02 {
		t.Errorf("metering settings wrong: model=%q ids=%v fallback=%v", s.model, s.requestIDs, s.fallbackPerSec)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

type inlineDoer func(*http.Request) (*http.Response, error)

func (f inlineDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestKeyInventoryAndSnapshotDegradeCoverage(t *testing.T) {
	t.Run("snapshot_degrades_on_unavailable_keys", func(t *testing.T) {
		s := newSource(t, &fixtureDoer{t: t, keysUnavail: true}, nil)
		cat, err := s.Snapshot(context.Background())
		if err != nil {
			t.Fatalf("Snapshot should degrade on 404, got: %v", err)
		}
		if len(cat.Keys) != 0 {
			t.Errorf("expected empty keys on unavailable surface, got %d", len(cat.Keys))
		}
		if len(cat.Models) != len(falModels) {
			t.Errorf("models = %d, want %d", len(cat.Models), len(falModels))
		}
	})

	t.Run("gatherKeyPosture_skips_unparseable_created_at", func(t *testing.T) {
		s := New()
		s.now = fixedClock
		s.doer = inlineDoer(func(*http.Request) (*http.Response, error) {
			return resp(200, `{"data":[{"id":"k_bad","alias":"bad","created_at":"not-a-date"}],"has_more":false}`), nil
		})
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "k:s"}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &captureSink{}
		if err := s.gatherKeyPosture(context.Background(), sink); err != nil {
			t.Fatalf("gatherKeyPosture: %v", err)
		}
		if len(sink.findings()) != 0 {
			t.Errorf("expected 0 findings for unparseable created_at, got %d", len(sink.findings()))
		}
	})
}

func TestMeterZeroTimeAndAllUnitsCoverage(t *testing.T) {
	s := New()
	s.now = fixedClock

	tests := []struct {
		name      string
		modelID   string
		secs      float64
		outputs   int64
		fallback  float64
		wantUnit  string
		wantMicro int64
		wantOK    bool
	}{
		{"megapixel", "fal-ai/flux/dev", 0, 2, 0, unitMegapixel, 50_000, true},
		{"audio_minute", "fal-ai/whisper", 0, 10, 0, unitAudioMin, 35_000, true},
		{"video_second", "fal-ai/wan-t2v", 0, 5, 0, unitVideoSec, 400_000, true},
		{"uncataloged_no_fallback", "fal-ai/custom", 3.0, 1, 0, unitSecond, 0, false},
		{"uncataloged_with_fallback", "fal-ai/custom", 3.0, 1, 0.02, unitSecond, 60_000, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s.fallbackPerSec = tc.fallback
			cs, ok := s.Meter(tc.modelID, tc.secs, tc.outputs, time.Time{})
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if cs.CostType != tc.wantUnit || cs.CostMicroUSD != tc.wantMicro {
				t.Errorf("got unit=%q micro=%d, want unit=%q micro=%d", cs.CostType, cs.CostMicroUSD, tc.wantUnit, tc.wantMicro)
			}
			if !cs.OccurredAt.Equal(fixedClock()) {
				t.Errorf("OccurredAt = %v, want %v", cs.OccurredAt, fixedClock())
			}
			if !strings.HasPrefix(cs.ModelRef, "fal-ai/") {
				t.Errorf("ModelRef = %q", cs.ModelRef)
			}
		})
	}
}
