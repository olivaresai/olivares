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

func TestParseLineVariantsAndMalformedP58(t *testing.T) {
	// Quoted prefix with extra bare token and trailing SQL body.
	rec, ok := parseLine(`'2026-06-03T10:23:45Z UTC [ baretok db=analytics user=bi_user pid=42 ]' LOG: select(secret_col) from private_tbl`)
	if !ok {
		t.Fatal("expected parseLine to succeed")
	}
	if rec.timestamp != "2026-06-03T10:23:45Z" || rec.db != "analytics" || rec.user != "bi_user" || rec.verb != "SELECT" {
		t.Fatalf("unexpected record: %+v", rec)
	}

	// Prefix without LOG: marker still parses with empty verb.
	rec, ok = parseLine(`2026-06-03T10:23:45Z [ db=dev user=ops ]`)
	if !ok || rec.verb != "" || rec.db != "dev" || rec.user != "ops" {
		t.Fatalf("unexpected no-LOG record: %+v (ok=%v)", rec, ok)
	}

	// Malformed lines: no brackets, inverted brackets, empty timestamp before '['.
	badLines := []string{
		"",
		"  WHERE id = 123",
		"] inverted [",
		"[ db=dev user=ops ] LOG: SELECT 1",
		"2026-06-03T10:23:45Z [ db=dev",
	}
	for _, line := range badLines {
		if _, ok := parseLine(line); ok {
			t.Errorf("parseLine(%q) unexpectedly succeeded", line)
		}
	}
}

func TestClassifyVerbAndFirstWordBoundariesP58(t *testing.T) {
	readVerbs := []string{"SELECT", "show", " Unload "}
	for _, v := range readVerbs {
		mode, got := classifyVerb(v)
		if mode != model.ModeRead || got == "" {
			t.Errorf("classifyVerb(%q) = (%q, %q), want ModeRead", v, mode, got)
		}
	}

	writeVerbs := []string{"INSERT", "UPDATE", "DELETE", "COPY", "TRUNCATE", "CREATE", "ALTER", "DROP", "GRANT", "REVOKE"}
	for _, v := range writeVerbs {
		mode, got := classifyVerb(v)
		if mode != model.ModeWrite || got != v {
			t.Errorf("classifyVerb(%q) = (%q, %q), want (ModeWrite, %q)", v, mode, got, v)
		}
	}

	if mode, got := classifyVerb("   "); mode != model.ModeUnknown || got != "" {
		t.Errorf("classifyVerb(blank) = (%q, %q), want (ModeUnknown, \"\")", mode, got)
	}
	if mode, got := classifyVerb("explain"); mode != model.ModeUnknown || got != "EXPLAIN" {
		t.Errorf("classifyVerb(explain) = (%q, %q), want (ModeUnknown, EXPLAIN)", mode, got)
	}

	fwCases := []struct {
		in   string
		want string
	}{
		{"  select\t* from t", "SELECT"},
		{"insert(a,b)", "INSERT"},
		{"commit;", "COMMIT"},
		{"vacuum\nfull", "VACUUM"},
		{"analyze", "ANALYZE"},
		{"   ", ""},
	}
	for _, tc := range fwCases {
		if got := firstWord(tc.in); got != tc.want {
			t.Errorf("firstWord(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseTimeAndBuildEdgeRejectionsP58(t *testing.T) {
	want := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	for _, in := range []string{
		"2026-06-03T10:23:45Z",
		" 2026-06-03T12:23:45+02:00 ",
		"2026-06-03T10:23:45.000000Z",
	} {
		got, ok := parseTime(in)
		if !ok || !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("parseTime(%q) = (%v, %v), want %v UTC", in, got, ok, want)
		}
	}
	if _, ok := parseTime("not-a-time"); ok {
		t.Fatal("parseTime accepted invalid timestamp")
	}

	src := New()
	src.shared = identity.ParseSharedAccounts("shared_bi")

	rejects := []activityRecord{
		{timestamp: "2026-06-03T10:23:45Z", db: "dev", user: "", verb: "SELECT"},
		{timestamp: "2026-06-03T10:23:45Z", db: "", user: "u1", verb: "SELECT"},
		{timestamp: "bad-ts", db: "dev", user: "u1", verb: "SELECT"},
	}
	for i, r := range rejects {
		if _, ok := src.buildEdge(r); ok {
			t.Errorf("reject case %d unexpectedly emitted edge", i)
		}
	}

	edge, ok := src.buildEdge(activityRecord{
		timestamp: "2026-06-03T10:23:45Z",
		db:        "warehouse",
		user:      "shared_bi",
		verb:      "",
	})
	if !ok {
		t.Fatal("expected buildEdge to emit edge with ModeUnknown for empty verb")
	}
	if edge.Mode != model.ModeUnknown || edge.Confidence != model.ConfidenceApproximate || edge.ResourceKind != resourceKind {
		t.Fatalf("unexpected edge: %+v", edge)
	}
}

func TestOpenDescriptorDefaultsAndSharedAccountsP58(t *testing.T) {
	src := New()
	if src.follow {
		t.Fatal("expected default follow=false")
	}
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("expected Open to reject blank path")
	}
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "/tmp/rs.log",
		"follow":          "true",
		"shared_accounts": "svc_a, svc_b",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !src.follow || src.shared.ConfidenceFor("svc_b") != model.ConfidenceApproximate {
		t.Fatalf("unexpected state after Open: follow=%v", src.follow)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestGatherBatchSinkErrorAndMissingFileP58(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "activity.log")
	content := "continuation line without brackets\n" +
		`'2026-06-03T10:23:45Z UTC [ db=dev pid=1 ]' LOG: SELECT 1` + "\n" +
		`'2026-06-03T10:23:46Z UTC [ db=prod user=analyst pid=2 ]' LOG: COPY raw FROM 's3://b/k'` + "\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": logPath}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p58Sink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 1 || sink.edges[0].Mode != model.ModeWrite || sink.edges[0].ToolRef != "COPY" || sink.edges[0].Source != SignalRedshiftAudit {
		t.Fatalf("unexpected gathered edges: %+v", sink.edges)
	}

	wantErr := errors.New("sink failure")
	if err := src.Gather(context.Background(), &p58Sink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "missing.log")}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := src.Gather(context.Background(), &p58Sink{}); err == nil {
		t.Fatal("expected Gather to fail on missing file")
	}
}
