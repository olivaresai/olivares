// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skillset

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestDigestAndPrintableP16(t *testing.T) {
	t.Parallel()

	// Known SHA-256 of empty bytes.
	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got := Digest(nil); got != emptySHA256 {
		t.Fatalf("Digest(nil) = %q, want %q", got, emptySHA256)
	}
	if got := Digest([]byte("olivares")); len(got) != 64 || got == emptySHA256 {
		t.Fatalf("Digest(non-empty) = %q, want 64-char hex digest", got)
	}

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "strips control chars", in: "hello\x00\n\r\t\x1bworld", want: "helloworld"},
		{name: "keeps printable ascii", in: "alpha-beta_123", want: "alpha-beta_123"},
		{name: "truncates over 120 runes", in: strings.Repeat("a", 140), want: strings.Repeat("a", 120)},
		{name: "truncates multibyte runes safely", in: strings.Repeat("\u00e9", 125), want: strings.Repeat("\u00e9", 120)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := Printable(tc.in); got != tc.want {
				t.Fatalf("Printable(%q) = %q (len=%d), want %q", tc.in, got, len([]rune(got)), tc.want)
			}
		})
	}
}

func TestRefuseInvalidSkillAndErrorP16(t *testing.T) {
	t.Parallel()

	longDetail := strings.Repeat("x", 200) + "\x07\n"
	err := refuseInvalidSkill(longDetail)
	var impErr *ImportError
	if !errors.As(err, &impErr) {
		t.Fatalf("expected *ImportError, got %T", err)
	}
	if impErr.Code != "invalid_skill" {
		t.Fatalf("Code = %q, want invalid_skill", impErr.Code)
	}
	if impErr.Error() != invalidSkillMessage {
		t.Fatalf("Error() = %q, want %q", impErr.Error(), invalidSkillMessage)
	}
	if len(impErr.Detail) != 160 {
		t.Fatalf("len(Detail) = %d, want 160", len(impErr.Detail))
	}
	ctrlErr := refuseInvalidSkill("bad\x00\x1bdetail\n")
	if !errors.As(ctrlErr, &impErr) || impErr.Detail != "baddetail" {
		t.Fatalf("Detail = %q, want baddetail", impErr.Detail)
	}
}

