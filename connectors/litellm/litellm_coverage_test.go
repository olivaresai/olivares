// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package litellm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestDecodeExportFormats(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantKeys  int
		wantTeams int
		wantUsers int
	}{
		{name: "empty input", input: "   \n\t  "},
		{name: "malformed text", input: "not json at all"},
		{
			name:      "bare json array of keys with one bad element",
			input:     `[{"key_alias":"k1","user_id":"u1"},{"max_budget":"bad"},{"key_alias":"k2","team_id":"t1"}]`,
			wantKeys:  2,
			wantTeams: 0,
			wantUsers: 0,
		},
		{
			name:      "ndjson key stream ignores blank, non-object, and empty key lines",
			input:     "{\"key_alias\":\"k1\"}\n\n# comment\n{}\n{\"user_id\":\"u2\"}\n{\"max_budget\":\"nope\"}\n",
			wantKeys:  2,
			wantTeams: 0,
			wantUsers: 0,
		},
		{
			name:      "combined object tolerates bad team and user elements",
			input:     `{"teams":[{"team_id":"t1"},{"max_budget":"bad"}],"users":[{"user_id":"u1"},{"max_budget":"bad"}]}`,
			wantKeys:  0,
			wantTeams: 1,
			wantUsers: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := decodeExport([]byte(tc.input))
			if len(got.Keys) != tc.wantKeys || len(got.Teams) != tc.wantTeams || len(got.Users) != tc.wantUsers {
				t.Errorf("decodeExport() = (keys=%d, teams=%d, users=%d), want (%d, %d, %d)",
					len(got.Keys), len(got.Teams), len(got.Users), tc.wantKeys, tc.wantTeams, tc.wantUsers)
			}
		})
	}
}

func TestParseSetAndParseBudgets(t *testing.T) {
	if got := parseSet(" ,  , "); got != nil {
		t.Errorf("parseSet(empty) = %v, want nil", got)
	}
	set := parseSet(" GPT-4o , claude-sonnet-4 , ")
	if len(set) != 2 {
		t.Fatalf("parseSet len = %d, want 2", len(set))
	}
	if _, ok := set["gpt-4o"]; !ok {
		t.Error("parseSet did not lowercase gpt-4o")
	}

	if got := parseBudgets("badentry, =10, neg=-5, nan=NaN, inf=Inf"); got != nil {
		t.Errorf("parseBudgets(all invalid) = %v, want nil", got)
	}
	budgets := parseBudgets(" Alice-Key = 125.5 , team-a=0, invalid, neg=-1 ")
	if len(budgets) != 2 || budgets["alice-key"] != 125.5 || budgets["team-a"] != 0 {
		t.Fatalf("parseBudgets() = %v, want alice-key=125.5 and team-a=0", budgets)
	}
}

func TestKeyHelpersAndExportFileDetection(t *testing.T) {
	if got := keyID(litellmKey{KeyAlias: "my-alias", Token: "tok"}); got != "my-alias" {
		t.Errorf("keyID(alias) = %q, want my-alias", got)
	}
	if got := keyID(litellmKey{Token: "raw-" + "token-value"}); !strings.HasPrefix(got, "tok:") || len(got) != len("tok:")+12 {
		t.Errorf("keyID(token) = %q, want tok:<12-hex>", got)
	}
	if got := keyID(litellmKey{}); got != "(anon)" {
		t.Errorf("keyID(empty) = %q, want (anon)", got)
	}

	if got := keyOwner(litellmKey{UserID: "u1", TeamID: "t1"}); got != "u1" {
		t.Errorf("keyOwner(user+team) = %q, want u1", got)
	}
	if got := keyOwner(litellmKey{TeamID: "t1"}); got != "t1" {
		t.Errorf("keyOwner(team) = %q, want t1", got)
	}

	if got := confidenceFor("u1"); got != model.ConfidenceAttributed {
		t.Errorf("confidenceFor(non-empty) = %q, want attributed", got)
	}
	if got := confidenceFor("   "); got != model.ConfidenceApproximate {
		t.Errorf("confidenceFor(empty) = %q, want approximate", got)
	}

	fileTests := []struct {
		name string
		want bool
	}{
		{name: "export.json", want: true},
		{name: "KEYS.JSONL", want: true},
		{name: "stream.ndjson", want: true},
		{name: "notes.txt", want: false},
		{name: "config.yaml", want: false},
	}
	for _, tc := range fileTests {
		if got := isExportFile(tc.name); got != tc.want {
			t.Errorf("isExportFile(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestReadCappedAndSingleFileExport(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.jsonl")
	content := "{\"key_alias\":\"k1\",\"user_id\":\"u1\",\"max_budget\":50,\"models\":[\"all-team-models\",\"all-proxy-models\",\"gpt-4o\"]}\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// Cap truncates cleanly to limit.
	capped, ok := readCapped(p, 10)
	if !ok || len(capped) != 10 {
		t.Fatalf("readCapped(10) = (len=%d, ok=%v), want (10, true)", len(capped), ok)
	}

	// Missing file returns false.
	if _, ok := readCapped(filepath.Join(dir, "missing.json"), 1024); ok {
		t.Fatal("readCapped(missing) = true, want false")
	}

	// Single file path works in Gather, and wildcard placeholders are skipped in modelObservations.
	sink := gather(t, map[string]string{
		"path":             p,
		"approved_models":  "gpt-4o",
		"declared_budgets": "k1=50.004", // within budgetEpsilon (0.005)
	})
	for _, f := range sink.findings() {
		if f.SubjectKind == subjectModelPol || f.SubjectKind == subjectBudget {
			t.Errorf("unexpected drift/policy finding for compliant key: %+v", f)
		}
	}
}

func TestTeamsUsersAndUnsetBudgetDrift(t *testing.T) {
	at := time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return at }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"approved_models":  "gpt-4o",
		"declared_budgets": "team-alpha=100,u-bob=25",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	exp := litellmExport{
		Teams: []litellmTeam{
			{TeamID: "t-blank-ignored"},
			{TeamID: "", TeamAlias: ""},
			{TeamID: "t1", TeamAlias: "team-alpha", MaxBudget: nil, Models: []string{"o3-mini"}},
		},
		Users: []litellmUser{
			{UserID: "   "},
			{UserID: "u-bob", MaxBudget: nil, Models: nil},
		},
	}

	obs := s.observations(exp, at)
	var findings []model.FindingReport
	for _, o := range obs {
		if f, ok := o.(model.FindingReport); ok {
			findings = append(findings, f)
		}
	}

	// Unset budget with declared budget emits both no-budget (Medium) and drift (High) mentioning "unset".
	driftTeam, ok := findSubject(findings, subjectBudget, "drift/team/team-alpha")
	if !ok || driftTeam.Severity != model.SeverityHigh || !strings.Contains(driftTeam.Title, "unset") {
		t.Errorf("expected High unset budget drift for team-alpha, got %+v ok=%v", driftTeam, ok)
	}
	if _, ok := findSubject(findings, subjectModelPol, "drift/team/team-alpha/o3-mini"); !ok {
		t.Error("expected model drift finding for team-alpha/o3-mini")
	}
	if _, ok := findSubject(findings, subjectModelPol, "user/u-bob/all-models"); !ok {
		t.Error("expected all-models finding for user u-bob")
	}
	if _, ok := findSubject(findings, subjectBudget, "drift/user/u-bob"); !ok {
		t.Error("expected budget drift finding for user u-bob")
	}
}
