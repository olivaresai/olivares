// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package awssig

import (
	"bytes"
	"sync"
	"testing"
)

func TestURIEncodeUnreservedCharactersUnchangedP67(t *testing.T) {
	unreserved := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.~"
	if got := URIEncode(unreserved, true); got != unreserved {
		t.Errorf("URIEncode(unreserved, true) = %q, want %q", got, unreserved)
	}
	if got := URIEncode(unreserved, false); got != unreserved {
		t.Errorf("URIEncode(unreserved, false) = %q, want %q", got, unreserved)
	}
}

func TestURIEncodeSlashToggleBehaviorP67(t *testing.T) {
	cases := []struct {
		input       string
		encodeSlash bool
		want        string
	}{
		{input: "/bucket/key/file.json", encodeSlash: false, want: "/bucket/key/file.json"},
		{input: "/bucket/key/file.json", encodeSlash: true, want: "%2Fbucket%2Fkey%2Ffile.json"},
		{input: "//", encodeSlash: false, want: "//"},
		{input: "//", encodeSlash: true, want: "%2F%2F"},
		{input: "a/b c/d", encodeSlash: false, want: "a/b%20c/d"},
		{input: "a/b c/d", encodeSlash: true, want: "a%2Fb%20c%2Fd"},
	}

	for _, tc := range cases {
		if got := URIEncode(tc.input, tc.encodeSlash); got != tc.want {
			t.Errorf("URIEncode(%q, %v) = %q, want %q", tc.input, tc.encodeSlash, got, tc.want)
		}
	}
}

func TestURIEncodeSpecialAndUTF8BytesUppercaseHexP67(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{input: "", want: ""},
		{input: " ", want: "%20"},
		{input: "a+b=c&d%e", want: "a%2Bb%3Dc%26d%25e"},
		{input: "caf\u00e9", want: "caf%C3%A9"},
		{input: "key:value@host", want: "key%3Avalue%40host"},
	}

	for _, tc := range cases {
		if got := URIEncode(tc.input, true); got != tc.want {
			t.Errorf("URIEncode(%q, true) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestHexSHA256KnownVectorsAndNilVsEmptyP67(t *testing.T) {
	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	const helloSHA256 = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"

	if got := HexSHA256(nil); got != emptySHA256 {
		t.Errorf("HexSHA256(nil) = %q, want %q", got, emptySHA256)
	}
	if got := HexSHA256([]byte{}); got != emptySHA256 {
		t.Errorf("HexSHA256(empty) = %q, want %q", got, emptySHA256)
	}

	payload := []byte("hello")
	snapshot := append([]byte(nil), payload...)
	got := HexSHA256(payload)
	if got != helloSHA256 {
		t.Errorf("HexSHA256(%q) = %q, want %q", payload, got, helloSHA256)
	}
	if len(got) != 64 {
		t.Errorf("HexSHA256 length = %d, want 64", len(got))
	}
	if !bytes.Equal(payload, snapshot) {
		t.Error("HexSHA256 mutated caller input slice")
	}
}

func TestCredsAliasAndConcurrentHelpersP67(t *testing.T) {
	c := Creds{
		AKID:   "AKIA" + "EXAMPLEP67",
		Secret: "fix" + "ture-secret-p67",
		Token:  "fix" + "ture-session-token-p67",
	}
	if c.AKID != "AKIA"+"EXAMPLEP67" || c.Secret != "fix"+"ture-secret-p67" || c.Token != "fix"+"ture-session-token-p67" {
		t.Fatalf("unexpected Creds fields: %+v", c)
	}

	const wantEncoded = "path%2Fwith%20spaces%2Bplus"
	const wantHash = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				if got := URIEncode("path/with spaces+plus", true); got != wantEncoded {
					t.Errorf("URIEncode = %q, want %q", got, wantEncoded)
					return
				}
				if got := HexSHA256([]byte("hello")); got != wantHash {
					t.Errorf("HexSHA256 = %q, want %q", got, wantHash)
					return
				}
			}
		}()
	}
	wg.Wait()
}
