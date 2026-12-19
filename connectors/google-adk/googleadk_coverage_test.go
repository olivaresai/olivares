// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package googleadk

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestParseToolSetTable(t *testing.T) {
	cases := []struct {
		name string
		csv  string
		want map[string]struct{}
	}{
		{"empty", "", nil},
		{"whitespace-and-commas-only", " , , \t ", nil},
		{
			name: "normalizes-case-and-deduplicates",
			csv:  " Google_Search, SHELL_EXEC , google_search , ",
			want: map[string]struct{}{"google_search": {}, "shell_exec": {}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseToolSet(tc.csv)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("parseToolSet(%q) = %v, want %v", tc.csv, got, tc.want)
			}
		})
	}
}

func TestParseVertexEnginesTable(t *testing.T) {
	cases := []struct {
		name string
		csv  string
		want map[string]string
	}{
		{"empty", "", nil},
		{"malformed-entries-skipped", "noequals,=missingkey,missingval=,", nil},
		{
			name: "valid-pairs-trimmed",
			csv:  " app-a = projects/p/locations/us/reasoningEngines/1 , app-b=projects/p/locations/eu/reasoningEngines/2 ",
			want: map[string]string{
				"app-a": "projects/p/locations/us/reasoningEngines/1",
				"app-b": "projects/p/locations/eu/reasoningEngines/2",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseVertexEngines(tc.csv)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("parseVertexEngines(%q) = %v, want %v", tc.csv, got, tc.want)
			}
		})
	}
}

func TestParseSessionsTable(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantLen int
	}{
		{"empty-object-ignored", `{}`, 0},
		{"malformed-array", `[{"id":"1"`, 0},
		{"leading-whitespace-array", "\n\t  [{\"id\":\"s1\",\"app_name\":\"a\"},{\"id\":\"s2\",\"app_name\":\"b\"}]", 2},
		{"single-session-with-only-id", `{"id":"only-id"}`, 1},
		{"single-session-with-only-events", `{"events":[{"id":"e1"}]}`, 1},
		{"invalid-json", `not-json`, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseSessions([]byte(tc.raw))
			if len(got) != tc.wantLen {
				t.Errorf("parseSessions len = %d, want %d", len(got), tc.wantLen)
			}
		})
	}
}

func TestCappedMapHelpers(t *testing.T) {
	set := map[string]struct{}{}
	if !addSetCapped(set, "a", 2) || !addSetCapped(set, "b", 2) {
		t.Fatal("expected first two set inserts to succeed")
	}
	if !addSetCapped(set, "a", 2) {
		t.Fatal("existing key must succeed even at limit")
	}
	if addSetCapped(set, "c", 2) {
		t.Fatal("new key past limit must return false")
	}
	if got := sortedKeys(set); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("sortedKeys = %v, want [a b]", got)
	}

	counts := map[string]int{}
	if !addCountCapped(counts, "x", 1) {
		t.Fatal("expected first counter insert to succeed")
	}
	if !addCountCapped(counts, "x", 1) || counts["x"] != 2 {
		t.Fatalf("existing counter key must increment at limit, got %v", counts)
	}
	if addCountCapped(counts, "y", 1) {
		t.Fatal("new counter key past limit must return false")
	}
	if got := sortedCountKeys(counts); !reflect.DeepEqual(got, []string{"x"}) {
		t.Errorf("sortedCountKeys = %v, want [x]", got)
	}
}

func TestAggregateDefaultsAndPolicy(t *testing.T) {
	sessions := []adkSession{
		{
			ID:      "s1",
			AppName: "   ",
			UserID:  "  ",
			Events: []adkEvent{
				{
					ID:     "e1",
					Author: " ",
					Content: &adkContent{
						Parts: []adkPart{
							{FunctionCall: &adkFunctionRef{Name: "  "}},
							{FunctionCall: &adkFunctionRef{Name: "Search_Docs"}},
							{FunctionCall: &adkFunctionRef{Name: "Delete_All"}},
						},
					},
					Actions: &adkActions{
						StateDelta:      map[string]any{},
						TransferToAgent: "  ",
						Escalate:        true,
					},
				},
			},
		},
	}

	approved := parseToolSet("search_docs")
	apps, truncated := aggregate(sessions, approved)
	if truncated {
		t.Fatal("unexpected apps truncation")
	}
	af, ok := apps["unknown"]
	if !ok {
		t.Fatalf("blank app_name should aggregate under 'unknown', got %v", apps)
	}
	if af.Sessions != 1 || af.Events != 1 || af.Escalations != 1 || af.StateWrites != 0 {
		t.Errorf("unexpected counts: %+v", af)
	}
	if len(af.Agents) != 0 || len(af.Users) != 0 || len(af.Transfers) != 0 {
		t.Errorf("blank authors/users/transfers should be ignored: %+v", af)
	}
	if _, ok := af.unapprovedTool["Delete_All"]; !ok {
		t.Errorf("expected Delete_All in unapprovedTool, got %v", af.unapprovedTool)
	}
	if _, ok := af.unapprovedTool["Search_Docs"]; ok {
		t.Errorf("case-insensitive approved tool Search_Docs wrongly marked unapproved")
	}
}

type failingADKSink struct{ err error }

func (f failingADKSink) Emit(_ context.Context, _ model.Observation) error { return f.err }

func TestSourceCloseMissingDirNonJSONAndSinkError(t *testing.T) {
	s := New()
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, ok := readCapped(filepath.Join(t.TempDir(), "does-not-exist.json"), 1024); ok {
		t.Fatal("readCapped should return false for missing file")
	}

	// Nonexistent session_dir is a clean no-op.
	missingDir := filepath.Join(t.TempDir(), "missing")
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"session_dir": missingDir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &captureSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather(missing dir): %v", err)
	}
	if len(sink.obs) != 0 {
		t.Fatalf("expected 0 observations for missing dir, got %d", len(sink.obs))
	}

	// Subdirectories and non-JSON files are skipped cleanly.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignore me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "valid.JSON"), []byte(`{"id":"s1","app_name":"demo"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	s = New()
	s.now = func() time.Time { return time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"session_dir": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather(valid): %v", err)
	}
	if _, ok := findWithSubject(sink.findings(), subjectInventory, "demo"); !ok {
		t.Fatalf("expected inventory finding for demo, got %+v", sink.findings())
	}

	// Sink Emit error is propagated.
	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), failingADKSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}
}
