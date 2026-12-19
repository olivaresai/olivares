// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package json5

import (
	"strings"
	"testing"
)

func TestUnmarshalEscapeSequencesP57(t *testing.T) {
	in := `{
		controls: "\b\f\n\r\t\v\0",
		slashes: "\\\/\'\"" ,
		contCRLF: "alpha\` + "\r\n" + `beta",
		contCR: "gamma\` + "\r" + `delta",
		unknownEsc: "\a\q",
		hexUpperLower: "\x4A\x6f\u004B\u0065",
		loneHighFollowedByASCII: "\uD83D\u0041",
		loneHighAtEnd: "\uD83D"
	}`
	var got map[string]string
	if err := Unmarshal([]byte(in), &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got["controls"] != "\b\f\n\r\t\v\x00" {
		t.Fatalf("controls = %q", got["controls"])
	}
	if got["slashes"] != `\/'"` {
		t.Fatalf("slashes = %q", got["slashes"])
	}
	if got["contCRLF"] != "alphabeta" {
		t.Fatalf("contCRLF = %q, want alphabeta", got["contCRLF"])
	}
	if got["contCR"] != "gammadelta" {
		t.Fatalf("contCR = %q, want gammadelta", got["contCR"])
	}
	if got["unknownEsc"] != "aq" {
		t.Fatalf("unknownEsc = %q, want aq", got["unknownEsc"])
	}
	if got["hexUpperLower"] != "JoKe" {
		t.Fatalf("hexUpperLower = %q, want JoKe", got["hexUpperLower"])
	}
	if !strings.HasSuffix(got["loneHighFollowedByASCII"], "A") {
		t.Fatalf("loneHighFollowedByASCII = %q, expected trailing A", got["loneHighFollowedByASCII"])
	}
	if got["loneHighAtEnd"] == "" {
		t.Fatalf("loneHighAtEnd should be non-empty")
	}
}

