// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kongaudit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type stubSink struct {
	obs []model.Observation
	err error
}

func (s *stubSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, obs)
	return nil
}

func f64Ptr(v float64) *float64 { return &v }

func TestRecordKindAndRBACUserCoverage(t *testing.T) {
	kindTests := []struct {
		name string
		rec  record
		want streamKind
	}{
		{
			name: "objects takes precedence when dao_name and operation present",
			rec:  record{DAOName: "services", Operation: "create", Method: "POST", Path: "/services"},
			want: streamObjects,
		},
		{
			name: "requests when method and path present",
			rec:  record{Method: "GET", Path: "/routes"},
			want: streamRequests,
		},
		{
			name: "missing operation is unknown",
			rec:  record{DAOName: "services"},
			want: streamUnknown,
		},
		{
			name: "missing path is unknown",
			rec:  record{Method: "GET"},
			want: streamUnknown,
		},
		{
			name: "empty record is unknown",
			rec:  record{},
			want: streamUnknown,
		},
	}
	for _, tc := range kindTests {
		t.Run("kind/"+tc.name, func(t *testing.T) {
			if got := tc.rec.kind(); got != tc.want {
				t.Errorf("kind() = %v, want %v", got, tc.want)
			}
		})
	}

	userTests := []struct {
		name string
		rec  record
		want string
	}{
		{name: "id wins", rec: record{RBACUserID: " id-1 ", RBACUserName: "alice", RBACUser: "bob"}, want: "id-1"},
		{name: "name fallback", rec: record{RBACUserName: " alice ", RBACUser: "bob"}, want: "alice"},
		{name: "generic alias fallback", rec: record{RBACUser: " bob "}, want: "bob"},
		{name: "empty", rec: record{}, want: ""},
	}
	for _, tc := range userTests {
		t.Run("user/"+tc.name, func(t *testing.T) {
			if got := tc.rec.rbacUser(); got != tc.want {
				t.Errorf("rbacUser() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRecordsFromBytesCoverage(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantCount int
	}{
		{name: "empty input", input: "   \n ", wantCount: 0},
		{
			name:      "json array filters unknown elements",
			input:     `[{"method":"GET","path":"/services"},{"noise":true},{"dao_name":"routes","operation":"delete"}]`,
			wantCount: 2,
		},
		{
			name:      "single json object known",
			input:     `{"method":"POST","path":"/plugins"}`,
			wantCount: 1,
		},
		{
			name:      "single json object unknown returns empty",
			input:     `{"foo":"bar"}`,
			wantCount: 0,
		},
		{
			name:      "ndjson skips blanks invalid lines and unknown objects",
			input:     "\nnot-json\n{\"method\":\"GET\",\"path\":\"/a\"}\n{\"unknown\":1}\n{broken\n{\"dao_name\":\"services\",\"operation\":\"update\"}\n",
			wantCount: 2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := recordsFromBytes([]byte(tc.input))
			if len(got) != tc.wantCount {
				t.Fatalf("len(recordsFromBytes) = %d, want %d", len(got), tc.wantCount)
			}
		})
	}
}

func TestTimestampsAndEpochCoverage(t *testing.T) {
	if _, ok := (record{}).requestTime(); ok {
		t.Error("nil RequestTimestamp should return ok=false")
	}
	rt, ok := (record{RequestTimestamp: f64Ptr(1700000000.5)}).requestTime()
	if !ok || rt.Unix() != 1700000000 || rt.Nanosecond() != 500_000_000 {
		t.Errorf("requestTime = (%v, %v), want 1700000000.5s", rt, ok)
	}

	objTests := []struct {
		name     string
		rec      record
		wantOK   bool
		wantUnix int64
	}{
		{
			name:     "expire minus ttl",
			rec:      record{Expire: f64Ptr(1700003600), TTL: f64Ptr(3600)},
			wantOK:   true,
			wantUnix: 1700000000,
		},
		{
			name:     "fallback to request_timestamp",
			rec:      record{RequestTimestamp: f64Ptr(1700001234)},
			wantOK:   true,
			wantUnix: 1700001234,
		},
		{
			name:   "no timestamp fields",
			rec:    record{Expire: f64Ptr(1700003600)},
			wantOK: false,
		},
	}
	for _, tc := range objTests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := tc.rec.objectTime()
			if ok != tc.wantOK {
				t.Fatalf("objectTime ok = %v, want %v", ok, tc.wantOK)
			}
			if tc.wantOK && got.Unix() != tc.wantUnix {
				t.Errorf("objectTime unix = %d, want %d", got.Unix(), tc.wantUnix)
			}
		})
	}
}

