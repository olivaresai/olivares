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

func TestClassifyActionCaseWhitespaceAndFallbackP58(t *testing.T) {
	cases := []struct {
		name       string
		actionID   string
		actionName string
		wantMode   model.AccessMode
		wantTool   string
		wantOK     bool
	}{
		{name: "id_sl_trimmed_lower", actionID: "  sl ", wantMode: model.ModeRead, wantTool: "SELECT", wantOK: true},
		{name: "id_in", actionID: "in", wantMode: model.ModeWrite, wantTool: "INSERT", wantOK: true},
		{name: "id_up", actionID: " Up ", wantMode: model.ModeWrite, wantTool: "UPDATE", wantOK: true},
		{name: "id_dl", actionID: "DL", wantMode: model.ModeWrite, wantTool: "DELETE", wantOK: true},
		{name: "id_ex", actionID: " ex\t", wantMode: model.ModeUnknown, wantTool: "EXECUTE", wantOK: true},
		{name: "fallback_select", actionID: "", actionName: " select ", wantMode: model.ModeRead, wantTool: "SELECT", wantOK: true},
		{name: "fallback_insert", actionID: "RC", actionName: "Insert", wantMode: model.ModeWrite, wantTool: "INSERT", wantOK: true},
		{name: "fallback_update", actionID: " ", actionName: "UPDATE", wantMode: model.ModeWrite, wantTool: "UPDATE", wantOK: true},
		{name: "fallback_delete", actionID: "", actionName: "delete", wantMode: model.ModeWrite, wantTool: "DELETE", wantOK: true},
		{name: "fallback_execute", actionID: "RF", actionName: " execute ", wantMode: model.ModeUnknown, wantTool: "EXECUTE", wantOK: true},
		{name: "reject_non_dml", actionID: "RC", actionName: "RECEIVE", wantOK: false},
		{name: "reject_empty", actionID: "", actionName: "", wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mode, tool, ok := classifyAction(tc.actionID, tc.actionName)
			if ok != tc.wantOK || mode != tc.wantMode || tool != tc.wantTool {
				t.Fatalf("classifyAction(%q, %q) = (%q, %q, %v), want (%q, %q, %v)",
					tc.actionID, tc.actionName, mode, tool, ok, tc.wantMode, tc.wantTool, tc.wantOK)
			}
		})
	}
}

