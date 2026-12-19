// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skillset

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseInstructionValidKindsAndExtensionsP39(t *testing.T) {
	skillBody := []byte(strings.Join([]string{
		"---",
		"name: deploy-check",
		"description: Verify deployment manifests",
		"license: Apache-2.0",
		"compatibility: linux",
		"metadata:",
		"  owner: platform",
		"custom-flag: true",
		"---",
		"Run !`uname -a` to inspect host.",
	}, "\n"))

	inst, err := ParseInstruction("skills/deploy-check", skillBody, "")
	if err != nil {
		t.Fatalf("ParseInstruction(skill) error = %v", err)
	}
	if inst.Name != "deploy-check" || inst.Description != "Verify deployment manifests" ||
		inst.License != "Apache-2.0" || inst.Compatibility != "linux" {
		t.Fatalf("unexpected skill metadata: %+v", inst)
	}
	if inst.Metadata["owner"] != "platform" {
		t.Fatalf("metadata = %v, want owner=platform", inst.Metadata)
	}
	wantExt := []string{"custom-flag", "dynamic-command-interpolation"}
	if !reflect.DeepEqual(inst.Extensions, wantExt) {
		t.Fatalf("Extensions = %v, want %v", inst.Extensions, wantExt)
	}

	detected, err := ParseDetectedSkill("skills/deploy-check", skillBody)
	if err != nil {
		t.Fatalf("ParseDetectedSkill error = %v", err)
	}
	if detected.Name != "deploy-check" || detected.Hash != Digest(skillBody) {
		t.Fatalf("ParseDetectedSkill = %+v", detected)
	}

	// Command without frontmatter derives name and description from directory basename.
	cmdInst, err := ParseInstruction("commands/lint-fix", []byte("Fix lint issues.\n```!\necho hi\n```\n"), "command")
	if err != nil {
		t.Fatalf("ParseInstruction(command) error = %v", err)
	}
	if cmdInst.Name != "lint-fix" || cmdInst.Description != "lint-fix" {
		t.Fatalf("command defaults = %+v", cmdInst)
	}
	if !reflect.DeepEqual(cmdInst.Extensions, []string{"dynamic-command-interpolation"}) {
		t.Fatalf("command extensions = %v", cmdInst.Extensions)
	}

	// Rule without frontmatter detects @file import.
	ruleInst, err := ParseInstruction("rules/sec-policy", []byte("Follow @docs/policy.md strictly.\n"), "rule")
	if err != nil {
		t.Fatalf("ParseInstruction(rule) error = %v", err)
	}
	if ruleInst.Name != "sec-policy" || !reflect.DeepEqual(ruleInst.Extensions, []string{"file-import"}) {
		t.Fatalf("rule = %+v", ruleInst)
	}
}

func TestParseInstructionRejectionsP39(t *testing.T) {
	cases := []struct {
		name string
		dir  string
		kind string
		body []byte
	}{
		{"oversized", "s/a", "", bytes.Repeat([]byte("a"), MaxSkillBytes+1)},
		{"invalid utf8", "s/a", "", []byte{0xff, 0xfe}},
		{"nul byte", "s/a", "", []byte("---\nname: a\ndescription: d\n---\n\x00")},
		{"skill missing frontmatter", "s/a", "", []byte("just markdown")},
		{"agent missing frontmatter", "a/my-agent", "agent", []byte("no frontmatter")},
		{"unclosed frontmatter", "s/a", "", []byte("---\nname: a\ndescription: d\n")},
		{"non-string name", "s/123", "", []byte("---\nname: 123\ndescription: d\n---\n")},
		{"non-map metadata", "s/a", "", []byte("---\nname: a\ndescription: d\nmetadata: [1]\n---\n")},
		{"non-string metadata value", "s/a", "", []byte("---\nname: a\ndescription: d\nmetadata:\n  k: 42\n---\n")},
		{"bad portable name", "s/Bad_Name", "", []byte("---\nname: Bad_Name\ndescription: d\n---\n")},
		{"name dir mismatch", "s/other", "", []byte("---\nname: a\ndescription: d\n---\n")},
		{"blank description", "s/a", "", []byte("---\nname: a\ndescription: \"   \"\n---\n")},
		{"long description", "s/a", "", []byte("---\nname: a\ndescription: " + strings.Repeat("x", 1025) + "\n---\n")},
		{"long compatibility", "s/a", "", []byte("---\nname: a\ndescription: d\ncompatibility: " + strings.Repeat("c", 501) + "\n---\n")},
	}
	for _, tc := range cases {
		_, err := ParseInstruction(tc.dir, tc.body, tc.kind)
		var ie *ImportError
		if !errors.As(err, &ie) || ie.Code != "invalid_skill" || ie.Error() != invalidSkillMessage {
			t.Errorf("%s: err = %v, want *ImportError{Code: invalid_skill}", tc.name, err)
		}
	}
}

