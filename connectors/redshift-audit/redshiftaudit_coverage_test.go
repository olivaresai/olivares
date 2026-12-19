// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package redshiftaudit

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

type covSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *covSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestCoverageClose(t *testing.T) {
	if err := New().Close(context.Background()); err != nil {
		t.Fatalf("Close returned unexpected error: %v", err)
	}
}

func TestCoverageOpenValidationAndOptions(t *testing.T) {
	ctx := context.Background()
	if err := New().Open(ctx, sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("Open with whitespace-only path should fail")
	}

	s := New()
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		"path":            " /tmp/redshift.log ",
		"follow":          "true",
		"shared_accounts": "bi_pool",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/redshift.log" || !s.follow {
		t.Errorf("got path=%q follow=%v, want /tmp/redshift.log true", s.path, s.follow)
	}
	if got := s.shared.ConfidenceFor("bi_pool"); got != model.ConfidenceApproximate {
		t.Errorf("shared confidence = %q, want approximate", got)
	}
}

func TestCoverageBuildEdgeRejectionsAndSuccess(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "unused",
		"shared_accounts": "bi_pool",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	edge, ok := s.buildEdge(activityRecord{
		timestamp: "2026-06-03T12:23:45+02:00",
		db:        "analytics",
		user:      "bi_pool",
		verb:      "copy",
	})
	if !ok {
		t.Fatal("buildEdge returned ok=false for valid record")
	}
	wantTS := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	if edge.OriginRef != "bi_pool" || edge.ResourceKind != resourceKind ||
		edge.ResourceRef != "analytics" || edge.Mode != model.ModeWrite ||
		edge.ToolRef != "COPY" || edge.Source != SignalRedshiftAudit ||
		edge.Confidence != model.ConfidenceApproximate || !edge.ObservedAt.Equal(wantTS) {
		t.Errorf("unexpected edge: %+v", edge)
	}

	noVerbEdge, ok := s.buildEdge(activityRecord{
		timestamp: "2026-06-03T10:23:45Z",
		db:        "analytics",
		user:      "analyst",
		verb:      "",
	})
	if !ok || noVerbEdge.Mode != model.ModeUnknown || noVerbEdge.ToolRef != "" {
		t.Errorf("buildEdge(empty verb) = (%+v, %v), want ModeUnknown and empty ToolRef", noVerbEdge, ok)
	}

	rejections := []struct {
		name string
		rec  activityRecord
	}{
		{"missing user", activityRecord{timestamp: "2026-06-03T10:23:45Z", db: "d", verb: "SELECT"}},
		{"missing db", activityRecord{timestamp: "2026-06-03T10:23:45Z", user: "u", verb: "SELECT"}},
		{"bad timestamp", activityRecord{timestamp: "invalid", db: "d", user: "u", verb: "SELECT"}},
	}
	for _, tc := range rejections {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := s.buildEdge(tc.rec); ok {
				t.Errorf("buildEdge(%s) = ok=true, want false", tc.name)
			}
		})
	}
}

func TestCoverageParseLineAndFirstWordEdgeCases(t *testing.T) {
	if _, ok := parseLine("2026-06-03T10:23:45Z ] db=d user=u ["); ok {
		t.Error("reversed brackets should fail parseLine")
	}
	if _, ok := parseLine("'[ db=d user=u ]' LOG: SELECT 1"); ok {
		t.Error("empty timestamp before '[' should fail parseLine")
	}

	// Without leading quote, with non-kv tokens inside brackets, and without LOG: marker.
	rec, ok := parseLine("2026-06-03T10:23:45Z [ stray db=prod flag user=alice ]")
	if !ok {
		t.Fatal("parseLine(no quote, no LOG marker) returned ok=false")
	}
	if rec.timestamp != "2026-06-03T10:23:45Z" || rec.db != "prod" || rec.user != "alice" || rec.verb != "" {
		t.Errorf("unexpected parsed record: %+v", rec)
	}

	wordCases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"  commit  ", "COMMIT"},
		{"select(1)", "SELECT"},
		{"begin;select 1", "BEGIN"},
		{"insert\tinto t", "INSERT"},
		{"update\nt set a=1", "UPDATE"},
		{"delete\rfrom t", "DELETE"},
	}
	for _, tc := range wordCases {
		if got := firstWord(tc.in); got != tc.want {
			t.Errorf("firstWord(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCoverageGatherEdgeCases(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "redshift.log")
	content := "   continuation line without brackets\n" +
		"'2026-06-03T10:00:00Z UTC [ db=dev ]' LOG: SELECT 1\n" +
		"'2026-06-03T10:01:00Z UTC [ db=dev user=alice pid=1 ]' LOG: UNLOAD ('select 1') TO 's3://b/k'\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": p}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &covSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 1 || sink.edges[0].ResourceRef != "dev" || sink.edges[0].ToolRef != "UNLOAD" || sink.edges[0].Mode != model.ModeRead {
		t.Fatalf("unexpected edges: %+v", sink.edges)
	}

	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), &covSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}

	sMissing := New()
	if err := sMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path": filepath.Join(dir, "missing.log"),
	}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := sMissing.Gather(context.Background(), &covSink{}); err == nil {
		t.Error("Gather on missing file should return error")
	}
}
