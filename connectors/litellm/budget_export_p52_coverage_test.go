// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package litellm

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestLookupBudgetAndBudgetObservationsP52(t *testing.T) {
	s := &Source{
		declaredBudgets: map[string]float64{
			"eng-team": 250.0,
			"alice":    100.0,
		},
	}
	if v, ok := s.lookupBudget("", " ENG-TEAM ", "alice"); !ok || v != 250.0 {
		t.Fatalf("lookupBudget(ENG-TEAM) = (%v, %v), want (250, true)", v, ok)
	}
	if _, ok := s.lookupBudget("unknown", "other"); ok {
		t.Fatalf("lookupBudget(unknown) = true, want false")
	}

	at := time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC)

	// Nil maxBudget with a declared budget emits both no-budget (Medium) and drift (High).
	obs := s.budgetObservations("key", "k1", "k1", nil, at, "alice")
	if len(obs) != 2 {
		t.Fatalf("nil maxBudget + declared len = %d, want 2", len(obs))
	}
	f0, ok0 := obs[0].(model.FindingReport)
	f1, ok1 := obs[1].(model.FindingReport)
	if !ok0 || !ok1 || f0.Severity != model.SeverityMedium || f1.Severity != model.SeverityHigh {
		t.Fatalf("unexpected findings: %+v, %+v", obs[0], obs[1])
	}

	// Within budgetEpsilon produces zero findings.
	within := 100.002
	if got := s.budgetObservations("key", "k1", "k1", &within, at, "alice"); len(got) != 0 {
		t.Fatalf("within epsilon findings len = %d, want 0", len(got))
	}

	// Exceeding budgetEpsilon produces a single High drift finding.
	drifted := 125.0
	got := s.budgetObservations("team", "eng-team", "eng-team", &drifted, at)
	if len(got) != 1 {
		t.Fatalf("drifted findings len = %d, want 1", len(got))
	}
	fd, ok := got[0].(model.FindingReport)
	if !ok || fd.Severity != model.SeverityHigh || fd.SubjectRef != "drift/team/eng-team" {
		t.Fatalf("unexpected drift finding: %+v", got[0])
	}
}

func TestReadExportFileAndDirP52(t *testing.T) {
	missing := &Source{path: filepath.Join(t.TempDir(), "does-not-exist.json")}
	if exp := missing.readExport(); len(exp.Keys) != 0 || len(exp.Teams) != 0 || len(exp.Users) != 0 {
		t.Fatalf("missing readExport = %+v, want empty", exp)
	}

	dir := t.TempDir()
	singleFile := filepath.Join(dir, "single.json")
	if err := os.WriteFile(singleFile, []byte(`{"keys":[{"key_alias":"k1"}],"teams":[{"team_id":"t1"}],"users":[{"user_id":"u1"}]}`), 0o600); err != nil {
		t.Fatalf("write single.json: %v", err)
	}
	sFile := &Source{path: singleFile}
	expFile := sFile.readExport()
	if len(expFile.Keys) != 1 || len(expFile.Teams) != 1 || len(expFile.Users) != 1 {
		t.Fatalf("single file export = %+v, want 1/1/1", expFile)
	}

	// Directory mode merges .json and .jsonl and ignores non-export files and subdirs.
	if err := os.WriteFile(filepath.Join(dir, "extra.jsonl"), []byte("{\"key_alias\":\"k2\"}\n"), 0o600); err != nil {
		t.Fatalf("write extra.jsonl: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte(`{"key_alias":"ignored"}`), 0o600); err != nil {
		t.Fatalf("write notes.txt: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir.json"), 0o700); err != nil {
		t.Fatalf("mkdir subdir.json: %v", err)
	}

	sDir := &Source{path: dir}
	expDir := sDir.readExport()
	if len(expDir.Keys) != 2 || len(expDir.Teams) != 1 || len(expDir.Users) != 1 {
		t.Fatalf("dir export = keys:%d teams:%d users:%d, want 2/1/1", len(expDir.Keys), len(expDir.Teams), len(expDir.Users))
	}
}

func TestSortingAndStringHelpersP52(t *testing.T) {
	if got := firstNonEmpty("", "  ", "picked", "later"); got != "picked" {
		t.Fatalf("firstNonEmpty = %q, want picked", got)
	}
	if got := firstNonEmpty("", "\t"); got != "" {
		t.Fatalf("firstNonEmpty(blank) = %q, want empty", got)
	}
	if got := quote("alpha"); got != `"alpha"` {
		t.Fatalf("quote = %q, want \"alpha\"", got)
	}

	inKeys := []litellmKey{{KeyAlias: "z-key"}, {KeyAlias: "a-key"}, {}}
	outKeys := sortedKeysByID(inKeys)
	if inKeys[0].KeyAlias != "z-key" {
		t.Fatalf("sortedKeysByID mutated input slice")
	}
	if keyID(outKeys[0]) != "(anon)" || outKeys[1].KeyAlias != "a-key" || outKeys[2].KeyAlias != "z-key" {
		t.Fatalf("unexpected sortedKeysByID order: %+v", outKeys)
	}

	inTeams := []litellmTeam{{TeamID: "t-zeta"}, {TeamAlias: "alpha", TeamID: "t-9"}, {TeamID: "beta"}}
	outTeams := sortedTeams(inTeams)
	if firstNonEmpty(outTeams[0].TeamAlias, outTeams[0].TeamID) != "alpha" || outTeams[1].TeamID != "beta" || outTeams[2].TeamID != "t-zeta" {
		t.Fatalf("unexpected sortedTeams order: %+v", outTeams)
	}

	inUsers := []litellmUser{{UserID: "u-charlie"}, {UserID: "u-alice"}, {UserID: "u-bob"}}
	outUsers := sortedUsers(inUsers)
	if outUsers[0].UserID != "u-alice" || outUsers[1].UserID != "u-bob" || outUsers[2].UserID != "u-charlie" {
		t.Fatalf("unexpected sortedUsers order: %+v", outUsers)
	}
}