func TestParseYAMLSecurityBoundsP39(t *testing.T) {
	deep := strings.Builder{}
	for i := 0; i <= MaxDepth+2; i++ {
		deep.WriteString(strings.Repeat("  ", i))
		deep.WriteString("k:\n")
	}
	deep.WriteString(strings.Repeat("  ", MaxDepth+3))
	deep.WriteString("v: 1\n")

	cases := []struct {
		name string
		yaml string
	}{
		{"sequence root", "- a\n- b\n"},
		{"multiple docs", "a: 1\n---\nb: 2\n"},
		{"duplicate keys", "a: 1\na: 2\n"},
		{"merge key", "<<: {a: 1}\n"},
		{"anchor and alias", "a: &x 1\nb: *x\n"},
		{"exotic tag", "a: !!binary SGVsbG8=\n"},
		{"excessive depth", deep.String()},
		{"nul byte", "a: ok\x00\n"},
	}
	for _, tc := range cases {
		if _, err := ParseYAML([]byte(tc.yaml)); err == nil {
			t.Errorf("ParseYAML(%s) succeeded, want error", tc.name)
		}
	}
}

func TestUnifiedTextDiffAddModifyDeleteAndNoNewlineP39(t *testing.T) {
	budget := MaxDiffTotalBytes

	// Added file without trailing newline.
	diffAdd, omit := UnifiedTextDiff("a.txt", nil, []byte("hello"), false, true, &budget)
	if omit != "" || !strings.Contains(diffAdd, "--- /dev/null\n+++ b/a.txt\n") || !strings.Contains(diffAdd, "\\ No newline at end of file\n") {
		t.Fatalf("add diff = (%q, %q)", diffAdd, omit)
	}
	if budget != MaxDiffTotalBytes-len(diffAdd) {
		t.Fatalf("budget = %d, want %d", budget, MaxDiffTotalBytes-len(diffAdd))
	}

	// Deleted file.
	diffDel, omit := UnifiedTextDiff("old.txt", []byte("gone\n"), nil, true, false, &budget)
	if omit != "" || !strings.Contains(diffDel, "--- a/old.txt\n+++ /dev/null\n") || !strings.Contains(diffDel, "-gone\n") {
		t.Fatalf("delete diff = (%q, %q)", diffDel, omit)
	}

	// Two far-apart changes produce two distinct hunks.
	oldLines := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"}
	newLines := []string{"1", "TWO", "3", "4", "5", "6", "7", "8", "9", "10", "ELEVEN", "12"}
	oldBody := []byte(strings.Join(oldLines, "\n") + "\n")
	newBody := []byte(strings.Join(newLines, "\n") + "\n")
	diffMod, omit := UnifiedTextDiff("num.txt", oldBody, newBody, true, true, &budget)
	if omit != "" || strings.Count(diffMod, "@@ ") != 2 {
		t.Fatalf("expected 2 hunks, got omit=%q diff=\n%s", omit, diffMod)
	}
}

func TestUnifiedTextDiffOmissionsAndPrintableP39(t *testing.T) {
	budget := MaxDiffTotalBytes
	if d, omit := UnifiedTextDiff("bin", []byte{0x00, 0x01}, []byte("a"), true, true, &budget); d != "" || omit != "binary" {
		t.Fatalf("binary NUL = (%q, %q), want (\"\", \"binary\")", d, omit)
	}
	if d, omit := UnifiedTextDiff("badutf8", []byte("a"), []byte{0xff}, true, true, &budget); d != "" || omit != "binary" {
		t.Fatalf("invalid UTF-8 = (%q, %q), want (\"\", \"binary\")", d, omit)
	}
	big := bytes.Repeat([]byte("a"), MaxDiffFileBytes+1)
	if d, omit := UnifiedTextDiff("big", big, []byte("a"), true, true, &budget); d != "" || omit != "too_large" {
		t.Fatalf("too_large = (%q, %q), want (\"\", \"too_large\")", d, omit)
	}

	smallBudget := 10
	if d, omit := UnifiedTextDiff("a.txt", []byte("old\n"), []byte("new\n"), true, true, &smallBudget); d != "" || omit != "limit" || smallBudget != 0 {
		t.Fatalf("budget exceeded = (%q, %q, budget=%d), want (\"\", \"limit\", 0)", d, omit, smallBudget)
	}
	if d, omit := UnifiedTextDiff("a.txt", []byte("old\n"), []byte("new\n"), true, true, &smallBudget); d != "" || omit != "limit" {
		t.Fatalf("zero budget = (%q, %q), want (\"\", \"limit\")", d, omit)
	}

	raw := "ok\x00\x1b\n\t" + strings.Repeat("\u00e9", 130)
	got := Printable(raw)
	if strings.ContainsAny(got, "\x00\x1b\n\t") || len([]rune(got)) != 120 {
		t.Fatalf("Printable len=%d val=%q", len([]rune(got)), got)
	}
	sum := sha256.Sum256([]byte("abc"))
	if Digest([]byte("abc")) != hex.EncodeToString(sum[:]) {
		t.Fatalf("Digest mismatch")
	}
}
