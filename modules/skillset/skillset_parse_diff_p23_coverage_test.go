// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skillset

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDigestAndPrintableP23(t *testing.T) {
	t.Parallel()

	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got := Digest(nil); got != emptySHA256 {
		t.Fatalf("Digest(nil) = %q, want %q", got, emptySHA256)
	}
	if got := Digest([]byte("abc")); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("Digest(abc) = %q", got)
	}

	if got := Printable("hello\x00\n\r\t\x7fworld"); got != "helloworld" {
		t.Fatalf("Printable() = %q, want helloworld", got)
	}
	longUTF8 := strings.Repeat("\u00e9", 150)
	gotLong := Printable(longUTF8)
	if utf8.RuneCountInString(gotLong) != 120 {
		t.Fatalf("Printable rune count = %d, want 120", utf8.RuneCountInString(gotLong))
	}

	ie := &ImportError{Code: "invalid_skill", Message: "bad skill", Detail: "name"}
	if ie.Error() != "bad skill" {
		t.Fatalf("ImportError.Error() = %q, want bad skill", ie.Error())
	}
}

func TestParseYAMLP23(t *testing.T) {
	t.Parallel()

	t.Run("accepts valid mapping with standard scalar and collection tags", func(t *testing.T) {
		t.Parallel()
		raw := []byte("name: demo\ncount: 3\nratio: 1.5\nenabled: true\nnote: null\nlist:\n  - a\n  - b\n")
		root, err := ParseYAML(raw)
		if err != nil || root == nil {
			t.Fatalf("ParseYAML() = (%v, %v), want non-nil root", root, err)
		}
	})

	badCases := []struct {
		name string
		raw  []byte
	}{
		{"oversized", bytes.Repeat([]byte("a"), MaxSkillBytes+1)},
		{"invalid UTF-8", []byte{0xff, 0xfe}},
		{"NUL byte", []byte("name: a\x00b\n")},
		{"sequence root", []byte("- one\n- two\n")},
		{"multiple documents", []byte("name: a\n---\nname: b\n")},
		{"anchor and alias", []byte("a: &x hello\nb: *x\n")},
		{"duplicate keys", []byte("name: first\nname: second\n")},
		{"merge key", []byte("<<: {a: 1}\n")},
		{"exotic tag", []byte("ts: !!timestamp 2026-01-01\n")},
		{"excessive nesting", []byte(strings.Repeat("a:\n", MaxDepth+2) + "  b: 1\n")},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseYAML(tc.raw)
			var ie *ImportError
			if !errors.As(err, &ie) || ie.Code != "invalid_skill" {
				t.Fatalf("ParseYAML(%s) err = %v, want *ImportError(invalid_skill)", tc.name, err)
			}
		})
	}
}

func TestParseInstructionAndDetectedSkillP23(t *testing.T) {
	t.Parallel()

	t.Run("valid portable skill with metadata and extensions", func(t *testing.T) {
		t.Parallel()
		body := []byte("---\nname: code-review\ndescription: Review diffs safely\nlicense: MIT\ncompatibility: claude\nmetadata:\n  owner: secops\ncustom-flag: true\n---\nRun !`git status` carefully.\n")
		inst, err := ParseInstruction("skills/code-review", body, "")
		if err != nil {
			t.Fatalf("ParseInstruction() err = %v", err)
		}
		if inst.Name != "code-review" || inst.Description != "Review diffs safely" || inst.License != "MIT" || inst.Compatibility != "claude" {
			t.Fatalf("unexpected instruction fields: %+v", inst)
		}
		if inst.Metadata["owner"] != "secops" {
			t.Fatalf("Metadata = %v, want owner=secops", inst.Metadata)
		}
		if inst.SkillDigest != Digest(body) {
			t.Fatalf("SkillDigest mismatch")
		}
		if !slices.Contains(inst.Extensions, "custom-flag") || !slices.Contains(inst.Extensions, "dynamic-command-interpolation") {
			t.Fatalf("Extensions = %v, want custom-flag and dynamic-command-interpolation", inst.Extensions)
		}

		det, err := ParseDetectedSkill("skills/code-review", body)
		if err != nil || det.Name != "code-review" || det.Hash != inst.SkillDigest {
			t.Fatalf("ParseDetectedSkill() = (%+v, %v)", det, err)
		}
	})

	t.Run("command and rule without frontmatter default name and description from dir", func(t *testing.T) {
		t.Parallel()
		cmd, err := ParseInstruction("commands/deploy-check", []byte("Check deployment status.\n"), "command")
		if err != nil {
			t.Fatalf("command ParseInstruction() err = %v", err)
		}
		if cmd.Name != "deploy-check" || cmd.Description != "deploy-check" {
			t.Fatalf("command defaults = (%q, %q)", cmd.Name, cmd.Description)
		}

		rule, err := ParseInstruction("rules/security-baseline", []byte("Always load @docs/policy.md first.\n"), "rule")
		if err != nil {
			t.Fatalf("rule ParseInstruction() err = %v", err)
		}
		if !slices.Contains(rule.Extensions, "file-import") {
			t.Fatalf("rule Extensions = %v, want file-import", rule.Extensions)
		}
	})

	t.Run("rejects malformed frontmatter and field violations", func(t *testing.T) {
		t.Parallel()
		badCases := []struct {
			name string
			dir  string
			kind string
			body []byte
		}{
			{"skill without frontmatter", "skills/demo", "", []byte("No frontmatter")},
			{"agent without frontmatter", "agents/demo", "agent", []byte("No frontmatter")},
			{"unclosed frontmatter", "skills/demo", "", []byte("---\nname: demo\ndescription: hi\n")},
			{"name dir mismatch", "skills/other", "", []byte("---\nname: demo\ndescription: hi\n---\n")},
			{"non-kebab name", "skills/Bad_Name", "", []byte("---\nname: Bad_Name\ndescription: hi\n---\n")},
			{"blank description", "skills/demo", "", []byte("---\nname: demo\ndescription: \"   \"\n---\n")},
			{"non-string metadata value", "skills/demo", "", []byte("---\nname: demo\ndescription: hi\nmetadata:\n  count: 3\n---\n")},
			{"compatibility too long", "skills/demo", "", []byte("---\nname: demo\ndescription: hi\ncompatibility: " + strings.Repeat("x", 501) + "\n---\n")},
		}

		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if _, err := ParseInstruction(tc.dir, tc.body, tc.kind); err == nil {
					t.Fatalf("expected error for %s", tc.name)
				}
			})
		}
	})
}

