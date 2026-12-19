// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openlineage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type covSink struct {
	obs []model.Observation
	err error
}

func (s *covSink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestCoverageOpenDefaultsAndClose(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("Open with whitespace path = nil, want error")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "  /tmp/events.ndjson  ",
		"follow":          "false",
		"shared_accounts": "ns/shared_job",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/events.ndjson" || s.follow {
		t.Fatalf("opened source = path:%q follow:%v", s.path, s.follow)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestCoverageParseEventAndRefs(t *testing.T) {
	if _, ok := parseEvent([]byte("not-json")); ok {
		t.Error("parseEvent accepted invalid JSON")
	}
	ev, ok := parseEvent([]byte(`{"eventType":"COMPLETE","eventTime":"2026-06-03T10:00:00Z","job":{"namespace":"airflow","name":"dag1"}}`))
	if !ok || jobRef(ev.Job) != "airflow/dag1" {
		t.Fatalf("parseEvent/jobRef = %+v ok=%v", ev, ok)
	}
	if got := datasetRef(dataset{Namespace: "s3://bucket", Name: "table"}); got != "s3://bucket/table" {
		t.Errorf("datasetRef = %q", got)
	}
	if got := datasetRef(dataset{}); got != "" {
		t.Errorf("empty datasetRef = %q, want empty", got)
	}
}

func TestCoverageBuildEdgesEmptyEventTypeAndPartialDatasets(t *testing.T) {
	s := New()
	s.shared = identity.ParseSharedAccounts("ns/shared")

	ev := runEvent{
		EventType: "", // empty eventType is treated as terminal COMPLETE
		EventTime: "2026-06-03T10:23:47Z",
		Job:       job{Namespace: "ns", Name: "shared"},
		Inputs: []dataset{
			{}, // blank dataset skipped
			{Namespace: "pg://prod", Name: "orders"},
		},
		Outputs: []dataset{
			{Namespace: "   ", Name: "   "}, // blank dataset skipped
			{Namespace: "s3://lake", Name: "curated"},
		},
	}
	edges, ok := s.buildEdges(ev)
	if !ok || len(edges) != 2 {
		t.Fatalf("buildEdges = %+v ok=%v, want 2 edges", edges, ok)
	}
	if edges[0].Mode != model.ModeRead || edges[0].ResourceRef != "pg://prod/orders" || edges[0].Confidence != model.ConfidenceApproximate {
		t.Errorf("read edge = %+v", edges[0])
	}
	if edges[1].Mode != model.ModeWrite || edges[1].ResourceRef != "s3://lake/curated" || edges[1].Source != signalSource {
		t.Errorf("write edge = %+v", edges[1])
	}
}

func TestCoverageEmitErrorPropagation(t *testing.T) {
	s := New()
	wantErr := errors.New("emit boom")
	sink := &covSink{err: wantErr}

	// Non-complete event does not call sink.
	if err := s.emit(context.Background(), sink, runEvent{EventType: "START"}); err != nil {
		t.Fatalf("emit skipped event returned %v", err)
	}

	// Complete event propagates sink error.
	ev := runEvent{
		EventType: "COMPLETE",
		EventTime: "2026-06-03T10:23:47Z",
		Job:       job{Namespace: "ns", Name: "j"},
		Inputs:    []dataset{{Namespace: "n", Name: "d"}},
	}
	if err := s.emit(context.Background(), sink, ev); !errors.Is(err, wantErr) {
		t.Fatalf("emit error = %v, want %v", err, wantErr)
	}
}

func TestCoverageGatherBatchSkipsMalformedAndNonComplete(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "run_events.ndjson")
	content := "not-json\n" +
		`{"eventType":"START","eventTime":"2026-06-03T10:00:00Z","job":{"namespace":"ns","name":"j"},"inputs":[{"namespace":"s3","name":"in"}]}` + "\n" +
		`{"eventType":"COMPLETE","eventTime":"2026-06-03T10:01:00Z","job":{"namespace":"ns","name":"j"},"inputs":[{"namespace":"s3","name":"in"}],"outputs":[{"namespace":"s3","name":"out"}]}` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   path,
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &covSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("emitted = %d observations, want 2", len(sink.obs))
	}
}
