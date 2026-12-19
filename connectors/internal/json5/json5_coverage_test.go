// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package json5

import (
	"reflect"
	"strings"
	"testing"
)

func TestUnmarshalValuesAndContainers(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want any
	}{
		{
			name: "boolean true",
			in:   " true ",
			want: true,
		},
		{
			name: "boolean false",
			in:   "/* lead */ false // tail\n",
			want: false,
		},
		{
			name: "null literal",
			in:   "null",
			want: nil,
		},
		{
			name: "plus Infinity and plus NaN normalize to null",
			in:   "{a: +Infinity, b: +NaN, c: -NaN}",
			want: map[string]any{"a": nil, "b": nil, "c": nil},
		},
		{
			name: "empty object and empty array",
			in:   "{obj: {}, arr: []}",
			want: map[string]any{"obj": map[string]any{}, "arr": nil},
		},
		{
			name: "array with trailing comma and comments",
			in:   "[1, /* mid */ 2, 3,]",
			want: []any{float64(1), float64(2), float64(3)},
		},
		{
			name: "signed hex and uppercase 0X",
			in:   "{pos: +0x1a, neg: -0Xff, zero: 0x0}",
			want: map[string]any{"pos": float64(26), "neg": float64(-255), "zero": float64(0)},
		},
		{
			name: "negative leading dot and scientific notation",
			in:   "{ndot: -.25, exp: 1.5e2, nexp: -2E-1}",
			want: map[string]any{"ndot": -0.25, "exp": float64(150), "nexp": -0.2},
		},
		{
			name: "quoted and dollar underscore keys",
			in:   `{"quoted-key": 1, 'single-key': 2, $dollar: 3, _under_1: 4}`,
			want: map[string]any{"quoted-key": float64(1), "single-key": float64(2), "$dollar": float64(3), "_under_1": float64(4)},
		},
		{
			name: "string escape sequences and CRLF continuation",
			in:   "{a: \"a\\bb\\fc\\nd\\re\\tf\\vg\\0h\\/i\\\\j\", b: 'line1\\\r\nline2', c: 'line1\\\rline2', d: '\\z'}",
			want: map[string]any{
				"a": "a\bb\fc\nd\re\tf\vg\x00h/i\\j",
				"b": "line1line2",
				"c": "line1line2",
				"d": "z",
			},
		},
		{
			name: "unpaired high surrogate falls back gracefully",
			in:   `{s: "\uD83D\u0041"}`,
			want: map[string]any{"s": "\uFFFDA"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got any
			if err := Unmarshal([]byte(tt.in), &got); err != nil {
				t.Fatalf("Unmarshal(%q) error = %v", tt.in, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Unmarshal(%q) = %#v, want %#v", tt.in, got, tt.want)
			}
		})
	}
}

func TestUnmarshalErrorCases(t *testing.T) {
	tests := []struct {
		name        string
		in          []byte
		wantErrPart string
	}{
		{
			name:        "empty input",
			in:          []byte("   "),
			wantErrPart: "unexpected end of input",
		},
		{
			name:        "trailing data after value",
			in:          []byte(`{a: 1} extra`),
			wantErrPart: "unexpected trailing data",
		},
		{
			name:        "unterminated block comment",
			in:          []byte(`/* never closed`),
			wantErrPart: "unterminated block comment",
		},
		{
			name:        "unexpected identifier",
			in:          []byte(`undefined`),
			wantErrPart: "unexpected identifier",
		},
		{
			name:        "unexpected token",
			in:          []byte(`@`),
			wantErrPart: "unexpected token",
		},
		{
			name:        "missing colon in object",
			in:          []byte(`{a 1}`),
			wantErrPart: "expected ':'",
		},
		{
			name:        "missing comma in object",
			in:          []byte(`{a: 1 b: 2}`),
			wantErrPart: "expected ',' or '}'",
		},
		{
			name:        "missing object key",
			in:          []byte(`{123: "v"}`),
			wantErrPart: "expected object key",
		},
		{
			name:        "unterminated string",
			in:          []byte(`"hello`),
			wantErrPart: "unterminated string",
		},
		{
			name:        "unterminated escape",
			in:          []byte(`"hello\`),
			wantErrPart: "unterminated escape",
		},
		{
			name:        "invalid nul escape followed by digit",
			in:          []byte(`"\01"`),
			wantErrPart: "invalid nul escape",
		},
		{
			name:        "invalid hex escape",
			in:          []byte(`"\x4"`),
			wantErrPart: "invalid hex escape",
		},
		{
			name:        "invalid hex escape digit",
			in:          []byte(`"\xGG"`),
			wantErrPart: "invalid hex escape",
		},
		{
			name:        "invalid hex number without digits",
			in:          []byte(`0x`),
			wantErrPart: "invalid hex number",
		},
		{
			name:        "lone plus sign",
			in:          []byte(`+`),
			wantErrPart: "invalid number",
		},
		{
			name:        "invalid utf-8 inside string",
			in:          []byte{'"', 0xff, '"'},
			wantErrPart: "invalid utf-8 in string",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got any
			err := Unmarshal(tt.in, &got)
			if err == nil {
				t.Fatalf("Unmarshal(%q) = nil error, want substring %q", string(tt.in), tt.wantErrPart)
			}
			if !strings.Contains(err.Error(), tt.wantErrPart) {
				t.Errorf("Unmarshal(%q) error = %q, want substring %q", string(tt.in), err.Error(), tt.wantErrPart)
			}
		})
	}
}

func TestHelperFunctions(t *testing.T) {
	normTests := []struct {
		in   string
		want string
	}{
		{"+42", "42"},
		{".5", "0.5"},
		{"-.5", "-0.5"},
		{"4.", "4.0"},
		{"+.5", "0.5"},
		{"-7.", "-7.0"},
	}
	for _, tt := range normTests {
		if got := normalizeNumber(tt.in); got != tt.want {
			t.Errorf("normalizeNumber(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}

	if !isIdentStart('$') || !isIdentStart('_') || !isIdentStart('a') || isIdentStart('9') {
		t.Error("unexpected isIdentStart result")
	}
	if !isIdentPart('9') || !isIdentPart('_') || isIdentPart('-') {
		t.Error("unexpected isIdentPart result")
	}
	for _, b := range []byte{'0', '9', 'a', 'f', 'A', 'F'} {
		if !isHex(b) {
			t.Errorf("isHex(%q) = false, want true", b)
		}
	}
	for _, b := range []byte{'g', 'G', '/', ':'} {
		if isHex(b) {
			t.Errorf("isHex(%q) = true, want false", b)
		}
	}
}
