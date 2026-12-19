// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sigv4

import (
	"bytes"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSigningKeyOfficialVectors(t *testing.T) {
	cases := []struct {
		name      string
		secret    string
		shortDate string
		region    string
		service   string
		wantHex   string
	}{
		{
			name:      "aws docs iam 20120215",
			secret:    "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY",
			shortDate: "20120215",
			region:    "us-east-1",
			service:   "iam",
			wantHex:   "f4780e2d9f65fa895f9c67b32ce1baf0b0d8a43505a000a1a9e090d414db404d",
		},
		{
			name:      "aws test suite service 20150830",
			secret:    "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY",
			shortDate: "20150830",
			region:    "us-east-1",
			service:   "service",
			wantHex:   "938127b5336810ddb6a5d6af445fcac9e371f9ed418ed386b022aed82901be75",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := hex.EncodeToString(signingKey(tc.secret, tc.shortDate, tc.region, tc.service))
			if got != tc.wantHex {
				t.Fatalf("signingKey = %s, want %s", got, tc.wantHex)
			}
		})
	}
}

func TestPayloadHashing(t *testing.T) {
	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got := hexSHA256(nil); got != emptySHA256 {
		t.Fatalf("hexSHA256(nil) = %s, want %s", got, emptySHA256)
	}
	if got := hexSHA256([]byte{}); got != emptySHA256 {
		t.Fatalf("hexSHA256(empty) = %s, want %s", got, emptySHA256)
	}
	if got := hexSHA256Str("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("hexSHA256Str(abc) = %s", got)
	}
	body := []byte(`{"KeyId":"alias/olivares-ledger","Message":"AAAA","MessageType":"DIGEST","SigningAlgorithm":"ECDSA_SHA_256"}`)
	const wantKMS = "b35bee94d13ff043ef3963d4eaeca280bb44324a8b009c1f4f3bfb7c774168d5"
	if got := hexSHA256(body); got != wantKMS {
		t.Fatalf("hexSHA256(kms body) = %s, want %s", got, wantKMS)
	}
}

func TestCanonicalURI(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "", want: "/"},
		{in: "/", want: "/"},
		{in: "/v1/keys", want: "/v1/keys"},
		{in: "/a%20b/c", want: "/a%20b/c"},
	}
	for _, tc := range cases {
		if got := canonicalURI(tc.in); got != tc.want {
			t.Errorf("canonicalURI(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCanonicalHeaders(t *testing.T) {
	t.Run("without session token collapses whitespace and sorts", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "https://kms.eu-west-1.amazonaws.com/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "  application/x-amz-json-1.1  ")
		req.Header.Set("X-Amz-Date", "20260615T123045Z")
		req.Header.Set("X-Amz-Target", "  TrentService.Sign   extra  ")
		req.Header.Set("X-Ignored", "should-not-be-signed")

		signed, canon := canonicalHeaders(req, false)
		wantSigned := "content-type;host;x-amz-date;x-amz-target"
		wantCanon := "content-type:application/x-amz-json-1.1\n" +
			"host:kms.eu-west-1.amazonaws.com\n" +
			"x-amz-date:20260615T123045Z\n" +
			"x-amz-target:TrentService.Sign extra\n"
		if signed != wantSigned {
			t.Fatalf("signed = %q, want %q", signed, wantSigned)
		}
		if canon != wantCanon {
			t.Fatalf("canonical =\n%q\nwant:\n%q", canon, wantCanon)
		}
	})

	t.Run("with session token and explicit Host override", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "https://127.0.0.1:4566/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "kms.us-west-2.amazonaws.com"
		req.Header.Set("Content-Type", "application/x-amz-json-1.1")
		req.Header.Set("X-Amz-Date", "20260615T123045Z")
		req.Header.Set("X-Amz-Target", "TrentService.GetPublicKey")
		req.Header.Set("X-Amz-Security-Token", "tok-abc")

		signed, canon := canonicalHeaders(req, true)
		wantSigned := "content-type;host;x-amz-date;x-amz-security-token;x-amz-target"
		if signed != wantSigned {
			t.Fatalf("signed = %q, want %q", signed, wantSigned)
		}
		if !strings.Contains(canon, "host:kms.us-west-2.amazonaws.com\n") {
			t.Fatalf("Host override not reflected in canonical headers:\n%s", canon)
		}
		if !strings.Contains(canon, "x-amz-security-token:tok-abc\n") {
			t.Fatalf("session token missing in canonical headers:\n%s", canon)
		}
	})

	t.Run("empty x-amz-target remains signed for KMS JSON protocol", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "https://kms.eu-west-1.amazonaws.com", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Amz-Date", "20260615T123045Z")
		signed, canon := canonicalHeaders(req, false)
		if signed != "content-type;host;x-amz-date;x-amz-target" {
			t.Fatalf("signed = %q", signed)
		}
		if !strings.Contains(canon, "x-amz-target:\n") {
			t.Fatalf("expected empty x-amz-target line in canonical headers:\n%s", canon)
		}
	})
}

