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

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p58Sink struct {
	edges     []model.EdgeObservation
	failAfter int
	err       error
}

func (s *p58Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil && len(s.edges) >= s.failAfter {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestSourceAndTargetRefTableColumnAndBlankP58(t *testing.T) {
	// Source ref cases.
	rTable := lineageRow{SourceTableFullName: " cat.sch.tbl ", SourceColumnName: "  "}
	if kind, ref, ok := rTable.sourceRef(); !ok || kind != kindTable || ref != "cat.sch.tbl" {
		t.Fatalf("sourceRef(table) = (%q, %q, %v)", kind, ref, ok)
	}

	rCol := lineageRow{SourceTableFullName: " cat.sch.tbl ", SourceColumnName: " email "}
	if kind, ref, ok := rCol.sourceRef(); !ok || kind != kindColumn || ref != "cat.sch.tbl.email" {
		t.Fatalf("sourceRef(col) = (%q, %q, %v)", kind, ref, ok)
	}

	rBlankTbl := lineageRow{SourceTableFullName: "   ", SourceColumnName: "email"}
	if _, _, ok := rBlankTbl.sourceRef(); ok {
		t.Fatal("sourceRef should fail when table is blank even if column is present")
	}

	// Target ref cases.
	tTable := lineageRow{TargetTableFullName: " cat.sch.out ", TargetColumnName: ""}
	if kind, ref, ok := tTable.targetRef(); !ok || kind != kindTable || ref != "cat.sch.out" {
		t.Fatalf("targetRef(table) = (%q, %q, %v)", kind, ref, ok)
	}

	tCol := lineageRow{TargetTableFullName: "cat.sch.out", TargetColumnName: " domain "}
	if kind, ref, ok := tCol.targetRef(); !ok || kind != kindColumn || ref != "cat.sch.out.domain" {
		t.Fatalf("targetRef(col) = (%q, %q, %v)", kind, ref, ok)
	}

	tBlank := lineageRow{TargetTableFullName: "", TargetColumnName: "domain"}
	if _, _, ok := tBlank.targetRef(); ok {
		t.Fatal("targetRef should fail when table is empty")
	}
}

func TestParseRowAndParseTimeAllLayoutsP58(t *testing.T) {
	if _, ok := parseRow([]byte("{malformed")); ok {
		t.Fatal("parseRow accepted malformed JSON")
	}

	row, ok := parseRow([]byte(`{"source_table_full_name":"c.s.t","created_by":"alice","event_time":"2026-06-03T10:23:45Z"}`))
	if !ok || row.SourceTableFullName != "c.s.t" || row.CreatedBy != "alice" {
		t.Fatalf("unexpected row: %+v (ok=%v)", row, ok)
	}

	wantBase := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	valid := []struct {
		in   string
		want time.Time
	}{
		{"2026-06-03T10:23:45.123456Z", wantBase.Add(123456 * time.Microsecond)},
		{"2026-06-03T12:23:45+02:00", wantBase},
		{"2026-06-03 10:23:45.500+00:00", wantBase.Add(500 * time.Millisecond)},
		{" 2026-06-03 06:23:45-04:00 ", wantBase},
	}
	for _, tc := range valid {
		got, ok := parseTime(tc.in)
		if !ok {
			t.Fatalf("parseTime(%q) failed", tc.in)
		}
		if !got.Equal(tc.want) || got.Location() != time.UTC {
			t.Errorf("parseTime(%q) = %v (%v), want %v UTC", tc.in, got, got.Location(), tc.want)
		}
	}

	for _, bad := range []string{"", "   ", "2026-06-03 10:23:45", "invalid"} {
		if _, ok := parseTime(bad); ok {
			t.Errorf("parseTime(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestEmitCombinationsAndSkipPathsP58(t *testing.T) {
	src := New()
	src.shared = identity.ParseSharedAccounts("etl-job")

	// Invalid timestamp -> 0 edges.
	sink := &p58Sink{}
	if err := src.emit(context.Background(), sink, lineageRow{
		SourceTableFullName: "c.s.src",
		CreatedBy:           "alice",
		EventTime:           "not-a-time",
	}); err != nil || len(sink.edges) != 0 {
		t.Fatalf("bad time: err=%v edges=%d", err, len(sink.edges))
	}

	// Blank CreatedBy -> 0 edges.
	if err := src.emit(context.Background(), sink, lineageRow{
		SourceTableFullName: "c.s.src",
		CreatedBy:           "   ",
		EventTime:           "2026-06-03T10:23:45Z",
	}); err != nil || len(sink.edges) != 0 {
		t.Fatalf("blank user: err=%v edges=%d", err, len(sink.edges))
	}

	// Neither source nor target -> 0 edges.
	if err := src.emit(context.Background(), sink, lineageRow{
		CreatedBy: "alice",
		EventTime: "2026-06-03T10:23:45Z",
	}); err != nil || len(sink.edges) != 0 {
		t.Fatalf("empty sides: err=%v edges=%d", err, len(sink.edges))
	}

	// Both sides with shared principal -> 2 edges (read then write), both approximate.
	if err := src.emit(context.Background(), sink, lineageRow{
		SourceTableFullName: "c.s.in",
		SourceColumnName:    "col_a",
		TargetTableFullName: "c.s.out",
		TargetColumnName:    "col_b",
		CreatedBy:           " etl-job ",
		EventTime:           "2026-06-03T10:23:45Z",
	}); err != nil {
		t.Fatalf("emit both sides: %v", err)
	}
	if len(sink.edges) != 2 {
		t.Fatalf("got %d edges, want 2", len(sink.edges))
	}
	if sink.edges[0].Mode != model.ModeRead || sink.edges[0].ResourceKind != kindColumn || sink.edges[0].ResourceRef != "c.s.in.col_a" || sink.edges[0].Confidence != model.ConfidenceApproximate {
		t.Fatalf("unexpected read edge: %+v", sink.edges[0])
	}
	if sink.edges[1].Mode != model.ModeWrite || sink.edges[1].ResourceKind != kindColumn || sink.edges[1].ResourceRef != "c.s.out.col_b" || sink.edges[1].Confidence != model.ConfidenceApproximate {
		t.Fatalf("unexpected write edge: %+v", sink.edges[1])
	}
}

func TestEmitSinkErrorOnSourceAndTargetP58(t *testing.T) {
	src := New()
	row := lineageRow{
		SourceTableFullName: "c.s.in",
		TargetTableFullName: "c.s.out",
		CreatedBy:           "alice",
		EventTime:           "2026-06-03T10:23:45Z",
	}

	errSource := errors.New("source emit failed")
	sink1 := &p58Sink{failAfter: 0, err: errSource}
	if err := src.emit(context.Background(), sink1, row); !errors.Is(err, errSource) {
		t.Fatalf("source error = %v, want %v", err, errSource)
	}
	if len(sink1.edges) != 0 {
		t.Fatalf("expected 0 edges emitted when source fails, got %d", len(sink1.edges))
	}

	errTarget := errors.New("target emit failed")
	sink2 := &p58Sink{failAfter: 1, err: errTarget}
	if err := src.emit(context.Background(), sink2, row); !errors.Is(err, errTarget) {
		t.Fatalf("target error = %v, want %v", err, errTarget)
	}
	if len(sink2.edges) != 1 || sink2.edges[0].Mode != model.ModeRead {
		t.Fatalf("expected 1 read edge before target error, got %+v", sink2.edges)
	}
}

func TestGatherBatchDescriptorOpenCloseAndMissingFileP58(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  "}}); err == nil {
		t.Fatal("expected Open to reject blank path")
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dir := t.TempDir()
	logPath := filepath.Join(dir, "lineage.ndjson")
	content := "not-json\n" +
		`{"source_table_full_name":"c.s.raw","target_table_full_name":"c.s.curated","created_by":"bob","event_time":"2026-06-03 10:23:45+00:00"}` + "\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": logPath}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p58Sink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 2 || sink.edges[0].Source != SignalDatabricksUC || sink.edges[1].Mode != model.ModeWrite {
		t.Fatalf("unexpected gathered edges: %+v", sink.edges)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "missing.ndjson")}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := src.Gather(context.Background(), &p58Sink{}); err == nil {
		t.Fatal("expected Gather to fail on missing file")
	}
}
