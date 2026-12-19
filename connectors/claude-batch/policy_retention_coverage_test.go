// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudebatch

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type failAfterSink struct {
	failAt int
	calls  int
	err    error
}

func (f *failAfterSink) Emit(_ context.Context, _ model.Observation) error {
	f.calls++
	if f.calls == f.failAt {
		return f.err
	}
	return nil
}

func TestClaudeBatchFormattersAndHelpersCoverage(t *testing.T) {
	byteTests := []struct {
		name string
		in   int64
		want string
	}{
		{name: "zero", in: 0, want: "0 B"},
		{name: "bytes", in: 512, want: "512 B"},
		{name: "kib", in: 1024, want: "1.0 KiB"},
		{name: "mib", in: 1536 * 1024, want: "1.5 MiB"},
		{name: "gib", in: 2 * (1 << 30), want: "2.0 GiB"},
	}
	for _, tc := range byteTests {
		t.Run("bytes/"+tc.name, func(t *testing.T) {
			if got := formatBytes(tc.in); got != tc.want {
				t.Errorf("formatBytes(%d) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	durTests := []struct {
		name string
		in   time.Duration
		want string
	}{
		{name: "minutes", in: 45 * time.Minute, want: "45m"},
		{name: "hours", in: 5 * time.Hour, want: "5h"},
		{name: "one day", in: 24 * time.Hour, want: "1d"},
		{name: "thirty days", in: 30 * 24 * time.Hour, want: "30d"},
	}
	for _, tc := range durTests {
		t.Run("dur/"+tc.name, func(t *testing.T) {
			if got := formatDuration(tc.in); got != tc.want {
				t.Errorf("formatDuration(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	fallback := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	if got := parseTime("", fallback); !got.Equal(fallback) {
		t.Errorf("parseTime empty = %v, want fallback", got)
	}
	if got := parseTime("bad", fallback); !got.Equal(fallback) {
		t.Errorf("parseTime bad = %v, want fallback", got)
	}
	wantUTC := time.Date(2026, 6, 25, 10, 0, 0, 0, time.UTC)
	if got := parseTime("2026-06-25T12:00:00+02:00", fallback); !got.Equal(wantUTC) || got.Location() != time.UTC {
		t.Errorf("parseTime offset = %v, want %v UTC", got, wantUTC)
	}

	rc := requestCounts{Processing: 1, Succeeded: 2, Errored: 3, Canceled: 4, Expired: 5}
	if got := rc.totalLines(); got != 15 {
		t.Errorf("totalLines() = %d, want 15", got)
	}

	set := toSet([]string{"a", "b", "a"})
	if len(set) != 2 {
		t.Errorf("toSet len = %d, want 2", len(set))
	}
	if empty := toSet(nil); empty == nil || len(empty) != 0 {
		t.Errorf("toSet(nil) = %v, want non-nil empty map", empty)
	}
}

func TestClaudeBatchParsePolicyAndEnforcementCoverage(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantNil bool
		wantErr bool
		wantMax int64
	}{
		{name: "empty", raw: "", wantNil: true},
		{name: "whitespace", raw: "   \t\n ", wantNil: true},
		{name: "valid", raw: `{"allowed_models":["m1"],"max_lines":500,"allowed_creators":["u1"]}`, wantMax: 500},
		{name: "malformed", raw: `{not-json`, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pol, err := parsePolicy(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantNil {
				if pol != nil {
					t.Fatalf("expected nil policy, got %+v", pol)
				}
				return
			}
			if pol == nil || pol.MaxLines != tc.wantMax {
				t.Fatalf("policy = %+v, want MaxLines=%d", pol, tc.wantMax)
			}
		})
	}

	s := New()
	s.now = fixedClock
	sink := &captureSink{}
	// Nil policy is a no-op.
	if err := s.gatherBatchPolicy(context.Background(), sink, []batchEntry{{ID: "b1"}}); err != nil {
		t.Fatalf("nil policy: %v", err)
	}
	if len(sink.obs) != 0 {
		t.Errorf("nil policy emitted %d obs, want 0", len(sink.obs))
	}

	// Boundary: blank ID skipped, exact MaxLines not a violation, MaxLines+1 emits finding + edge.
	s.policy = &batchPolicy{MaxLines: 100}
	batches := []batchEntry{
		{ID: "", RequestCounts: requestCounts{Succeeded: 999}},
		{ID: "b-eq", RequestCounts: requestCounts{Succeeded: 100}, CreatedAt: "2026-06-25T10:00:00Z"},
		{ID: "b-over", RequestCounts: requestCounts{Succeeded: 101}, CreatedAt: "2026-06-25T11:00:00Z"},
	}
	if err := s.gatherBatchPolicy(context.Background(), sink, batches); err != nil {
		t.Fatalf("gatherBatchPolicy: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("emitted %d obs, want 2 (1 finding + 1 edge)", len(sink.obs))
	}

	// Sink error propagation on finding (call 1) and edge (call 2).
	boom := errors.New("sink err")
	if err := s.gatherBatchPolicy(context.Background(), &failAfterSink{failAt: 1, err: boom}, batches); !errors.Is(err, boom) {
		t.Errorf("finding sink err = %v, want %v", err, boom)
	}
	if err := s.gatherBatchPolicy(context.Background(), &failAfterSink{failAt: 2, err: boom}, batches); !errors.Is(err, boom) {
		t.Errorf("edge sink err = %v, want %v", err, boom)
	}
}

func TestClaudeBatchRetentionBoundariesAndErrorsCoverage(t *testing.T) {
	s := New()
	s.now = fixedClock
	s.uploadTTL = 0

	sink := &captureSink{}
	if err := s.gatherRetention(context.Background(), sink, []fileEntry{{ID: "f1", CreatedAt: "2025-01-01T00:00:00Z"}}); err != nil {
		t.Fatalf("disabled TTL: %v", err)
	}
	if len(sink.obs) != 0 {
		t.Errorf("disabled TTL emitted %d obs, want 0", len(sink.obs))
	}

	// 24h TTL with fixedClock = 2026-06-25T12:00:00Z => cutoff = 2026-06-24T12:00:00Z.
	s.uploadTTL = 24 * time.Hour
	files := []fileEntry{
		{ID: "", Filename: "skip.txt", CreatedAt: "2026-06-01T00:00:00Z"},
		{ID: "f-fresh", Filename: "fresh.txt", CreatedAt: "2026-06-24T12:00:01Z"},
		{ID: "f-exact", Filename: "exact.txt", CreatedAt: "2026-06-24T12:00:00Z"},
	}
	if err := s.gatherRetention(context.Background(), sink, files); err != nil {
		t.Fatalf("gatherRetention: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("retention emitted %d obs, want 1", len(sink.obs))
	}
	f, ok := sink.obs[0].(model.FindingReport)
	if !ok || f.SubjectRef != "f-exact" || f.Kind != findingKindRetentionExpired {
		t.Errorf("unexpected finding: %+v", sink.obs[0])
	}

	boom := errors.New("retention sink err")
	if err := s.gatherRetention(context.Background(), &failAfterSink{failAt: 1, err: boom}, files); !errors.Is(err, boom) {
		t.Errorf("retention sink err = %v, want %v", err, boom)
	}
}

func TestClaudeBatchOpenConfigFilePaginationAndErrorsCoverage(t *testing.T) {
	fileCalls := 0
	doer := &routeDoer{handler: func(req *http.Request) (int, string) {
		switch {
		case strings.HasPrefix(req.URL.Path, batchesPath):
			return http.StatusOK, `{"data":[{"id":""}],"has_more":false}`
		case strings.HasPrefix(req.URL.Path, filesPath):
			fileCalls++
			if req.URL.Query().Get("after_id") == "" {
				return http.StatusOK, `{"data":[{"id":""},{"id":"f1","filename":"a.csv","size_bytes":2048,"purpose":"batch","created_at":"2026-06-25T10:00:00Z"}],"has_more":true,"last_id":"f1"}`
			}
			return http.StatusOK, `{"data":[{"id":"f2","filename":"b.csv","size_bytes":100,"purpose":"batch","created_at":"2026-06-25T11:00:00Z"}],"has_more":false,"last_id":"f2"}`
		default:
			return http.StatusNotFound, `{}`
		}
	}}

	s := New()
	s.SetTestTransport(doer)
	cfg := sdk.Config{Settings: map[string]string{
		"admin_key":         "test-admin-key",
		"base_url":          "https://api.example.test",
		"anthropic_version": "2024-01-01",
		"org_ref":           "org-custom",
		"max_pages":         "5",
		"upload_ttl":        "48h",
	}}
	if err := s.Open(context.Background(), cfg); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.baseURL != "https://api.example.test" || s.version != "2024-01-01" || s.orgRef != "org-custom" || s.maxPages != 5 || s.uploadTTL != 48*time.Hour {
		t.Errorf("Open settings not applied: baseURL=%q version=%q orgRef=%q maxPages=%d uploadTTL=%v",
			s.baseURL, s.version, s.orgRef, s.maxPages, s.uploadTTL)
	}

	sink := &captureSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if fileCalls != 2 {
		t.Errorf("fileCalls = %d, want 2", fileCalls)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Canceled context aborts fetchBatches immediately.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(canceled, sink); !errors.Is(err, context.Canceled) {
		t.Errorf("Gather canceled = %v, want context.Canceled", err)
	}

	// Malformed batch_policy fails Open.
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{"batch_policy": "{bad"}}); err == nil {
		t.Error("Open should fail on malformed batch_policy")
	}
}