func TestSignKMSTargetReferenceVectors(t *testing.T) {
	when := time.Date(2026, 6, 15, 12, 30, 45, 0, time.UTC)
	body := []byte(`{"KeyId":"alias/olivares-ledger","Message":"AAAA","MessageType":"DIGEST","SigningAlgorithm":"ECDSA_SHA_256"}`)

	t.Run("without session token", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "https://kms.eu-west-1.amazonaws.com/", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-amz-json-1.1")
		req.Header.Set("X-Amz-Target", "TrentService.Sign")

		creds := Credentials{
			AccessKeyID:     "TESTACCESSKEYID00001",
			SecretAccessKey: "test-secret-access-key-for-sigv4-unit-test",
		}
		Sign(req, body, "kms", "eu-west-1", creds, when)

		if got := req.Header.Get("X-Amz-Date"); got != "20260615T123045Z" {
			t.Fatalf("X-Amz-Date = %q, want 20260615T123045Z", got)
		}
		if got := req.Header.Get("X-Amz-Security-Token"); got != "" {
			t.Fatalf("unexpected X-Amz-Security-Token = %q", got)
		}
		wantAuth := "AWS4-HMAC-SHA256 Credential=TESTACCESSKEYID00001/20260615/eu-west-1/kms/aws4_request, " +
			"SignedHeaders=content-type;host;x-amz-date;x-amz-target, " +
			"Signature=36d69ab02faa86a0802f33cc0c5d8ddffb4f4070947e6c1943d51623301f8706"
		if got := req.Header.Get("Authorization"); got != wantAuth {
			t.Fatalf("Authorization =\n %q\nwant:\n %q", got, wantAuth)
		}
	})

	t.Run("with session token", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "https://kms.eu-west-1.amazonaws.com/", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-amz-json-1.1")
		req.Header.Set("X-Amz-Target", "TrentService.Sign")

		creds := Credentials{
			AccessKeyID:     "TESTACCESSKEYID00001",
			SecretAccessKey: "test-secret-access-key-for-sigv4-unit-test",
			SessionToken:    "test-session-token-123",
		}
		Sign(req, body, "kms", "eu-west-1", creds, when)

		if got := req.Header.Get("X-Amz-Security-Token"); got != "test-session-token-123" {
			t.Fatalf("X-Amz-Security-Token = %q, want test-session-token-123", got)
		}
		wantAuth := "AWS4-HMAC-SHA256 Credential=TESTACCESSKEYID00001/20260615/eu-west-1/kms/aws4_request, " +
			"SignedHeaders=content-type;host;x-amz-date;x-amz-security-token;x-amz-target, " +
			"Signature=547d8d7c959b03f69b3304fa24ef8a43b9cd5a48897a08dc2757687d1b0d0daa"
		if got := req.Header.Get("Authorization"); got != wantAuth {
			t.Fatalf("Authorization =\n %q\nwant:\n %q", got, wantAuth)
		}
	})
}

