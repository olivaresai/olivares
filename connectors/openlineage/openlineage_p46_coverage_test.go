// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openlineage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type sinkP46 struct {
	obs []model.Observation
}

func (s *sinkP46) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestIsCompleteCaseAndWhitespaceP46(t *testing.T) {
	for _, accepted := range []string{"COMPLETE", "complete", "  Complete  ", "", "   "} {
		if !isComplete(accepted) {
			t.Errorf("isComplete(%q) = false, want true", accepted)
		}
	}
	for _, rejected := range []string{"START", "RUNNING", "FAIL", "ABORT", "OTHER", "pending"} {
		if isComplete(rejected) {
			t.Errorf("isComplete(%q) = true, want false", rejected)
		}
	}
}

func TestJoinRefComponentCombinationsP46(t *testing.T) {
	cases := []struct {
		ns   string
		name string
		want string
	}{
		{"", "", ""},
		{"   ", "  ", ""},
		{"airflow", "", "airflow"},
		{"", "daily_etl", "daily_etl"},
		{"  airflow  ", "  daily_etl  ", "airflow/daily_etl"},
	}
	for _, tc := range cases {
		if got := joinRef(tc.ns, tc.name); got != tc.want {
			t.Errorf("joinRef(%q, %q) = %q, want %q", tc.ns, tc.name, got, tc.want)
		}
		if got := jobRef(job{Namespace: tc.ns, Name: tc.name}); got != tc.want {
			t.Errorf("jobRef(%q, %q) = %q, want %q", tc.ns, tc.name, got, tc.want)
		}
		if got := datasetRef(dataset{Namespace: tc.ns, Name: tc.name}); got != tc.want {
			t.Errorf("datasetRef(%q, %q) = %q, want %q", tc.ns, tc.name, got, tc.want)
		}
	}
}

func TestBuildEdgesRejectionPathsAndAttributedConfidenceP46(t *testing.T) {
	s := New()

	rejected := []struct {
		name string
		ev   runEvent
	}{
		{
			name: "FAIL eventType",
			ev:   runEvent{EventType: "FAIL", EventTime: "2026-08-12T10:00:00Z", Job: job{Name: "j"}, Inputs: []dataset{{Name: "d"}}},
		},
		{
			name: "invalid eventTime",
			ev:   runEvent{EventType: "COMPLETE", EventTime: "not-a-time", Job: job{Name: "j"}, Inputs: []dataset{{Name: "d"}}},
		},
		{
			name: "empty job",
			ev:   runEvent{EventType: "COMPLETE", EventTime: "2026-08-12T10:00:00Z", Inputs: []dataset{{Name: "d"}}},
		},
		{
			name: "no datasets",
			ev:   runEvent{EventType: "COMPLETE", EventTime: "2026-08-12T10:00:00Z", Job: job{Name: "j"}},
		},
		{
			name: "only blank datasets",
			ev:   runEvent{EventType: "COMPLETE", EventTime: "2026-08-12T10:00:00Z", Job: job{Name: "j"}, Inputs: []dataset{{Namespace: " ", Name: " "}}, Outputs: []dataset{{}}},
		},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			if edges, ok := s.buildEdges(tc.ev); ok || len(edges) != 0 {
				t.Errorf("buildEdges(%s) = (%+v, %v), want (nil, false)", tc.name, edges, ok)
			}
		})
	}

	ev := runEvent{
		EventType: "COMPLETE",
		EventTime: "2026-08-12T12:30:00+02:00",
		Job:       job{Namespace: "spark", Name: "enrich"},
		Outputs:   []dataset{{Name: "curated_table"}},
	}
	edges, ok := s.buildEdges(ev)
	if !ok || len(edges) != 1 {
		t.Fatalf("buildEdges = (%+v, %v), want 1 edge", edges, ok)
	}
	if edges[0].OriginRef != "spark/enrich" || edges[0].ResourceRef != "curated_table" ||
		edges[0].ResourceKind != resourceKind || edges[0].Mode != model.ModeWrite ||
		edges[0].Confidence != model.ConfidenceAttributed || edges[0].ToolRef != "COMPLETE" {
		t.Errorf("unexpected edge: %+v", edges[0])
	}
	wantTS := time.Date(2026, 8, 12, 10, 30, 0, 0, time.UTC)
	if !edges[0].ObservedAt.Equal(wantTS) {
		t.Errorf("ObservedAt = %v, want %v", edges[0].ObservedAt, wantTS)
	}
}

func TestParseTimeOffsetsAndGatherMissingFileP46(t *testing.T) {
	valid := []struct {
		in   string
		want time.Time
	}{
		{"2026-08-12T15:08:00.001+10:00", time.Date(2026, 8, 12, 5, 8, 0, 1000000, time.UTC)},
		{"  2026-08-12T06:00:00-04:00  ", time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)},
	}
	for _, tc := range valid {
		got, ok := parseTime(tc.in)
		if !ok || !got.Equal(tc.want) || got.Location() != time.UTC {
			t.Errorf("parseTime(%q) = (%v, %v), want %v UTC", tc.in, got, ok, tc.want)
		}
	}
	if _, ok := parseTime("2026-08-12"); ok {
		t.Error("date-only timestamp must return ok=false")
	}

	s := New()
	missing := filepath.Join(t.TempDir(), "does-not-exist.ndjson")
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   missing,
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Gather(context.Background(), &sinkP46{}); err == nil {
		t.Fatal("Gather on missing file must return error")
	}
}
