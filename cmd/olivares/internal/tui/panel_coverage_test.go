// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package tui

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
)

func newTestPanelHost(width, height int) *Host {
	var buf bytes.Buffer
	noColor := false
	r := termrender.New(&buf, termrender.Options{Color: &noColor, Width: width})
	h := newHost(width, height, r)
	h.PushPanel(&Panel{Heading: "root"})
	return h
}

func TestPanelFieldsFocusValuesAndClear(t *testing.T) {
	p := &Panel{Heading: "Configure"}
	p.SetFields([]Field{
		{Label: "Host", Value: "localhost"},
		{Label: "Secret", Value: "top-secret", Secret: true},
		{Label: "Mode", Value: "fast", Choices: []string{"fast", "safe"}},
	})

	if got := p.Values(); !slices.Equal(got, []string{"localhost", "top-secret", "fast"}) {
		t.Fatalf("Values() = %v, want [localhost top-secret fast]", got)
	}
	if p.form.Focus() != 0 {
		t.Fatalf("initial focus = %d, want 0", p.form.Focus())
	}

	p.Focus(2)
	if p.form.Focus() != 2 {
		t.Fatalf("Focus(2) = %d, want 2", p.form.Focus())
	}
	p.Focus(-1)
	p.Focus(99)
	if p.form.Focus() != 2 {
		t.Fatalf("out-of-range Focus changed focus to %d, want 2", p.form.Focus())
	}

	p.ClearFields()
	if got := p.Values(); !slices.Equal(got, []string{"", "", ""}) {
		t.Fatalf("Values() after ClearFields = %v, want all empty", got)
	}
}

func TestPanelLeaveCallsCancelWhenSet(t *testing.T) {
	pNoCancel := &Panel{}
	pNoCancel.leave()

	called := 0
	pWithCancel := &Panel{Cancel: func() { called++ }}
	pWithCancel.leave()
	if called != 1 {
		t.Fatalf("Cancel call count = %d, want 1", called)
	}
}

func TestPanelHandleNavigationAndEditing(t *testing.T) {
	h := newTestPanelHost(80, 20)
	var closed, canceled int
	p := &Panel{
		Heading: "Edit",
		Cancel:  func() { canceled++ },
		OnClose: func() { closed++ },
	}
	p.SetFields([]Field{
		{Label: "Name", Value: "ab"},
		{Label: "Mode", Value: "one", Choices: []string{"one", "two", "three"}},
	})
	h.PushPanel(p)

	// Typing printable rune and ignoring control rune.
	if quit, code := p.handle(key{kind: keyRune, rune: 'c'}); quit || code != 0 {
		t.Fatalf("handle('c') = (%v, %d), want (false, 0)", quit, code)
	}
	if quit, code := p.handle(key{kind: keyRune, rune: '\x07'}); quit || code != 0 {
		t.Fatalf("handle(BEL) = (%v, %d), want (false, 0)", quit, code)
	}
	if got := p.Values()[0]; got != "abc" {
		t.Fatalf("field 0 = %q, want %q", got, "abc")
	}

	// Backspace removes one rune.
	p.handle(key{kind: keyBackspace})
	if got := p.Values()[0]; got != "ab" {
		t.Fatalf("field 0 after backspace = %q, want %q", got, "ab")
	}

	// Tab/Down moves to next field; Right/Left cycle choices.
	p.handle(key{kind: keyTab})
	if p.form.Focus() != 1 {
		t.Fatalf("focus after Tab = %d, want 1", p.form.Focus())
	}
	p.handle(key{kind: keyRight})
	if got := p.Values()[1]; got != "two" {
		t.Fatalf("choice after Right = %q, want %q", got, "two")
	}
	p.handle(key{kind: keyLeft})
	if got := p.Values()[1]; got != "one" {
		t.Fatalf("choice after Left = %q, want %q", got, "one")
	}

	// ShiftTab/Up returns to previous field.
	p.handle(key{kind: keyShiftTab})
	if p.form.Focus() != 0 {
		t.Fatalf("focus after ShiftTab = %d, want 0", p.form.Focus())
	}
	p.handle(key{kind: keyDown})
	p.handle(key{kind: keyUp})
	if p.form.Focus() != 0 {
		t.Fatalf("focus after Down+Up = %d, want 0", p.form.Focus())
	}

	// Busy suppresses typing and backspace.
	p.Busy = true
	p.handle(key{kind: keyRune, rune: 'z'})
	p.handle(key{kind: keyBackspace})
	if got := p.Values()[0]; got != "ab" {
		t.Fatalf("field 0 changed while Busy: %q", got)
	}
	p.Busy = false

	// Max field length caps insertion.
	p.form.fields[0].Value = strings.Repeat("x", maxFieldLen)
	p.handle(key{kind: keyRune, rune: 'y'})
	if len(p.Values()[0]) != maxFieldLen {
		t.Fatalf("len(field 0) = %d, want cap %d", len(p.Values()[0]), maxFieldLen)
	}

	// CtrlD requests quit.
	if quit, code := p.handle(key{kind: keyCtrlD}); !quit || code != 0 {
		t.Fatalf("handle(CtrlD) = (%v, %d), want (true, 0)", quit, code)
	}

	// Esc leaves panel, calls Cancel and OnClose.
	if quit, code := p.handle(key{kind: keyEsc}); quit || code != 0 {
		t.Fatalf("handle(Esc) = (%v, %d), want (false, 0)", quit, code)
	}
	if h.Depth() != 1 || canceled != 1 || closed != 1 {
		t.Fatalf("after Esc: depth=%d canceled=%d closed=%d, want 1/1/1", h.Depth(), canceled, closed)
	}

	// CtrlC also leaves panel.
	p2 := &Panel{Heading: "Second", Cancel: func() { canceled++ }, OnClose: func() { closed++ }}
	h.PushPanel(p2)
	p2.handle(key{kind: keyCtrlC})
	if h.Depth() != 1 || canceled != 2 || closed != 2 {
		t.Fatalf("after CtrlC: depth=%d canceled=%d closed=%d, want 1/2/2", h.Depth(), canceled, closed)
	}
}

