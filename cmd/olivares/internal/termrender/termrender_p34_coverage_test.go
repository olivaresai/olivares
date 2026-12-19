// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package termrender

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"
)

func p34Lookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
}

func p34BoolPtr(v bool) *bool { return &v }

func TestNewRendererEnvAndWidthMatrixP34(t *testing.T) {
	var buf bytes.Buffer

	// Terminal with no NO_COLOR and no COLUMNS uses color=true, width=defaultWidth.
	rTerm := New(&buf, Options{
		LookupEnv:  p34Lookup(nil),
		IsTerminal: func(io.Writer) bool { return true },
	})
	if !rTerm.Color() || rTerm.Width() != defaultWidth || rTerm.Writer() != &buf {
		t.Fatalf("terminal defaults: color=%v width=%d", rTerm.Color(), rTerm.Width())
	}

	// NO_COLOR set to empty string still disables color.
	rNoColor := New(&buf, Options{
		LookupEnv:  p34Lookup(map[string]string{"NO_COLOR": "", "COLUMNS": "120"}),
		IsTerminal: func(io.Writer) bool { return true },
	})
	if rNoColor.Color() {
		t.Fatal("expected NO_COLOR='' to disable color")
	}
	if rNoColor.Width() != 120 {
		t.Fatalf("Width() = %d, want 120", rNoColor.Width())
	}

	// Non-terminal with invalid COLUMNS gets color=false and width=0.
	rPipe := New(&buf, Options{
		LookupEnv:  p34Lookup(map[string]string{"COLUMNS": "not-a-number"}),
		IsTerminal: func(io.Writer) bool { return false },
	})
	if rPipe.Color() || rPipe.Width() != 0 {
		t.Fatalf("pipe defaults: color=%v width=%d", rPipe.Color(), rPipe.Width())
	}

	// Explicit Color and Width overrides win over environment and terminal status.
	rOverride := New(&buf, Options{
		Color:      p34BoolPtr(true),
		Width:      92,
		LookupEnv:  p34Lookup(map[string]string{"NO_COLOR": "1", "COLUMNS": "50"}),
		IsTerminal: func(io.Writer) bool { return false },
	})
	if !rOverride.Color() || rOverride.Width() != 92 {
		t.Fatalf("override failed: color=%v width=%d", rOverride.Color(), rOverride.Width())
	}
}

func TestVisibleWidthStripANSIAndSafeP34(t *testing.T) {
	// CSI, OSC (BEL and ST), combining acute accent, and invalid UTF-8 byte.
	csi := "\x1b[32mok\x1b[0m"
	oscBEL := "\x1b]8;;https://example.invalid\x07link\x1b]8;;\x07"
	oscST := "\x1b]0;title\x1b\\ab"
	combining := "e\u0301"

	if got := visibleWidth(csi); got != 2 {
		t.Errorf("visibleWidth(csi) = %d, want 2", got)
	}
	if got := visibleWidth(oscBEL); got != 4 {
		t.Errorf("visibleWidth(oscBEL) = %d, want 4", got)
	}
	if got := visibleWidth(oscST); got != 2 {
		t.Errorf("visibleWidth(oscST) = %d, want 2", got)
	}
	if got := visibleWidth(combining); got != 1 {
		t.Errorf("visibleWidth(combining) = %d, want 1", got)
	}
	if got := visibleWidth(string([]byte{0xff, 'x'})); got != 2 {
		t.Errorf("visibleWidth(invalid utf8) = %d, want 2", got)
	}

	// StripANSI(Paint(s, role)) == s for all roles.
	var buf bytes.Buffer
	rColor := New(&buf, Options{Color: p34BoolPtr(true), IsTerminal: func(io.Writer) bool { return true }})
	for _, role := range []Role{RoleNone, RoleOK, RoleWarn, RoleFail, RoleMuted, Role(99)} {
		if got := StripANSI(rColor.Paint("sample", role)); got != "sample" {
			t.Errorf("StripANSI(Paint(role=%d)) = %q, want sample", role, got)
		}
	}
	if got := rColor.Paint("", RoleOK); got != "" {
		t.Errorf("Paint empty string = %q, want empty", got)
	}

	// Safe strips CSI, OSC 52 (BEL and ST), DCS, and C0/C1 controls while keeping \n and \t.
	dirty := "hi\t\n\x1b[31mred\x1b[0m\x1b]52;c;AAAA\x07\x1bP1$r\x1b\\\x00\x7f\u0085ok"
	if got := Safe(dirty); got != "hi\t\nredok" {
		t.Errorf("Safe(dirty) = %q, want %q", got, "hi\t\nredok")
	}
	if clean := "plain text 123"; Safe(clean) != clean {
		t.Errorf("Safe(clean) modified clean string")
	}
}

