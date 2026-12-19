// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skillset

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestPrintableAndDigestP35(t *testing.T) {
	data := []byte("skillset-digest-input")
	sum := sha256.Sum256(data)
	if got, want := Digest(data), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("Digest = %q, want %q", got, want)
	}

	cleaned := Printable("ab\x00\x1bc\td\ne")
	if cleaned != "abcde" {
		t.Fatalf("Printable control strip = %q, want %q", cleaned, "abcde")
	}

	long := strings.Repeat("\u00e9", 150)
	trimmed := Printable(long)
	if len([]rune(trimmed)) != 120 {
		t.Fatalf("Printable rune truncation len = %d, want 120", len([]rune(trimmed)))
	}

	ie := &ImportError{Code: "invalid_skill", Message: "bad skill", Detail: "name"}
	if ie.Error() != "bad skill" {
		t.Fatalf("ImportError.Error() = %q", ie.Error())
	}
}

func TestParseYAMLSecurityBoundsP35(t *testing.T) {
	root, err := ParseYAML([]byte("name: demo-skill\ndescription: A valid skill\n"))
	if err != nil || root == nil {
		t.Fatalf("ParseYAML valid = (%v, %v)", root, err)
	}

	invalidDocs := []struct {
		name string
		body []byte
	}{
		{"invalid utf8", []byte{0xff, 0xfe}},
		{"nul byte", []byte("name: a\x00b\n")},
		{"non-mapping sequence", []byte("- one\n- two\n")},
		{"multi document", []byte("a: 1\n---\nb: 2\n")},
		{"anchor and alias", []byte("a: &x hi\nb: *x\n")},
		{"duplicate key", []byte("a: 1\na: 2\n")},
		{"merge key", []byte("<<: {a: 1}\n")},
		{"non-string key", []byte("123: value\n")},
		{"oversized", []byte(strings.Repeat("a", MaxSkillBytes+1))},
	}
	for _, tc := range invalidDocs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseYAML(tc.body); err == nil {
				t.Errorf("ParseYAML(%s) succeeded, want error", tc.name)
			} else {
				var ie *ImportError
				if !errors.As(err, &ie) || ie.Code != "invalid_skill" {
					t.Errorf("ParseYAML(%s) err = %v, want *ImportError(invalid_skill)", tc.name, err)
				}
			}
		})
	}
}

func TestParseInstructionAndDetectedSkillP35(t *testing.T) {
	skillDoc := []byte("---\nname: code-review\ndescription: Reviews Go code\nlicense: Apache-2.0\ncompatibility: v1\nmetadata:\n  owner: core\ncustom-ext: true\n---\nRun !`git status` carefully.\n")
	inst, err := ParseInstruction("skills/code-review", skillDoc, "")
	if err != nil {
		t.Fatalf("ParseInstruction valid skill: %v", err)
	}
	if inst.Name != "code-review" || inst.Description != "Reviews Go code" || inst.License != "Apache-2.0" || inst.Compatibility != "v1" {
		t.Fatalf("unexpected parsed fields: %+v", inst)
	}
	if inst.Metadata["owner"] != "core" {
		t.Fatalf("unexpected metadata: %+v", inst.Metadata)
	}
	wantExt := []string{"custom-ext", "dynamic-command-interpolation"}
	if !reflect.DeepEqual(inst.Extensions, wantExt) {
		t.Fatalf("Extensions = %v, want %v", inst.Extensions, wantExt)
	}

	det, err := ParseDetectedSkill("skills/code-review", skillDoc)
	if err != nil {
		t.Fatalf("ParseDetectedSkill: %v", err)
	}
	if det.Name != "code-review" || det.Description != "Reviews Go code" || det.Hash != Digest(skillDoc) {
		t.Fatalf("unexpected DetectedSkill: %+v", det)
	}

	// Rule without frontmatter derives name/description from dir base and detects @file import.
	ruleDoc := []byte("Always follow @docs/style.md when editing.\n")
	rule, err := ParseInstruction("rules/go-style", ruleDoc, "rule")
	if err != nil {
		t.Fatalf("ParseInstruction rule: %v", err)
	}
	if rule.Name != "go-style" || rule.Description != "go-style" || !reflect.DeepEqual(rule.Extensions, []string{"file-import"}) {
		t.Fatalf("unexpected rule instruction: %+v", rule)
	}

	// Reject skill missing frontmatter, dir/name mismatch, or non-string metadata value.
	if _, err := ParseInstruction("skills/x", []byte("no frontmatter"), ""); err == nil {
		t.Errorf("skill without frontmatter should fail")
	}
	if _, err := ParseInstruction("skills/other-dir", skillDoc, ""); err == nil {
		t.Errorf("skill with mismatched dir basename should fail")
	}
	badMeta := []byte("---\nname: demo\ndescription: ok\nmetadata:\n  count: 42\n---\nbody\n")
	if _, err := ParseInstruction("skills/demo", badMeta, ""); err == nil {
		t.Errorf("non-string metadata value should fail")
	}
}