func TestPanelEnterTransitions(t *testing.T) {
	t.Run("busy ignores enter", func(t *testing.T) {
		h := newTestPanelHost(80, 20)
		submitted := false
		p := &Panel{Busy: true, Submit: func([]string) { submitted = true }}
		h.PushPanel(p)
		p.handle(key{kind: keyEnter})
		if submitted || h.Depth() != 2 {
			t.Fatalf("Busy Enter changed state: submitted=%v depth=%d", submitted, h.Depth())
		}
	})

	t.Run("no fields and nil submit pops and calls OnClose", func(t *testing.T) {
		h := newTestPanelHost(80, 20)
		closed := false
		p := &Panel{OnClose: func() { closed = true }}
		h.PushPanel(p)
		p.handle(key{kind: keyEnter})
		if !closed || h.Depth() != 1 {
			t.Fatalf("no-field nil-submit Enter: closed=%v depth=%d, want true/1", closed, h.Depth())
		}
	})

	t.Run("no fields with submit invokes submit(nil)", func(t *testing.T) {
		h := newTestPanelHost(80, 20)
		called := false
		var gotVals []string
		p := &Panel{Submit: func(v []string) { called = true; gotVals = v }}
		h.PushPanel(p)
		p.handle(key{kind: keyEnter})
		if !called || gotVals != nil {
			t.Fatalf("Submit called=%v vals=%v, want true/nil", called, gotVals)
		}
	})

	t.Run("multi-field advances focus then submits on last field", func(t *testing.T) {
		h := newTestPanelHost(80, 20)
		var gotVals []string
		p := &Panel{Submit: func(v []string) { gotVals = v }}
		p.SetFields([]Field{
			{Label: "First", Value: "a"},
			{Label: "Second", Value: "b"},
		})
		h.PushPanel(p)

		p.handle(key{kind: keyEnter})
		if p.form.Focus() != 1 || gotVals != nil {
			t.Fatalf("first Enter: focus=%d gotVals=%v, want 1/nil", p.form.Focus(), gotVals)
		}
		p.handle(key{kind: keyEnter})
		if !slices.Equal(gotVals, []string{"a", "b"}) {
			t.Fatalf("second Enter submitted %v, want [a b]", gotVals)
		}
	})
}

