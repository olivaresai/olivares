// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kongaudit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p32Sink struct {
	all   []model.Observation
	errAt int
	err   error
}

func (s *p32Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil && len(s.all) == s.errAt {
		return s.err
	}
	s.all = append(s.all, obs)
	return nil
}

func p32FloatPtr(v float64) *float64 { return &v }

func TestDescriptorAndLifecycleP32(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name {
		t.Fatalf("Descriptor.Name = %q, want %q", d.Name, Name)
	}
	if d.Version == "" || d.APIVersion != sdk.APIVersion || d.Type != sdk.TypeSource {
		t.Fatalf("Descriptor metadata invalid: %+v", d)
	}
	if d.Title == "" || d.Description == "" {
		t.Fatalf("Descriptor title/description must be non-empty")
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  \t  "}}); err == nil {
		t.Fatal("Open with whitespace-only path should error")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  /tmp/kong.jsonl  "}}); err != nil {
		t.Fatalf("Open with padded path: %v", err)
	}
	if s.path != "/tmp/kong.jsonl" {
		t.Fatalf("Open path = %q, want trimmed", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestClockAndChangeFindingFallbacksP32(t *testing.T) {
	s := New()
	before := time.Now().UTC().Add(-time.Second)
	got := s.clock()
	after := time.Now().UTC().Add(time.Second)
	if got.Before(before) || got.After(after) {
		t.Fatalf("default clock %v outside [%v, %v]", got, before, after)
	}

	fixed := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }

	// Empty DAOName and EntityKey -> skipped.
	if _, ok := s.changeFinding(record{Operation: "create"}); ok {
		t.Fatal("changeFinding with empty dao and key should return ok=false")
	}

	// Empty EntityKey falls back to DAOName; empty rbac user falls back to "unknown";
	// missing expire/ttl falls back to injected clock.
	f, ok := s.changeFinding(record{
		RequestID: "req-42",
		DAOName:   "services",
		Operation: "UPDATE",
	})
	if !ok {
		t.Fatal("expected finding when dao_name is present")
	}
	if f.SubjectRef != "services:services" {
		t.Errorf("SubjectRef = %q, want services:services", f.SubjectRef)
	}
	if f.Title != "kong update services by unknown" {
		t.Errorf("Title = %q, want kong update services by unknown", f.Title)
	}
	if !f.OccurredAt.Equal(fixed) {
		t.Errorf("OccurredAt = %v, want %v", f.OccurredAt, fixed)
	}
	if len(f.DetailHash) != 64 {
		t.Errorf("DetailHash len = %d, want 64", len(f.DetailHash))
	}

	// Secret-like RBAC user string is scrubbed by redact.Clean in Title.
	f2, ok := s.changeFinding(record{
		DAOName:      "consumers",
		EntityKey:    "c-1",
		Operation:    "create",
		RBACUserName: "user-AKIA" + "IOSFODNN7EXAMPLE",
	})
	if !ok {
		t.Fatal("expected finding for consumers create")
	}
	if strings.Contains(f2.Title, "AKIA"+"IOSFODNN7EXAMPLE") {
		t.Errorf("Title leaked AWS key: %q", f2.Title)
	}
}

func TestRequestEdgeAndObservationBranchesP32(t *testing.T) {
	s := New()
	ts := p32FloatPtr(1760000000)

	cases := []struct {
		name   string
		rec    record
		wantOK bool
	}{
		{
			name:   "unknown stream",
			rec:    record{RequestID: "r1"},
			wantOK: false,
		},
		{
			name:   "request missing timestamp",
			rec:    record{Method: "GET", Path: "/services", ClientIP: "10.0.0.1"},
			wantOK: false,
		},
		{
			name:   "request missing origin",
			rec:    record{Method: "GET", Path: "/services", RequestTimestamp: ts},
			wantOK: false,
		},
		{
			name:   "request valid with rbac user",
			rec:    record{Method: "patch", Path: "/services/s1", RequestTimestamp: ts, RBACUser: "ops-admin"},
			wantOK: true,
		},
	}
	for _, tc := range cases {
		obs, ok := s.observation(tc.rec)
		if ok != tc.wantOK {
			t.Errorf("%s: ok = %v, want %v (obs=%+v)", tc.name, ok, tc.wantOK, obs)
		}
		if tc.wantOK {
			edge, isEdge := obs.(model.EdgeObservation)
			if !isEdge {
				t.Fatalf("%s: expected EdgeObservation, got %T", tc.name, obs)
			}
			if edge.ToolRef != "PATCH" || edge.Mode != model.ModeReadWrite || edge.OriginRef != "ops-admin" {
				t.Errorf("%s: unexpected edge %+v", tc.name, edge)
			}
		}
	}
}

func TestListFilesReadRecordsAndGatherErrorsP32(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir.jsonl"), 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}
	reqLine := `{"request_timestamp":1760000000,"method":"GET","path":"/routes","rbac_user_id":"u-1"}` + "\n"
	objLine := `{"dao_name":"routes","entity_key":"r-1","operation":"delete","rbac_user_id":"u-1"}` + "\n"
	for name, body := range map[string]string{
		"02.log":   objLine,
		"01.jsonl": reqLine,
		"skip.txt": "ignored",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	s := New()
	s.now = func() time.Time { return time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles: %v", err)
	}
	if len(files) != 2 || filepath.Base(files[0]) != "01.jsonl" || filepath.Base(files[1]) != "02.log" {
		t.Fatalf("listFiles = %v, want [01.jsonl, 02.log]", files)
	}

	sink := &p32Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.all) != 2 {
		t.Fatalf("got %d observations, want 2", len(sink.all))
	}
	if _, ok := sink.all[0].(model.EdgeObservation); !ok {
		t.Errorf("first observation = %T, want EdgeObservation (sorted file order)", sink.all[0])
	}
	if _, ok := sink.all[1].(model.FindingReport); !ok {
		t.Errorf("second observation = %T, want FindingReport", sink.all[1])
	}

	wantErr := errors.New("sink boom")
	if err := s.Gather(context.Background(), &p32Sink{errAt: 1, err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink error = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &p32Sink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}

	if _, err := readRecords(filepath.Join(dir, "nope.jsonl")); err == nil {
		t.Fatal("readRecords on missing file should error")
	}
	s.path = filepath.Join(dir, "missing")
	if err := s.Gather(context.Background(), &p32Sink{}); err == nil {
		t.Fatal("Gather on missing path should error")
	}
}
