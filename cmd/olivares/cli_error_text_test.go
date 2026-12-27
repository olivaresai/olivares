// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"strings"
	"syscall"
	"testing"
	"unicode"
	"unicode/utf8"
)

// An error can name a path nobody here chose. The printer writes what a terminal would act
// on as its escape, in the text form and in the JSON form, whose value stays the path.
func TestAnErrorDoesNotDriveTheTerminal(t *testing.T) {
	name := "/srv/a\x1b[2J\x1b]52;c;eA==\x07\rb\x7f\u009b\u202ec\u2066d\u2028e\u2029f"
	err := &fs.PathError{Op: "open", Path: name, Err: syscall.EACCES}

	var text, js bytes.Buffer
	if werr := printCLIErrorAs(&text, err, false); werr != nil {
		t.Fatal(werr)
	}
	if want := `Error: open /srv/a\x1b[2J\x1b]52;c;eA==\a\rb\x7f\u009b\u202ec\u2066d\u2028e\u2029f: permission denied` + "\n"; text.String() != want {
		t.Errorf("text = %q, want %q", text.String(), want)
	}
	if werr := printCLIErrorAs(&js, err, true); werr != nil {
		t.Fatal(werr)
	}
	for form, out := range map[string]string{"text": text.String(), "json": js.String()} {
		line := strings.TrimSuffix(out, "\n")
		if i := strings.IndexFunc(line, func(r rune) bool { return !unicode.IsPrint(r) }); i >= 0 || !utf8.ValidString(line) {
			t.Errorf("the %s form carries a character that is not printable at %d: %q", form, i, line)
		}
	}
	var got struct {
		Error struct{ Message string } `json:"error"`
	}
	if jerr := json.Unmarshal(js.Bytes(), &got); jerr != nil {
		t.Fatalf("%v in %q", jerr, js.String())
	}
	if got.Error.Message != err.Error() {
		t.Errorf("the JSON message reads %q, want %q", got.Error.Message, err.Error())
	}

	// A byte that is not UTF-8 is shown.
	text.Reset()
	if werr := printCLIErrorAs(&text, &fs.PathError{Op: "read", Path: "x\xff", Err: fs.ErrNotExist}, false); werr != nil {
		t.Fatal(werr)
	}
	if want := "Error: read x\\xff: file does not exist\n"; text.String() != want {
		t.Errorf("text = %q, want %q", text.String(), want)
	}
}