func TestUnmarshalNumbersAndIdentifiersP57(t *testing.T) {
	in := `{
		$dollarKey: -0x1A,
		_under_2: +0Xff,
		negDot: -.25,
		sciNeg: 1.5e-2,
		sciPos: +3E+2,
		posInf: +Infinity,
		posNaN: +NaN,
		negNaN: -NaN,
		flagT: true,
		flagF: false,
		emptyObj: {},
		emptyArr: [],
		nestedArr: [1, [2, 3,], null,],
	}`
	var got map[string]any
	if err := Unmarshal([]byte(in), &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got["$dollarKey"] != float64(-26) {
		t.Fatalf("$dollarKey = %#v, want -26", got["$dollarKey"])
	}
	if got["_under_2"] != float64(255) {
		t.Fatalf("_under_2 = %#v, want 255", got["_under_2"])
	}
	if got["negDot"] != -0.25 {
		t.Fatalf("negDot = %#v, want -0.25", got["negDot"])
	}
	if got["sciNeg"] != 0.015 {
		t.Fatalf("sciNeg = %#v, want 0.015", got["sciNeg"])
	}
	if got["sciPos"] != float64(300) {
		t.Fatalf("sciPos = %#v, want 300", got["sciPos"])
	}
	for _, k := range []string{"posInf", "posNaN", "negNaN"} {
		if got[k] != nil {
			t.Fatalf("%s = %#v, want nil", k, got[k])
		}
	}
	if got["flagT"] != true || got["flagF"] != false {
		t.Fatalf("booleans = (%#v, %#v)", got["flagT"], got["flagF"])
	}
	if m, ok := got["emptyObj"].(map[string]any); !ok || len(m) != 0 {
		t.Fatalf("emptyObj = %#v", got["emptyObj"])
	}
	if got["emptyArr"] != nil {
		// parseArray returns nil slice for [], which json.Marshal encodes as null.
		if s, ok := got["emptyArr"].([]any); !ok || len(s) != 0 {
			t.Fatalf("emptyArr = %#v", got["emptyArr"])
		}
	}
	nested, ok := got["nestedArr"].([]any)
	if !ok || len(nested) != 3 || nested[2] != nil {
		t.Fatalf("nestedArr = %#v", got["nestedArr"])
	}
}

func TestUnmarshalParserErrorPathsP57(t *testing.T) {
	cases := []struct {
		name    string
		in      []byte
		wantSub string
	}{
		{name: "empty input", in: []byte("   "), wantSub: "unexpected end of input"},
		{name: "trailing data", in: []byte("{} 123"), wantSub: "unexpected trailing data"},
		{name: "unexpected token", in: []byte("@"), wantSub: "unexpected token"},
		{name: "unexpected ident", in: []byte("undefined"), wantSub: "unexpected identifier"},
		{name: "unterminated block comment", in: []byte("/* open"), wantSub: "unterminated block comment"},
		{name: "object missing colon", in: []byte("{a 1}"), wantSub: "expected ':'"},
		{name: "object missing comma", in: []byte("{a: 1 b: 2}"), wantSub: "expected ',' or '}'"},
		{name: "object invalid key", in: []byte("{1: 2}"), wantSub: "expected object key"},
		{name: "object eof", in: []byte("{"), wantSub: "unexpected end of input"},
		{name: "array missing comma", in: []byte("[1 2]"), wantSub: "expected ',' or ']'"},
		{name: "unterminated string", in: []byte(`"abc`), wantSub: "unterminated string"},
		{name: "unterminated escape", in: []byte(`"abc\`), wantSub: "unterminated escape"},
		{name: "invalid nul escape", in: []byte(`"\01"`), wantSub: "invalid nul escape"},
		{name: "short hex escape x", in: []byte(`"\x1"`), wantSub: "invalid hex escape"},
		{name: "short hex escape u", in: []byte(`"\u12"`), wantSub: "short hex escape"},
		{name: "invalid hex escape", in: []byte(`"\xZZ"`), wantSub: "invalid hex escape"},
		{name: "invalid utf8 string", in: []byte{'"', 0xff, '"'}, wantSub: "invalid utf-8 in string"},
		{name: "invalid utf8 escape", in: []byte{'"', '\\', 0xff, '"'}, wantSub: "invalid escape"},
		{name: "dangling plus", in: []byte("+"), wantSub: "invalid number"},
		{name: "empty hex", in: []byte("0x"), wantSub: "invalid hex number"},
		{name: "bad float", in: []byte("1.2.3"), wantSub: "invalid syntax"},
		{name: "slash not comment", in: []byte("/a"), wantSub: "unexpected token"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var v any
			err := Unmarshal(tc.in, &v)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestUnmarshalCommentsAndWhitespaceP57(t *testing.T) {
	in := "\f\v // cr-comment\r/* c1 */ { /* c2 */ 'k' /* c3 */ : /* c4 */ [ /* c5 */ 1 /* c6 */ , /* c7 */ ] /* c8 */ } // eof-comment"
	var got map[string][]int
	if err := Unmarshal([]byte(in), &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(got["k"]) != 1 || got["k"][0] != 1 {
		t.Fatalf("got = %#v, want k=[1]", got)
	}
}

func TestHelperFunctionsAndErrPositionP57(t *testing.T) {
	if got := normalizeNumber("+.5"); got != "0.5" {
		t.Fatalf("normalizeNumber(+.5) = %q, want 0.5", got)
	}
	if got := normalizeNumber("-.5"); got != "-0.5" {
		t.Fatalf("normalizeNumber(-.5) = %q, want -0.5", got)
	}
	if got := normalizeNumber("7."); got != "7.0" {
		t.Fatalf("normalizeNumber(7.) = %q, want 7.0", got)
	}
	if !isHex('9') || !isHex('a') || !isHex('F') || isHex('g') {
		t.Fatalf("unexpected isHex result")
	}
	if !isIdentStart('$') || !isIdentStart('_') || !isIdentStart('Z') || isIdentStart('9') {
		t.Fatalf("unexpected isIdentStart result")
	}
	if !isIdentPart('9') || isIdentPart('-') {
		t.Fatalf("unexpected isIdentPart result")
	}

	p := parser{data: []byte("InfinityX"), pos: 0}
	if p.matchWord("Infinity") {
		t.Fatalf("matchWord should reject prefix when followed by identifier rune")
	}
	p2 := parser{data: []byte("Infinity,"), pos: 0}
	if !p2.matchWord("Infinity") || p2.pos != len("Infinity") {
		t.Fatalf("matchWord should match word before delimiter")
	}

	p3 := parser{data: []byte("line1\nline2"), pos: 99}
	err := p3.err("boom")
	if !strings.Contains(err.Error(), "line 2 column 6") {
		t.Fatalf("err = %q, want line 2 column 6", err.Error())
	}
}