func TestResourceKindAndRefBoundariesP58(t *testing.T) {
	kindCases := []struct {
		in   string
		want string
	}{
		{"U", "mssql.table"},
		{" u ", "mssql.table"},
		{"V", "mssql.object"},
		{"P", "mssql.object"},
		{"FN", "mssql.object"},
		{"", "mssql.object"},
	}
	for _, tc := range kindCases {
		if got := resourceKindFor(tc.in); got != tc.want {
			t.Errorf("resourceKindFor(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	refCases := []struct {
		db, schema, obj string
		want            string
	}{
		{"sales", "dbo", "orders", "sales.dbo.orders"},
		{" sales ", " dbo ", " orders ", "sales.dbo.orders"},
		{"", "dbo", "orders", "dbo.orders"},
		{"sales", "", "orders", "sales.orders"},
		{"", "", "orders", "orders"},
		{"sales", "dbo", "   ", ""},
		{"", "", "", ""},
	}
	for _, tc := range refCases {
		if got := resourceRef(tc.db, tc.schema, tc.obj); got != tc.want {
			t.Errorf("resourceRef(%q, %q, %q) = %q, want %q", tc.db, tc.schema, tc.obj, got, tc.want)
		}
	}
}

func TestParseTimeLayoutsAndNormalizationP58(t *testing.T) {
	wantBase := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	valid := []struct {
		in   string
		want time.Time
	}{
		{"2026-06-03T10:23:45.1234567", wantBase.Add(123456700 * time.Nanosecond)},
		{" 2026-06-03T10:23:45 ", wantBase},
		{"2026-06-03 10:23:45.1234567", wantBase.Add(123456700 * time.Nanosecond)},
		{"2026-06-03 10:23:45.123", wantBase.Add(123 * time.Millisecond)},
		{"2026-06-03 10:23:45", wantBase},
		{"2026-06-03T12:23:45.5+02:00", wantBase.Add(500 * time.Millisecond)},
		{"2026-06-03T06:23:45-04:00", wantBase},
	}
	for _, tc := range valid {
		got, ok := parseTime(tc.in)
		if !ok {
			t.Fatalf("parseTime(%q) failed, want %v", tc.in, tc.want)
		}
		if !got.Equal(tc.want) || got.Location() != time.UTC {
			t.Errorf("parseTime(%q) = %v (%v), want %v (UTC)", tc.in, got, got.Location(), tc.want)
		}
	}

	for _, bad := range []string{"", "   ", "not-a-time", "2026/06/03 10:23:45"} {
		if _, ok := parseTime(bad); ok {
			t.Errorf("parseTime(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestBuildEdgeIdentityFallbackAndSharedAccountsP58(t *testing.T) {
	if _, ok := recordFromLine([]byte("{not-json")); ok {
		t.Fatal("recordFromLine accepted invalid JSON")
	}

	src := New()
	src.shared = identity.ParseSharedAccounts("pooled_db_user")

	// Fallback to DatabasePrincipalName when ServerPrincipalName is empty.
	edge, ok := src.buildEdge(record{
		EventTime:             "2026-06-03T10:23:45Z",
		ActionID:              "SL",
		ServerPrincipalName:   "   ",
		DatabasePrincipalName: "analyst_db",
		DatabaseName:          "fin",
		SchemaName:            "dbo",
		ObjectName:            "ledger",
		ClassType:             "U",
	})
	if !ok {
		t.Fatal("expected buildEdge to succeed with database principal fallback")
	}
	if edge.OriginRef != "analyst_db" || edge.Confidence != model.ConfidenceAttributed || edge.ResourceKind != "mssql.table" {
		t.Fatalf("unexpected edge: %+v", edge)
	}

	// Non-shared server principal with shared database principal still flips confidence to approximate.
	edge, ok = src.buildEdge(record{
		EventTime:             "2026-06-03T10:23:45Z",
		ActionName:            "UPDATE",
		ServerPrincipalName:   "app_login",
		DatabasePrincipalName: "pooled_db_user",
		ObjectName:            "ledger",
		ClassType:             "V",
	})
	if !ok {
		t.Fatal("expected buildEdge to succeed with shared database principal")
	}
	if edge.OriginRef != "app_login" || edge.Confidence != model.ConfidenceApproximate || edge.ResourceKind != "mssql.object" {
		t.Fatalf("unexpected shared edge: %+v", edge)
	}

	// Rejection branches: bad action, missing object, bad time, missing principal.
	rejects := []record{
		{EventTime: "2026-06-03T10:23:45Z", ActionID: "RC", ServerPrincipalName: "u", ObjectName: "t"},
		{EventTime: "2026-06-03T10:23:45Z", ActionID: "SL", ServerPrincipalName: "u", ObjectName: " "},
		{EventTime: "bad-ts", ActionID: "SL", ServerPrincipalName: "u", ObjectName: "t"},
		{EventTime: "2026-06-03T10:23:45Z", ActionID: "SL", ServerPrincipalName: " ", DatabasePrincipalName: " ", ObjectName: "t"},
	}
	for i, rec := range rejects {
		if _, ok := src.buildEdge(rec); ok {
			t.Errorf("reject case %d unexpectedly emitted an edge", i)
		}
	}
}

func TestGatherSinkErrorAndMissingFileP58(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("expected Open to reject whitespace path")
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}

	dir := t.TempDir()
	logPath := filepath.Join(dir, "audit.ndjson")
	content := "not-json\n" +
		`{"event_time":"2026-06-03T10:23:45Z","action_id":"RC","server_principal_name":"u1","object_name":"t1"}` + "\n" +
		`{"event_time":"2026-06-03T10:23:45Z","action_id":"SL","server_principal_name":"u1","database_name":"db","schema_name":"dbo","object_name":"t1","class_type":"U"}` + "\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   logPath,
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p58Sink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 1 || sink.edges[0].ResourceRef != "db.dbo.t1" {
		t.Fatalf("unexpected gathered edges: %+v", sink.edges)
	}

	wantErr := errors.New("sink failed")
	if err := src.Gather(context.Background(), &p58Sink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   filepath.Join(dir, "does-not-exist.ndjson"),
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open missing path: %v", err)
	}
	if err := src.Gather(context.Background(), &p58Sink{}); err == nil {
		t.Fatal("expected Gather to fail on missing file")
	}
}
