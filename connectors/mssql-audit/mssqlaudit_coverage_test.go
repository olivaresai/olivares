// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mssqlaudit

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

func TestCoverageNewAndClose(t *testing.T) {
	s := New()
	if !s.follow {
		t.Error("New().follow = false, want true")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close returned unexpected error: %v", err)
	}
}

func TestCoverageOpenValidationAndDefaults(t *testing.T) {
	ctx := context.Background()
	if err := New().Open(ctx, sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("Open with whitespace-only path should fail")
	}

	sDefault := New()
	if err := sDefault.Open(ctx, sdk.Config{Settings: map[string]string{"path": " /tmp/mssql.ndjson "}}); err != nil {
		t.Fatalf("Open default: %v", err)
	}
	if sDefault.path != "/tmp/mssql.ndjson" || !sDefault.follow {
		t.Errorf("got path=%q follow=%v, want /tmp/mssql.ndjson true", sDefault.path, sDefault.follow)
	}

	sBatch := New()
	if err := sBatch.Open(ctx, sdk.Config{Settings: map[string]string{
		"path":            "/tmp/mssql.ndjson",
		"follow":          "false",
		"shared_accounts": "app_pool_user",
	}}); err != nil {
		t.Fatalf("Open batch: %v", err)
	}
	if sBatch.follow {
		t.Error("follow = true, want false")
	}
	if got := sBatch.shared.ConfidenceFor("app_pool_user"); got != model.ConfidenceApproximate {
		t.Errorf("shared confidence = %q, want approximate", got)
	}
}

func TestCoverageBuildEdgeRejectionsAndIdentityFallback(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "unused",
		"follow":          "false",
		"shared_accounts": "db_shared",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Fallback to DatabasePrincipalName when ServerPrincipalName is blank.
	fallbackEdge, ok := s.buildEdge(record{
		EventTime:             "2026-06-03T10:23:45",
		ActionID:              "EX",
		ServerPrincipalName:   "   ",
		DatabasePrincipalName: "  db_reader  ",
		DatabaseName:          "salesdb",
		SchemaName:            "dbo",
		ObjectName:            "sp_report",
		ClassType:             "P",
	})
	if !ok {
		t.Fatal("buildEdge(fallback) returned ok=false")
	}
	if fallbackEdge.OriginRef != "db_reader" || fallbackEdge.ResourceKind != "mssql.object" ||
		fallbackEdge.ResourceRef != "salesdb.dbo.sp_report" || fallbackEdge.Mode != model.ModeUnknown ||
		fallbackEdge.ToolRef != "EXECUTE" || fallbackEdge.Confidence != model.ConfidenceAttributed ||
		fallbackEdge.Source != SignalMSSQLAudit {
		t.Errorf("unexpected fallback edge: %+v", fallbackEdge)
	}

	// Shared match on DatabasePrincipalName drops confidence even when ServerPrincipalName is emitted.
	sharedDBEdge, ok := s.buildEdge(record{
		EventTime:             "2026-06-03T12:23:45+02:00",
		ActionID:              "UP",
		ServerPrincipalName:   "login_alice",
		DatabasePrincipalName: "db_shared",
		DatabaseName:          "salesdb",
		SchemaName:            "dbo",
		ObjectName:            "orders",
		ClassType:             "U",
	})
	if !ok {
		t.Fatal("buildEdge(shared db user) returned ok=false")
	}
	wantTS := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	if sharedDBEdge.OriginRef != "login_alice" || sharedDBEdge.Confidence != model.ConfidenceApproximate ||
		sharedDBEdge.ResourceKind != "mssql.table" || sharedDBEdge.Mode != model.ModeWrite ||
		sharedDBEdge.ToolRef != "UPDATE" || !sharedDBEdge.ObservedAt.Equal(wantTS) {
		t.Errorf("unexpected sharedDBEdge: %+v", sharedDBEdge)
	}

	rejections := []struct {
		name string
		rec  record
	}{
		{
			name: "non-dml action",
			rec:  record{EventTime: "2026-06-03T10:00:00", ActionID: "RC", ServerPrincipalName: "u", ObjectName: "t"},
		},
		{
			name: "missing object",
			rec:  record{EventTime: "2026-06-03T10:00:00", ActionID: "SL", ServerPrincipalName: "u"},
		},
		{
			name: "invalid event_time",
			rec:  record{EventTime: "bad-time", ActionID: "SL", ServerPrincipalName: "u", ObjectName: "t"},
		},
		{
			name: "no principals",
			rec:  record{EventTime: "2026-06-03T10:00:00", ActionID: "SL", ServerPrincipalName: " ", DatabasePrincipalName: "\t", ObjectName: "t"},
		},
	}
	for _, tc := range rejections {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := s.buildEdge(tc.rec); ok {
				t.Errorf("buildEdge(%s) = ok=true, want false", tc.name)
			}
		})
	}
}

func TestCoverageParseHelpersEdgeCases(t *testing.T) {
	// action_id takes precedence over action_name and trims whitespace.
	mode, tool, ok := classifyAction("  dl ", "SELECT")
	if !ok || mode != model.ModeWrite || tool != "DELETE" {
		t.Errorf("classifyAction(dl, SELECT) = (%q, %q, %v), want (write, DELETE, true)", mode, tool, ok)
	}

	if got := resourceKindFor("  u  "); got != "mssql.table" {
		t.Errorf("resourceKindFor('  u  ') = %q, want mssql.table", got)
	}

	if got := resourceRef("  ", " ", "  only_obj  "); got != "only_obj" {
		t.Errorf("resourceRef(only_obj) = %q, want only_obj", got)
	}

	want := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	for _, in := range []string{
		"2026-06-03T10:23:45",
		"2026-06-03 10:23:45",
		"  2026-06-03T12:23:45+02:00  ",
	} {
		got, ok := parseTime(in)
		if !ok || !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("parseTime(%q) = (%v, %v), want %v UTC", in, got, ok, want)
		}
	}
}

func TestCoverageGatherEdgeCases(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "mssql.ndjson")
	content := "{bad json\n" +
		`{"event_time":"2026-06-03T10:00:00","action_id":"RC","server_principal_name":"u","object_name":"t"}` + "\n" +
		`{"event_time":"2026-06-03T10:01:00","action_name":"INSERT","database_principal_name":"svc","database_name":"db","schema_name":"dbo","object_name":"items","class_type":"U"}` + "\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   p,
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &covSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 1 || sink.edges[0].ResourceRef != "db.dbo.items" || sink.edges[0].OriginRef != "svc" {
		t.Fatalf("unexpected edges: %+v", sink.edges)
	}

	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), &covSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}

	sMissing := New()
	if err := sMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   filepath.Join(dir, "missing.ndjson"),
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := sMissing.Gather(context.Background(), &covSink{}); err == nil {
		t.Error("Gather on missing file should return error")
	}
}