func TestRequestOriginEdgeAndChangeFindingCoverage(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return now }

	if ref, conf, ok := requestOrigin(record{}); ok || ref != "" || conf != "" {
		t.Errorf("empty requestOrigin = (%q, %q, %v), want empty/false", ref, conf, ok)
	}

	// requestEdge rejection cases.
	edgeRejects := []struct {
		name string
		rec  record
	}{
		{name: "missing timestamp", rec: record{Method: "GET", Path: "/x", ClientIP: "10.0.0.1"}},
		{name: "missing origin", rec: record{Method: "GET", Path: "/x", RequestTimestamp: f64Ptr(1700000000)}},
		{name: "missing path", rec: record{Method: "GET", ClientIP: "10.0.0.1", RequestTimestamp: f64Ptr(1700000000)}},
	}
	for _, tc := range edgeRejects {
		t.Run("reject_edge/"+tc.name, func(t *testing.T) {
			if _, ok := s.requestEdge(tc.rec); ok {
				t.Errorf("requestEdge(%s) = true, want false", tc.name)
			}
		})
	}

	// Lowercase method is normalized to uppercase.
	edge, ok := s.requestEdge(record{
		Method:           "patch",
		Path:             "/services/s1",
		RBACUserName:     "ops-admin",
		RequestTimestamp: f64Ptr(1700000000),
	})
	if !ok || edge.ToolRef != "PATCH" || edge.Mode != model.ModeReadWrite || edge.Confidence != model.ConfidenceAttributed {
		t.Errorf("unexpected edge: ok=%v %+v", ok, edge)
	}

	// changeFinding: empty dao + empty key rejected.
	if _, ok := s.changeFinding(record{Operation: "create"}); ok {
		t.Error("changeFinding with empty dao and key = true, want false")
	}

	// changeFinding: missing entity_key falls back to dao, missing user -> "unknown", missing time -> injected clock.
	f, ok := s.changeFinding(record{
		RequestID: "req-1",
		DAOName:   "services",
		Operation: "UPDATE",
	})
	if !ok {
		t.Fatal("changeFinding fallback = false, want true")
	}
	if f.SubjectRef != "services:services" || f.Title != "kong update services by unknown" || !f.OccurredAt.Equal(now) {
		t.Errorf("unexpected finding: %+v", f)
	}

	// observation skips unknown records.
	if _, ok := s.observation(record{}); ok {
		t.Error("observation on unknown record = true, want false")
	}
}

func TestFileHelpersAndGatherErrorsCoverage(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.yaml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.log"), []byte(`{"dao_name":"routes","operation":"create","entity_key":"r1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"method":"GET","path":"/status","client_ip":"127.0.0.1","request_timestamp":1700000000}`), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles: %v", err)
	}
	if len(files) != 2 || filepath.Base(files[0]) != "a.json" || filepath.Base(files[1]) != "b.log" {
		t.Fatalf("listFiles = %v, want [a.json b.log]", files)
	}

	sink := &stubSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("got %d observations, want 2", len(sink.obs))
	}

	wantErr := errors.New("sink error")
	if err := s.Gather(context.Background(), &stubSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &stubSink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}

	if _, err := readRecords(filepath.Join(dir, "missing.jsonl")); err == nil {
		t.Fatal("readRecords missing file = nil, want error")
	}

	missing := New()
	_ = missing.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "nope.jsonl")}})
	if err := missing.Gather(context.Background(), &stubSink{}); err == nil {
		t.Fatal("Gather missing path = nil, want error")
	}
}
