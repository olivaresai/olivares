// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package tui

import (
	"bufio"
	"io"
	"strings"
	"testing"
)

func p43MenuItems(labels ...string) []MenuItem {
	items := make([]MenuItem, len(labels))
	for i, lbl := range labels {
		items[i] = MenuItem{Label: lbl}
	}
	return items
}

func TestListNavigationClampingAndWindowP43(t *testing.T) {
	t.Parallel()
	var l List
	if _, ok := l.Selected(); ok {
		t.Fatal("empty list should have no selected item")
	}
	l.Move(5)
	if l.Cursor() != 0 || l.Len() != 0 {
		t.Fatalf("empty Move changed cursor=%d len=%d", l.Cursor(), l.Len())
	}
	if start, rows := l.Window(3); start != 0 || rows != nil {
		t.Fatalf("empty Window = (%d, %v), want (0, nil)", start, rows)
	}

	l.SetItems(p43MenuItems("a", "b", "c", "d", "e"))
	if start, rows := l.Window(0); start != 0 || rows != nil {
		t.Fatalf("zero-height Window = (%d, %v), want (0, nil)", start, rows)
	}

	l.Move(10)
	if l.Cursor() != 4 {
		t.Fatalf("cursor = %d, want 4", l.Cursor())
	}
	start, rows := l.Window(2)
	if start != 3 || len(rows) != 2 || rows[0].Label != "d" || rows[1].Label != "e" {
		t.Fatalf("Window(2) at bottom = (%d, %+v)", start, rows)
	}

	l.Move(-3)
	start, rows = l.Window(2)
	if l.Cursor() != 1 || start != 1 || rows[0].Label != "b" {
		t.Fatalf("after Move(-3): cursor=%d start=%d rows=%+v", l.Cursor(), start, rows)
	}

	l.SetItems(p43MenuItems("only"))
	sel, ok := l.Selected()
	if !ok || l.Cursor() != 0 || sel.Label != "only" {
		t.Fatalf("after shrink: cursor=%d sel=%+v ok=%t", l.Cursor(), sel, ok)
	}
}

func TestFormFocusEditingChoicesAndUTF8P43(t *testing.T) {
	t.Parallel()
	var f Form
	f.Next()
	f.Prev()
	f.Cycle(1)
	f.Insert('x')
	f.Backspace()
	if f.Value() != "" || f.Len() != 0 {
		t.Fatalf("empty form mutated: val=%q len=%d", f.Value(), f.Len())
	}

	f.SetFields([]Field{
		{Label: "Name", Value: "a"},
		{Label: "Mode", Value: "fast", Choices: []string{"fast", "safe", "strict"}},
		{Label: "Token", Secret: true},
	})
	f.Insert('\u00e9')
	if f.Value() != "a\u00e9" {
		t.Fatalf("after Insert: %q, want %q", f.Value(), "a\u00e9")
	}
	f.Backspace()
	if f.Value() != "a" {
		t.Fatalf("after UTF-8 Backspace: %q, want %q", f.Value(), "a")
	}

	f.Next()
	f.Insert('z') // ignored on Choices field
	if f.Value() != "fast" {
		t.Fatalf("choice field allowed typing: %q", f.Value())
	}
	f.Cycle(1)
	if f.Value() != "safe" {
		t.Fatalf("Cycle(+1) = %q, want safe", f.Value())
	}
	f.Cycle(-2)
	if f.Value() != "strict" {
		t.Fatalf("Cycle(-2) wrap = %q, want strict", f.Value())
	}

	f.SetFocus(99) // out of bounds ignored
	if f.Focus() != 1 {
		t.Fatalf("out-of-range SetFocus changed focus to %d", f.Focus())
	}
	f.Prev()
	f.Prev() // wraps to index 2
	if f.Focus() != 2 {
		t.Fatalf("Prev wrap focus = %d, want 2", f.Focus())
	}
	f.SetValue("secret-val")
	vals := f.Values()
	if len(vals) != 3 || vals[0] != "a" || vals[1] != "strict" || vals[2] != "secret-val" {
		t.Fatalf("Values() = %#v", vals)
	}
}

