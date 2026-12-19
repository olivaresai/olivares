// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package tui

import (
	"bufio"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestReadKeyCoverage(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantKind keyKind
		wantRune rune
		wantEOF  bool
	}{
		{name: "empty eof", input: "", wantEOF: true},
		{name: "ctrl-c", input: "\x03", wantKind: keyCtrlC},
		{name: "ctrl-d", input: "\x04", wantKind: keyCtrlD},
		{name: "backspace 0x08", input: "\x08", wantKind: keyBackspace},
		{name: "backspace 0x7f", input: "\x7f", wantKind: keyBackspace},
		{name: "tab", input: "\x09", wantKind: keyTab},
		{name: "ctrl-o", input: "\x0f", wantKind: keyCtrlO},
		{name: "ctrl-t", input: "\x14", wantKind: keyCtrlT},
		{name: "enter cr", input: "\r", wantKind: keyEnter},
		{name: "enter lf", input: "\n", wantKind: keyEnter},
		{name: "ascii rune", input: "a", wantKind: keyRune, wantRune: 'a'},
		{name: "utf8 2-byte rune", input: "\u00e9", wantKind: keyRune, wantRune: '\u00e9'},
		{name: "utf8 3-byte rune", input: "€", wantKind: keyRune, wantRune: '€'},
		{name: "utf8 4-byte rune", input: "🚀", wantKind: keyRune, wantRune: '🚀'},
		{name: "lone esc", input: "\x1b", wantKind: keyEsc},
		{name: "alt-enter cr", input: "\x1b\r", wantKind: keyAltEnter},
		{name: "alt-enter lf", input: "\x1b\n", wantKind: keyAltEnter},
		{name: "esc unknown byte", input: "\x1bx", wantKind: keyEsc},
		{name: "csi up", input: "\x1b[A", wantKind: keyUp},
		{name: "csi down", input: "\x1b[B", wantKind: keyDown},
		{name: "csi right", input: "\x1b[C", wantKind: keyRight},
		{name: "csi left", input: "\x1b[D", wantKind: keyLeft},
		{name: "csi shift-tab", input: "\x1b[Z", wantKind: keyShiftTab},
		{name: "csi paste start", input: "\x1b[200~", wantKind: keyPasteStart},
		{name: "csi paste end", input: "\x1b[201~", wantKind: keyPasteEnd},
		{name: "csi unknown tilde", input: "\x1b[5~", wantKind: keyNone},
		{name: "csi unknown final", input: "\x1b[H", wantKind: keyNone},
		{name: "csi invalid control byte", input: "\x1b[\x01", wantKind: keyNone},
		{name: "csi truncated", input: "\x1b[", wantKind: keyNone},
		{name: "csi truncated mid-params", input: "\x1b[1;5", wantKind: keyNone},
		{name: "csi overlong exceeds bound", input: "\x1b[" + strings.Repeat("0", maxCSIBytes+2) + "A", wantKind: keyNone},
		{name: "ss3 up", input: "\x1bOA", wantKind: keyUp},
		{name: "ss3 down", input: "\x1bOB", wantKind: keyDown},
		{name: "ss3 right", input: "\x1bOC", wantKind: keyRight},
		{name: "ss3 left", input: "\x1bOD", wantKind: keyLeft},
		{name: "ss3 unknown", input: "\x1bOP", wantKind: keyNone},
		{name: "ss3 truncated", input: "\x1bO", wantKind: keyNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := bufio.NewReader(strings.NewReader(tc.input))
			got, err := readKey(r, -1)
			if tc.wantEOF {
				if !errors.Is(err, io.EOF) {
					t.Fatalf("readKey(%q) err = %v, want io.EOF", tc.input, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("readKey(%q) unexpected err = %v", tc.input, err)
			}
			if got.kind != tc.wantKind || got.rune != tc.wantRune {
				t.Fatalf("readKey(%q) = {kind:%v rune:%q}, want {kind:%v rune:%q}", tc.input, got.kind, got.rune, tc.wantKind, tc.wantRune)
			}
		})
	}
}

func TestListWidgetCoverage(t *testing.T) {
	var l List
	if _, ok := l.Selected(); ok {
		t.Fatal("empty List.Selected() = true, want false")
	}
	l.Move(3)
	if l.Cursor() != 0 || l.Len() != 0 {
		t.Fatalf("empty List after Move: cursor=%d len=%d, want 0, 0", l.Cursor(), l.Len())
	}
	if start, rows := l.Window(5); start != 0 || rows != nil {
		t.Fatalf("empty List.Window(5) = (%d, %v), want (0, nil)", start, rows)
	}

	items := []MenuItem{
		{Label: "one"},
		{Label: "two"},
		{Label: "three"},
		{Label: "four"},
		{Label: "five"},
	}
	l.SetItems(items)
	if l.Len() != 5 || l.Cursor() != 0 {
		t.Fatalf("after SetItems: len=%d cursor=%d, want 5, 0", l.Len(), l.Cursor())
	}
	if start, rows := l.Window(0); start != 0 || rows != nil {
		t.Fatalf("Window(0) = (%d, %v), want (0, nil)", start, rows)
	}

	l.Move(3)
	if l.Cursor() != 3 {
		t.Fatalf("Cursor() = %d, want 3", l.Cursor())
	}
	sel, ok := l.Selected()
	if !ok || sel.Label != "four" {
		t.Fatalf("Selected() = (%+v, %v), want four", sel, ok)
	}

	start, rows := l.Window(2)
	if start != 2 || len(rows) != 2 || rows[0].Label != "three" || rows[1].Label != "four" {
		t.Fatalf("Window(2) at cursor 3 = (%d, %+v), want start=2 [three four]", start, rows)
	}

	l.Move(100)
	if l.Cursor() != 4 {
		t.Fatalf("Cursor() clamped high = %d, want 4", l.Cursor())
	}
	l.Move(-100)
	if l.Cursor() != 0 {
		t.Fatalf("Cursor() clamped low = %d, want 0", l.Cursor())
	}
	start, rows = l.Window(10)
	if start != 0 || len(rows) != 5 {
		t.Fatalf("Window(10) = (%d, len=%d), want (0, 5)", start, len(rows))
	}

	// Shrinking items clamps cursor and offset.
	l.Move(4)
	l.Window(2)
	l.SetItems(items[:2])
	if l.Cursor() != 1 {
		t.Fatalf("Cursor() after shrink = %d, want 1", l.Cursor())
	}
}

func TestIsTextCoverage(t *testing.T) {
	cases := []struct {
		name string
		r    rune
		want bool
	}{
		{name: "space", r: ' ', want: true},
		{name: "ascii letter", r: 'Z', want: true},
		{name: "tilde", r: '~', want: true},
		{name: "nul control", r: 0x00, want: false},
		{name: "esc control", r: 0x1b, want: false},
		{name: "del", r: 0x7f, want: false},
		{name: "c1 start", r: 0x80, want: false},
		{name: "c1 end", r: 0x9f, want: false},
		{name: "nbsp after c1", r: 0xa0, want: true},
		{name: "accented rune", r: '\u00f1', want: true},
		{name: "emoji", r: '✓', want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isText(tc.r); got != tc.want {
				t.Fatalf("isText(%U) = %v, want %v", tc.r, got, tc.want)
			}
		})
	}
}

