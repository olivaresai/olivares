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

type p64FailSink struct {
	err error
}

func (s p64FailSink) Emit(_ context.Context, _ model.Observation) error { return s.err }

func TestParseToolSetAndVertexEnginesP64(t *testing.T) {
	if got := parseToolSet(" ,  , "); got != nil {
		t.Fatalf("parseToolSet(blank) = %v, want nil", got)
	}
	tools := parseToolSet(" Google_Search , calc , google_search ")
	wantTools := map[string]struct{}{"google_search": {}, "calc": {}}
	if !reflect.DeepEqual(tools, wantTools) {
		t.Fatalf("parseToolSet = %v, want %v", tools, wantTools)
	}

	if got := parseVertexEngines(" , badentry , =val , key= "); got != nil {
		t.Fatalf("parseVertexEngines(invalid) = %v, want nil", got)
	}
	engines := parseVertexEngines(" app-a = projects/p/locations/us/reasoningEngines/1 , malformed , app-b=re-2 ")
	wantEngines := map[string]string{
		"app-a": "projects/p/locations/us/reasoningEngines/1",
		"app-b": "re-2",
	}
	if !reflect.DeepEqual(engines, wantEngines) {
		t.Fatalf("parseVertexEngines = %v, want %v", engines, wantEngines)
	}
}

func TestParseSessionsShapesP64(t *testing.T) {
	arr := parseSessions([]byte("  \n\t [{\"id\":\"s1\",\"app_name\":\"a1\"},{\"id\":\"s2\",\"app_name\":\"a2\"}]"))
	if len(arr) != 2 || arr[0].AppName != "a1" || arr[1].AppName != "a2" {
		t.Fatalf("parseSessions array = %+v", arr)
	}
	if badArr := parseSessions([]byte("[{bad")); badArr != nil {
		t.Fatalf("malformed array = %+v, want nil", badArr)
	}
	if emptyObj := parseSessions([]byte("{}")); emptyObj != nil {
		t.Fatalf("empty object = %+v, want nil", emptyObj)
	}
	eventsOnly := parseSessions([]byte(`{"events":[{"id":"e1","author":"bot"}]}`))
	if len(eventsOnly) != 1 || len(eventsOnly[0].Events) != 1 {
		t.Fatalf("events-only session = %+v", eventsOnly)
	}
}

func TestAddSetCappedAndAddCountCappedP64(t *testing.T) {
	set := map[string]struct{}{}
	if !addSetCapped(set, "a", 2) || !addSetCapped(set, "b", 2) {
		t.Fatal("adding within limit must succeed")
	}
	if !addSetCapped(set, "a", 2) {
		t.Fatal("re-adding existing key at limit must succeed")
	}
	if addSetCapped(set, "c", 2) {
		t.Fatal("adding new key past limit must return false")
	}

	counts := map[string]int{}
	if !addCountCapped(counts, "t1", 1) {
		t.Fatal("first count key must succeed")
	}
	if !addCountCapped(counts, "t1", 1) || counts["t1"] != 2 {
		t.Fatalf("existing count key at limit must increment, got %d", counts["t1"])
	}
	if addCountCapped(counts, "t2", 1) {
		t.Fatal("new count key past limit must return false")
	}
}

func TestAggregateEmptyAppNameAndReadCappedP64(t *testing.T) {
	sessions := []adkSession{
		{
			ID:      "s1",
			AppName: "   ",
			UserID:  "u1",
			Events: []adkEvent{
				{
					Author: "agent-1",
					Content: &adkContent{
						Parts: []adkPart{
							{FunctionCall: &adkFunctionRef{Name: "Google_Search"}},
							{FunctionCall: &adkFunctionRef{Name: "Delete_All"}},
						},
					},
					Actions: &adkActions{
						StateDelta:      map[string]any{"k": "v"},
						TransferToAgent: "reviewer",
						Escalate:        true,
					},
					ErrorCode: "TIMEOUT",
				},
			},
		},
	}
	approved := parseToolSet("google_search")
	apps, truncated := aggregate(sessions, approved)
	if truncated {
		t.Fatal("unexpected apps truncation")
	}
	af, ok := apps["unknown"]
	if !ok {
		t.Fatalf("blank app_name should default to \"unknown\", got keys %v", apps)
	}
	if af.StateWrites != 1 || af.Escalations != 1 || af.Errors != 1 {
		t.Fatalf("counts = state:%d esc:%d err:%d, want 1/1/1", af.StateWrites, af.Escalations, af.Errors)
	}
	if _, ok := af.unapprovedTool["Google_Search"]; ok {
		t.Error("case-insensitive approved tool must not be flagged unapproved")
	}
	if _, ok := af.unapprovedTool["Delete_All"]; !ok {
		t.Error("unapproved tool Delete_All must be flagged")
	}

	// readCapped missing file and truncation cap.
	if _, ok := readCapped(filepath.Join(t.TempDir(), "missing.json"), 100); ok {
		t.Fatal("readCapped on missing file must return false")
	}
	p := filepath.Join(t.TempDir(), "data.json")
	if err := os.WriteFile(p, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	buf, ok := readCapped(p, 4)
	if !ok || string(buf) != "0123" {
		t.Fatalf("readCapped(4) = (%q, %v), want (\"0123\", true)", string(buf), ok)
	}
}

func TestGatherPropagatesSinkErrorAndMissingDirP64(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{
		Settings: map[string]string{"session_dir": filepath.Join(t.TempDir(), "does-not-exist")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Gather(context.Background(), &captureSink{}); err != nil {
		t.Fatalf("Gather on missing dir should return nil, got %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close = %v, want nil", err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "one.json"), []byte(`{"id":"s1","app_name":"app1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := New()
	s2.now = func() time.Time { return time.Date(2026, 7, 12, 0, 0, 0, 0, time.UTC) }
	_ = s2.Open(context.Background(), sdk.Config{Settings: map[string]string{"session_dir": dir}})
	sentinel := errors.New("emit failed")
	if err := s2.Gather(context.Background(), p64FailSink{err: sentinel}); !errors.Is(err, sentinel) {
		t.Fatalf("Gather error = %v, want sentinel", err)
	}
}