func TestParseInstructionAndDetectedSkillP16(t *testing.T) {
	t.Parallel()

	validSkill := []byte("---\r\nname: my-skill\r\ndescription: Helps run checks\r\nlicense: MIT\r\ncompatibility: v1\r\nmetadata:\r\n  author: team\r\ncustom-flag: true\r\n---\r\nBody with !`uname -a`\r\n")
	inst, err := ParseInstruction("skills/my-skill", validSkill, "")
	if err != nil {
		t.Fatalf("ParseInstruction valid skill failed: %v", err)
	}
	if inst.Name != "my-skill" || inst.Description != "Helps run checks" || inst.License != "MIT" || inst.Compatibility != "v1" {
		t.Fatalf("unexpected parsed fields: %+v", inst)
	}
	if inst.Metadata["author"] != "team" {
		t.Fatalf("Metadata = %+v, want author=team", inst.Metadata)
	}
	if inst.SkillDigest != Digest(validSkill) {
		t.Fatalf("SkillDigest = %q, want %q", inst.SkillDigest, Digest(validSkill))
	}
	if len(inst.Extensions) != 2 || inst.Extensions[0] != "custom-flag" || inst.Extensions[1] != "dynamic-command-interpolation" {
		t.Fatalf("Extensions = %v, want [custom-flag dynamic-command-interpolation]", inst.Extensions)
	}

	det, err := ParseDetectedSkill("skills/my-skill", validSkill)
	if err != nil {
		t.Fatalf("ParseDetectedSkill failed: %v", err)
	}
	if det.Name != "my-skill" || det.Description != "Helps run checks" || det.Hash != Digest(validSkill) {
		t.Fatalf("unexpected DetectedSkill: %+v", det)
	}

	// Command and rule without frontmatter derive name and description from dir basename.
	cmdInst, err := ParseInstruction("commands/run-lint", []byte("Run the linter.\n"), "command")
	if err != nil {
		t.Fatalf("ParseInstruction command without frontmatter failed: %v", err)
	}
	if cmdInst.Name != "run-lint" || cmdInst.Description != "run-lint" {
		t.Fatalf("command fallback fields = %+v", cmdInst)
	}

	ruleInst, err := ParseInstruction("rules/security-guard", []byte("Always follow @docs/policy.md\n"), "rule")
	if err != nil {
		t.Fatalf("ParseInstruction rule without frontmatter failed: %v", err)
	}
	if len(ruleInst.Extensions) != 1 || ruleInst.Extensions[0] != "file-import" {
		t.Fatalf("rule Extensions = %v, want [file-import]", ruleInst.Extensions)
	}

	// Error cases table.
	errCases := []struct {
		name string
		dir  string
		body []byte
		kind string
	}{
		{name: "oversized", dir: "skills/a", body: bytes.Repeat([]byte("a"), MaxSkillBytes+1), kind: ""},
		{name: "invalid utf8", dir: "skills/a", body: []byte{0xff, 0xfe}, kind: ""},
		{name: "nul byte", dir: "skills/a", body: []byte("---\nname: a\ndescription: b\n---\n\x00"), kind: ""},
		{name: "missing frontmatter for skill", dir: "skills/a", body: []byte("no frontmatter"), kind: ""},
		{name: "missing frontmatter for agent", dir: "agents/a", body: []byte("no frontmatter"), kind: "agent"},
		{name: "unterminated frontmatter", dir: "skills/a", body: []byte("---\nname: a\ndescription: b\n"), kind: ""},
		{name: "non-string name", dir: "skills/a", body: []byte("---\nname: 123\ndescription: ok\n---\n"), kind: ""},
		{name: "non-mapping metadata", dir: "skills/a", body: []byte("---\nname: a\ndescription: ok\nmetadata: flat\n---\n"), kind: ""},
		{name: "non-string metadata value", dir: "skills/a", body: []byte("---\nname: a\ndescription: ok\nmetadata:\n  n: 42\n---\n"), kind: ""},
		{name: "name mismatch with dir", dir: "skills/other", body: []byte("---\nname: a\ndescription: ok\n---\n"), kind: ""},
		{name: "non-portable name", dir: "skills/Bad_Name", body: []byte("---\nname: Bad_Name\ndescription: ok\n---\n"), kind: ""},
		{name: "blank description", dir: "skills/a", body: []byte("---\nname: a\ndescription: \"   \"\n---\n"), kind: ""},
		{name: "compatibility too long", dir: "skills/a", body: []byte("---\nname: a\ndescription: ok\ncompatibility: " + strings.Repeat("c", 501) + "\n---\n"), kind: ""},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParseInstruction(tc.dir, tc.body, tc.kind); err == nil {
				t.Fatalf("ParseInstruction(%s) expected error, got nil", tc.name)
			}
		})
	}
}

func TestParseYAMLEdgeCasesP16(t *testing.T) {
	t.Parallel()

	root, err := ParseYAML([]byte("name: demo\ncount: 3\nflag: true\nratio: 1.5\nempty: null\nitems:\n  - one\n"))
	if err != nil || root == nil {
		t.Fatalf("ParseYAML valid failed: root=%v err=%v", root, err)
	}

	invalidCases := []struct {
		name string
		in   []byte
	}{
		{name: "oversized", in: bytes.Repeat([]byte("a"), MaxSkillBytes+1)},
		{name: "invalid utf8", in: []byte{0xff}},
		{name: "nul byte", in: []byte("a: b\x00")},
		{name: "sequence root", in: []byte("- a\n- b\n")},
		{name: "multiple docs", in: []byte("a: 1\n---\nb: 2\n")},
		{name: "anchor and alias", in: []byte("a: &x hello\nb: *x\n")},
		{name: "merge key", in: []byte("<<: {}\n")},
		{name: "duplicate keys", in: []byte("a: 1\na: 2\n")},
		{name: "exotic tag", in: []byte("a: !!binary SGVsbG8=\n")},
		{name: "non-string key", in: []byte("123: value\n")},
		{name: "excessive nesting", in: []byte(strings.Repeat("{a: ", MaxDepth+2) + "1" + strings.Repeat("}", MaxDepth+2))},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParseYAML(tc.in); err == nil {
				t.Fatalf("ParseYAML(%s) expected error, got nil", tc.name)
			}
		})
	}
}

