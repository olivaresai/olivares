// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package bigqueryaudit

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

func TestCoverageOpenWhitespaceAndOptions(t *testing.T) {
	ctx := context.Background()
	if err := New().Open(ctx, sdk.Config{Settings: map[string]string{"path": "   \t  "}}); err == nil {
		t.Fatal("Open with whitespace-only path should fail")
	}

	s := New()
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		"path":            "  /tmp/bq.ndjson  ",
		"follow":          "true",
		"shared_accounts": "pool@acme.iam.gserviceaccount.com",
	}}); err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	if s.path != "/tmp/bq.ndjson" {
		t.Errorf("path = %q, want /tmp/bq.ndjson", s.path)
	}
	if !s.follow {
		t.Error("follow = false, want true")
	}
	if got := s.shared.ConfidenceFor("pool@acme.iam.gserviceaccount.com"); got != model.ConfidenceApproximate {
		t.Errorf("shared confidence = %q, want approximate", got)
	}
}

func TestCoverageEntryFromJSON(t *testing.T) {
	valid := []byte(`{"timestamp":"2026-06-03T10:00:00Z","protoPayload":{"methodName":"m","resourceName":"projects/p/datasets/d/tables/t","authenticationInfo":{"principalEmail":"u@e"},"metadata":{"tableDataRead":{}}}}`)
	e, ok := entryFromJSON(valid)
	if !ok {
		t.Fatal("entryFromJSON returned ok=false for valid JSON")
	}
	if e.Timestamp != "2026-06-03T10:00:00Z" || e.ProtoPayload.MethodName != "m" || e.ProtoPayload.Metadata.TableDataRead == nil {
		t.Errorf("unexpected parsed entry: %+v", e)
	}
	if _, ok := entryFromJSON([]byte(`{broken`)); ok {
		t.Error("entryFromJSON should reject malformed JSON")
	}
	if _, ok := entryFromJSON(nil); ok {
		t.Error("entryFromJSON should reject empty input")
	}
}

func TestCoverageBuildEdgeRejectionsAndSuccess(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "unused",
		"shared_accounts": "shared@acme.iam.gserviceaccount.com",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	base := logEntry{
		Timestamp: "2026-06-03T12:23:45+02:00",
		ProtoPayload: protoPayload{
			AuthenticationInfo: authenticationInfo{PrincipalEmail: "  shared@acme.iam.gserviceaccount.com  "},
			MethodName:         "google.cloud.bigquery.v2.JobService.InsertJob",
			ResourceName:       "projects/acme/datasets/sales/tables/orders",
			Metadata:           bqAuditMetadata{TableDataRead: &tableDataEvent{}},
		},
	}

	edge, ok := s.buildEdge(base)
	if !ok {
		t.Fatal("buildEdge returned ok=false for valid entry")
	}
	wantTS := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	if edge.OriginRef != "shared@acme.iam.gserviceaccount.com" ||
		edge.ResourceKind != "bigquery.table" ||
		edge.ResourceRef != "acme.sales.orders" ||
		edge.Mode != model.ModeRead ||
		edge.Source != SignalBigQueryAudit ||
		edge.Confidence != model.ConfidenceApproximate ||
		edge.ToolRef != base.ProtoPayload.MethodName ||
		!edge.ObservedAt.Equal(wantTS) {
		t.Errorf("unexpected edge: %+v", edge)
	}

	rejections := []struct {
		name  string
		entry logEntry
	}{
		{
			name: "no table data event",
			entry: func() logEntry {
				e := base
				e.ProtoPayload.Metadata = bqAuditMetadata{}
				return e
			}(),
		},
		{
			name: "invalid timestamp",
			entry: func() logEntry {
				e := base
				e.Timestamp = "not-a-timestamp"
				return e
			}(),
		},
		{
			name: "non-table resource",
			entry: func() logEntry {
				e := base
				e.ProtoPayload.ResourceName = "projects/acme/datasets/sales"
				return e
			}(),
		},
		{
			name: "whitespace principal",
			entry: func() logEntry {
				e := base
				e.ProtoPayload.AuthenticationInfo.PrincipalEmail = "   "
				return e
			}(),
		},
	}
	for _, tc := range rejections {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := s.buildEdge(tc.entry); ok {
				t.Errorf("buildEdge(%s) = ok=true, want false", tc.name)
			}
		})
	}
}

func TestCoverageHelpersEdgeCases(t *testing.T) {
	// When both read and change markers are present, classifyMode picks read first.
	mode, ok := classifyMode(bqAuditMetadata{
		TableDataRead:   &tableDataEvent{},
		TableDataChange: &tableDataEvent{},
	})
	if !ok || mode != model.ModeRead {
		t.Errorf("classifyMode(both) = (%q, %v), want (%q, true)", mode, ok, model.ModeRead)
	}

	refCases := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{"trimmed", "  projects/p/datasets/d/tables/t  ", "p.d.t", true},
		{"empty project", "projects//datasets/d/tables/t", "", false},
		{"empty dataset", "projects/p/datasets//tables/t", "", false},
		{"wrong prefix", "orgs/p/datasets/d/tables/t", "", false},
		{"wrong middle", "projects/p/schemas/d/tables/t", "", false},
		{"extra segment", "projects/p/datasets/d/tables/t/extra", "", false},
	}
	for _, tc := range refCases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := resourceRefFromName(tc.in)
			if ok != tc.ok || got != tc.want {
				t.Errorf("resourceRefFromName(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
			}
		})
	}

	ts, ok := parseTime("  2026-06-03T12:23:45+02:00  ")
	if !ok || ts.Location() != time.UTC || ts.Hour() != 10 {
		t.Errorf("parseTime(offset) = (%v, %v), want 10:23:45 UTC", ts, ok)
	}
}

func TestCoverageGatherEdgeCases(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "mixed.ndjson")
	content := "{malformed json\n" +
		`{"timestamp":"2026-06-03T10:00:00Z","protoPayload":{"authenticationInfo":{"principalEmail":"a@b"},"resourceName":"projects/p/datasets/d","metadata":{"tableDataRead":{}}}}` + "\n" +
		`{"timestamp":"2026-06-03T10:01:00Z","protoPayload":{"authenticationInfo":{"principalEmail":"a@b"},"methodName":"m","resourceName":"projects/p/datasets/d/tables/t","metadata":{"tableDataChange":{}}}}` + "\n"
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
	if len(sink.edges) != 1 || sink.edges[0].ResourceRef != "p.d.t" || sink.edges[0].Mode != model.ModeWrite {
		t.Fatalf("unexpected edges: %+v", sink.edges)
	}

	wantErr := errors.New("sink boom")
	if err := s.Gather(context.Background(), &covSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}

	sMissing := New()
	if err := sMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path": filepath.Join(dir, "does-not-exist.ndjson"),
	}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := sMissing.Gather(context.Background(), &covSink{}); err == nil {
		t.Error("Gather on missing file should return error")
	}
}
