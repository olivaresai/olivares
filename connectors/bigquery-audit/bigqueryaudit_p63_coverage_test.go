// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package bigqueryaudit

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

type p63Sink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *p63Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestDescriptorAndLifecycleP63(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name {
		t.Fatalf("Descriptor().Name = %q, want %q", desc.Name, Name)
	}
	if desc.Type != sdk.TypeSource {
		t.Fatalf("Descriptor().Type = %q, want %q", desc.Type, sdk.TypeSource)
	}
	if desc.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor().APIVersion = %q, want %q", desc.APIVersion, sdk.APIVersion)
	}
	if len(desc.ConfigFields) != 3 {
		t.Fatalf("len(ConfigFields) = %d, want 3", len(desc.ConfigFields))
	}
	if !desc.ConfigFields[0].Required || desc.ConfigFields[0].Key != "path" {
		t.Fatalf("first ConfigField = %+v, want required key path", desc.ConfigFields[0])
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close before Open: %v", err)
	}
}

func TestOpenConfigValidationP63(t *testing.T) {
	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatal("Open without path: got nil, want error")
	}
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   \t "}}); err == nil {
		t.Fatal("Open with whitespace path: got nil, want error")
	}

	err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            " /tmp/bq-audit.ndjson ",
		"follow":          "true",
		"shared_accounts": "pool-a@example.com, pool-b@example.com",
	}})
	if err != nil {
		t.Fatalf("Open valid config: %v", err)
	}
	if src.path != "/tmp/bq-audit.ndjson" {
		t.Fatalf("trimmed path = %q, want /tmp/bq-audit.ndjson", src.path)
	}
	if !src.follow {
		t.Fatal("follow = false, want true")
	}
	if got := src.shared.ConfidenceFor("pool-a@example.com"); got != model.ConfidenceApproximate {
		t.Fatalf("ConfidenceFor(pool-a) = %q, want %q", got, model.ConfidenceApproximate)
	}
	if got := src.shared.ConfidenceFor("user@example.com"); got != model.ConfidenceAttributed {
		t.Fatalf("ConfidenceFor(user) = %q, want %q", got, model.ConfidenceAttributed)
	}
}