func TestUnifiedTextDiffBasicAndNewDeleteP35(t *testing.T) {
	budget := MaxDiffTotalBytes
	diff, omitted := UnifiedTextDiff(
		"SKILL.md",
		[]byte("line1\nline2\nline3\n"),
		[]byte("line1\nline2-edited\nline3\n"),
		true, true, &budget,
	)
	if omitted != "" {
		t.Fatalf("omitted = %q, want empty", omitted)
	}
	for _, want := range []string{
		"--- a/SKILL.md\n+++ b/SKILL.md\n",
		"@@ -1,3 +1,3 @@\n",
		" line1\n",
		"-line2\n",
		"+line2-edited\n",
		" line3\n",
	} {
		if !strings.Contains(diff, want) {
			t.Errorf("diff missing %q:\n%s", want, diff)
		}
	}
	if budget != MaxDiffTotalBytes-len(diff) {
		t.Errorf("budget = %d, want %d", budget, MaxDiffTotalBytes-len(diff))
	}

	// Added file uses /dev/null as old header and handles missing trailing newline.
	bAdd := MaxDiffTotalBytes
	addDiff, omitted := UnifiedTextDiff("new.md", nil, []byte("hello"), false, true, &bAdd)
	if omitted != "" || !strings.Contains(addDiff, "--- /dev/null\n+++ b/new.md\n") || !strings.Contains(addDiff, "\\ No newline at end of file\n") {
		t.Fatalf("unexpected add diff (omitted=%q):\n%s", omitted, addDiff)
	}

	// Deleted file uses /dev/null as new header.
	bDel := MaxDiffTotalBytes
	delDiff, omitted := UnifiedTextDiff("old.md", []byte("bye\n"), nil, true, false, &bDel)
	if omitted != "" || !strings.Contains(delDiff, "--- a/old.md\n+++ /dev/null\n") || !strings.Contains(delDiff, "-bye\n") {
		t.Fatalf("unexpected delete diff (omitted=%q):\n%s", omitted, delDiff)
	}
}

func TestUnifiedTextDiffGuardsAndBudgetP35(t *testing.T) {
	zero := 0
	if diff, omitted := UnifiedTextDiff("a.txt", []byte("a\n"), []byte("b\n"), true, true, &zero); diff != "" || omitted != "limit" {
		t.Fatalf("zero budget = (%q, %q), want (\"\", \"limit\")", diff, omitted)
	}

	big := make([]byte, MaxDiffFileBytes+1)
	for i := range big {
		big[i] = 'x'
	}
	b := MaxDiffTotalBytes
	if diff, omitted := UnifiedTextDiff("big.txt", big, []byte("x"), true, true, &b); diff != "" || omitted != "too_large" {
		t.Fatalf("oversized = (%q, %q), want (\"\", \"too_large\")", diff, omitted)
	}

	if diff, omitted := UnifiedTextDiff("bin.dat", []byte("a\x00b"), []byte("ab"), true, true, &b); diff != "" || omitted != "binary" {
		t.Fatalf("nul byte = (%q, %q), want (\"\", \"binary\")", diff, omitted)
	}
	if diff, omitted := UnifiedTextDiff("utf8.dat", []byte{0xff}, []byte("ok"), true, true, &b); diff != "" || omitted != "binary" {
		t.Fatalf("invalid utf8 = (%q, %q), want (\"\", \"binary\")", diff, omitted)
	}

	// Small non-zero budget that cannot fit the diff zeros out budget and returns "limit".
	tiny := 10
	if diff, omitted := UnifiedTextDiff("small.txt", []byte("alpha\n"), []byte("beta\n"), true, true, &tiny); diff != "" || omitted != "limit" || tiny != 0 {
		t.Fatalf("tiny budget = (%q, %q, %d), want (\"\", \"limit\", 0)", diff, omitted, tiny)
	}
}
