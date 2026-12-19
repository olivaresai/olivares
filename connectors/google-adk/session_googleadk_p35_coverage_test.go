// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package googleadk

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

type p35ADKSink struct {
	obs     []model.Observation
	emitErr error
}

func (s *p35ADKSink) Emit(_ context.Context, o model.Observation) error {
	if s.emitErr != nil {
		return s.emitErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestCappedMapsAndSortHelpersP35(t *testing.T) {
	t.Run("addSetCapped", func(t *testing.T) {
		m := map[string]struct{}{}
		if !addSetCapped(m, "a", 2) || !addSetCapped(m, "b", 2) {
			t.Fatal("expected inserts under cap to succeed")
		}
		// Existing key at cap must still succeed.
		if !addSetCapped(m, "a", 2) {
			t.Fatal("existing key at cap should return true")
		}
		// New key past cap must be rejected.
		if addSetCapped(m, "c", 2) {
			t.Fatal("new key past cap should return false")
		}
		if len(m) != 2 {
			t.Fatalf("len(m) = %d, want 2", len(m))
		}
	})

	t.Run("addCountCapped", func(t *testing.T) {
		m := map[string]int{}
		if !addCountCapped(m, "toolA", 1) {
			t.Fatal("first key should succeed")
		}
		if !addCountCapped(m, "toolA", 1) {
			t.Fatal("incrementing existing key at cap should succeed")
		}
		if addCountCapped(m, "toolB", 1) {
			t.Fatal("new key past cap should return false")
		}
		if m["toolA"] != 2 || len(m) != 1 {
			t.Fatalf("unexpected counts: %v", m)
		}
	})

	t.Run("sortedKeys and sortedCountKeys", func(t *testing.T) {
		sk := sortedKeys(map[string]struct{}{"z": {}, "a": {}, "m": {}})
		if strings.Join(sk, ",") != "a,m,z" {
			t.Fatalf("sortedKeys = %v", sk)
		}
		sck := sortedCountKeys(map[string]int{"beta": 2, "alpha": 1, "gamma": 3})
		if strings.Join(sck, ",") != "alpha,beta,gamma" {
			t.Fatalf("sortedCountKeys = %v", sck)
		}
	})
}

func TestParseConfigHelpersP35(t *testing.T) {
	t.Run("parseToolSet", func(t *testing.T) {
		if got := parseToolSet(" ,  , "); got != nil {
			t.Fatalf("expected nil for blank csv, got %v", got)
		}
		got := parseToolSet(" Search ,  Fetch_Doc,search ")
		if len(got) != 2 {
			t.Fatalf("expected 2 lowercased tools, got %v", got)
		}
		if _, ok := got["search"]; !ok {
			t.Fatalf("missing lowercased 'search': %v", got)
		}
		if _, ok := got["fetch_doc"]; !ok {
			t.Fatalf("missing lowercased 'fetch_doc': %v", got)
		}
	})

	t.Run("parseVertexEngines", func(t *testing.T) {
		if got := parseVertexEngines(" , invalid, =val, key= "); got != nil {
			t.Fatalf("expected nil for invalid pairs, got %v", got)
		}
		got := parseVertexEngines(" app1 = projects/p/locations/us/reasoningEngines/1 , bad , app2=re/2 ")
		if len(got) != 2 || got["app1"] != "projects/p/locations/us/reasoningEngines/1" || got["app2"] != "re/2" {
			t.Fatalf("unexpected vertex engines map: %v", got)
		}
	})
}

func TestParseSessionsAndReadCappedP35(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantLen int
	}{
		{name: "leading whitespace array", input: " \n\t [{\"id\":\"s1\",\"app_name\":\"a1\"},{\"id\":\"s2\",\"app_name\":\"a2\"}]", wantLen: 2},
		{name: "malformed array", input: "[{\"id\":", wantLen: 0},
		{name: "single object with events only", input: `{"events":[{"author":"bot"}]}`, wantLen: 1},
		{name: "empty object ignored", input: `{}`, wantLen: 0},
		{name: "invalid json", input: `not-json`, wantLen: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseSessions([]byte(tc.input))
			if len(got) != tc.wantLen {
				t.Fatalf("parseSessions len = %d, want %d", len(got), tc.wantLen)
			}
		})
	}

	t.Run("readCapped missing file and truncation", func(t *testing.T) {
		if _, ok := readCapped(filepath.Join(t.TempDir(), "does-not-exist.json"), 1024); ok {
			t.Fatal("expected false for missing file")
		}
		p := filepath.Join(t.TempDir(), "big.json")
		if err := os.WriteFile(p, []byte("0123456789"), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		buf, ok := readCapped(p, 4)
		if !ok || string(buf) != "0123" {
			t.Fatalf("readCapped = (%q, %v), want (\"0123\", true)", string(buf), ok)
		}
	})
}

func TestAggregateAndAppObservationsP35(t *testing.T) {
	sessions := []adkSession{
		{
			ID:      "s-1",
			AppName: "   ", // defaults to "unknown"
			UserID:  "user-1",
			Events: []adkEvent{
				{
					Author:    "planner",
					ErrorCode: "E_TIMEOUT",
					Content: &adkContent{
						Role: "model",
						Parts: []adkPart{
							{FunctionCall: &adkFunctionRef{Name: "SafeTool"}},
							{FunctionCall: &adkFunctionRef{Name: "RogueTool"}},
							{FunctionResponse: &adkFunctionRef{Name: "IgnoredResponse"}},
						},
					},
					Actions: &adkActions{
						StateDelta:      map[string]any{"step": 1},
						TransferToAgent: "reviewer",
						Escalate:        true,
					},
				},
			},
		},
	}

	apps, truncated := aggregate(sessions, parseToolSet("safetool"))
	if truncated {
		t.Fatal("did not expect apps truncation")
	}
	af := apps["unknown"]
	if af == nil {
		t.Fatalf("expected 'unknown' app key, got %v", apps)
	}
	if af.Sessions != 1 || af.Events != 1 || af.Errors != 1 || af.StateWrites != 1 || af.Escalations != 1 {
		t.Fatalf("unexpected counters: %+v", af)
	}
	if af.ToolCalls["SafeTool"] != 1 || af.ToolCalls["RogueTool"] != 1 || len(af.ToolCalls) != 2 {
		t.Fatalf("unexpected ToolCalls: %v", af.ToolCalls)
	}
	if _, ok := af.unapprovedTool["RogueTool"]; !ok || len(af.unapprovedTool) != 1 {
		t.Fatalf("unexpected unapprovedTool: %v", af.unapprovedTool)
	}
	if af.Transfers["reviewer"] != 1 {
		t.Fatalf("unexpected Transfers: %v", af.Transfers)
	}

	// Mark truncation and verify appObservations emits inventory, vertex, unapproved, errors, truncated, and edges.
	af.markTruncated("tools")
	s := New()
	s.vertexEngines = map[string]string{"unknown": "projects/p/locations/us/reasoningEngines/99"}
	at := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	obs := s.appObservations(af, at)

	var findings []model.FindingReport
	var edges []model.EdgeObservation
	for _, o := range obs {
		switch v := o.(type) {
		case model.FindingReport:
			findings = append(findings, v)
		case model.EdgeObservation:
			edges = append(edges, v)
		}
	}
	if len(findings) != 5 {
		t.Fatalf("expected 5 findings (inventory, vertex, unapproved, errors, truncated), got %d", len(findings))
	}
	if len(edges) != 3 {
		t.Fatalf("expected 3 edges (2 tools + 1 transfer), got %d", len(edges))
	}
}

func TestSourceLifecycleAndGatherEdgeCasesP35(t *testing.T) {
	t.Run("descriptor, offline gather, and close", func(t *testing.T) {
		s := New()
		d := s.Descriptor()
		if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) != 3 {
			t.Fatalf("unexpected descriptor: %+v", d)
		}
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p35ADKSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("offline Gather: %v", err)
		}
		if len(sink.obs) != 0 {
			t.Fatalf("expected 0 observations offline, got %d", len(sink.obs))
		}
		if err := s.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("directory filtering and sink error propagation", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "subdir.json"), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte(`{"id":"ignored"}`), 0o600); err != nil {
			t.Fatalf("write txt: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte(`{bad`), 0o600); err != nil {
			t.Fatalf("write bad: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "UPPER.JSON"), []byte(`{"id":"s1","app_name":"triage","user_id":"u1"}`), 0o600); err != nil {
			t.Fatalf("write upper: %v", err)
		}

		s := New()
		fixed := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)
		s.now = func() time.Time { return fixed }
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"session_dir": dir,
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}

		sink := &p35ADKSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		if len(sink.obs) != 1 {
			t.Fatalf("expected 1 inventory finding, got %d", len(sink.obs))
		}

		wantErr := errors.New("sink unavailable")
		if err := s.Gather(context.Background(), &p35ADKSink{emitErr: wantErr}); !errors.Is(err, wantErr) {
			t.Fatalf("Gather err = %v, want %v", err, wantErr)
		}
	})

	t.Run("missing session_dir returns nil without error", func(t *testing.T) {
		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"session_dir": filepath.Join(t.TempDir(), "missing"),
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := s.Gather(context.Background(), &p35ADKSink{}); err != nil {
			t.Fatalf("Gather on missing dir: %v", err)
		}
	})
}