func TestFormWidgetCoverage(t *testing.T) {
	var f Form
	// Empty form operations must be safe no-ops.
	f.Next()
	f.Prev()
	f.SetFocus(0)
	f.Cycle(1)
	f.SetValue("ignored")
	f.Insert('x')
	f.Backspace()
	if f.Len() != 0 || f.Value() != "" || len(f.Values()) != 0 {
		t.Fatalf("empty form state unexpected: len=%d val=%q", f.Len(), f.Value())
	}

	f.SetFields([]Field{
		{Label: "Name", Value: "ab"},
		{Label: "Mode", Value: "fast", Choices: []string{"fast", "safe", "strict"}},
		{Label: "Token", Value: "sec", Secret: true},
	})
	if f.Len() != 3 || f.Focus() != 0 || f.Value() != "ab" {
		t.Fatalf("initial form state: len=%d focus=%d val=%q", f.Len(), f.Focus(), f.Value())
	}

	// Insert and Backspace on editable field, including multi-byte rune.
	f.Insert('\u00e9')
	if f.Value() != "ab\u00e9" {
		t.Fatalf("after Insert = %q, want ab\u00e9", f.Value())
	}
	f.Backspace()
	if f.Value() != "ab" {
		t.Fatalf("after Backspace = %q, want ab", f.Value())
	}
	// Cycle on non-choice field is a no-op.
	f.Cycle(1)
	if f.Value() != "ab" {
		t.Fatalf("Cycle on text field changed value to %q", f.Value())
	}

	// Move to choice field; Insert/Backspace are ignored, Cycle wraps both ways.
	f.Next()
	if f.Focus() != 1 {
		t.Fatalf("Focus after Next = %d, want 1", f.Focus())
	}
	f.Insert('z')
	f.Backspace()
	if f.Value() != "fast" {
		t.Fatalf("choice field mutated by typing: %q", f.Value())
	}
	f.Cycle(-1)
	if f.Value() != "strict" {
		t.Fatalf("Cycle(-1) = %q, want strict", f.Value())
	}
	f.Cycle(1)
	if f.Value() != "fast" {
		t.Fatalf("Cycle(1) = %q, want fast", f.Value())
	}

	// Focus wraparound and out-of-bounds SetFocus.
	f.Next()
	f.Next()
	if f.Focus() != 0 {
		t.Fatalf("Next wraparound = %d, want 0", f.Focus())
	}
	f.Prev()
	if f.Focus() != 2 {
		t.Fatalf("Prev wraparound = %d, want 2", f.Focus())
	}
	f.SetFocus(-1)
	f.SetFocus(99)
	if f.Focus() != 2 {
		t.Fatalf("out-of-bounds SetFocus changed focus to %d", f.Focus())
	}
	f.SetValue("updated")
	wantValues := []string{"ab", "fast", "updated"}
	if got := f.Values(); !slices.Equal(got, wantValues) {
		t.Fatalf("Values() = %v, want %v", got, wantValues)
	}
}

