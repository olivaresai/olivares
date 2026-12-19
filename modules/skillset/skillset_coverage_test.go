// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skillset

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDigestAndImportError(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
	}{
		{name: "empty", in: nil},
		{name: "ascii", in: []byte("hello skillset")},
		{name: "binary", in: []byte{0x00, 0xff, 0x10, 0xab}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sum := sha256.Sum256(tc.in)
			want := hex.EncodeToString(sum[:])
			if got := Digest(tc.in); got != want {
				t.Fatalf("Digest(%q) = %q, want %q", tc.in, got, want)
			}
		})
	}

	err := &ImportError{Code: "invalid_skill", Message: "bad skill", Detail: "name"}
	if err.Error() != "bad skill" {
		t.Fatalf("ImportError.Error() = %q, want %q", err.Error(), "bad skill")
	}
}

func TestPrintable(t *testing.T) {
	longASCII := strings.Repeat("a", 150)
	longUnicode := strings.Repeat("\u00e9", 130)

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain", in: "hello-world", want: "hello-world"},
		{name: "strips controls", in: "a\x00b\tc\nd\re\x1bf\x7fg", want: "abcdefg"},
		{name: "exact 120 runes", in: strings.Repeat("x", 120), want: strings.Repeat("x", 120)},
		{name: "truncates ascii to 120", in: longASCII, want: strings.Repeat("a", 120)},
		{name: "truncates multibyte runes to 120", in: longUnicode, want: strings.Repeat("\u00e9", 120)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Printable(tc.in)
			if got != tc.want {
				t.Fatalf("Printable() = %q (runes=%d), want %q (runes=%d)", got, utf8.RuneCountInString(got), tc.want, utf8.RuneCountInString(tc.want))
			}
			if !utf8.ValidString(got) {
				t.Fatalf("Printable() produced invalid UTF-8: %q", got)
			}
		})
	}
}

func TestParseYAML(t *testing.T) {
	deepNest := ""
	for i := 0; i <= MaxDepth+2; i++ {
		deepNest += strings.Repeat("  ", i) + "k:\n"
	}
	deepNest += strings.Repeat("  ", MaxDepth+3) + "v: 1\n"

	cases := []struct {
		name       string
		in         []byte
		wantErr    bool
		wantDetail string
	}{
		{
			name: "valid mapping with standard tags",
			in:   []byte("name: demo\ncount: 3\nratio: 1.5\nenabled: true\nempty: null\nlist:\n  - a\n  - b\n"),
		},
		{
			name:       "invalid utf8",
			in:         []byte{0xff, 0xfe},
			wantErr:    true,
			wantDetail: "YAML",
		},
		{
			name:       "nul byte",
			in:         []byte("name: a\x00b\n"),
			wantErr:    true,
			wantDetail: "YAML",
		},
		{
			name:       "oversized",
			in:         []byte("k: " + strings.Repeat("a", MaxSkillBytes)),
			wantErr:    true,
			wantDetail: "YAML",
		},
		{
			name:       "sequence root rejected",
			in:         []byte("- one\n- two\n"),
			wantErr:    true,
			wantDetail: "YAML",
		},
		{
			name:       "multiple documents rejected",
			in:         []byte("a: 1\n---\nb: 2\n"),
			wantErr:    true,
			wantDetail: "multiple YAML documents",
		},
		{
			name:       "anchor and alias rejected",
			in:         []byte("a: &ref foo\nb: *ref\n"),
			wantErr:    true,
			wantDetail: "YAML tags, aliases, duplicate keys or nesting",
		},
		{
			name:       "duplicate keys rejected",
			in:         []byte("a: one\na: two\n"),
			wantErr:    true,
			wantDetail: "YAML tags, aliases, duplicate keys or nesting",
		},
		{
			name:       "merge key rejected",
			in:         []byte("<<: {a: 1}\n"),
			wantErr:    true,
			wantDetail: "YAML tags, aliases, duplicate keys or nesting",
		},
		{
			name:       "non-string key rejected",
			in:         []byte("123: value\n"),
			wantErr:    true,
			wantDetail: "YAML tags, aliases, duplicate keys or nesting",
		},
		{
			name:       "exotic timestamp tag rejected",
			in:         []byte("when: 2026-01-02\n"),
			wantErr:    true,
			wantDetail: "YAML tags, aliases, duplicate keys or nesting",
		},
		{
			name:       "excessive nesting rejected",
			in:         []byte(deepNest),
			wantErr:    true,
			wantDetail: "YAML tags, aliases, duplicate keys or nesting",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, err := ParseYAML(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseYAML() succeeded, want error")
				}
				var ie *ImportError
				if !errors.As(err, &ie) {
					t.Fatalf("ParseYAML() error = %T, want *ImportError", err)
				}
				if ie.Code != "invalid_skill" || ie.Detail != tc.wantDetail {
					t.Fatalf("ImportError = %+v, want code=invalid_skill detail=%q", ie, tc.wantDetail)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseYAML() unexpected error: %v", err)
			}
			if root == nil {
				t.Fatal("ParseYAML() returned nil root")
			}
		})
	}
}