func TestSignConvertsTimestampToUTC(t *testing.T) {
	body := []byte(`{"KeyId":"k1"}`)
	creds := Credentials{AccessKeyID: "AKID1", SecretAccessKey: "secret1"}

	utcTime := time.Date(2026, 6, 15, 12, 30, 45, 0, time.UTC)
	plusTwo := time.FixedZone("UTC+2", 2*3600)
	localTime := time.Date(2026, 6, 15, 14, 30, 45, 0, plusTwo)

	makeSigned := func(at time.Time) (string, string) {
		req, err := http.NewRequest(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-amz-json-1.1")
		req.Header.Set("X-Amz-Target", "TrentService.Sign")
		Sign(req, body, "kms", "us-east-1", creds, at)
		return req.Header.Get("X-Amz-Date"), req.Header.Get("Authorization")
	}

	d1, a1 := makeSigned(utcTime)
	d2, a2 := makeSigned(localTime)
	if d1 != d2 || a1 != a2 {
		t.Fatalf("timezone conversion mismatch:\n UTC:   date=%q auth=%q\n Local: date=%q auth=%q", d1, a1, d2, a2)
	}
}

func TestSignDeterminismAndMutationScope(t *testing.T) {
	when := time.Date(2026, 6, 15, 12, 30, 45, 0, time.UTC)
	body := []byte(`{"KeyId":"k1"}`)
	bodyCopy := append([]byte(nil), body...)
	creds := Credentials{AccessKeyID: "AKID1", SecretAccessKey: "secret1"}

	build := func() *http.Request {
		req, err := http.NewRequest(http.MethodPost, "https://kms.us-east-1.amazonaws.com/v1?x=1", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-amz-json-1.1")
		req.Header.Set("X-Amz-Target", "TrentService.Sign")
		req.Header.Set("X-Custom", "keep-me")
		return req
	}

	r1 := build()
	r2 := build()
	Sign(r1, body, "kms", "us-east-1", creds, when)
	Sign(r2, body, "kms", "us-east-1", creds, when)

	if r1.Header.Get("Authorization") != r2.Header.Get("Authorization") {
		t.Fatal("Sign is not deterministic")
	}
	if r1.Method != http.MethodPost {
		t.Fatalf("Method mutated to %q", r1.Method)
	}
	if r1.URL.String() != "https://kms.us-east-1.amazonaws.com/v1?x=1" {
		t.Fatalf("URL mutated to %q", r1.URL.String())
	}
	if r1.Header.Get("X-Custom") != "keep-me" {
		t.Fatalf("unrelated header mutated to %q", r1.Header.Get("X-Custom"))
	}
	if !bytes.Equal(body, bodyCopy) {
		t.Fatal("body slice was mutated")
	}
}

func TestSignSensitivity(t *testing.T) {
	when := time.Date(2026, 6, 15, 12, 30, 45, 0, time.UTC)
	baseCreds := Credentials{AccessKeyID: "AKID1", SecretAccessKey: "secret1"}
	baseBody := []byte(`{"KeyId":"k1"}`)

	signWith := func(method, rawURL, contentType, target, service, region string, body []byte, creds Credentials, at time.Time) string {
		req, err := http.NewRequest(method, rawURL, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("X-Amz-Target", target)
		Sign(req, body, service, region, creds, at)
		return req.Header.Get("Authorization")
	}

	base := signWith(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", "application/x-amz-json-1.1", "TrentService.Sign", "kms", "us-east-1", baseBody, baseCreds, when)

	variants := []struct {
		name string
		auth string
	}{
		{"method", signWith(http.MethodPut, "https://kms.us-east-1.amazonaws.com/", "application/x-amz-json-1.1", "TrentService.Sign", "kms", "us-east-1", baseBody, baseCreds, when)},
		{"path", signWith(http.MethodPost, "https://kms.us-east-1.amazonaws.com/other", "application/x-amz-json-1.1", "TrentService.Sign", "kms", "us-east-1", baseBody, baseCreds, when)},
		{"query", signWith(http.MethodPost, "https://kms.us-east-1.amazonaws.com/?a=1", "application/x-amz-json-1.1", "TrentService.Sign", "kms", "us-east-1", baseBody, baseCreds, when)},
		{"content-type", signWith(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", "application/json", "TrentService.Sign", "kms", "us-east-1", baseBody, baseCreds, when)},
		{"target", signWith(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", "application/x-amz-json-1.1", "TrentService.GetPublicKey", "kms", "us-east-1", baseBody, baseCreds, when)},
		{"service", signWith(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", "application/x-amz-json-1.1", "TrentService.Sign", "sts", "us-east-1", baseBody, baseCreds, when)},
		{"region", signWith(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", "application/x-amz-json-1.1", "TrentService.Sign", "kms", "eu-west-1", baseBody, baseCreds, when)},
		{"body", signWith(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", "application/x-amz-json-1.1", "TrentService.Sign", "kms", "us-east-1", []byte(`{"KeyId":"k2"}`), baseCreds, when)},
		{"secret", signWith(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", "application/x-amz-json-1.1", "TrentService.Sign", "kms", "us-east-1", baseBody, Credentials{AccessKeyID: "AKID1", SecretAccessKey: "secret2"}, when)},
		{"token", signWith(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", "application/x-amz-json-1.1", "TrentService.Sign", "kms", "us-east-1", baseBody, Credentials{AccessKeyID: "AKID1", SecretAccessKey: "secret1", SessionToken: "tok"}, when)},
		{"timestamp", signWith(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", "application/x-amz-json-1.1", "TrentService.Sign", "kms", "us-east-1", baseBody, baseCreds, when.Add(time.Second))},
	}

	for _, tc := range variants {
		if tc.auth == base {
			t.Errorf("changing %s did not change Authorization header", tc.name)
		}
	}
}
