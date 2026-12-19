// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package pgaudit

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

type sinkP46 struct {
	edges []model.EdgeObservation
	err   error
}

func (s *sinkP46) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestParseAuditMessageBoundaryAndQuotingP46(t *testing.T) {
	if _, ok := parseAuditMessage("LOG: checkpoint complete"); ok {
		t.Error("non-AUDIT prefix must return ok=false")
	}
	if _, ok := parseAuditMessage("AUDIT: SESSION,1,1,READ,SELECT,TABLE"); ok {
		t.Error("fewer than 7 CSV fields must return ok=false")
	}

	msg := `AUDIT: OBJECT,2,1, WRITE , INSERT , TABLE , public.events ,"INSERT INTO public.events(a,b) VALUES ('x,y', 1)",<not logged>`
	ar, ok := parseAuditMessage(msg)
	if !ok {
		t.Fatal("expected valid quoted OBJECT audit message to parse")
	}
	if ar.auditType != "OBJECT" || ar.class != "WRITE" || ar.command != "INSERT" || ar.objType != "TABLE" || ar.objName != "public.events" {
		t.Errorf("unexpected parsed auditRecord: %+v", ar)
	}
}

func TestResourceKindForAndClassToModeNormalizationP46(t *testing.T) {
	kindCases := []struct {
		in   string
		want string
	}{
		{"", "postgres.object"},
		{"   ", "postgres.object"},
		{"TABLE", "postgres.table"},
		{" MATERIALIZED VIEW ", "postgres.materialized_view"},
		{"Foreign Table", "postgres.foreign_table"},
	}
	for _, tc := range kindCases {
		if got := resourceKindFor(tc.in); got != tc.want {
			t.Errorf("resourceKindFor(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	modeCases := []struct {
		class  string
		want   model.AccessMode
		wantOK bool
	}{
		{"read", model.ModeRead, true},
		{"write", model.ModeWrite, true},
		{"ddl", model.ModeWrite, true},
		{"function", model.ModeUnknown, true},
		{"MISC", "", false},
		{"MISC_SET", "", false},
		{"", "", false},
	}
	for _, tc := range modeCases {
		got, ok := classToMode(tc.class)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("classToMode(%q) = (%q, %v), want (%q, %v)", tc.class, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestParseTimestampLayoutsAndUnresolvedZonesP46(t *testing.T) {
	valid := []struct {
		in   string
		want time.Time
	}{
		{"2026-08-01 10:23:45.123 UTC", time.Date(2026, 8, 1, 10, 23, 45, 123000000, time.UTC)},
		{"2026-08-01 10:23:45 GMT", time.Date(2026, 8, 1, 10, 23, 45, 0, time.UTC)},
		{"2026-08-01 05:23:45.5-05", time.Date(2026, 8, 1, 10, 23, 45, 500000000, time.UTC)},
		{"  2026-08-01T10:23:45.987654321Z  ", time.Date(2026, 8, 1, 10, 23, 45, 987654321, time.UTC)},
	}
	for _, tc := range valid {
		got, ok := parseTimestamp(tc.in)
		if !ok || !got.Equal(tc.want) || got.Location() != time.UTC {
			t.Errorf("parseTimestamp(%q) = (%v, %v), want %v UTC", tc.in, got, ok, tc.want)
		}
	}

	for _, bad := range []string{
		"",
		"not-a-time",
		"2026-08-01 10:23:45 CEST",
		"2026-08-01 10:23:45.123 PST",
	} {
		if got, ok := parseTimestamp(bad); ok {
			t.Errorf("parseTimestamp(%q) = (%v, true), want ok=false", bad, got)
		}
	}
}

func TestGatherJSONBatchAndSinkErrorP46(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "pg.jsonlog")
	content := strings.Join([]string{
		"{malformed-json",
		`{"timestamp":"2026-08-01T10:00:00Z","user":"alice","dbname":"app","message":"LOG: connection received"}`,
		`{"timestamp":"2026-08-01T10:01:00Z","user":"alice","dbname":"app","application_name":"migrator","message":"AUDIT: SESSION,1,1,DDL,ALTER TABLE,TABLE,public.users,ALTER TABLE public.users ADD COLUMN x int,none"}`,
		`{"timestamp":"2026-08-01T10:02:00Z","user":"bob","dbname":"app","message":"AUDIT: SESSION,2,1,WRITE,UPDATE,MATERIALIZED VIEW,public.summary,UPDATE ...,none"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"log_path": logPath,
		"format":   "jsonlog",
		"follow":   "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &sinkP46{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 2 {
		t.Fatalf("got %d edges, want 2: %+v", len(sink.edges), sink.edges)
	}
	if sink.edges[0].OriginRef != "migrator" || sink.edges[0].Mode != model.ModeWrite || sink.edges[0].ResourceRef != "app.public.users" {
		t.Errorf("first edge = %+v", sink.edges[0])
	}
	if sink.edges[1].OriginRef != "bob" || sink.edges[1].ResourceKind != "postgres.materialized_view" || sink.edges[1].ToolRef != "UPDATE" {
		t.Errorf("second edge = %+v", sink.edges[1])
	}

	wantErr := errors.New("json sink error")
	if err := src.Gather(context.Background(), &sinkP46{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}
}
