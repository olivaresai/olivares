// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package databricksuc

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
	edges     []model.EdgeObservation
	failAt    int
	callCount int
	err       error
}

func (s *covSink) Emit(_ context.Context, obs model.Observation) error {
	s.callCount++
	if s.err != nil && (s.failAt == 0 || s.callCount == s.failAt) {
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
	if err := New().Open(ctx, sdk.Config{Settings: map[string]string{"path": "  \n\t "}}); err == nil {
		t.Fatal("Open with whitespace-only path should fail")
	}

	s := New()
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		"path":            " /tmp/lineage.ndjson ",
		"follow":          "true",
		"shared_accounts": "etl-svc@acme.com",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/lineage.ndjson" {
		t.Errorf("path = %q, want /tmp/lineage.ndjson", s.path)
	}
	if !s.follow {
		t.Error("follow = false, want true")
	}
	if got := s.shared.ConfidenceFor("etl-svc@acme.com"); got != model.ConfidenceApproximate {
		t.Errorf("shared confidence = %q, want approximate", got)
	}
}

func TestCoverageEmitEdgeCases(t *testing.T) {
	ctx := context.Background()
	s := New()
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		"path":            "unused",
		"shared_accounts": "pool@acme.com",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Bad timestamp -> no emit, no error.
	sink := &covSink{}
	if err := s.emit(ctx, sink, lineageRow{
		SourceTableFullName: "c.s.t",
		CreatedBy:           "u@acme.com",
		EventTime:           "not-a-time",
	}); err != nil {
		t.Fatalf("emit(bad time) error: %v", err)
	}
	if len(sink.edges) != 0 {
		t.Errorf("emit(bad time) emitted %d edges, want 0", len(sink.edges))
	}

	// Whitespace CreatedBy -> no emit, no error.
	if err := s.emit(ctx, sink, lineageRow{
		SourceTableFullName: "c.s.t",
		CreatedBy:           "   ",
		EventTime:           "2026-06-03T10:00:00Z",
	}); err != nil {
		t.Fatalf("emit(blank creator) error: %v", err)
	}
	if len(sink.edges) != 0 {
		t.Errorf("emit(blank creator) emitted %d edges, want 0", len(sink.edges))
	}

	// Row with neither source nor target -> no emit, no error.
	if err := s.emit(ctx, sink, lineageRow{
		CreatedBy: "u@acme.com",
		EventTime: "2026-06-03T10:00:00Z",
	}); err != nil {
		t.Fatalf("emit(empty sides) error: %v", err)
	}
	if len(sink.edges) != 0 {
		t.Errorf("emit(empty sides) emitted %d edges, want 0", len(sink.edges))
	}

	// Both source and target with trimmed CreatedBy and shared account.
	bothRow := lineageRow{
		SourceTableFullName: "cat.sch.src",
		SourceColumnName:    "col_a",
		TargetTableFullName: "cat.sch.dst",
		CreatedBy:           "  pool@acme.com  ",
		EventTime:           "2026-06-03 12:00:00+02:00",
	}
	if err := s.emit(ctx, sink, bothRow); err != nil {
		t.Fatalf("emit(both) error: %v", err)
	}
	if len(sink.edges) != 2 {
		t.Fatalf("emit(both) emitted %d edges, want 2", len(sink.edges))
	}
	wantTS := time.Date(2026, 6, 3, 10, 0, 0, 0, time.UTC)
	if sink.edges[0].Mode != model.ModeRead || sink.edges[0].ResourceKind != kindColumn || sink.edges[0].ResourceRef != "cat.sch.src.col_a" || sink.edges[0].Confidence != model.ConfidenceApproximate || !sink.edges[0].ObservedAt.Equal(wantTS) {
		t.Errorf("unexpected source edge: %+v", sink.edges[0])
	}
	if sink.edges[1].Mode != model.ModeWrite || sink.edges[1].ResourceKind != kindTable || sink.edges[1].ResourceRef != "cat.sch.dst" || sink.edges[1].OriginRef != "pool@acme.com" || sink.edges[1].Source != SignalDatabricksUC {
		t.Errorf("unexpected target edge: %+v", sink.edges[1])
	}

	// Sink failure on source side stops before target emit.
	errSrc := errors.New("source emit failed")
	failSrc := &covSink{failAt: 1, err: errSrc}
	if err := s.emit(ctx, failSrc, bothRow); !errors.Is(err, errSrc) {
		t.Errorf("emit(fail source) = %v, want %v", err, errSrc)
	}
	if failSrc.callCount != 1 {
		t.Errorf("emit(fail source) callCount = %d, want 1", failSrc.callCount)
	}

	// Sink failure on target side returns error after source succeeds.
	errTgt := errors.New("target emit failed")
	failTgt := &covSink{failAt: 2, err: errTgt}
	if err := s.emit(ctx, failTgt, bothRow); !errors.Is(err, errTgt) {
		t.Errorf("emit(fail target) = %v, want %v", err, errTgt)
	}
	if failTgt.callCount != 2 || len(failTgt.edges) != 1 {
		t.Errorf("emit(fail target) callCount=%d edges=%d, want 2 and 1", failTgt.callCount, len(failTgt.edges))
	}
}

func TestCoverageRefTrimmingAndParseTimeVariants(t *testing.T) {
	r := lineageRow{
		SourceTableFullName: "  c.s.src  ",
		SourceColumnName:    "   ",
		TargetTableFullName: "  c.s.tgt  ",
		TargetColumnName:    "  id  ",
	}
	if k, ref, ok := r.sourceRef(); !ok || k != kindTable || ref != "c.s.src" {
		t.Errorf("sourceRef(whitespace col) = (%q, %q, %v)", k, ref, ok)
	}
	if k, ref, ok := r.targetRef(); !ok || k != kindColumn || ref != "c.s.tgt.id" {
		t.Errorf("targetRef(trimmed col) = (%q, %q, %v)", k, ref, ok)
	}

	colOnly := lineageRow{SourceColumnName: "col_only", TargetColumnName: "col_only"}
	if _, _, ok := colOnly.sourceRef(); ok {
		t.Error("sourceRef with column but no table should return ok=false")
	}
	if _, _, ok := colOnly.targetRef(); ok {
		t.Error("targetRef with column but no table should return ok=false")
	}

	want := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	for _, in := range []string{
		"2026-06-03T10:23:45Z",
		"2026-06-03 10:23:45Z",
		"  2026-06-03 12:23:45+02:00  ",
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
	p := filepath.Join(dir, "lineage.ndjson")
	content := "{bad json\n\n" +
		`{"source_table_full_name":"c.s.a","created_by":"alice@acme.com","event_time":"2026-06-03T10:00:00Z"}` + "\n"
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
	if len(sink.edges) != 1 || sink.edges[0].ResourceRef != "c.s.a" {
		t.Fatalf("unexpected edges: %+v", sink.edges)
	}

	wantErr := errors.New("sink error")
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
