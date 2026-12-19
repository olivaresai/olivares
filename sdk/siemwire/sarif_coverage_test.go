// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package siemwire

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestValidSARIFLevelTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		level string
		want  bool
	}{
		{"none", true},
		{"note", true},
		{"warning", true},
		{"error", true},
		{"", false},
		{"ERROR", false},
		{"info", false},
		{"critical", false},
	}

	for _, tc := range cases {
		t.Run("level_"+tc.level, func(t *testing.T) {
			if got := validSARIFLevel(tc.level); got != tc.want {
				t.Errorf("validSARIFLevel(%q) = %v, want %v", tc.level, got, tc.want)
			}
		})
	}
}

func TestSARIFHelpTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		finding      SARIFFinding
		wantNil      bool
		wantText     string
		wantMarkdown string
	}{
		{
			name:    "empty_help_returns_nil",
			finding: SARIFFinding{},
			wantNil: true,
		},
		{
			name:         "text_only",
			finding:      SARIFFinding{HelpText: "plain guidance"},
			wantText:     "plain guidance",
			wantMarkdown: "",
		},
		{
			name:         "markdown_only_populates_text_too",
			finding:      SARIFFinding{HelpMarkdown: "use **policy**"},
			wantText:     "use **policy**",
			wantMarkdown: "use **policy**",
		},
		{
			name: "both_text_and_markdown_kept_distinct",
			finding: SARIFFinding{
				HelpText:     "use policy",
				HelpMarkdown: "use **policy**",
			},
			wantText:     "use policy",
			wantMarkdown: "use **policy**",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sarifHelp(tc.finding)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("sarifHelp() = %+v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("sarifHelp() = nil, want non-nil")
			}
			if got.Text != tc.wantText || got.Markdown != tc.wantMarkdown {
				t.Errorf("sarifHelp() = %+v, want text=%q markdown=%q", got, tc.wantText, tc.wantMarkdown)
			}
		})
	}
}

func TestTruncateSARIFDescriptionTable(t *testing.T) {
	t.Parallel()

	exact := strings.Repeat("x", sarifDescriptionMaxRunes)
	overASCII := strings.Repeat("x", sarifDescriptionMaxRunes+25)
	overUnicode := strings.Repeat("\u00e9", sarifDescriptionMaxRunes+10)

	cases := []struct {
		name      string
		input     string
		wantRunes int
	}{
		{"empty", "", 0},
		{"short", "brief description", 17},
		{"exact_limit", exact, sarifDescriptionMaxRunes},
		{"over_ascii", overASCII, sarifDescriptionMaxRunes},
		{"over_multibyte_unicode", overUnicode, sarifDescriptionMaxRunes},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateSARIFDescription(tc.input)
			if !utf8.ValidString(got) {
				t.Fatalf("truncated string is not valid UTF-8")
			}
			if runes := utf8.RuneCountInString(got); runes != tc.wantRunes {
				t.Errorf("rune count = %d, want %d", runes, tc.wantRunes)
			}
		})
	}
}

func TestSARIFTagsCopyAndErrorIndex(t *testing.T) {
	t.Parallel()

	tags := []string{"tag-a", "tag-b"}
	raw, err := SARIF(ToolInfo{Name: "Olivares AI", AutomationID: "sec"}, []SARIFFinding{
		{RuleID: "R1", Level: "warning", Tags: tags, StartLine: 0, ArtifactURI: "a.go", Message: "m1"},
	})
	if err != nil {
		t.Fatalf("SARIF: %v", err)
	}
	tags[0] = "mutated"

	var doc sarifLog
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(doc.Runs) != 1 || len(doc.Runs[0].Tool.Driver.Rules) != 1 {
		t.Fatalf("unexpected run/rule count: %+v", doc)
	}
	if got := doc.Runs[0].Tool.Driver.Rules[0].Properties.Tags; len(got) != 2 || got[0] != "tag-a" {
		t.Errorf("tags = %+v, want [tag-a tag-b]", got)
	}
	if got := doc.Runs[0].Results[0].Locations[0].PhysicalLocation.Region.StartLine; got != 1 {
		t.Errorf("StartLine 0 should clamp to 1, got %d", got)
	}
	if got := doc.Runs[0].Results[0].Locations[0].PhysicalLocation.ArtifactLocation.URIBaseID; got != sarifSourceRoot {
		t.Errorf("URIBaseID = %q, want %q", got, sarifSourceRoot)
	}

	// Second finding invalid must report index 1.
	_, err = SARIF(ToolInfo{Name: "Olivares AI"}, []SARIFFinding{
		{RuleID: "R1", Level: "note", Message: "ok"},
		{RuleID: "", Level: "error", Message: "missing rule"},
	})
	if err == nil || !strings.Contains(err.Error(), "finding 1") {
		t.Errorf("expected error naming finding 1, got %v", err)
	}
}
