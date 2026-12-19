// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package glm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type covErrSink struct {
	err error
}

func (s *covErrSink) Emit(context.Context, model.Observation) error {
	return s.err
}

func TestCoverageOpenBaseURLAndClose(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url": "https://open.bigmodel.cn/api/paas/v4///",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.baseURL != "https://open.bigmodel.cn/api/paas/v4" {
		t.Fatalf("baseURL = %q, want trailing slashes trimmed", s.baseURL)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestCoverageClockDefaultAndInjectable(t *testing.T) {
	s := New()
	if got := s.clock(); got.IsZero() {
		t.Fatal("default clock returned zero time")
	}
	want := time.Date(2026, 9, 27, 8, 30, 0, 0, time.UTC)
	s.now = func() time.Time { return want }
	if got := s.clock(); !got.Equal(want) {
		t.Fatalf("injected clock = %v, want %v", got, want)
	}
}

func TestCoverageIsUnavailable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"api 401", &modelprovider.APIError{Status: 401}, true},
		{"api 403", &modelprovider.APIError{Status: 403}, true},
		{"api 404", &modelprovider.APIError{Status: 404}, false},
		{"api 500", &modelprovider.APIError{Status: 500}, false},
		{"string 401", errors.New("gateway status 401 unauthorized"), true},
		{"string 403", errors.New("gateway status 403 forbidden"), true},
		{"string 500", errors.New("gateway status 500 failed"), false},
	}
	for _, tc := range cases {
		if got := isUnavailable(tc.err); got != tc.want {
			t.Errorf("%s: isUnavailable = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCoverageGatherSinkAndContextErrors(t *testing.T) {
	// Sink error on sovereignty caveat returns immediately without probing /models.
	doer := &fixtureDoer{t: t}
	s := newSource(t, doer, nil)
	wantErr := errors.New("sink emit failed")
	if err := s.Gather(context.Background(), &covErrSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink error = %v, want %v", err, wantErr)
	}
	if len(doer.reqs) != 0 {
		t.Fatalf("requests = %d, want 0 after sovereignty emit error", len(doer.reqs))
	}

	// Context cancellation and deadline errors from /models probe are propagated directly.
	for _, ctxErr := range []error{context.Canceled, context.DeadlineExceeded} {
		doer := &fixtureDoer{t: t, err: ctxErr}
		s := newSource(t, doer, nil)
		err := s.Gather(context.Background(), &captureSink{})
		if !errors.Is(err, ctxErr) {
			t.Fatalf("Gather(%v) = %v, want %v", ctxErr, err, ctxErr)
		}
	}
}

func TestCoverageDatedSnapshotAndPrefixHelpers(t *testing.T) {
	// Valid dated snapshots match their respective glm-5.3 family.
	for _, tc := range []struct {
		id     string
		wantIn float64
	}{
		{"glm-5.3-20260927", 1.40},
		{"glm-5.3-2026-09-27", 1.40},
		{"glm-5.3-flash-20260927", 0.15},
		{"glm-5.3-flashx-2026-09-27", 0.37},
	} {
		f, ok := familyFor(tc.id)
		if !ok || f.pricing == nil || f.pricing.InputPerMTokUSD != tc.wantIn {
			t.Errorf("familyFor(%q) = %+v ok=%v, want input %v", tc.id, f, ok, tc.wantIn)
		}
	}

	// Non-dated suffix on a datedSnapshotOnly prefix is blocked and does not fall through.
	for _, id := range []string{"glm-5.3-experimental", "glm-5.3-flash-preview", "glm-5.3-flashx-beta"} {
		if _, ok := declaredFamilyFor(id); ok {
			t.Errorf("declaredFamilyFor(%q) = true, want false (blocked non-dated suffix)", id)
		}
	}

	if !hasPrefix("glm-5.3", "glm-5") {
		t.Error("hasPrefix(glm-5.3, glm-5) = false, want true")
	}
	if hasPrefix("glm", "glm-5") {
		t.Error("hasPrefix(glm, glm-5) = true, want false")
	}
}

func TestCoverageMeterZeroTimeAndMaxInt64(t *testing.T) {
	s := New()
	s.now = fixedClock

	cs, ok := s.Meter("glm-5.3-20260927", 1_000_000, 1_000_000, 1_000_000, time.Time{})
	// 1.40 + 4.40 + 0.26 = 6.06 USD = 6,060,000 micro-USD.
	if !ok || cs.CostMicroUSD != 6_060_000 {
		t.Fatalf("Meter(glm-5.3-20260927) = %d ok=%v, want 6060000 true", cs.CostMicroUSD, ok)
	}
	if !cs.OccurredAt.Equal(fixedClock()) {
		t.Fatalf("OccurredAt = %v, want %v", cs.OccurredAt, fixedClock())
	}

	if got := maxInt64(-10, 0); got != 0 {
		t.Errorf("maxInt64(-10, 0) = %d, want 0", got)
	}
	if got := maxInt64(7, 0); got != 7 {
		t.Errorf("maxInt64(7, 0) = %d, want 7", got)
	}
}