func TestPaneAndTextHelpersCoverage(t *testing.T) {
	var p Pane
	if got := p.Visible(3); got != nil {
		t.Fatalf("empty Pane.Visible = %v, want nil", got)
	}
	p.SetLines([]string{"L1", "L2", "L3", "L4", "L5"})
	if got := p.Visible(0); got != nil {
		t.Fatalf("Pane.Visible(0) = %v, want nil", got)
	}
	p.Scroll(2, 3)
	if p.Offset() != 2 {
		t.Fatalf("Pane.Offset() = %d, want 2", p.Offset())
	}
	if got := p.Visible(3); !slices.Equal(got, []string{"L3", "L4", "L5"}) {
		t.Fatalf("Pane.Visible(3) = %v, want [L3 L4 L5]", got)
	}
	p.Scroll(50, 3)
	if p.Offset() != 2 {
		t.Fatalf("Pane.Offset() clamped high = %d, want 2", p.Offset())
	}
	p.Scroll(-50, 3)
	if p.Offset() != 0 {
		t.Fatalf("Pane.Offset() clamped low = %d, want 0", p.Offset())
	}

	statusCases := []struct {
		name  string
		line  StatusLine
		width int
		want  string
	}{
		{name: "zero width", line: StatusLine{Left: "a", Right: "b"}, width: 0, want: ""},
		{name: "left only clipped", line: StatusLine{Left: "abcdef"}, width: 4, want: "abcd"},
		{name: "left and right fit", line: StatusLine{Left: "L", Right: "R"}, width: 5, want: "L   R"},
		{name: "left and right tight fallback", line: StatusLine{Left: "Left", Right: "Right"}, width: 7, want: "Left  R"},
	}
	for _, tc := range statusCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.line.Render(tc.width); got != tc.want {
				t.Fatalf("StatusLine.Render(%d) = %q, want %q", tc.width, got, tc.want)
			}
		})
	}

	if got := clip("hello", 0); got != "" {
		t.Fatalf("clip(0) = %q, want empty", got)
	}
	if got := clip("caf\u00e9!", 4); got != "caf\u00e9" {
		t.Fatalf("clip(caf\u00e9!, 4) = %q, want caf\u00e9", got)
	}
	if got := entryRows("abc", 0); got != 1 {
		t.Fatalf("entryRows(width=0) = %d, want 1", got)
	}
	if got := entryRows("\x1b[31mabcdef\x1b[0m", 4); got != 2 {
		t.Fatalf("entryRows(ANSI 6 runes, width 4) = %d, want 2", got)
	}
	if got := padRight("hi", 5); got != "hi   " {
		t.Fatalf("padRight = %q, want %q", got, "hi   ")
	}
	if got := padRight("toolong", 3); got != "toolong" {
		t.Fatalf("padRight no-trunc = %q, want toolong", got)
	}
}