func TestUnifiedTextDiffP16(t *testing.T) {
	t.Parallel()

	t.Run("exhausted budget", func(t *testing.T) {
		t.Parallel()
		b := 0
		diff, omitted := UnifiedTextDiff("a.txt", []byte("a\n"), []byte("b\n"), true, true, &b)
		if diff != "" || omitted != "limit" {
			t.Fatalf("got (%q, %q), want (\"\", \"limit\")", diff, omitted)
		}
	})

	t.Run("too large file", func(t *testing.T) {
		t.Parallel()
		b := MaxDiffTotalBytes
		big := bytes.Repeat([]byte("x"), MaxDiffFileBytes+1)
		diff, omitted := UnifiedTextDiff("a.txt", big, []byte("b\n"), true, true, &b)
		if diff != "" || omitted != "too_large" {
			t.Fatalf("got (%q, %q), want (\"\", \"too_large\")", diff, omitted)
		}
	})

	t.Run("binary nul and invalid utf8", func(t *testing.T) {
		t.Parallel()
		b := MaxDiffTotalBytes
		if _, omitted := UnifiedTextDiff("a.bin", []byte("a\x00b"), []byte("ok"), true, true, &b); omitted != "binary" {
			t.Fatalf("nul omitted = %q, want binary", omitted)
		}
		if _, omitted := UnifiedTextDiff("a.bin", []byte("ok"), []byte{0xff, 0xfe}, true, true, &b); omitted != "binary" {
			t.Fatalf("invalid utf8 omitted = %q, want binary", omitted)
		}
	})

	t.Run("added file without trailing newline", func(t *testing.T) {
		t.Parallel()
		b := MaxDiffTotalBytes
		diff, omitted := UnifiedTextDiff("new.txt", nil, []byte("hello"), false, true, &b)
		if omitted != "" {
			t.Fatalf("omitted = %q, want empty", omitted)
		}
		if !strings.Contains(diff, "--- /dev/null\n+++ b/new.txt\n") || !strings.Contains(diff, "\\ No newline at end of file\n") {
			t.Fatalf("unexpected diff:\n%s", diff)
		}
		if b != MaxDiffTotalBytes-len(diff) {
			t.Fatalf("budget = %d, want %d", b, MaxDiffTotalBytes-len(diff))
		}
	})

	t.Run("deleted file", func(t *testing.T) {
		t.Parallel()
		b := MaxDiffTotalBytes
		diff, omitted := UnifiedTextDiff("old.txt", []byte("line1\nline2\n"), nil, true, false, &b)
		if omitted != "" {
			t.Fatalf("omitted = %q, want empty", omitted)
		}
		if !strings.Contains(diff, "--- a/old.txt\n+++ /dev/null\n") || !strings.Contains(diff, "-line1\n-line2\n") {
			t.Fatalf("unexpected diff:\n%s", diff)
		}
	})

	t.Run("two separate hunks", func(t *testing.T) {
		t.Parallel()
		oldLines := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n"
		newLines := "1\nTWO\n3\n4\n5\n6\n7\n8\n9\n10\nELEVEN\n12\n"
		b := MaxDiffTotalBytes
		diff, omitted := UnifiedTextDiff("multi.txt", []byte(oldLines), []byte(newLines), true, true, &b)
		if omitted != "" {
			t.Fatalf("omitted = %q, want empty", omitted)
		}
		if strings.Count(diff, "@@ ") != 2 {
			t.Fatalf("expected 2 hunks, got:\n%s", diff)
		}
	})

	t.Run("budget exceeded after formatting", func(t *testing.T) {
		t.Parallel()
		b := 10
		diff, omitted := UnifiedTextDiff("small.txt", []byte("alpha\n"), []byte("beta\n"), true, true, &b)
		if diff != "" || omitted != "limit" || b != 0 {
			t.Fatalf("got (%q, %q, budget=%d), want (\"\", \"limit\", 0)", diff, omitted, b)
		}
	})
}

func TestDeliveryRefusalAndHelpersP16(t *testing.T) {
	t.Parallel()

	if got := RefuseDelivery("unknown-tool", false, nil); got != nil {
		t.Fatalf("empty kinds should return nil, got %+v", got)
	}
	if got := RefuseDelivery("claude", true, []string{""}); got == nil || got.Status != http.StatusConflict || got.Error() == "" {
		t.Fatalf("remote refusal = %+v, want 409 Conflict", got)
	}
	if got := RefuseDelivery("nonexistent-driver", false, []string{""}); got == nil || got.Status != http.StatusServiceUnavailable {
		t.Fatalf("unknown driver refusal = %+v, want 503", got)
	}
	if !DeliverableMemberKind("claude", "") || !DeliverableMemberKind("claude", "agent") {
		t.Fatalf("expected claude to support skill and agent delivery")
	}
	if kinds := DeliveredKinds("nonexistent-driver"); len(kinds) != 0 {
		t.Fatalf("DeliveredKinds(unknown) = %v, want empty", kinds)
	}
}
