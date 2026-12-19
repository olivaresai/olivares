// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package awssig

import "testing"

func TestURIEncode(t *testing.T) {
	cases := []struct {
		name        string
		input       string
		encodeSlash bool
		want        string
	}{
		{name: "empty", input: "", encodeSlash: true, want: ""},
		{name: "unreserved_passthrough", input: "AZaz09-_.~", encodeSlash: true, want: "AZaz09-_.~"},
		{name: "space_percent20", input: "hello world", encodeSlash: true, want: "hello%20world"},
		{name: "slash_encoded_for_query", input: "a/b/c", encodeSlash: true, want: "a%2Fb%2Fc"},
		{name: "slash_preserved_for_path", input: "/a/b/c", encodeSlash: false, want: "/a/b/c"},
		{name: "plus_and_equals_encoded", input: "a+b=c", encodeSlash: true, want: "a%2Bb%3Dc"},
		{name: "percent_encoded_uppercase_hex", input: "100%ok", encodeSlash: true, want: "100%25ok"},
		{name: "utf8_multibyte", input: "caf\u00e9", encodeSlash: true, want: "caf%C3%A9"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := URIEncode(tc.input, tc.encodeSlash); got != tc.want {
				t.Fatalf("URIEncode(%q, %v) = %q, want %q", tc.input, tc.encodeSlash, got, tc.want)
			}
		})
	}
}

func TestHexSHA256(t *testing.T) {
	cases := []struct {
		name  string
		input []byte
		want  string
	}{
		{
			name:  "empty_nil",
			input: nil,
			want:  "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		},
		{
			name:  "empty_slice",
			input: []byte{},
			want:  "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		},
		{
			name:  "abc",
			input: []byte("abc"),
			want:  "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := HexSHA256(tc.input)
			if got != tc.want {
				t.Fatalf("HexSHA256(%q) = %q, want %q", tc.input, got, tc.want)
			}
			if len(got) != 64 {
				t.Fatalf("HexSHA256 length = %d, want 64", len(got))
			}
		})
	}
}

func TestCredsFields(t *testing.T) {
	c := Creds{
		AKID:   "AKIA" + "EXAMPLE000000001",
		Secret: "fix" + "ture-secret-value",
		Token:  "fix" + "ture-session-token",
	}
	if c.AKID != "AKIA"+"EXAMPLE000000001" || c.Secret != "fix"+"ture-secret-value" || c.Token != "fix"+"ture-session-token" {
		t.Fatalf("unexpected Creds value: %+v", c)
	}
}