func TestParseHelpersAndEdgeCasesP63(t *testing.T) {
	if mode, ok := classifyMode(bqAuditMetadata{TableDataRead: &tableDataEvent{}}); !ok || mode != model.ModeRead {
		t.Fatalf("classifyMode(read) = (%q, %v), want (%q, true)", mode, ok, model.ModeRead)
	}
	if mode, ok := classifyMode(bqAuditMetadata{TableDataChange: &tableDataEvent{}}); !ok || mode != model.ModeWrite {
		t.Fatalf("classifyMode(change) = (%q, %v), want (%q, true)", mode, ok, model.ModeWrite)
	}
	if mode, ok := classifyMode(bqAuditMetadata{TableDataRead: &tableDataEvent{}, TableDataChange: &tableDataEvent{}}); !ok || mode != model.ModeRead {
		t.Fatalf("classifyMode(both) = (%q, %v), want (%q, true)", mode, ok, model.ModeRead)
	}
	if _, ok := classifyMode(bqAuditMetadata{}); ok {
		t.Fatal("classifyMode(empty) = ok, want false")
	}

	refCases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"projects/p1/datasets/d1/tables/t1", "p1.d1.t1", true},
		{"  projects/my-proj/datasets/ds_1/tables/tbl_2  ", "my-proj.ds_1.tbl_2", true},
		{"projects/p1/datasets/d1", "", false},
		{"projects//datasets/d1/tables/t1", "", false},
		{"projects/p1/datasets//tables/t1", "", false},
		{"projects/p1/datasets/d1/tables/", "", false},
		{"org/p1/datasets/d1/tables/t1", "", false},
		{"projects/p1/buckets/d1/tables/t1", "", false},
		{"projects/p1/datasets/d1/views/t1", "", false},
	}
	for _, tc := range refCases {
		got, ok := resourceRefFromName(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("resourceRefFromName(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}

	ts, ok := parseTime(" 2026-06-03T12:30:45+02:00 ")
	if !ok {
		t.Fatal("parseTime(+02:00) failed")
	}
	wantTS := time.Date(2026, 6, 3, 10, 30, 45, 0, time.UTC)
	if !ts.Equal(wantTS) || ts.Location() != time.UTC {
		t.Fatalf("parseTime(+02:00) = %v (%v), want %v UTC", ts, ts.Location(), wantTS)
	}
	if _, ok := parseTime("2026-06-03 10:30:45"); ok {
		t.Fatal("parseTime(non-RFC3339) = ok, want false")
	}

	if _, ok := entryFromJSON([]byte("{invalid")); ok {
		t.Fatal("entryFromJSON(invalid) = ok, want false")
	}
	if e, ok := entryFromJSON([]byte(`{"timestamp":"2026-06-03T00:00:00Z"}`)); !ok || e.Timestamp != "2026-06-03T00:00:00Z" {
		t.Fatalf("entryFromJSON(valid) = (%+v, %v)", e, ok)
	}
}

func TestBuildEdgeRejectionAndAttributionP63(t *testing.T) {
	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "/unused",
		"shared_accounts": "shared-etl@example.com",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	valid := logEntry{
		Timestamp: "2026-06-03T08:00:00.5Z",
		ProtoPayload: protoPayload{
			AuthenticationInfo: authenticationInfo{PrincipalEmail: "  shared-etl@example.com  "},
			MethodName:         "google.cloud.bigquery.v2.JobService.InsertJob",
			ResourceName:       "projects/acme/datasets/fin/tables/ledger",
			Metadata:           bqAuditMetadata{TableDataChange: &tableDataEvent{}},
		},
	}

	edge, ok := src.buildEdge(valid)
	if !ok {
		t.Fatal("buildEdge(valid) = false, want true")
	}
	if edge.OriginRef != "shared-etl@example.com" || edge.ResourceRef != "acme.fin.ledger" {
		t.Fatalf("unexpected edge refs: %+v", edge)
	}
	if edge.Mode != model.ModeWrite || edge.Confidence != model.ConfidenceApproximate || edge.Source != SignalBigQueryAudit {
		t.Fatalf("unexpected edge metadata: %+v", edge)
	}

	// Reject missing event arm
	noEvent := valid
	noEvent.ProtoPayload.Metadata = bqAuditMetadata{}
	if _, ok := src.buildEdge(noEvent); ok {
		t.Fatal("buildEdge(noEvent) = true, want false")
	}

	// Reject bad timestamp
	badTS := valid
	badTS.Timestamp = "not-a-timestamp"
	if _, ok := src.buildEdge(badTS); ok {
		t.Fatal("buildEdge(badTS) = true, want false")
	}

	// Reject non-table resource
	badRes := valid
	badRes.ProtoPayload.ResourceName = "projects/acme/jobs/job-1"
	if _, ok := src.buildEdge(badRes); ok {
		t.Fatal("buildEdge(badRes) = true, want false")
	}

	// Reject empty principal
	noPrincipal := valid
	noPrincipal.ProtoPayload.AuthenticationInfo.PrincipalEmail = "   "
	if _, ok := src.buildEdge(noPrincipal); ok {
		t.Fatal("buildEdge(noPrincipal) = true, want false")
	}
}

func TestGatherBatchAndSinkErrorP63(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.ndjson")
	lines := strings.Join([]string{
		"not-json-at-all",
		`{"timestamp":"2026-06-03T10:00:00Z","protoPayload":{"authenticationInfo":{"principalEmail":"alice@example.com"},"methodName":"InsertJob","resourceName":"projects/p/datasets/d/tables/t","metadata":{"tableDataRead":{}}}}`,
		`{"timestamp":"2026-06-03T10:01:00Z","protoPayload":{"authenticationInfo":{"principalEmail":"alice@example.com"},"methodName":"GetDataset","resourceName":"projects/p/datasets/d","metadata":{}}}`,
		`{"timestamp":"2026-06-03T10:02:00Z","protoPayload":{"authenticationInfo":{"principalEmail":"bob@example.com"},"methodName":"AppendRows","resourceName":"projects/p/datasets/d/tables/t2","metadata":{"tableDataChange":{}}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   path,
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p63Sink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 2 {
		t.Fatalf("len(edges) = %d, want 2", len(sink.edges))
	}
	if sink.edges[0].Mode != model.ModeRead || sink.edges[1].Mode != model.ModeWrite {
		t.Fatalf("unexpected edge modes: %+v", sink.edges)
	}

	wantErr := errors.New("sink boom")
	errSink := &p63Sink{err: wantErr}
	if err := src.Gather(context.Background(), errSink); !errors.Is(err, wantErr) {
		t.Fatalf("Gather with failing sink = %v, want %v", err, wantErr)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