func TestParseInstruction(t *testing.T) {
	cases := []struct {
		name       string
		dir        string
		kind       string
		body       []byte
		wantErr    bool
		wantDetail string
		wantName   string
		wantDesc   string
		wantExts   []string
	}{
		{
			name:     "valid skill with metadata and extensions",
			dir:      "packs/my-skill",
			kind:     "",
			body:     []byte("---\r\nname: my-skill\r\ndescription: Helps review code.\r\nlicense: MIT\r\ncompatibility: claude\r\nmetadata:\r\n  team: core\r\ncustom-flag: true\r\n---\r\nBody text.\n"),
			wantName: "my-skill",
			wantDesc: "Helps review code.",
			wantExts: []string{"custom-flag"},
		},
		{
			name:     "valid agent",
			dir:      "agents/code-reviewer",
			kind:     "agent",
			body:     []byte("---\nname: code-reviewer\ndescription: Reviews pull requests.\n---\nInstructions.\n"),
			wantName: "code-reviewer",
			wantDesc: "Reviews pull requests.",
		},
		{
			name:     "command without frontmatter defaults to dir base",
			dir:      "commands/run-lint",
			kind:     "command",
			body:     []byte("Run the linter on changed files.\n"),
			wantName: "run-lint",
			wantDesc: "run-lint",
		},
		{
			name:     "rule without frontmatter detects file import",
			dir:      "rules/style-guide",
			kind:     "rule",
			body:     []byte("Follow @docs/style.md strictly.\n"),
			wantName: "style-guide",
			wantDesc: "style-guide",
			wantExts: []string{"file-import"},
		},
		{
			name:     "inline interpolation detected",
			dir:      "skills/dyn-inline",
			kind:     "",
			body:     []byte("---\nname: dyn-inline\ndescription: Dynamic command.\n---\nRun !`git status` now.\n"),
			wantName: "dyn-inline",
			wantDesc: "Dynamic command.",
			wantExts: []string{"dynamic-command-interpolation"},
		},
		{
			name:     "fenced interpolation detected",
			dir:      "skills/dyn-fence",
			kind:     "",
			body:     []byte("---\nname: dyn-fence\ndescription: Fenced command.\n---\n```!\necho hi\n```\n"),
			wantName: "dyn-fence",
			wantDesc: "Fenced command.",
			wantExts: []string{"dynamic-command-interpolation"},
		},
		{
			name:       "invalid utf8",
			dir:        "skills/bad",
			kind:       "",
			body:       []byte{0xff, 0xfe},
			wantErr:    true,
			wantDetail: "encoding/size",
		},
		{
			name:       "nul byte",
			dir:        "skills/bad",
			kind:       "",
			body:       []byte("---\nname: bad\ndescription: hi\x00\n---\n"),
			wantErr:    true,
			wantDetail: "encoding/size",
		},
		{
			name:       "missing frontmatter for skill",
			dir:        "skills/no-fm",
			kind:       "",
			body:       []byte("Plain markdown without frontmatter.\n"),
			wantErr:    true,
			wantDetail: "frontmatter",
		},
		{
			name:       "unclosed frontmatter",
			dir:        "skills/unclosed",
			kind:       "",
			body:       []byte("---\nname: unclosed\ndescription: missing fence\n"),
			wantErr:    true,
			wantDetail: "frontmatter",
		},
		{
			name:       "non-string name",
			dir:        "skills/123",
			kind:       "",
			body:       []byte("---\nname: 123\ndescription: numeric name\n---\n"),
			wantErr:    true,
			wantDetail: "name",
		},
		{
			name:       "non-mapping metadata",
			dir:        "skills/meta-bad",
			kind:       "",
			body:       []byte("---\nname: meta-bad\ndescription: bad meta\nmetadata: oops\n---\n"),
			wantErr:    true,
			wantDetail: "metadata",
		},
		{
			name:       "non-string metadata value",
			dir:        "skills/meta-val",
			kind:       "",
			body:       []byte("---\nname: meta-val\ndescription: bad meta val\nmetadata:\n  count: 42\n---\n"),
			wantErr:    true,
			wantDetail: "metadata",
		},
		{
			name:       "name mismatch with directory",
			dir:        "skills/dir-a",
			kind:       "",
			body:       []byte("---\nname: dir-b\ndescription: mismatch\n---\n"),
			wantErr:    true,
			wantDetail: "name/description/compatibility",
		},
		{
			name:       "non-kebab name",
			dir:        "skills/Bad_Name",
			kind:       "",
			body:       []byte("---\nname: Bad_Name\ndescription: bad format\n---\n"),
			wantErr:    true,
			wantDetail: "name/description/compatibility",
		},
		{
			name:       "blank description",
			dir:        "skills/blank-desc",
			kind:       "",
			body:       []byte("---\nname: blank-desc\ndescription: '   '\n---\n"),
			wantErr:    true,
			wantDetail: "name/description/compatibility",
		},
		{
			name:       "compatibility exceeds 500 runes",
			dir:        "skills/long-compat",
			kind:       "",
			body:       []byte("---\nname: long-compat\ndescription: ok\ncompatibility: " + strings.Repeat("c", 501) + "\n---\n"),
			wantErr:    true,
			wantDetail: "name/description/compatibility",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inst, err := ParseInstruction(tc.dir, tc.body, tc.kind)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseInstruction() succeeded, want error")
				}
				var ie *ImportError
				if !errors.As(err, &ie) {
					t.Fatalf("ParseInstruction() error = %T, want *ImportError", err)
				}
				if ie.Detail != tc.wantDetail {
					t.Fatalf("ImportError.Detail = %q, want %q", ie.Detail, tc.wantDetail)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseInstruction() unexpected error: %v", err)
			}
			if inst.Name != tc.wantName || inst.Description != tc.wantDesc {
				t.Fatalf("got Name=%q Desc=%q, want Name=%q Desc=%q", inst.Name, inst.Description, tc.wantName, tc.wantDesc)
			}
			if inst.SkillDigest != Digest(tc.body) {
				t.Fatalf("SkillDigest = %q, want %q", inst.SkillDigest, Digest(tc.body))
			}
			if len(inst.Extensions) != len(tc.wantExts) {
				t.Fatalf("Extensions = %v, want %v", inst.Extensions, tc.wantExts)
			}
			for i := range tc.wantExts {
				if inst.Extensions[i] != tc.wantExts[i] {
					t.Fatalf("Extensions[%d] = %q, want %q", i, inst.Extensions[i], tc.wantExts[i])
				}
			}
		})
	}
}