func TestPaneScrollingAndClampingP43(t *testing.T) {
	t.Parallel()
	var p Pane
	if vis := p.Visible(3); vis != nil {
		t.Fatalf("empty Pane.Visible = %v, want nil", vis)
	}
	p.SetLines([]string{"l0", "l1", "l2", "l3", "l4"})
	if vis := p.Visible(0); vis != nil {
		t.Fatalf("zero-height Pane.Visible = %v, want nil", vis)
	}
	p.Scroll(10, 2)
	if p.Offset() != 3 {
		t.Fatalf("clamped bottom offset = %d, want 3", p.Offset())
	}
	vis := p.Visible(2)
	if len(vis) != 2 || vis[0] != "l3" || vis[1] != "l4" {
		t.Fatalf("Visible(2) at bottom = %#v", vis)
	}
	p.Scroll(-10, 2)
	if p.Offset() != 0 {
		t.Fatalf("clamped top offset = %d, want 0", p.Offset())
	}
	if all := p.Visible(10); len(all) != 5 {
		t.Fatalf("Visible(10) len = %d, want 5", len(all))
	}
}

func TestStatusLineAndTextHelpersP43(t *testing.T) {
	t.Parallel()
	if got := (StatusLine{Left: "abc", Right: "xyz"}).Render(0); got != "" {
		t.Fatalf("Render(0) = %q, want empty", got)
	}
	if got := (StatusLine{Left: "abcdef"}).Render(4); got != "abcd" {
		t.Fatalf("left-only Render(4) = %q, want abcd", got)
	}
	if got := (StatusLine{Left: "L", Right: "R"}).Render(5); got != "L   R" {
		t.Fatalf("spaced Render(5) = %q, want %q", got, "L   R")
	}
	if got := (StatusLine{Left: "LEFT", Right: "RIGHT"}).Render(6); got != "LEFT  " {
		t.Fatalf("tight Render(6) = %q, want %q", got, "LEFT  ")
	}

	if isText('\x1b') || isText(0x7f) || isText(0x85) {
		t.Fatal("control runes must not be classified as text")
	}
	if !isText(' ') || !isText('A') || !isText('\u00f1') {
		t.Fatal("printable ASCII and Unicode runes must be classified as text")
	}
	if got := padRight("hi", 5); got != "hi   " {
		t.Fatalf("padRight = %q", got)
	}
	if got := entryRows("\x1b[31m123456\x1b[0m", 4); got != 2 {
		t.Fatalf("entryRows with ANSI = %d, want 2", got)
	}
	if got := entryRows("abc", 0); got != 1 {
		t.Fatalf("entryRows width 0 = %d, want 1", got)
	}
}

func TestReadKeyControlSequencesAndUTF8P43(t *testing.T) {
	t.Parallel()
	stream := strings.Join([]string{
		"\x03",      // Ctrl-C
		"\x04",      // Ctrl-D
		"\x08",      // Backspace
		"\x7f",      // DEL Backspace
		"\x09",      // Tab
		"\x0f",      // Ctrl-O
		"\x14",      // Ctrl-T
		"\r",        // Enter
		"\x1b\n",    // Alt-Enter
		"\x1b[A",    // Up
		"\x1b[B",    // Down
		"\x1b[C",    // Right
		"\x1b[D",    // Left
		"\x1b[Z",    // Shift-Tab
		"\x1b[200~", // PasteStart
		"\x1b[201~", // PasteEnd
		"\x1b[999~", // Unknown CSI -> keyNone
		"\x1bOA",    // SS3 Up
		"\x1bOD",    // SS3 Left
		"\u00e9",    // UTF-8 rune
	}, "")
	r := bufio.NewReaderSize(strings.NewReader(stream), len(stream)+16)
	// Pre-fill buffer so readEscape/readCSI/readSS3 see r.Buffered() > 0 without polling fd.
	if _, err := r.Peek(len(stream)); err != nil {
		t.Fatalf("Peek: %v", err)
	}

	want := []key{
		{kind: keyCtrlC},
		{kind: keyCtrlD},
		{kind: keyBackspace},
		{kind: keyBackspace},
		{kind: keyTab},
		{kind: keyCtrlO},
		{kind: keyCtrlT},
		{kind: keyEnter},
		{kind: keyAltEnter},
		{kind: keyUp},
		{kind: keyDown},
		{kind: keyRight},
		{kind: keyLeft},
		{kind: keyShiftTab},
		{kind: keyPasteStart},
		{kind: keyPasteEnd},
		{kind: keyNone},
		{kind: keyUp},
		{kind: keyLeft},
		{kind: keyRune, rune: '\u00e9'},
	}
	for i, w := range want {
		got, err := readKey(r, -1)
		if err != nil {
			t.Fatalf("key[%d]: unexpected err %v", i, err)
		}
		if got != w {
			t.Fatalf("key[%d] = %+v, want %+v", i, got, w)
		}
	}
	if _, err := readKey(r, -1); err != io.EOF {
		t.Fatalf("trailing readKey err = %v, want io.EOF", err)
	}
}