func TestUnifiedTextDiffP23(t *testing.T) {
	t.Parallel()

	t.Run("modification, addition, deletion and no-newline marker", func(t *testing.T) {
		t.Parallel()
		budget := MaxDiffTotalBytes
		diff, omitted := UnifiedTextDiff("a.txt", []byte("line1\nline2\nline3\n"), []byte("line1\nchanged\nline3\n"), true, true, &budget)
		if omitted != "" || !strings.Contains(diff, "--- a/a.txt\n+++ b/a.txt\n") || !strings.Contains(diff, "-line2\n+changed\n") {
			t.Fatalf("unexpected modification diff: (%q, %q)", diff, omitted)
		}
		if budget != MaxDiffTotalBytes-len(diff) {
			t.Fatalf("budget = %d, want %d", budget, MaxDiffTotalBytes-len(diff))
		}

		added, omitted := UnifiedTextDiff("new.txt", nil, []byte("no-newline"), false, true, &budget)
		if omitted != "" || !strings.Contains(added, "--- /dev/null\n+++ b/new.txt\n") || !strings.Contains(added, `\ No newline at end of file`) {
			t.Fatalf("unexpected added diff: (%q, %q)", added, omitted)
		}

		deleted, omitted := UnifiedTextDiff("old.txt", []byte("gone\n"), nil, true, false, &budget)
		if omitted != "" || !strings.Contains(deleted, "--- a/old.txt\n+++ /dev/null\n") || !strings.Contains(deleted, "-gone\n") {
			t.Fatalf("unexpected deleted diff: (%q, %q)", deleted, omitted)
		}
	})

	t.Run("omission reasons: binary, too_large, and limit", func(t *testing.T) {
		t.Parallel()
		budget := MaxDiffTotalBytes
		if _, omitted := UnifiedTextDiff("bin", []byte("a\x00b"), []byte("c"), true, true, &budget); omitted != "binary" {
			t.Fatalf("NUL byte omitted = %q, want binary", omitted)
		}
		if _, omitted := UnifiedTextDiff("utf8", []byte{0xff}, []byte("c"), true, true, &budget); omitted != "binary" {
			t.Fatalf("invalid UTF-8 omitted = %q, want binary", omitted)
		}
		if _, omitted := UnifiedTextDiff("big", bytes.Repeat([]byte("a"), MaxDiffFileBytes+1), []byte("c"), true, true, &budget); omitted != "too_large" {
			t.Fatalf("oversized omitted = %q, want too_large", omitted)
		}

		zeroBudget := 0
		if _, omitted := UnifiedTextDiff("a.txt", []byte("a\n"), []byte("b\n"), true, true, &zeroBudget); omitted != "limit" {
			t.Fatalf("zero budget omitted = %q, want limit", omitted)
		}
		tinyBudget := 5
		if _, omitted := UnifiedTextDiff("a.txt", []byte("a\n"), []byte("b\n"), true, true, &tinyBudget); omitted != "limit" || tinyBudget != 0 {
			t.Fatalf("tiny budget = (%q, %d), want (limit, 0)", omitted, tinyBudget)
		}
	})
}

func TestDeliverableMemberKindP23(t *testing.T) {
	t.Parallel()

	cases := []struct {
		tool string
		kind string
		want bool
	}{
		{"claude", "", true},
		{"claude", "agent", true},
		{"claude", "command", true},
		{"claude", "rule", true},
		{"opencode", "rule", true},
		{"codex", "", true},
		{"codex", "agent", false},
		{"cursor", "", false},
		{"unknown-tool", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.tool+"_"+tc.kind, func(t *testing.T) {
			t.Parallel()
			if got := DeliverableMemberKind(tc.tool, tc.kind); got != tc.want {
				t.Fatalf("DeliverableMemberKind(%q, %q) = %v, want %v", tc.tool, tc.kind, got, tc.want)
			}
		})
	}
}
