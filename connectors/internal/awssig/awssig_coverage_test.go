// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package awssig

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHexSHA256Coverage(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want string
	}{
		{
			name: "empty_payload",
			in:   nil,
			want: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		},
		{
			name: "hello_world",
			in:   []byte("hello world"),
			want: "b94d27b9934d3e08a52e52d7da7dabfac484efe37a5380ee9088f7ace2efcde9",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := HexSHA256(tc.in); got != tc.want {
				t.Errorf("HexSHA256(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestURIEncodeCoverage(t *testing.T) {
	tests := []struct {
		name        string
		in          string
		encodeSlash bool
		want        string
	}{
		{name: "unreserved_passthrough", in: "AZaz09-_.~", encodeSlash: true, want: "AZaz09-_.~"},
		{name: "slash_preserved_in_path", in: "/a/b/c", encodeSlash: false, want: "/a/b/c"},
		{name: "slash_encoded_in_query", in: "/a/b/c", encodeSlash: true, want: "%2Fa%2Fb%2Fc"},
		{name: "reserved_uppercase_hex", in: "a+b=c&d%e", encodeSlash: true, want: "a%2Bb%3Dc%26d%25e"},
		{name: "utf8_bytes_encoded", in: "caf\u00e9", encodeSlash: false, want: "caf%C3%A9"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := URIEncode(tc.in, tc.encodeSlash); got != tc.want {
				t.Errorf("URIEncode(%q, %v) = %q, want %q", tc.in, tc.encodeSlash, got, tc.want)
			}
		})
	}
}

func TestCanonicalURICoverage(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty_defaults_to_root", in: "", want: "/"},
		{name: "root_preserved", in: "/", want: "/"},
		{name: "nested_path", in: "/v1/items/42", want: "/v1/items/42"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := canonicalURI(tc.in); got != tc.want {
				t.Errorf("canonicalURI(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestCanonicalQueryCoverage(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty_query", raw: "", want: ""},
		{name: "blank_segments_ignored", raw: "&b=2&&a=1&", want: "a=1&b=2"},
		{name: "duplicate_keys_sorted_by_value", raw: "k=z&k=a&k=m", want: "k=a&k=m&k=z"},
		{name: "key_without_equals", raw: "flag", want: "flag="},
		{name: "undecodable_escape_fallback", raw: "k=%ZZ", want: "k=%25ZZ"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := canonicalQuery(tc.raw); got != tc.want {
				t.Errorf("canonicalQuery(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestCanonicalHeadersCoverage(t *testing.T) {
	t.Run("uses_url_host_when_req_host_empty", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, "https://sts.us-east-1.amazonaws.com/", nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Host = ""
		req.Header.Set("X-Amz-Date", "20260601T000000Z")

		signed, canonical := canonicalHeaders(req, false)
		if signed != "host;x-amz-date" {
			t.Fatalf("signed = %q, want host;x-amz-date", signed)
		}
		wantCanonical := "host:sts.us-east-1.amazonaws.com\nx-amz-date:20260601T000000Z\n"
		if canonical != wantCanonical {
			t.Fatalf("canonical = %q, want %q", canonical, wantCanonical)
		}
	})

	t.Run("collapses_whitespace_and_includes_token", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "https://example.amazonaws.com/path", nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Host = "  example.amazonaws.com  "
		req.Header.Set("X-Amz-Date", "20260601T000000Z")
		req.Header.Set("X-Amz-Security-Token", "tok   part")

		signed, canonical := canonicalHeaders(req, true)
		if signed != "host;x-amz-date;x-amz-security-token" {
			t.Fatalf("signed = %q, want host;x-amz-date;x-amz-security-token", signed)
		}
		if !strings.Contains(canonical, "host:example.amazonaws.com\n") {
			t.Fatalf("canonical missing trimmed host: %q", canonical)
		}
		if !strings.Contains(canonical, "x-amz-security-token:tok part\n") {
			t.Fatalf("canonical missing collapsed token: %q", canonical)
		}
	})
}

func TestSignDeterminismAndUTCCoverage(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*60*60)
	localTime := time.Date(2026, 6, 15, 14, 0, 0, 0, loc)
	utcTime := localTime.UTC()
	creds := Creds{AKID: "AKIDTEST", Secret: "test-secret-key"}

	req1, _ := http.NewRequest(http.MethodPost, "https://sqs.eu-west-1.amazonaws.com/123/q", nil)
	req2, _ := http.NewRequest(http.MethodPost, "https://sqs.eu-west-1.amazonaws.com/123/q", nil)
	req3, _ := http.NewRequest(http.MethodPost, "https://sqs.eu-west-1.amazonaws.com/123/q", nil)

	Sign(req1, []byte("body-a"), "sqs", "eu-west-1", creds, localTime)
	Sign(req2, []byte("body-a"), "sqs", "eu-west-1", creds, utcTime)
	Sign(req3, []byte("body-b"), "sqs", "eu-west-1", creds, utcTime)

	if req1.Header.Get("Authorization") != req2.Header.Get("Authorization") {
		t.Fatalf("UTC normalization mismatch:\n local=%s\n utc=%s", req1.Header.Get("Authorization"), req2.Header.Get("Authorization"))
	}
	if req1.Header.Get("X-Amz-Date") != "20260615T120000Z" {
		t.Fatalf("X-Amz-Date = %q, want 20260615T120000Z", req1.Header.Get("X-Amz-Date"))
	}
	if req1.Header.Get("X-Amz-Security-Token") != "" {
		t.Fatalf("unexpected X-Amz-Security-Token when creds.Token is empty: %q", req1.Header.Get("X-Amz-Security-Token"))
	}
	if req2.Header.Get("Authorization") == req3.Header.Get("Authorization") {
		t.Fatal("different payload bodies produced identical signatures")
	}
}