func TestFieldsAndWrappedFieldsP34(t *testing.T) {
	var plainBuf, richBuf bytes.Buffer
	rPlain := New(&plainBuf, Options{Color: p34BoolPtr(false), Width: 60, IsTerminal: func(io.Writer) bool { return true }})
	rRich := New(&richBuf, Options{Color: p34BoolPtr(true), Width: 60, IsTerminal: func(io.Writer) bool { return true }})

	// Empty slice writes nothing.
	rPlain.Fields(nil)
	rPlain.WrappedFields(nil)
	if plainBuf.Len() != 0 {
		t.Fatalf("empty Fields/WrappedFields wrote %q", plainBuf.String())
	}

	fields := []Field{
		{Key: "status", Value: "healthy", Role: RoleOK},
		{Key: "empty", Value: "   ", Role: RoleNone},
	}
	rPlain.Fields(fields)
	rRich.Fields(fields)
	if StripANSI(richBuf.String()) != plainBuf.String() {
		t.Fatalf("Fields StripANSI(rich) != plain:\nrich:  %q\nplain: %q", StripANSI(richBuf.String()), plainBuf.String())
	}
	if !strings.Contains(plainBuf.String(), "EMPTY   -") {
		t.Fatalf("expected blank value to render as '-', got:\n%s", plainBuf.String())
	}

	plainBuf.Reset()
	richBuf.Reset()
	longSentence := "this is a long diagnostic sentence that should wrap cleanly across multiple lines without cutting averyveryveryveryveryveryveryveryveryveryveryveryveryveryverylongword"
	wrapped := []Field{
		{Key: "detail", Value: longSentence, Role: RoleWarn},
		{Key: "note", Value: "", Role: RoleNone},
	}
	rPlain.WrappedFields(wrapped)
	rRich.WrappedFields(wrapped)
	if StripANSI(richBuf.String()) != plainBuf.String() {
		t.Fatalf("WrappedFields StripANSI(rich) != plain")
	}
	lines := strings.Split(strings.TrimSuffix(plainBuf.String(), "\n"), "\n")
	if len(lines) < 3 {
		t.Fatalf("expected wrapped output across >=3 lines, got %d:\n%s", len(lines), plainBuf.String())
	}
	if !strings.HasPrefix(lines[1], strings.Repeat(" ", len("detail")+2)) {
		t.Errorf("second wrapped line missing hanging indent: %q", lines[1])
	}
}

func TestTableColumnRecordMarksAndEmptyP34(t *testing.T) {
	// Empty table with Empty message vs without.
	var buf bytes.Buffer
	r := New(&buf, Options{Color: p34BoolPtr(false), Width: 80, IsTerminal: func(io.Writer) bool { return true }})
	r.Table(Table{Header: []string{"name"}, Empty: "no items found"})
	if got := buf.String(); got != "no items found\n" {
		t.Fatalf("empty table = %q, want %q", got, "no items found\n")
	}
	buf.Reset()
	r.Table(Table{Header: []string{"name"}})
	if buf.Len() != 0 {
		t.Fatalf("empty table without Empty wrote %q", buf.String())
	}

	// Column layout: StripANSI(rich) == plain.
	tbl := Table{
		Header: []string{"name", "state"},
		Rows: [][]string{
			{"alpha", "ok"},
			{"beta", "fail"},
		},
		Roles: [][]Role{
			{RoleNone, RoleOK},
			{RoleNone, RoleFail},
		},
	}
	var plainCol, richCol bytes.Buffer
	New(&plainCol, Options{Color: p34BoolPtr(false), Width: 80, IsTerminal: func(io.Writer) bool { return true }}).Table(tbl)
	New(&richCol, Options{Color: p34BoolPtr(true), Width: 80, IsTerminal: func(io.Writer) bool { return true }}).Table(tbl)
	if StripANSI(richCol.String()) != plainCol.String() {
		t.Fatalf("Table column StripANSI(rich) != plain")
	}

	// Narrow width triggers record fallback and unnamed header becomes "field N".
	var recBuf bytes.Buffer
	New(&recBuf, Options{Color: p34BoolPtr(false), Width: 10, IsTerminal: func(io.Writer) bool { return true }}).Table(Table{
		Header: []string{"name"},
		Rows: [][]string{
			{"long-identifier-one", "extra-col"},
			{"long-identifier-two", "extra-two"},
		},
	})
	recOut := recBuf.String()
	if !strings.Contains(recOut, "FIELD 2") || !strings.Contains(recOut, "\n\n") {
		t.Fatalf("expected record fallback with FIELD 2 and blank separator, got:\n%s", recOut)
	}

	// Marks appear on a terminal (valid hex color and fallback) and are omitted on a pipe.
	markedTbl := Table{
		Header: []string{"tool"},
		Rows:   [][]string{{"one"}, {"two"}},
		Marks:  []Mark{{Letters: "A", Color: "#112233"}, {Letters: "BB", Color: "invalid"}},
	}
	var termOut, pipeOut bytes.Buffer
	New(&termOut, Options{Color: p34BoolPtr(true), Width: 80, IsTerminal: func(io.Writer) bool { return true }}).Table(markedTbl)
	New(&pipeOut, Options{Color: p34BoolPtr(false), Width: 0, IsTerminal: func(io.Writer) bool { return false }}).Table(markedTbl)
	if !strings.Contains(termOut.String(), "\x1b[1;38;2;255;255;255;48;2;17;34;51mA\x1b[0m") {
		t.Errorf("terminal output missing colored mark: %q", termOut.String())
	}
	if strings.Contains(pipeOut.String(), "BB ") {
		t.Errorf("pipe output should not include terminal marks: %q", pipeOut.String())
	}
}

