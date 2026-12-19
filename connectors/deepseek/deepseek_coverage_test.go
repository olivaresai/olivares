// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package deepseek

import (
	"context"
	"errors"
	"net/http"
	"strings"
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

type covStatusDoer struct {
	status int
	body   string
	err    error
}

func (d *covStatusDoer) Do(*http.Request) (*http.Response, error) {
	if d.err != nil {
		return nil, d.err
	}
	return resp(d.status, d.body), nil
}

func TestCoverageOpenBaseURLAndClose(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url": "https://custom.deepseek.example///",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.baseURL != "https://custom.deepseek.example" {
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
	want := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return want }
	if got := s.clock(); !got.Equal(want) {
		t.Fatalf("injected clock = %v, want %v", got, want)
	}
}

func TestCoverageDisplayNameForAndUnixTime(t *testing.T) {
	if got := displayNameFor("deepseek-chat"); got != "DeepSeek Chat (V3)" {
		t.Fatalf("displayNameFor(deepseek-chat) = %q", got)
	}
	if got := displayNameFor("deepseek-unlisted-preview"); got != "deepseek-unlisted-preview" {
		t.Fatalf("displayNameFor(unknown) = %q, want id fallback", got)
	}
	if got := unixTime(0); !got.IsZero() {
		t.Fatalf("unixTime(0) = %v, want zero", got)
	}
	got := unixTime(1700000000)
	if got.Location() != time.UTC || got.Unix() != 1700000000 {
		t.Fatalf("unixTime(1700000000) = %v", got)
	}
}

func TestCoverageIsUnavailable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"api 403", &modelprovider.APIError{Status: 403}, true},
		{"api 404", &modelprovider.APIError{Status: 404}, true},
		{"api 401", &modelprovider.APIError{Status: 401}, false},
		{"api 500", &modelprovider.APIError{Status: 500}, false},
		{"string 403", errors.New("upstream status 403 forbidden"), true},
		{"string 404", errors.New("upstream status 404 not found"), true},
		{"string 500", errors.New("upstream status 500 error"), false},
	}
	for _, tc := range cases {
		if got := isUnavailable(tc.err); got != tc.want {
			t.Errorf("%s: isUnavailable = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCoverageBalanceDetail(t *testing.T) {
	r := balanceResponse{
		IsAvailable: true,
		BalanceInfos: []balanceInfo{
			{Currency: "USD", TotalBalance: "10.00", GrantedBalance: "2.00", ToppedUpBalance: "8.00"},
			{Currency: "CNY", TotalBalance: "50.00", GrantedBalance: "0.00", ToppedUpBalance: "50.00"},
		},
	}
	got := balanceDetail(r)
	for _, sub := range []string{"is_available=true", "currency=USD", "total=10.00", "currency=CNY", "topped_up=50.00"} {
		if !strings.Contains(got, sub) {
			t.Errorf("balanceDetail missing %q: %q", sub, got)
		}
	}

	empty := balanceDetail(balanceResponse{IsAvailable: false})
	if empty != "is_available=false" {
		t.Errorf("empty balanceDetail = %q, want is_available=false", empty)
	}
}

func TestCoverageGatherErrorPaths(t *testing.T) {
	// Sink error on sovereignty caveat returns immediately.
	s := New()
	s.now = fixedClock
	s.doer = &covStatusDoer{status: 200, body: `{"is_available":true}`}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "sk-test"}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), &covErrSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink error = %v, want %v", err, wantErr)
	}

	// Non-403/404 balance error (500) is propagated.
	s500 := New()
	s500.now = fixedClock
	s500.doer = &covStatusDoer{status: 500, body: `{"error":"internal"}`}
	if err := s500.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "sk-test"}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s500.Gather(context.Background(), &captureSink{}); err == nil {
		t.Fatal("Gather on 500 balance response = nil, want error")
	}
}

func TestCoverageFetchModelsEdgeCases(t *testing.T) {
	doer := &covStatusDoer{
		status: 200,
		body: `{"object":"list","data":[` +
			`{"id":"","created":1700000000},` +
			`{"id":"deepseek-chat-20260601","created":1700000000},` +
			`{"id":"deepseek-unknown-v9","created":0}` +
			`]}`,
	}
	s := New()
	s.now = fixedClock
	s.doer = doer
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "sk-test"}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	cat, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(cat.Models) != 2 {
		t.Fatalf("models = %d, want 2 (empty id skipped)", len(cat.Models))
	}
	dated, ok := cat.FindModel("deepseek-chat-20260601")
	if !ok || dated.Pricing == nil || dated.CreatedAt.Unix() != 1700000000 {
		t.Fatalf("dated model = %+v", dated)
	}
	unk, ok := cat.FindModel("deepseek-unknown-v9")
	if !ok || unk.Pricing != nil || !unk.CreatedAt.IsZero() || unk.DisplayName != "deepseek-unknown-v9" {
		t.Fatalf("unknown model = %+v", unk)
	}

	// API error from /models is returned by Snapshot.
	sErr := New()
	sErr.doer = &covStatusDoer{status: 500, body: `{"error":"boom"}`}
	if err := sErr.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "sk-test"}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := sErr.Snapshot(context.Background()); err == nil {
		t.Fatal("Snapshot on 500 = nil, want error")
	}
}

func TestCoverageMeterZeroTimeAndExactTariffUnpriced(t *testing.T) {
	s := New()
	s.now = fixedClock

	// Zero time falls back to s.clock().UTC().
	cs, ok := s.Meter("deepseek-chat", 1000, 1000, 0, time.Time{})
	if !ok || !cs.OccurredAt.Equal(fixedClock()) {
		t.Fatalf("Meter zero time = %+v ok=%v", cs, ok)
	}

	// Exact-tariff models stay unpriced in Meter.
	for _, id := range []string{"deepseek-flash", "deepseek-v4-pro", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp"} {
		cs, ok := s.Meter(id, 1_000_000, 1_000_000, 0, fixedClock())
		if ok || cs.CostMicroUSD != 0 {
			t.Errorf("Meter(%q) = cost %d ok=%v, want 0 false", id, cs.CostMicroUSD, ok)
		}
	}

	if got := maxInt64(-1, 0); got != 0 {
		t.Errorf("maxInt64(-1, 0) = %d, want 0", got)
	}
	if got := maxInt64(42, 0); got != 42 {
		t.Errorf("maxInt64(42, 0) = %d, want 42", got)
	}
}
