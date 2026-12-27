// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package termrender

import (
	"bytes"
	"strings"
	"testing"
)

func TestSafeStripsControlAndEscapeSequences(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain printable text fast path",
			in:   "hello world 123!",
			want: "hello world 123!",
		},
		{
			name: "preserves newline and tab",
			in:   "line1\n\tline2",
			want: "line1\n\tline2",
		},
		{
			name: "strips C0 controls except newline and tab",
			in:   "a\x00b\x07c\x08d\re",
			want: "abcde",
		},
		{
			name: "strips DEL and C1 controls",
			in:   "ok\x7f\u0080\u0085\u009fend",
			want: "okend",
		},
		{
			name: "strips CSI SGR and cursor sequences",
			in:   "\x1b[31mred\x1b[0m and \x1b[2Jclear",
			want: "red and clear",
		},
		{
			name: "strips OSC 52 clipboard sequence terminated by BEL",
			in:   "before\x1b]52;c;cGF5bG9hZA==\x07after",
			want: "beforeafter",
		},
		{
			name: "strips OSC sequence terminated by ST",
			in:   "before\x1b]0;window title\x1b\\after",
			want: "beforeafter",
		},
		{
			name: "strips DCS PM APC SOS sequences",
			in:   "a\x1bPdcs\x1b\\b\x1b^pm\x1b\\c\x1b_apc\x1b\\d\x1bXsos\x07e",
			want: "abcde",
		},
		{
			name: "strips 2-byte escape sequence",
			in:   "left\x1bMright",
			want: "leftright",
		},
		{
			name: "handles trailing bare ESC",
			in:   "tail\x1b",
			want: "tail",
		},
		{
			name: "handles unterminated CSI and OSC",
			in:   "x\x1b[31",
			want: "x",
		},
		{
			name: "handles unterminated OSC to end of string",
			in:   "x\x1b]52;c;unterminated",
			want: "x",
		},
		{
			name: "preserves UTF-8 text alongside stripped controls",
			in:   "caf\u00e9\x1b[32m✓\x1b[0m\x00",
			want: "caf\u00e9✓",
		},
		{
			name: "strips bidirectional controls and line separators",
			in:   "a\u061cb\u200ec\u200fd\u202ee\u2066f\u2069g\u2028h\u2029i",
			want: "abcdefghi",
		},
		{
			name: "keeps the joiners that spell a name",
			in:   "a\u200cb\u200dc\u202e",
			want: "a\u200cb\u200dc",
		},
		{
			name: "replaces a byte that is not UTF-8",
			in:   "x\x9by",
			want: "x\ufffdy",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Safe(tc.in); got != tc.want {
				t.Errorf("Safe(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// Visible removes nothing: what a terminal would act on is written as its escape.
func TestVisibleWritesWhatATerminalActsOnAsItsEscape(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"plain text, newline and tab", "caf\u00e9 ✓\n\tdone", "caf\u00e9 ✓\n\tdone"},
		{"C0 controls and DEL", "a\x00b\x07c\rd\x7fe", `a\x00b\ac\rd\x7fe`},
		{"an escape sequence", "\x1b[2Jgone\x1b]52;c;eA==\x07", `\x1b[2Jgone\x1b]52;c;eA==\a`},
		{"C1 controls", "a\u009b31mb", `a\u009b31mb`},
		{"bidirectional controls", "a\u061cb\u200ec\u202ed\u2066e", `a\u061cb\u200ec\u202ed\u2066e`},
		{"line separators", "a\u2028b\u2029c", `a\u2028b\u2029c`},
		{"bytes that are not UTF-8", "x\x9by\xff", `x\x9by\xff`},
		{"a replacement character that was there", "a\ufffdb", "a\ufffdb"},
		{"joiners that spell a name", "a\u200cb\u200dc", "a\u200cb\u200dc"},
	} {
		if got := Visible(tc.in); got != tc.want {
			t.Errorf("%s: Visible(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestStripANSIEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "CSI SGR stripped",
			in:   "\x1b[32mok\x1b[0m",
			want: "ok",
		},
		{
			name: "OSC BEL stripped",
			in:   "a\x1b]8;;https://example.invalid\x07link\x1b]8;;\x07b",
			want: "alinkb",
		},
		{
			name: "OSC ST stripped",
			in:   "a\x1b]0;title\x1b\\b",
			want: "ab",
		},
		{
			name: "incomplete CSI preserved",
			in:   "a\x1b[31",
			want: "a\x1b[31",
		},
		{
			name: "trailing bare ESC preserved",
			in:   "a\x1b",
			want: "a\x1b",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripANSI(tc.in); got != tc.want {
				t.Errorf("StripANSI(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestResolveWidthAndNoColorRequested(t *testing.T) {
	env := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	widthCases := []struct {
		name string
		env  map[string]string
		term bool
		want int
	}{
		{"valid COLUMNS on pipe", map[string]string{"COLUMNS": "120"}, false, 120},
		{"padded COLUMNS", map[string]string{"COLUMNS": "  96  "}, true, 96},
		{"zero COLUMNS falls back on terminal", map[string]string{"COLUMNS": "0"}, true, defaultWidth},
		{"negative COLUMNS falls back on pipe", map[string]string{"COLUMNS": "-5"}, false, 0},
		{"non-numeric COLUMNS falls back on terminal", map[string]string{"COLUMNS": "wide"}, true, defaultWidth},
		{"unset COLUMNS on terminal", nil, true, defaultWidth},
		{"unset COLUMNS on pipe", nil, false, 0},
	}
	for _, tc := range widthCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveWidth(env(tc.env), tc.term); got != tc.want {
				t.Errorf("resolveWidth() = %d, want %d", got, tc.want)
			}
		})
	}

	if noColorRequested(env(nil)) {
		t.Error("noColorRequested(unset) = true, want false")
	}
	if !noColorRequested(env(map[string]string{"NO_COLOR": ""})) {
		t.Error("noColorRequested(empty string) = false, want true")
	}
	if !noColorRequested(env(map[string]string{"NO_COLOR": "1"})) {
		t.Error("noColorRequested(1) = false, want true")
	}
}

func TestStatusTokenAndRoleWord(t *testing.T) {
	cases := []struct {
		role      Role
		wantToken string
		wantWord  string
	}{
		{RoleOK, "[ok]", "ok"},
		{RoleWarn, "[warn]", "warn"},
		{RoleFail, "[fail]", "fail"},
		{RoleNone, "[--]", "unmeasured"},
		{RoleMuted, "[--]", "unmeasured"},
		{Role(99), "[--]", "unmeasured"},
	}

	for _, tc := range cases {
		if got := StatusToken(tc.role); got != tc.wantToken {
			t.Errorf("StatusToken(%d) = %q, want %q", tc.role, got, tc.wantToken)
		}
		if got := roleWord(tc.role); got != tc.wantWord {
			t.Errorf("roleWord(%d) = %q, want %q", tc.role, got, tc.wantWord)
		}
	}
}

func TestRendererHelpersLineBlankNextPaintAndAccessors(t *testing.T) {
	var buf bytes.Buffer
	colorOn := true
	r := New(&buf, Options{Color: &colorOn, Width: 100})

	if !r.Color() {
		t.Error("Color() = false, want true")
	}
	if r.Width() != 100 {
		t.Errorf("Width() = %d, want 100", r.Width())
	}
	if r.Writer() != &buf {
		t.Error("Writer() did not return underlying writer")
	}

	// Paint edge cases: empty string, RoleNone, unknown Role, valid Role.
	if got := r.Paint("", RoleOK); got != "" {
		t.Errorf("Paint empty = %q, want empty", got)
	}
	if got := r.Paint("plain", RoleNone); got != "plain" {
		t.Errorf("Paint RoleNone = %q, want plain", got)
	}
	if got := r.Paint("plain", Role(99)); got != "plain" {
		t.Errorf("Paint unknown Role = %q, want plain", got)
	}
	if got := r.Paint("good", RoleOK); got != "\x1b[32mgood\x1b[0m" {
		t.Errorf("Paint RoleOK = %q, want SGR-wrapped good", got)
	}

	// Line trims trailing spaces/tabs; Blank writes empty line; Next skips blank command.
	r.Line("hello   \t ")
	r.Blank()
	r.Next("   ")
	r.Next("olivares doctor")

	want := "hello\n\n\x1b[2mnext:\x1b[0m olivares doctor\n"
	if buf.String() != want {
		t.Errorf("output = %q, want %q", buf.String(), want)
	}
	if !strings.Contains(StripANSI(buf.String()), "next: olivares doctor") {
		t.Errorf("StripANSI missing plain next line: %q", StripANSI(buf.String()))
	}
}
