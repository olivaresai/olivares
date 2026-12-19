// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoopSkillEnforcer_Coverage(t *testing.T) {
	var enforcer SkillEnforcer = NoopSkillEnforcer{}

	for _, name := range []string{"", "code-review", "plugin:skill-name", "hostile-skill"} {
		t.Run("skill_"+name, func(t *testing.T) {
			blocked, reason := enforcer.ShouldBlock(name)
			if blocked || reason != "" {
				t.Fatalf("NoopSkillEnforcer.ShouldBlock(%q) = (%v, %q), want (false, \"\")", name, blocked, reason)
			}
		})
	}
}

func TestParseNameList_Coverage(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		wantNil   bool
		wantItems []string
	}{
		{name: "empty_returns_nil", raw: "", wantNil: true},
		{name: "whitespace_returns_nil", raw: "   \t ", wantNil: true},
		{name: "comma_separated", raw: " alpha , , beta ,gamma ", wantItems: []string{"alpha", "beta", "gamma"}},
		{name: "json_array", raw: `["skill-a", " skill-b "]`, wantItems: []string{"skill-a", "skill-b"}},
		{name: "empty_json_array_is_non_nil_lockdown", raw: `[]`, wantNil: false, wantItems: nil},
		{name: "malformed_json_array_returns_nil", raw: `["unclosed`, wantNil: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseNameList(tc.raw)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("parseNameList(%q) = %v, want nil", tc.raw, got)
				}
				return
			}
			if got == nil {
				t.Fatalf("parseNameList(%q) = nil, want non-nil map", tc.raw)
			}
			if len(got) != len(tc.wantItems) {
				t.Fatalf("len(parseNameList(%q)) = %d, want %d (%v)", tc.raw, len(got), len(tc.wantItems), got)
			}
			for _, item := range tc.wantItems {
				if _, ok := got[item]; !ok {
					t.Errorf("parseNameList(%q) missing %q", tc.raw, item)
				}
			}
		})
	}
}

func TestSkillGradeAndNameViolation_Coverage(t *testing.T) {
	gradeTests := []struct {
		score int
		want  string
	}{
		{score: 100, want: "A"},
		{score: 90, want: "A"},
		{score: 89, want: "B"},
		{score: 75, want: "B"},
		{score: 74, want: "C"},
		{score: 60, want: "C"},
		{score: 59, want: "D"},
		{score: 40, want: "D"},
		{score: 39, want: "F"},
		{score: 0, want: "F"},
	}
	for _, tc := range gradeTests {
		if got := skillGrade(tc.score); got != tc.want {
			t.Errorf("skillGrade(%d) = %q, want %q", tc.score, got, tc.want)
		}
	}

	nameTests := []struct {
		name    string
		in      string
		wantSub string
	}{
		{name: "valid_simple", in: "code-review-2", wantSub: ""},
		{name: "valid_i18n_lowercase", in: "revisi\u00f3n-c\u00f3digo", wantSub: ""},
		{name: "too_long", in: strings.Repeat("a", 65), wantSub: "exceeds 64"},
		{name: "leading_hyphen", in: "-bad", wantSub: "starts or ends"},
		{name: "trailing_hyphen", in: "bad-", wantSub: "starts or ends"},
		{name: "consecutive_hyphens", in: "bad--name", wantSub: "consecutive hyphens"},
		{name: "uppercase", in: "BadName", wantSub: "uppercase"},
		{name: "underscore", in: "bad_name", wantSub: "non-alphanumeric"},
	}
	for _, tc := range nameTests {
		t.Run(tc.name, func(t *testing.T) {
			got := skillNameViolation(tc.in)
			if tc.wantSub == "" && got != "" {
				t.Fatalf("skillNameViolation(%q) = %q, want empty", tc.in, got)
			}
			if tc.wantSub != "" && !strings.Contains(got, tc.wantSub) {
				t.Fatalf("skillNameViolation(%q) = %q, want substring %q", tc.in, got, tc.wantSub)
			}
		})
	}
}

func TestFeederPathAndFrontmatterHelpers_Coverage(t *testing.T) {
	if !isMarkdown("SKILL.MD") || !isMarkdown("agent.md") || isMarkdown("readme.txt") {
		t.Fatalf("isMarkdown unexpected result")
	}
	if stem("reviewer.md") != "reviewer" || stem("plain") != "plain" {
		t.Fatalf("stem unexpected result")
	}
	for _, d := range []string{".git", "node_modules", "vendor", ".venv", "__pycache__"} {
		if !skipDir(d) {
			t.Errorf("skipDir(%q) = false, want true", d)
		}
	}
	for _, d := range []string{".claude", ".claude-plugin", "skills"} {
		if skipDir(d) {
			t.Errorf("skipDir(%q) = true, want false", d)
		}
	}

	dir := t.TempDir()
	if !isDir(dir) || isFile(dir) {
		t.Fatalf("isDir/isFile failed on temp dir")
	}

	mdPath := filepath.Join(dir, "agent.md")
	content := "\ufeff---\nname: helper-agent\nallowed-tools: Read Grep\n---\nbody ignored\n"
	if err := os.WriteFile(mdPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write md: %v", err)
	}
	if !isFile(mdPath) || isDir(mdPath) {
		t.Fatalf("isFile/isDir failed on md file")
	}
	if got := frontmatterName(mdPath); got != "helper-agent" {
		t.Fatalf("frontmatterName() = %q, want helper-agent", got)
	}
	name, tools := frontmatterNameAndTools(mdPath)
	if name != "helper-agent" || len(tools) != 2 || tools[0] != "Read" || tools[1] != "Grep" {
		t.Fatalf("frontmatterNameAndTools() = (%q, %v)", name, tools)
	}

	noFM := filepath.Join(dir, "plain.md")
	if err := os.WriteFile(noFM, []byte("# no frontmatter\n"), 0o600); err != nil {
		t.Fatalf("write plain md: %v", err)
	}
	if got := frontmatterName(noFM); got != "" {
		t.Fatalf("frontmatterName(noFM) = %q, want empty", got)
	}

	pluginJSON := filepath.Join(dir, "plugin.json")
	if err := os.WriteFile(pluginJSON, []byte(`{"name":" my-plugin "}`), 0o600); err != nil {
		t.Fatalf("write plugin.json: %v", err)
	}
	if got := jsonName(pluginJSON); got != "my-plugin" {
		t.Fatalf("jsonName() = %q, want my-plugin", got)
	}

	marketJSON := filepath.Join(dir, "marketplace.json")
	if err := os.WriteFile(marketJSON, []byte(`{"plugins":[{"name":"p1"},{"name":"  "},{"name":"p2"}]}`), 0o600); err != nil {
		t.Fatalf("write marketplace.json: %v", err)
	}
	plugins := marketplacePluginNames(marketJSON)
	if len(plugins) != 2 || plugins[0] != "p1" || plugins[1] != "p2" {
		t.Fatalf("marketplacePluginNames() = %v", plugins)
	}
}
