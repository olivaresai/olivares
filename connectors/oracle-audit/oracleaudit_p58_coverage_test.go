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

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p58Sink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *p58Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestClassifyActionDMLDDLAndUnknownP58(t *testing.T) {
	cases := []struct {
		action string
		want   model.AccessMode
	}{
		{"SELECT", model.ModeRead},
		{"  select ", model.ModeRead},
		{"INSERT", model.ModeWrite},
		{"UPDATE", model.ModeWrite},
		{"DELETE", model.ModeWrite},
		{"TRUNCATE TABLE", model.ModeWrite},
		{"create table", model.ModeWrite},
		{"ALTER INDEX", model.ModeWrite},
		{"DROP VIEW", model.ModeWrite},
		{"CREATE", model.ModeWrite},
		{"EXECUTE", model.ModeUnknown},
		{"LOCK", model.ModeUnknown},
		{"LOGON", model.ModeUnknown},
		{"", model.ModeUnknown},
	}
	for _, tc := range cases {
		if got := classifyAction(tc.action); got != tc.want {
			t.Errorf("classifyAction(%q) = %q, want %q", tc.action, got, tc.want)
		}
	}

	if got := firstWord("CREATE TABLE"); got != "CREATE" {
		t.Errorf("firstWord(CREATE TABLE) = %q, want CREATE", got)
	}
	if got := firstWord("ALTER"); got != "ALTER" {
		t.Errorf("firstWord(ALTER) = %q, want ALTER", got)
	}
}

func TestRowResourceRefAndEventTimestampP58(t *testing.T) {
	if _, ok := parseRow([]byte("{invalid")); ok {
		t.Fatal("parseRow accepted malformed JSON")
	}

	r, ok := parseRow([]byte(`{"dbusername":"HR_USER","action_name":"SELECT","object_schema":" HR ","object_name":" EMPLOYEES ","event_timestamp_utc":"2026-06-03T10:23:45Z","event_timestamp":"2026-06-03 08:23:45"}`))
	if !ok {
		t.Fatal("parseRow rejected lower-cased valid JSON")
	}
	if ref, ok := r.resourceRef(); !ok || ref != "HR.EMPLOYEES" {
		t.Fatalf("resourceRef = (%q, %v), want (HR.EMPLOYEES, true)", ref, ok)
	}
	if ts := r.eventTimestamp(); ts != "2026-06-03T10:23:45Z" {
		t.Fatalf("eventTimestamp = %q, want UTC column", ts)
	}

	// Name without schema.
	rNoSchema := row{ObjectSchema: "  ", ObjectName: "AUDIT_LOG", EventTSUTC: "  ", EventTS: "2026-06-03 10:23:45"}
	if ref, ok := rNoSchema.resourceRef(); !ok || ref != "AUDIT_LOG" {
		t.Fatalf("resourceRef(no schema) = (%q, %v), want (AUDIT_LOG, true)", ref, ok)
	}
	if ts := rNoSchema.eventTimestamp(); ts != "2026-06-03 10:23:45" {
		t.Fatalf("eventTimestamp fallback = %q, want EventTS", ts)
	}

	// Empty object name -> false.
	if _, ok := (row{ObjectSchema: "HR", ObjectName: "   "}).resourceRef(); ok {
		t.Fatal("resourceRef should reject empty object name")
	}
}

func TestParseTimeAllOracleLayoutsP58(t *testing.T) {
	wantBase := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	valid := []struct {
		in   string
		want time.Time
	}{
		{"2026-06-03T10:23:45.123456Z", wantBase.Add(123456 * time.Microsecond)},
		{"2026-06-03T12:23:45+02:00", wantBase},
		{"2026-06-03 10:23:45.654321", wantBase.Add(654321 * time.Microsecond)},
		{" 2026-06-03 10:23:45 ", wantBase},
		{"2026-06-03T10:23:45.500", wantBase.Add(500 * time.Millisecond)},
		{"2026-06-03T10:23:45", wantBase},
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

	for _, bad := range []string{"", "   ", "03-JUN-26 10.23.45", "invalid"} {
		if _, ok := parseTime(bad); ok {
			t.Errorf("parseTime(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestBuildEdgeRejectionsAndSharedConfidenceP58(t *testing.T) {
	src := New()
	src.shared = identity.ParseSharedAccounts("APP_POOL")

	rejects := []row{
		{DBUsername: "SCOTT", ActionName: "SELECT", ObjectName: "", EventTSUTC: "2026-06-03T10:23:45Z"},
		{DBUsername: "SCOTT", ActionName: "SELECT", ObjectName: "EMP", EventTSUTC: "bad-time"},
		{DBUsername: "   ", ActionName: "SELECT", ObjectName: "EMP", EventTSUTC: "2026-06-03T10:23:45Z"},
	}
	for i, r := range rejects {
		if _, ok := src.buildEdge(r); ok {
			t.Errorf("reject case %d unexpectedly emitted edge", i)
		}
	}

	edge, ok := src.buildEdge(row{
		DBUsername:   " APP_POOL ",
		ActionName:   " EXECUTE ",
		ObjectSchema: "FIN",
		ObjectName:   "PKG_PAYROLL",
		EventTS:      "2026-06-03 10:23:45",
	})
	if !ok {
		t.Fatal("expected buildEdge to succeed")
	}
	if edge.OriginRef != "APP_POOL" ||
		edge.Confidence != model.ConfidenceApproximate ||
		edge.Mode != model.ModeUnknown ||
		edge.ToolRef != "EXECUTE" ||
		edge.ResourceKind != resourceKind ||
		edge.ResourceRef != "FIN.PKG_PAYROLL" ||
		edge.Source != SignalOracleAudit {
		t.Fatalf("unexpected edge: %+v", edge)
	}
}

func TestGatherBatchSinkErrorAndMissingFileP58(t *testing.T) {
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
	logPath := filepath.Join(dir, "oracle.ndjson")
	content := "not-json\n" +
		`{"DBUSERNAME":"SCOTT","ACTION_NAME":"LOGON","EVENT_TIMESTAMP_UTC":"2026-06-03T10:23:45Z"}` + "\n" +
		`{"DBUSERNAME":"SCOTT","ACTION_NAME":"DROP TABLE","OBJECT_SCHEMA":"FIN","OBJECT_NAME":"TEMP_STAGE","EVENT_TIMESTAMP_UTC":"2026-06-03T10:23:46Z"}` + "\n"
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
	if len(sink.edges) != 1 || sink.edges[0].Mode != model.ModeWrite || sink.edges[0].ResourceRef != "FIN.TEMP_STAGE" {
		t.Fatalf("unexpected gathered edges: %+v", sink.edges)
	}

	wantErr := errors.New("sink error")
	if err := src.Gather(context.Background(), &p58Sink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "missing.ndjson")}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := src.Gather(context.Background(), &p58Sink{}); err == nil {
		t.Fatal("expected Gather to fail on missing file")
	}
}
