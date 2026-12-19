// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package awssig

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCanonicalURIAndHeadersP64(t *testing.T) {
	if got := canonicalURI(""); got != "/" {
		t.Fatalf("canonicalURI(\"\") = %q, want \"/\"", got)
	}
	if got := canonicalURI("/v1/buckets/my-bucket"); got != "/v1/buckets/my-bucket" {
		t.Fatalf("canonicalURI path = %q", got)
	}

	req, err := http.NewRequest(http.MethodGet, "https://sts.us-east-1.amazonaws.com/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "" // force fallback to req.URL.Host
	req.Header.Set("X-Amz-Date", "  20260601T120000Z  ")
	req.Header.Set("X-Amz-Security-Token", "tok   with   spaces")

	signed, canon := canonicalHeaders(req, false)
	if signed != "host;x-amz-date" {
		t.Fatalf("signed without token = %q, want host;x-amz-date", signed)
	}
	wantCanon := "host:sts.us-east-1.amazonaws.com\nx-amz-date:20260601T120000Z\n"
	if canon != wantCanon {
		t.Fatalf("canonical without token = %q, want %q", canon, wantCanon)
	}

	signedTok, canonTok := canonicalHeaders(req, true)
	if signedTok != "host;x-amz-date;x-amz-security-token" {
		t.Fatalf("signed with token = %q", signedTok)
	}
	if !strings.Contains(canonTok, "x-amz-security-token:tok with spaces\n") {
		t.Fatalf("expected collapsed whitespace in token header, got %q", canonTok)
	}
}

func TestCanonicalQueryEdgeCasesP64(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"empty-segments", "b=2&&a=1&", "a=1&b=2"},
		{"valueless-key", "list-type", "list-type="},
		{"duplicate-keys-sorted-by-value", "k=z&k=a&k=m", "k=a&k=m&k=z"},
		{"malformed-escape-fallback", "bad=%ZZ", "bad=%25ZZ"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := canonicalQuery(tc.raw); got != tc.want {
				t.Errorf("canonicalQuery(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestURIEncodeUnreservedAndMultibyteP64(t *testing.T) {
	const unreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.~"
	if got := URIEncode(unreserved, true); got != unreserved {
		t.Fatalf("unreserved chars altered: %q", got)
	}
	if got := URIEncode("caf\u00e9/path", false); got != "caf%C3%A9/path" {
		t.Fatalf("URIEncode(encodeSlash=false) = %q, want caf%%C3%%A9/path", got)
	}
	if got := URIEncode("caf\u00e9/path", true); got != "caf%C3%A9%2Fpath" {
		t.Fatalf("URIEncode(encodeSlash=true) = %q, want caf%%C3%%A9%%2Fpath", got)
	}
}

func TestSignBodyTimezoneAndNoTokenP64(t *testing.T) {
	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got := HexSHA256(nil); got != emptySHA256 {
		t.Fatalf("HexSHA256(nil) = %q, want %q", got, emptySHA256)
	}

	creds := Creds{AKID: "AKIA" + "IOSFODNN7EXAMPLE", Secret: "test-secret-key"}
	utcTime := time.Date(2026, 6, 15, 10, 30, 0, 0, time.UTC)
	nonUTCTime := utcTime.In(time.FixedZone("UTC+3", 3*3600))

	req1, _ := http.NewRequest(http.MethodPost, "https://sqs.us-west-2.amazonaws.com/", nil)
	Sign(req1, []byte(`{"ok":true}`), "sqs", "us-west-2", creds, utcTime)

	req2, _ := http.NewRequest(http.MethodPost, "https://sqs.us-west-2.amazonaws.com/", nil)
	Sign(req2, []byte(`{"ok":true}`), "sqs", "us-west-2", creds, nonUTCTime)

	if req1.Header.Get("Authorization") != req2.Header.Get("Authorization") {
		t.Fatalf("non-UTC time produced different signature:\n utc=%s\n loc=%s",
			req1.Header.Get("Authorization"), req2.Header.Get("Authorization"))
	}
	if req1.Header.Get("X-Amz-Security-Token") != "" {
		t.Fatalf("X-Amz-Security-Token should be empty when Creds.Token is empty")
	}

	req3, _ := http.NewRequest(http.MethodPost, "https://sqs.us-west-2.amazonaws.com/", nil)
	Sign(req3, []byte(`{"ok":false}`), "sqs", "us-west-2", creds, utcTime)
	if req1.Header.Get("Authorization") == req3.Header.Get("Authorization") {
		t.Fatal("different payload body must produce different signature")
	}
}
