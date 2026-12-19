// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package json5

import (
	"strings"
	"testing"
)

func TestUnmarshalJSON5FeaturesP34(t *testing.T) {
	t.Parallel()

	input := `{
		// single-line comment
		unquotedKey: 'single quoted',
		$dollar_key1: true,
		_under: false,
		/* multi-line
		   block comment */
		trailingArray: [1, 2, 3,],
		leadingDot: .5,
		negLeadingDot: -.25,
		trailingDot: 5.,
		plusNum: +42,
		hexPos: 0x1f,
		hexUpper: +0XFF,
		hexNeg: -0x10,
		nanVal: NaN,
		posNan: +NaN,
		infVal: Infinity,
		negInf: -Infinity,
		posInf: +Infinity,
		nullVal: null,
		emptyObj: {},
		emptyArr: [],
	}`

	var got map[string]any
	if err := Unmarshal([]byte(input), &got); err != nil {
		t.Fatalf("Unmarshal() unexpected error: %v", err)
	}

	if got["unquotedKey"] != "single quoted" {
		t.Errorf("unquotedKey = %v, want %q", got["unquotedKey"], "single quoted")
	}
	if got["$dollar_key1"] != true || got["_under"] != false {
		t.Errorf("booleans = (%v, %v), want (true, false)", got["$dollar_key1"], got["_under"])
	}
	if got["leadingDot"] != 0.5 || got["negLeadingDot"] != -0.25 || got["trailingDot"] != 5.0 {
		t.Errorf("dot numbers = (%v, %v, %v)", got["leadingDot"], got["negLeadingDot"], got["trailingDot"])
	}
	if got["plusNum"] != 42.0 || got["hexPos"] != 31.0 || got["hexUpper"] != 255.0 || got["hexNeg"] != -16.0 {
		t.Errorf("int/hex numbers = (%v, %v, %v, %v)", got["plusNum"], got["hexPos"], got["hexUpper"], got["hexNeg"])
	}
	for _, k := range []string{"nanVal", "posNan", "infVal", "negInf", "posInf", "nullVal"} {
		if got[k] != nil {
			t.Errorf("%s = %v, want nil", k, got[k])
		}
	}
	arr, ok := got["trailingArray"].([]any)
	if !ok || len(arr) != 3 {
		t.Errorf("trailingArray = %#v, want len 3", got["trailingArray"])
	}
	if m, ok := got["emptyObj"].(map[string]any); !ok || len(m) != 0 {
		t.Errorf("emptyObj = %#v, want empty map", got["emptyObj"])
	}
	if got["emptyArr"] != nil {
		if a, ok := got["emptyArr"].([]any); !ok || len(a) != 0 {
			t.Errorf("emptyArr = %#v, want empty or nil slice", got["emptyArr"])
		}
	}
}

func TestStringEscapesP34(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "standard escapes", raw: `"\b\f\n\r\t\v\'\"\\\/"`, want: "\b\f\n\r\t\v'\"\\/"},
		{name: "nul escape", raw: `"\0"`, want: "\x00"},
		{name: "hex escape", raw: `"\x41\x6a"`, want: "Aj"},
		{name: "unicode bmp", raw: `"\u0041\u00e9"`, want: "A\u00e9"},
		{name: "unicode surrogate pair", raw: `"\uD83D\uDE00"`, want: "😀"},
		{name: "lone high surrogate", raw: `"\uD83Dplain"`, want: "\uFFFDplain"},
		{name: "line continuation lf", raw: "\"hello\\\nworld\"", want: "helloworld"},
		{name: "line continuation crlf", raw: "\"hello\\\r\nworld\"", want: "helloworld"},
		{name: "line continuation cr", raw: "\"hello\\\rworld\"", want: "helloworld"},
		{name: "identity escape", raw: `"\a\q"`, want: "aq"},
		{name: "utf8 multibyte in string", raw: "'caf\u00e9'", want: "caf\u00e9"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			if err := Unmarshal([]byte(tc.raw), &got); err != nil {
				t.Fatalf("Unmarshal(%s) error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUnmarshalErrorsP34(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		input   []byte
		wantSub string
	}{
		{name: "empty input", input: []byte("   "), wantSub: "unexpected end of input"},
		{name: "trailing data", input: []byte("123 456"), wantSub: "unexpected trailing data"},
		{name: "unterminated block comment", input: []byte("/* open"), wantSub: "unterminated block comment"},
		{name: "unterminated string", input: []byte(`"abc`), wantSub: "unterminated string"},
		{name: "unterminated escape", input: []byte(`"abc\`), wantSub: "unterminated escape"},
		{name: "invalid nul escape", input: []byte(`"\01"`), wantSub: "invalid nul escape"},
		{name: "invalid hex escape", input: []byte(`"\x4"`), wantSub: "invalid hex escape"},
		{name: "invalid hex escape", input: []byte(`"\xZZ"`), wantSub: "invalid hex escape"},
		{name: "invalid hex number", input: []byte(`0x`), wantSub: "invalid hex number"},
		{name: "bare sign", input: []byte(`+`), wantSub: "invalid number"},
		{name: "missing colon", input: []byte(`{a 1}`), wantSub: "expected ':'"},
		{name: "missing object comma", input: []byte(`{a: 1 b: 2}`), wantSub: "expected ',' or '}'"},
		{name: "missing array comma", input: []byte(`[1 2]`), wantSub: "expected ',' or ']'"},
		{name: "unexpected identifier", input: []byte(`undefined`), wantSub: "unexpected identifier"},
		{name: "unexpected token", input: []byte(`@`), wantSub: "unexpected token"},
		{name: "bad object key", input: []byte(`{123: 1}`), wantSub: "expected object key"},
		{name: "invalid utf8 in string", input: []byte{'"', 0xff, '"'}, wantSub: "invalid utf-8"},
		{name: "invalid utf8 in escape", input: []byte{'"', '\\', 0xff, '"'}, wantSub: "invalid escape"},
		{name: "multiline error location", input: []byte("{\n  a: @\n}"), wantSub: "line 2 column 6"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var v any
			err := Unmarshal(tc.input, &v)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil (val=%#v)", tc.wantSub, v)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestNormalizeNumberAndHelpersP34(t *testing.T) {
	t.Parallel()

	numCases := []struct {
		in   string
		want string
	}{
		{in: "+1", want: "1"},
		{in: ".5", want: "0.5"},
		{in: "-.5", want: "-0.5"},
		{in: "5.", want: "5.0"},
		{in: "+.5", want: "0.5"},
		{in: "42", want: "42"},
	}
	for _, tc := range numCases {
		if got := normalizeNumber(tc.in); got != tc.want {
			t.Errorf("normalizeNumber(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if !isIdentStart('$') || !isIdentStart('_') || !isIdentStart('a') || isIdentStart('1') {
		t.Errorf("unexpected isIdentStart results")
	}
	if !isIdentPart('9') || !isIdentPart('_') || isIdentPart('-') {
		t.Errorf("unexpected isIdentPart results")
	}
	if !isHex('0') || !isHex('a') || !isHex('F') || isHex('g') {
		t.Errorf("unexpected isHex results")
	}
}