func TestParseDetectedSkill(t *testing.T) {
	body := []byte("---\nname: audit-check\ndescription: Audits configs.\n---\nSteps.\n")
	got, err := ParseDetectedSkill("skills/audit-check", body)
	if err != nil {
		t.Fatalf("ParseDetectedSkill() unexpected error: %v", err)
	}
	if got.Name != "audit-check" || got.Description != "Audits configs." || got.Hash != Digest(body) {
		t.Fatalf("ParseDetectedSkill() = %+v", got)
	}

	if _, err := ParseDetectedSkill("skills/audit-check", []byte("no frontmatter")); err == nil {
		t.Fatal("ParseDetectedSkill() with invalid body succeeded, want error")
	}
}

func TestUnifiedTextDiff(t *testing.T) {
	cases := []struct {
		name        string
		path        string
		oldBody     []byte
		newBody     []byte
		hadOld      bool
		hasNew      bool
		budget      int
		wantOmitted string
		wantSubs    []string
	}{
		{
			name:        "zero budget returns limit",
			path:        "a.txt",
			oldBody:     []byte("a\n"),
			newBody:     []byte("b\n"),
			hadOld:      true,
			hasNew:      true,
			budget:      0,
			wantOmitted: "limit",
		},
		{
			name:        "oversized file returns too_large",
			path:        "big.txt",
			oldBody:     make([]byte, MaxDiffFileBytes+1),
			newBody:     []byte("ok\n"),
			hadOld:      true,
			hasNew:      true,
			budget:      MaxDiffTotalBytes,
			wantOmitted: "too_large",
		},
		{
			name:        "nul byte returns binary",
			path:        "bin.dat",
			oldBody:     []byte("abc\x00def"),
			newBody:     []byte("abc"),
			hadOld:      true,
			hasNew:      true,
			budget:      MaxDiffTotalBytes,
			wantOmitted: "binary",
		},
		{
			name:        "invalid utf8 returns binary",
			path:        "bin.dat",
			oldBody:     []byte("ok\n"),
			newBody:     []byte{0xff, 0xfe},
			hadOld:      true,
			hasNew:      true,
			budget:      MaxDiffTotalBytes,
			wantOmitted: "binary",
		},
		{
			name:     "new file uses /dev/null old header",
			path:     "SKILL.md",
			oldBody:  nil,
			newBody:  []byte("line1\nline2\n"),
			hadOld:   false,
			hasNew:   true,
			budget:   MaxDiffTotalBytes,
			wantSubs: []string{"--- /dev/null\n+++ b/SKILL.md\n", "@@ -0,0 +1,2 @@\n", "+line1\n", "+line2\n"},
		},
		{
			name:     "deleted file uses /dev/null new header",
			path:     "SKILL.md",
			oldBody:  []byte("gone\n"),
			newBody:  nil,
			hadOld:   true,
			hasNew:   false,
			budget:   MaxDiffTotalBytes,
			wantSubs: []string{"--- a/SKILL.md\n+++ /dev/null\n", "@@ -1,1 +0,0 @@\n", "-gone\n"},
		},
		{
			name:     "modification without trailing newline",
			path:     "note.txt",
			oldBody:  []byte("hello"),
			newBody:  []byte("world"),
			hadOld:   true,
			hasNew:   true,
			budget:   MaxDiffTotalBytes,
			wantSubs: []string{"-hello\n\\ No newline at end of file\n", "+world\n\\ No newline at end of file\n"},
		},
		{
			name:     "separated changes produce two hunks",
			path:     "multi.txt",
			oldBody:  []byte("1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n"),
			newBody:  []byte("1x\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12y\n"),
			hadOld:   true,
			hasNew:   true,
			budget:   MaxDiffTotalBytes,
			wantSubs: []string{"@@ -1,4 +1,4 @@\n", "@@ -9,4 +9,4 @@\n", "-1\n", "+1x\n", "-12\n", "+12y\n"},
		},
		{
			name:        "diff larger than remaining budget returns limit",
			path:        "small-budget.txt",
			oldBody:     []byte("old line\n"),
			newBody:     []byte("new line\n"),
			hadOld:      true,
			hasNew:      true,
			budget:      10,
			wantOmitted: "limit",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			budget := tc.budget
			diff, omitted := UnifiedTextDiff(tc.path, tc.oldBody, tc.newBody, tc.hadOld, tc.hasNew, &budget)
			if omitted != tc.wantOmitted {
				t.Fatalf("omitted = %q, want %q (diff=%q)", omitted, tc.wantOmitted, diff)
			}
			if tc.wantOmitted != "" {
				if diff != "" {
					t.Fatalf("diff = %q, want empty when omitted=%q", diff, tc.wantOmitted)
				}
				return
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(diff, sub) {
					t.Fatalf("diff missing %q:\n%s", sub, diff)
				}
			}
			if budget != tc.budget-len(diff) {
				t.Fatalf("remaining budget = %d, want %d", budget, tc.budget-len(diff))
			}
		})
	}
}