func TestPanelFieldRowFormatting(t *testing.T) {
	p := &Panel{}
	cases := []struct {
		name    string
		field   Field
		focused bool
		want    string
	}{
		{
			name:    "unfocused text",
			field:   Field{Label: "Host", Value: "srv"},
			focused: false,
			want:    "    Host      srv",
		},
		{
			name:    "focused text has cursor",
			field:   Field{Label: "Host", Value: "srv"},
			focused: true,
			want:    "  ▸ Host      srv_",
		},
		{
			name:    "secret non-empty hides characters",
			field:   Field{Label: "Key", Value: "abcd", Secret: true},
			focused: true,
			want:    "  ▸ Key       hidden · 4 characters",
		},
		{
			name:    "secret empty shows blank without cursor",
			field:   Field{Label: "Key", Value: "", Secret: true},
			focused: true,
			want:    "  ▸ Key       ",
		},
		{
			name:    "focused choice wraps with chevrons",
			field:   Field{Label: "Mode", Value: "auto", Choices: []string{"auto", "manual"}},
			focused: true,
			want:    "  ▸ Mode      ‹ auto ›",
		},
		{
			name:    "unfocused choice has plain value",
			field:   Field{Label: "Mode", Value: "auto", Choices: []string{"auto", "manual"}},
			focused: false,
			want:    "    Mode      auto",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := p.fieldRow(tc.field, tc.focused); got != tc.want {
				t.Errorf("fieldRow() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPanelStatusLineMatrix(t *testing.T) {
	cases := []struct {
		name      string
		panel     func() *Panel
		wantLeft  string
		wantRight string
	}{
		{
			name:      "idle no fields no command",
			panel:     func() *Panel { return &Panel{} },
			wantLeft:  "Esc back",
			wantRight: "Enter back",
		},
		{
			name:      "command sets left label",
			panel:     func() *Panel { return &Panel{Command: "olivares status"} },
			wantLeft:  "= olivares status",
			wantRight: "Enter back",
		},
		{
			name:      "busy with cancel",
			panel:     func() *Panel { return &Panel{Busy: true, Cancel: func() {}} },
			wantLeft:  "Esc back",
			wantRight: "Ctrl-C cancel",
		},
		{
			name:      "busy without cancel",
			panel:     func() *Panel { return &Panel{Busy: true} },
			wantLeft:  "Esc back",
			wantRight: "Esc leave",
		},
		{
			name: "form with text field",
			panel: func() *Panel {
				p := &Panel{}
				p.SetFields([]Field{{Label: "Name", Value: "x"}})
				return p
			},
			wantLeft:  "Esc back",
			wantRight: "Enter next  Esc cancel",
		},
		{
			name: "form with choices field focused",
			panel: func() *Panel {
				p := &Panel{}
				p.SetFields([]Field{{Label: "Mode", Value: "a", Choices: []string{"a", "b"}}})
				return p
			},
			wantLeft:  "Esc back",
			wantRight: "←→ change  Enter next  Esc cancel",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.panel().statusLine()
			if got.Left != tc.wantLeft || got.Right != tc.wantRight {
				t.Errorf("statusLine() = {%q, %q}, want {%q, %q}", got.Left, got.Right, tc.wantLeft, tc.wantRight)
			}
		})
	}
}

func TestPanelRenderDimensionsAndTruncation(t *testing.T) {
	t.Run("short terminal returns heading and separator only", func(t *testing.T) {
		h := newTestPanelHost(40, 5)
		p := &Panel{Heading: "Short", Lines: []string{"hidden"}}
		h.PushPanel(p)
		entries := p.render()
		if len(entries) != 2 {
			t.Fatalf("len(entries) = %d, want 2", len(entries))
		}
	})

	t.Run("normal render includes body form footer and status", func(t *testing.T) {
		h := newTestPanelHost(60, 14)
		p := &Panel{
			Heading:    "Setup",
			Right:      "v1",
			Lines:      []string{"  Enter your host details."},
			Footer:     "All fields required",
			FooterRole: termrender.RoleWarn,
			Command:    "olivares init",
		}
		p.SetFields([]Field{{Label: "Host", Value: "example.local"}})
		h.PushPanel(p)

		entries := p.render()
		joined := strings.Join(entries, "\n")
		for _, want := range []string{"Setup", "Enter your host details.", "Host", "example.local_", "All fields required", "= olivares init"} {
			if !strings.Contains(joined, want) {
				t.Errorf("rendered panel missing %q:\n%s", want, joined)
			}
		}
	})

	t.Run("overflow body truncates with more lines marker", func(t *testing.T) {
		h := newTestPanelHost(50, 9) // room = 9 - 5 = 4 rows
		p := &Panel{
			Heading: "Logs",
			Lines:   []string{"line 1", "line 2", "line 3", "line 4", "line 5", "line 6"},
		}
		h.PushPanel(p)

		entries := p.render()
		joined := strings.Join(entries, "\n")
		if !strings.Contains(joined, "… 3 more lines") {
			t.Errorf("expected truncation marker for 3 hidden lines, got:\n%s", joined)
		}
	})
}

func TestWrapWordsEdgeCases(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		width int
		want  []string
	}{
		{
			name:  "fits within width",
			text:  "short line",
			width: 20,
			want:  []string{"short line"},
		},
		{
			name:  "wraps preserving indent",
			text:  "  alpha beta gamma delta",
			width: 14,
			want:  []string{"  alpha beta", "  gamma delta"},
		},
		{
			name:  "oversized word stays whole on its own line",
			text:  "  visit https://example.invalid/very/long/path now",
			width: 16,
			want:  []string{"  visit", "  https://example.invalid/very/long/path", "  now"},
		},
		{
			name:  "empty string",
			text:  "",
			width: 10,
			want:  []string{""},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := wrapWords(tc.text, tc.width); !slices.Equal(got, tc.want) {
				t.Errorf("wrapWords(%q, %d) = %#v, want %#v", tc.text, tc.width, got, tc.want)
			}
		})
	}
}
