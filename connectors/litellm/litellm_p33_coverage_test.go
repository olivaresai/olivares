// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package litellm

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

type p33CaptureSink struct {
	obs     []model.Observation
	failAt  int
	failErr error
}

func (s *p33CaptureSink) Emit(_ context.Context, o model.Observation) error {
	if s.failErr != nil && len(s.obs) >= s.failAt {
		return s.failErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func p33FindFinding(obs []model.Observation, kind, ref string) (model.FindingReport, bool) {
	for _, o := range obs {
		if f, ok := o.(model.FindingReport); ok && f.SubjectKind == kind && f.SubjectRef == ref {
			return f, true
		}
	}
	return model.FindingReport{}, false
}

func p33FloatPtr(v float64) *float64 { return &v }

func TestDecodeExportFormatsP33(t *testing.T) {
	// Empty / whitespace / non-JSON.
	if e := decodeExport([]byte("   ")); len(e.Keys) != 0 || len(e.Teams) != 0 || len(e.Users) != 0 {
		t.Fatalf("whitespace decoded to %+v", e)
	}
	if e := decodeExport([]byte("not-json")); len(e.Keys) != 0 {
		t.Fatalf("non-json decoded to %+v", e)
	}

	// Bare array with one bad element.
	arr := `[{"key_alias":"k1","user_id":"u1"},{"key_alias":"bad","max_budget":"nope"},{"key_alias":"k2"}]`
	eArr := decodeExport([]byte(arr))
	if len(eArr.Keys) != 2 || eArr.Keys[0].KeyAlias != "k1" || eArr.Keys[1].KeyAlias != "k2" {
		t.Fatalf("array decode = %+v", eArr.Keys)
	}

	// JSON-lines stream with blank lines, comment line, empty object, and malformed line.
	jsonl := "\n  {\"key_alias\":\"jl1\",\"team_id\":\"t1\"}\n# comment\n{}\n{\"bad\":\n{\"token\":\"tok-xyz\"}\n"
	eStream := decodeExport([]byte(jsonl))
	if len(eStream.Keys) != 2 || eStream.Keys[0].KeyAlias != "jl1" || eStream.Keys[1].Token != "tok-xyz" {
		t.Fatalf("jsonl decode = %+v", eStream.Keys)
	}

	// Combined object tolerates bad team and user elements.
	combined := `{"teams":[{"team_id":"t1","team_alias":"eng"},{"team_id":"bad","max_budget":"inf"}],"users":[{"user_id":"u1"},{"user_id":"bad","max_budget":"x"}]}`
	eComb := decodeExport([]byte(combined))
	if len(eComb.Teams) != 1 || eComb.Teams[0].TeamAlias != "eng" {
		t.Fatalf("teams decode = %+v", eComb.Teams)
	}
	if len(eComb.Users) != 1 || eComb.Users[0].UserID != "u1" {
		t.Fatalf("users decode = %+v", eComb.Users)
	}
}

func TestTeamsUsersBudgetEpsilonAndWildcardModelsP33(t *testing.T) {
	exp := litellmExport{
		Keys: []litellmKey{
			{
				KeyAlias:  "within-eps",
				UserID:    "alice",
				MaxBudget: p33FloatPtr(100.002), // within budgetEpsilon of 100
				Models:    []string{"", "all-team-models", "all-proxy-models", "gpt-4o"},
			},
			{
				KeyAlias:  "unset-drift",
				TeamID:    "core",
				MaxBudget: nil,
				Models:    []string{"gpt-4o"},
			},
		},
		Teams: []litellmTeam{
			{TeamID: "", TeamAlias: ""}, // skipped
			{TeamID: "t-eng", TeamAlias: "eng", MaxBudget: p33FloatPtr(50), Models: []string{"claude-4"}},
		},
		Users: []litellmUser{
			{UserID: "   "}, // skipped
			{UserID: "bob", MaxBudget: nil, Models: []string{"gpt-4o"}},
		},
	}

	src := New()
	src.approvedModels = parseSet("gpt-4o")
	src.declaredBudgets = parseBudgets("within-eps=100, unset-drift=25, eng=75")
	obs := src.observations(exp, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))

	// within-eps should have NO budget drift and NO model drift.
	if _, ok := p33FindFinding(obs, subjectBudget, "drift/key/within-eps"); ok {
		t.Fatal("within-eps should not trigger budget drift within epsilon")
	}
	if _, ok := p33FindFinding(obs, subjectModelPol, "drift/key/within-eps/all-team-models"); ok {
		t.Fatal("all-team-models placeholder should be skipped")
	}

	// unset-drift has nil MaxBudget and declared budget 25 -> drift with "unset" in title.
	fDrift, ok := p33FindFinding(obs, subjectBudget, "drift/key/unset-drift")
	if !ok || !strings.Contains(fDrift.Title, "unset") {
		t.Fatalf("expected unset budget drift for unset-drift, got %+v ok=%v", fDrift, ok)
	}

	// Team eng has both budget drift (50 vs 75) and model drift (claude-4).
	if _, ok := p33FindFinding(obs, subjectBudget, "drift/team/eng"); !ok {
		t.Fatal("expected team budget drift for eng")
	}
	if _, ok := p33FindFinding(obs, subjectModelPol, "drift/team/eng/claude-4"); !ok {
		t.Fatal("expected team model drift for eng/claude-4")
	}

	// User bob has no budget cap.
	if _, ok := p33FindFinding(obs, subjectBudget, "user/bob/no-budget"); !ok {
		t.Fatal("expected no-budget finding for user bob")
	}
}

func TestReadExportSingleFileDirCappedAndSinkErrorP33(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonlPath := filepath.Join(dir, "keys.jsonl")
	if err := os.WriteFile(jsonlPath, []byte(`{"key_alias":"solo","user_id":"u-solo"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": jsonlPath}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src.clock().IsZero() {
		t.Fatal("default clock returned zero time")
	}

	sink := &p33CaptureSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather single file: %v", err)
	}
	if _, ok := p33FindFinding(sink.obs, subjectBudget, "key/solo/no-budget"); !ok {
		t.Fatal("expected no-budget finding for solo")
	}

	wantErr := errors.New("sink error")
	failSink := &p33CaptureSink{failAt: 0, failErr: wantErr}
	if err := src.Gather(context.Background(), failSink); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Missing path is a no-op.
	missing := New()
	_ = missing.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "absent.json")}})
	emptySink := &p33CaptureSink{}
	if err := missing.Gather(context.Background(), emptySink); err != nil {
		t.Fatalf("Gather missing: %v", err)
	}
	if len(emptySink.obs) != 0 {
		t.Fatalf("expected 0 observations for missing path, got %d", len(emptySink.obs))
	}

	// readCapped truncates and handles missing file.
	capped, ok := readCapped(jsonlPath, 12)
	if !ok || len(capped) != 12 {
		t.Fatalf("readCapped(12) = len %d ok=%v, want 12 true", len(capped), ok)
	}
	if _, ok := readCapped(filepath.Join(dir, "none"), 12); ok {
		t.Fatal("readCapped on missing file should return false")
	}
}

func TestHelpersKeyIDConfidenceAndParsersP33(t *testing.T) {
	if got := keyID(litellmKey{KeyAlias: "a", Token: "t"}); got != "a" {
		t.Fatalf("keyID alias = %q", got)
	}
	if got := keyID(litellmKey{Token: "secret-tok"}); !strings.HasPrefix(got, "tok:") {
		t.Fatalf("keyID token = %q, want tok: prefix", got)
	}
	if got := keyID(litellmKey{}); got != "(anon)" {
		t.Fatalf("keyID empty = %q, want (anon)", got)
	}

	if got := confidenceFor("alice"); got != model.ConfidenceAttributed {
		t.Fatalf("confidenceFor(alice) = %v", got)
	}
	if got := confidenceFor("   "); got != model.ConfidenceApproximate {
		t.Fatalf("confidenceFor(blank) = %v", got)
	}

	if got := parseBudgets("bad, =10, a=-5, b=NaN, c=Inf, d=abc"); got != nil {
		t.Fatalf("parseBudgets invalid = %v, want nil", got)
	}
	budgets := parseBudgets(" Alice=10.5 , team-1=0 ")
	if len(budgets) != 2 || budgets["alice"] != 10.5 || budgets["team-1"] != 0 {
		t.Fatalf("parseBudgets = %v", budgets)
	}

	if got := parseSet(" , "); got != nil {
		t.Fatalf("parseSet blank = %v, want nil", got)
	}
	for _, f := range []string{"a.json", "b.JSONL", "c.ndjson"} {
		if !isExportFile(f) {
			t.Fatalf("isExportFile(%q) = false", f)
		}
	}
	for _, f := range []string{"a.yaml", "b.txt"} {
		if isExportFile(f) {
			t.Fatalf("isExportFile(%q) = true", f)
		}
	}
}
