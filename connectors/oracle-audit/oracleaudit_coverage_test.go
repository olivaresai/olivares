// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package oracleaudit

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
	if err := New().Open(ctx, sdk.Config{Settings: map[string]string{"path": "  \t "}}); err == nil {
		t.Fatal("Open with whitespace-only path should fail")
	}

	s := New()
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		"path":            " /tmp/oracle.ndjson ",
		"follow":          "true",
		"shared_accounts": "APP_POOL",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/oracle.ndjson" || !s.follow {
		t.Errorf("got path=%q follow=%v, want /tmp/oracle.ndjson true", s.path, s.follow)
	}
	if got := s.shared.ConfidenceFor("APP_POOL"); got != model.ConfidenceApproximate {
		t.Errorf("shared confidence = %q, want approximate", got)
	}
}

func TestCoverageBuildEdgeRejectionsAndFallback(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "unused",
		"shared_accounts": "APP_POOL",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Uses EventTS fallback when EventTSUTC is whitespace-only, trims user & action.
	edge, ok := s.buildEdge(row{
		DBUsername:   "  APP_POOL  ",
		ActionName:   "  ALTER VIEW  ",
		ObjectSchema: "  FIN  ",
		ObjectName:   "  LEDGER  ",
		EventTSUTC:   "   ",
		EventTS:      "2026-06-03 10:23:45",
	})
	if !ok {
		t.Fatal("buildEdge returned ok=false for valid fallback row")
	}
	wantTS := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	if edge.OriginRef != "APP_POOL" || edge.ResourceKind != resourceKind ||
		edge.ResourceRef != "FIN.LEDGER" || edge.Mode != model.ModeWrite ||
		edge.ToolRef != "ALTER VIEW" || edge.Source != SignalOracleAudit ||
		edge.Confidence != model.ConfidenceApproximate || !edge.ObservedAt.Equal(wantTS) {
		t.Errorf("unexpected edge: %+v", edge)
	}

	rejections := []struct {
		name string
		r    row
	}{
		{
			name: "missing object name",
			r:    row{DBUsername: "SCOTT", ActionName: "LOGON", EventTSUTC: "2026-06-03 10:00:00"},
		},
		{
			name: "invalid timestamp",
			r:    row{DBUsername: "SCOTT", ActionName: "SELECT", ObjectName: "EMP", EventTSUTC: "nope"},
		},
		{
			name: "whitespace user",
			r:    row{DBUsername: "   ", ActionName: "SELECT", ObjectName: "EMP", EventTSUTC: "2026-06-03 10:00:00"},
		},
	}
	for _, tc := range rejections {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := s.buildEdge(tc.r); ok {
				t.Errorf("buildEdge(%s) = ok=true, want false", tc.name)
			}
		})
	}
}

func TestCoverageFirstWordAndParseHelpers(t *testing.T) {
	if got := firstWord("SELECT"); got != "SELECT" {
		t.Errorf("firstWord(SELECT) = %q, want SELECT", got)
	}
	if got := firstWord("CREATE TABLE"); got != "CREATE" {
		t.Errorf("firstWord(CREATE TABLE) = %q, want CREATE", got)
	}
	if got := firstWord(""); got != "" {
		t.Errorf("firstWord('') = %q, want ''", got)
	}

	if got := classifyAction("  drop index  "); got != model.ModeWrite {
		t.Errorf("classifyAction('  drop index  ') = %q, want write", got)
	}
	if _, ok := (row{ObjectSchema: "S", ObjectName: "   "}).resourceRef(); ok {
		t.Error("resourceRef with whitespace-only ObjectName should return ok=false")
	}

	want := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	for _, in := range []string{
		"2026-06-03 10:23:45",
		"2026-06-03T10:23:45",
		"  2026-06-03T10:23:45Z  ",
	} {
		got, ok := parseTime(in)
		if !ok || !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("parseTime(%q) = (%v, %v), want %v UTC", in, got, ok, want)
		}
	}
	if _, ok := parseTime(""); ok {
		t.Error("parseTime(empty) should return ok=false")
	}
}

func TestCoverageGatherEdgeCases(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "oracle.ndjson")
	content := "{bad json\n" +
		`{"DBUSERNAME":"SCOTT","ACTION_NAME":"LOGON","EVENT_TIMESTAMP_UTC":"2026-06-03 10:00:00"}` + "\n" +
		`{"DBUSERNAME":"SCOTT","ACTION_NAME":"DELETE","OBJECT_SCHEMA":"HR","OBJECT_NAME":"EMP","EVENT_TIMESTAMP_UTC":"2026-06-03 10:01:00"}` + "\n"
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
	if len(sink.edges) != 1 || sink.edges[0].ResourceRef != "HR.EMP" || sink.edges[0].Mode != model.ModeWrite {
		t.Fatalf("unexpected edges: %+v", sink.edges)
	}

	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), &covSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}

	sMissing := New()
	if err := sMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path": filepath.Join(dir, "missing.ndjson"),
	}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := sMissing.Gather(context.Background(), &covSink{}); err == nil {
		t.Error("Gather on missing file should return error")
	}
}
