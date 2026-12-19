// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package awssig

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCanonicalURIP39(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "/"},
		{"/", "/"},
		{"/v1/items", "/v1/items"},
		{"/bucket/key%20name", "/bucket/key%20name"},
	}
	for _, tc := range cases {
		if got := canonicalURI(tc.in); got != tc.want {
			t.Errorf("canonicalURI(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestURIEncodeExhaustiveP39(t *testing.T) {
	unreserved := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.~"
	if got := URIEncode(unreserved, true); got != unreserved {
		t.Fatalf("URIEncode(unreserved, true) = %q, want %q", got, unreserved)
	}
	if got := URIEncode(unreserved, false); got != unreserved {
		t.Fatalf("URIEncode(unreserved, false) = %q, want %q", got, unreserved)
	}

	cases := []struct {
		name        string
		in          string
		encodeSlash bool
		want        string
	}{
		{"empty", "", true, ""},
		{"slash kept", "a/b/c", false, "a/b/c"},
		{"slash encoded", "a/b/c", true, "a%2Fb%2Fc"},
		{"space and percent", "100% ok", true, "100%25%20ok"},
		{"plus and equals", "a+b=c", true, "a%2Bb%3Dc"},
		{"utf8 multibyte uppercase hex", "caf\u00e9", true, "caf%C3%A9"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := URIEncode(tc.in, tc.encodeSlash); got != tc.want {
				t.Errorf("URIEncode(%q, %v) = %q, want %q", tc.in, tc.encodeSlash, got, tc.want)
			}
		})
	}
}

func TestCanonicalQueryEdgeCasesP39(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"only ampersands", "&&&", ""},
		{"empty segments skipped", "&b=2&&a=1&", "a=1&b=2"},
		{"key without equals", "flag", "flag="},
		{"duplicate keys sorted by value", "k=z&k=a&k=m", "k=a&k=m&k=z"},
		{"plus becomes space percent20", "q=hello+world", "q=hello%20world"},
		{"encoded plus preserved", "q=hello%2Bworld", "q=hello%2Bworld"},
		{"malformed escape falls back to raw", "k=%ZZ", "k=%25ZZ"},
		{"malformed key escape falls back to raw", "%ZZ=v", "%25ZZ=v"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := canonicalQuery(tc.raw); got != tc.want {
				t.Errorf("canonicalQuery(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestCanonicalHeadersHostFallbackAndWhitespaceP39(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://sqs.us-west-2.amazonaws.com/123/q", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Host = "" // force fallback to req.URL.Host
	req.Header.Set("X-Amz-Date", "  20260720T120000Z  ")

	signed, canon := canonicalHeaders(req, false)
	if signed != "host;x-amz-date" {
		t.Fatalf("signed = %q, want host;x-amz-date", signed)
	}
	wantCanon := "host:sqs.us-west-2.amazonaws.com\nx-amz-date:20260720T120000Z\n"
	if canon != wantCanon {
		t.Fatalf("canon = %q, want %q", canon, wantCanon)
	}

	req.Host = "override.example.com"
	req.Header.Set("X-Amz-Security-Token", "tok   with\tspaces")
	signedTok, canonTok := canonicalHeaders(req, true)
	if signedTok != "host;x-amz-date;x-amz-security-token" {
		t.Fatalf("signedTok = %q, want host;x-amz-date;x-amz-security-token", signedTok)
	}
	wantCanonTok := "host:override.example.com\nx-amz-date:20260720T120000Z\nx-amz-security-token:tok with spaces\n"
	if canonTok != wantCanonTok {
		t.Fatalf("canonTok = %q, want %q", canonTok, wantCanonTok)
	}
}

func TestSignBodyTimezoneAndMutationInvariantsP39(t *testing.T) {
	creds := Creds{AKID: "AKIA" + "IOSFODNN7EXAMPLE", Secret: "wJalrXUt" + "nFEMI/K7MDENG/" + "bPxRfiCYEXAMPLEKEY"}
	utcTime := time.Date(2026, 7, 20, 10, 15, 30, 0, time.UTC)
	plusTwo := utcTime.In(time.FixedZone("CEST", 2*3600))

	reqUTC, _ := http.NewRequest(http.MethodPost, "https://sts.amazonaws.com/?Action=GetCallerIdentity", nil)
	reqUTC.Header.Set("X-Custom", "keep-me")
	Sign(reqUTC, nil, "sts", "us-east-1", creds, utcTime)

	reqTZ, _ := http.NewRequest(http.MethodPost, "https://sts.amazonaws.com/?Action=GetCallerIdentity", nil)
	Sign(reqTZ, []byte{}, "sts", "us-east-1", creds, plusTwo)

	if reqUTC.Header.Get("Authorization") != reqTZ.Header.Get("Authorization") {
		t.Fatalf("UTC and non-UTC timezone or nil vs empty body signatures differ:\n %s\n %s",
			reqUTC.Header.Get("Authorization"), reqTZ.Header.Get("Authorization"))
	}
	if reqUTC.Header.Get("X-Amz-Security-Token") != "" {
		t.Fatalf("unexpected X-Amz-Security-Token when creds.Token is empty")
	}
	if strings.Contains(reqUTC.Header.Get("Authorization"), "x-amz-security-token") {
		t.Fatalf("unexpected x-amz-security-token in SignedHeaders without token")
	}
	if reqUTC.Header.Get("X-Custom") != "keep-me" || reqUTC.Method != http.MethodPost || reqUTC.URL.RawQuery != "Action=GetCallerIdentity" {
		t.Fatalf("Sign mutated unrelated request fields")
	}

	// Non-empty body changes signature.
	reqBody, _ := http.NewRequest(http.MethodPost, "https://sts.amazonaws.com/?Action=GetCallerIdentity", nil)
	Sign(reqBody, []byte(`{"k":"v"}`), "sts", "us-east-1", creds, utcTime)
	if reqBody.Header.Get("Authorization") == reqUTC.Header.Get("Authorization") {
		t.Fatal("different payload must produce different signature")
	}
}

func TestHexSHA256VectorsP39(t *testing.T) {
	cases := []struct {
		in   []byte
		want string
	}{
		{nil, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{[]byte(""), "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{[]byte("abc"), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
	}
	for _, tc := range cases {
		if got := HexSHA256(tc.in); got != tc.want {
			t.Errorf("HexSHA256(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