func TestStatusLineSummaryErrorProgressAndSortedKeysP34(t *testing.T) {
	if StatusToken(RoleOK) != "[ok]" || StatusToken(RoleWarn) != "[warn]" || StatusToken(RoleFail) != "[fail]" || StatusToken(RoleNone) != "[--]" {
		t.Fatal("unexpected StatusToken values")
	}

	var plainBuf, richBuf bytes.Buffer
	rPlain := New(&plainBuf, Options{Color: p34BoolPtr(false), Width: 80, IsTerminal: func(io.Writer) bool { return true }})
	rRich := New(&richBuf, Options{Color: p34BoolPtr(true), Width: 80, IsTerminal: func(io.Writer) bool { return true }})

	for _, r := range []*Renderer{rPlain, rRich} {
		r.StatusLine(Status{Role: RoleOK, Label: "db", Detail: "ready"})
		r.StatusLine(Status{Role: RoleNone, Label: "cache"})
		r.Summary(map[Role]int{RoleOK: 2, RoleWarn: 1, RoleFail: 1}, "check complete")
		r.Summary(map[Role]int{}, "")
		r.Error(Problem{What: "cannot connect", Cause: "timeout", Next: "olivares doctor"})
		r.Next("   ")
	}
	if StripANSI(richBuf.String()) != plainBuf.String() {
		t.Fatalf("StatusLine/Summary/Error StripANSI(rich) != plain")
	}
	if !strings.Contains(plainBuf.String(), "nothing to report") {
		t.Errorf("expected empty summary text, got:\n%s", plainBuf.String())
	}
	if !strings.Contains(plainBuf.String(), "next: olivares doctor") {
		t.Errorf("expected next command in Error output, got:\n%s", plainBuf.String())
	}

	// Progress writes live CR frames to terminal, pads shrinking updates, clears on Done, and stays silent on pipe/nil.
	var progTerm, progPipe bytes.Buffer
	pTerm := New(&progTerm, Options{Width: 80, IsTerminal: func(io.Writer) bool { return true }}).Progress("download")
	pTerm.Set("100 MB of 200 MB")
	pTerm.Set("done")
	pTerm.Done()
	if !strings.Contains(progTerm.String(), "\rdownload 100 MB of 200 MB") || !strings.HasSuffix(progTerm.String(), "\r") {
		t.Errorf("unexpected terminal progress output: %q", progTerm.String())
	}

	pPipe := New(&progPipe, Options{Width: 0, IsTerminal: func(io.Writer) bool { return false }}).Progress("download")
	pPipe.Set("50%")
	pPipe.Done()
	if progPipe.Len() != 0 {
		t.Errorf("pipe progress should write nothing, got %q", progPipe.String())
	}
	var nilProg *Progress
	nilProg.Set("ignored")
	nilProg.Done()

	gotKeys := SortedKeys(map[string]int{"c": 3, "a": 1, "b": 2})
	if !slices.Equal(gotKeys, []string{"a", "b", "c"}) {
		t.Fatalf("SortedKeys = %v, want [a b c]", gotKeys)
	}
}
