// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openclaw

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestKnownInstallKindAndCredentialHelpersP50(t *testing.T) {
	for _, k := range []string{"brew", "homebrew", "apt", "pip", "npm", "cargo", "go", "winget"} {
		if !knownInstallKind(k) {
			t.Errorf("knownInstallKind(%q) = false, want true", k)
		}
	}
	for _, k := range []string{"", "curl", "bash", "wget", "BREW"} {
		if knownInstallKind(k) {
			t.Errorf("knownInstallKind(%q) = true, want false", k)
		}
	}

	if got := credentialConfigMarker("  auth.token  "); got == "" {
		t.Fatal("credentialConfigMarker(auth.token) = empty, want marker")
	}
	if got := credentialConfigMarker("ui.theme.color"); got != "" {
		t.Fatalf("credentialConfigMarker(ui.theme.color) = %q, want empty", got)
	}

	meta := openclawSkillMeta{
		PrimaryEnv: "openai_api_key",
		EnvVars: []skillEnvVar{
			{Name: "GITHUB_TOKEN", Required: true},
			{Name: "LOG_LEVEL", Required: false},
		},
		Requires: skillRequires{
			Env: []string{"OPENAI_API_KEY", "db_secret", "HOME"},
		},
	}
	gotEnv := credentialEnvNames(meta)
	wantEnv := []string{"DB_SECRET", "GITHUB_TOKEN", "OPENAI_API_KEY"}
	if !slices.Equal(gotEnv, wantEnv) {
		t.Fatalf("credentialEnvNames = %v, want %v", gotEnv, wantEnv)
	}
}

func TestURLHostAndSeverityFloorP50(t *testing.T) {
	urlCases := []struct {
		raw  string
		want string
	}{
		{"https://API.Example.com:8443/v1/items?a=1", "api.example.com"},
		{"http://user:pass@Host.Internal/path#frag", "host.internal"},
		{"  https://plain.example  ", "plain.example"},
		{"not-a-url", ""},
		{"", ""},
	}
	for _, tc := range urlCases {
		if got := urlHost(tc.raw); got != tc.want {
			t.Errorf("urlHost(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	if got := parseSeverityLabel("CRITICAL"); got != model.SeverityCritical {
		t.Errorf("parseSeverityLabel(CRITICAL) = %q", got)
	}
	if got := parseSeverityLabel(" moderate "); got != model.SeverityMedium {
		t.Errorf("parseSeverityLabel(moderate) = %q", got)
	}
	if got := parseSeverityLabel("unknown"); got != model.SeverityInfo {
		t.Errorf("parseSeverityLabel(unknown) = %q", got)
	}

	if got := atLeastSeverity("low", model.SeverityHigh); got != model.SeverityHigh {
		t.Errorf("atLeastSeverity(low, High) = %q, want High", got)
	}
	if got := atLeastSeverity("critical", model.SeverityHigh); got != model.SeverityCritical {
		t.Errorf("atLeastSeverity(critical, High) = %q, want Critical", got)
	}
}

func TestEnumerateSkillDirsP50(t *testing.T) {
	// Case 1: source dir itself contains SKILL.md -> returns single ref for that dir.
	singleDir := filepath.Join(t.TempDir(), "my-skill")
	if err := os.MkdirAll(singleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(singleDir, "SKILL.md"), []byte("# Skill\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refs := enumerateSkillDirs(skillSource{Dir: singleDir, Names: []string{"ignored"}})
	if len(refs) != 1 || refs[0].dir != singleDir || refs[0].name != "my-skill" {
		t.Fatalf("enumerateSkillDirs(direct SKILL.md) = %+v", refs)
	}

	// Case 2: container dir without SKILL.md -> expands each named child.
	container := t.TempDir()
	refs = enumerateSkillDirs(skillSource{Dir: container, Names: []string{"alpha", "beta"}})
	if len(refs) != 2 || refs[0].name != "alpha" || refs[0].dir != filepath.Join(container, "alpha") || refs[1].name != "beta" {
		t.Fatalf("enumerateSkillDirs(container) = %+v", refs)
	}
}

func TestSkillIssueAndScoreFindingsP50(t *testing.T) {
	at := time.Date(2026, 7, 10, 9, 0, 0, 0, time.UTC)

	issue := skillIssue{
		severity:  model.SeverityHigh,
		title:     "suspicious download command",
		detailKey: "download-cmd",
		owaspASI:  []string{"ASI01"},
		owaspLLM:  []string{"LLM01:2025"},
	}
	f := skillIssueFinding("helper-skill", issue, at)
	if f.Kind != findingSkillSupplyChain || f.Severity != model.SeverityHigh || f.SubjectRef != "helper-skill" {
		t.Fatalf("unexpected skillIssueFinding: %+v", f)
	}
	if !strings.Contains(f.Title, "suspicious download command") || !f.OccurredAt.Equal(at) {
		t.Fatalf("unexpected title or timestamp: %+v", f)
	}

	// Score with 0 issues stays Info; score with >0 issues takes worst severity.
	cleanScore := skillScoreFinding("helper-skill", 100, 0, model.SeverityHigh, at)
	if cleanScore.Severity != model.SeverityInfo || !strings.Contains(cleanScore.Title, "100/100") {
		t.Fatalf("unexpected clean score finding: %+v", cleanScore)
	}
	flaggedScore := skillScoreFinding("helper-skill", 45, 2, model.SeverityCritical, at)
	if flaggedScore.Severity != model.SeverityCritical || !strings.Contains(flaggedScore.Title, "45/100") || !strings.Contains(flaggedScore.Title, "2 issue(s)") {
		t.Fatalf("unexpected flagged score finding: %+v", flaggedScore)
	}
}