func TestPanelHelpersCoverage(t *testing.T) {
	wrapCases := []struct {
		name  string
		text  string
		width int
		want  []string
	}{
		{name: "fits in width", text: "short line", width: 20, want: []string{"short line"}},
		{name: "wraps preserving indent", text: "  one two three four", width: 10, want: []string{"  one two", "  three", "  four"}},
		{name: "overlong word stays whole", text: "  see https://example.com/very/long/path now", width: 12, want: []string{"  see", "  https://example.com/very/long/path", "  now"}},
	}
	for _, tc := range wrapCases {
		t.Run(tc.name, func(t *testing.T) {
			got := wrapWords(tc.text, tc.width)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("wrapWords(%q, %d) = %#v, want %#v", tc.text, tc.width, got, tc.want)
			}
		})
	}

	p := &Panel{}
	p.SetFields([]Field{
		{Label: "User", Value: "alice"},
		{Label: "Secret", Value: "abcd", Secret: true},
		{Label: "Mode", Value: "auto", Choices: []string{"auto", "manual"}},
	})
	if row := p.fieldRow(p.form.fields[0], true); !strings.Contains(row, "▸ ") || !strings.HasSuffix(row, "alice_") {
		t.Fatalf("focused text fieldRow = %q", row)
	}
	if row := p.fieldRow(p.form.fields[1], true); !strings.Contains(row, "hidden · 4 characters") {
		t.Fatalf("secret fieldRow = %q", row)
	}
	if row := p.fieldRow(p.form.fields[2], true); !strings.Contains(row, "‹ auto ›") {
		t.Fatalf("focused choice fieldRow = %q", row)
	}
	if row := p.fieldRow(p.form.fields[2], false); strings.Contains(row, "‹") || !strings.Contains(row, "auto") {
		t.Fatalf("unfocused choice fieldRow = %q", row)
	}

	p.Focus(2)
	if sl := p.statusLine(); sl.Left != "Esc back" || sl.Right != "←→ change  Enter next  Esc cancel" {
		t.Fatalf("choice statusLine = %+v", sl)
	}
	p.Focus(0)
	p.Command = "olivares status"
	if sl := p.statusLine(); sl.Left != "= olivares status" || sl.Right != "Enter next  Esc cancel" {
		t.Fatalf("text field statusLine = %+v", sl)
	}
	p.Busy = true
	if sl := p.statusLine(); sl.Right != "Esc leave" {
		t.Fatalf("busy without cancel statusLine = %+v", sl)
	}
	p.Cancel = func() {}
	if sl := p.statusLine(); sl.Right != "Ctrl-C cancel" {
		t.Fatalf("busy with cancel statusLine = %+v", sl)
	}
	p.ClearFields()
	if got := p.Values(); !slices.Equal(got, []string{"", "", ""}) {
		t.Fatalf("Values() after ClearFields = %v, want empty strings", got)
	}
}
