// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sigv4

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"
)

func p38ExpectedSig(req *http.Request, body []byte, service, region string, creds Credentials, t time.Time) string {
	t = t.UTC()
	amzDate := t.Format("20060102T150405Z")
	shortDate := t.Format("20060102")
	sum := sha256.Sum256(body)
	payloadHash := hex.EncodeToString(sum[:])

	signed, canonHeaders := canonicalHeaders(req, creds.SessionToken != "")
	canonReq := strings.Join([]string{
		req.Method,
		canonicalURI(req.URL.EscapedPath()),
		req.URL.RawQuery,
		canonHeaders,
		signed,
		payloadHash,
	}, "\n")
	canonSum := sha256.Sum256([]byte(canonReq))
	scope := strings.Join([]string{shortDate, region, service, "aws4_request"}, "/")
	sts := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(canonSum[:]),
	}, "\n")

	hmacStep := func(k, d []byte) []byte {
		h := hmac.New(sha256.New, k)
		h.Write(d)
		return h.Sum(nil)
	}
	kDate := hmacStep([]byte("AWS4"+creds.SecretAccessKey), []byte(shortDate))
	kRegion := hmacStep(kDate, []byte(region))
	kService := hmacStep(kRegion, []byte(service))
	kSigning := hmacStep(kService, []byte("aws4_request"))
	return hex.EncodeToString(hmacStep(kSigning, []byte(sts)))
}

func TestSignDeterministicHeaderFormatP38(t *testing.T) {
	body := []byte(`{"KeyId":"alias/demo"}`)
	req, err := http.NewRequest(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", "TrentService.Sign")

	creds := Credentials{
		AccessKeyID:     "TESTACCESSKEYID0001",
		SecretAccessKey: "test-" + "secret-material-p38",
	}
	// Non-UTC timezone must be normalized to UTC.
	cet := time.FixedZone("CET", 3600)
	ts := time.Date(2026, 5, 1, 14, 30, 45, 0, cet)

	origURL := req.URL.String()
	Sign(req, body, "kms", "us-east-1", creds, ts)

	if got, want := req.Header.Get("X-Amz-Date"), "20260501T133045Z"; got != want {
		t.Fatalf("X-Amz-Date = %q, want %q", got, want)
	}
	if got := req.Header.Get("X-Amz-Security-Token"); got != "" {
		t.Fatalf("unexpected X-Amz-Security-Token = %q", got)
	}
	if req.URL.String() != origURL || req.Method != http.MethodPost {
		t.Fatalf("Sign mutated request URL or method: %s %s", req.Method, req.URL.String())
	}

	wantSig := p38ExpectedSig(req, body, "kms", "us-east-1", creds, ts)
	wantAuth := "AWS4-HMAC-SHA256 Credential=TESTACCESSKEYID0001/20260501/us-east-1/kms/aws4_request, SignedHeaders=content-type;host;x-amz-date;x-amz-target, Signature=" + wantSig
	gotAuth := req.Header.Get("Authorization")
	if gotAuth != wantAuth {
		t.Fatalf("Authorization = %q, want %q", gotAuth, wantAuth)
	}

	// Signing again with identical inputs must be deterministic.
	Sign(req, body, "kms", "us-east-1", creds, ts)
	if req.Header.Get("Authorization") != gotAuth {
		t.Fatalf("second Sign call produced different Authorization header")
	}
}

func TestSignWithSessionTokenAndHostOverrideP38(t *testing.T) {
	body := []byte(`{"KeyId":"alias/demo"}`)
	ts := time.Date(2026, 6, 15, 8, 0, 0, 0, time.UTC)
	creds := Credentials{
		AccessKeyID:     "TESTACCESSKEYID0002",
		SecretAccessKey: "test-" + "secret-material-p38",
		SessionToken:    "test-sts-session-token-p38",
	}

	reqDefault, err := http.NewRequest(http.MethodPost, "https://kms.eu-west-1.amazonaws.com/", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	reqDefault.Header.Set("Content-Type", "application/x-amz-json-1.1")
	reqDefault.Header.Set("X-Amz-Target", "TrentService.Verify")
	Sign(reqDefault, body, "kms", "eu-west-1", creds, ts)

	if got := reqDefault.Header.Get("X-Amz-Security-Token"); got != creds.SessionToken {
		t.Fatalf("X-Amz-Security-Token = %q, want %q", got, creds.SessionToken)
	}
	authDefault := reqDefault.Header.Get("Authorization")
	if !strings.Contains(authDefault, "Signed"+"Headers=content-type;host;x-amz-date;x-amz-security-token;x-amz-target,") {
		t.Fatalf("Authorization missing x-amz-security-token in SignedHeaders: %q", authDefault)
	}

	reqOverride, err := http.NewRequest(http.MethodPost, "https://kms.eu-west-1.amazonaws.com/", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	reqOverride.Host = "kms-proxy.internal:8443"
	reqOverride.Header.Set("Content-Type", "application/x-amz-json-1.1")
	reqOverride.Header.Set("X-Amz-Target", "TrentService.Verify")
	Sign(reqOverride, body, "kms", "eu-west-1", creds, ts)

	if reqOverride.Header.Get("Authorization") == authDefault {
		t.Fatalf("expected Host override to change signature")
	}
}

func TestCanonicalHeadersWhitespaceCollapseP38(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "https://kms.us-west-2.amazonaws.com/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Host = ""
	req.Header.Set("Content-Type", "  application/x-amz-json-1.1 ;\tcharset=utf-8  ")
	req.Header.Set("X-Amz-Date", "20260701T000000Z")
	req.Header.Set("X-Amz-Target", "  TrentService.Encrypt  ")
	req.Header.Set("X-Amz-Security-Token", "tok  with   spaces")

	signed, canon := canonicalHeaders(req, false)
	if signed != "content-type;host;x-amz-date;x-amz-target" {
		t.Fatalf("signed = %q", signed)
	}
	wantCanon := "content-type:application/x-amz-json-1.1 ; charset=utf-8\n" +
		"host:kms.us-west-2.amazonaws.com\n" +
		"x-amz-date:20260701T000000Z\n" +
		"x-amz-target:TrentService.Encrypt\n"
	if canon != wantCanon {
		t.Fatalf("canonical = %q, want %q", canon, wantCanon)
	}

	signedWithTok, canonWithTok := canonicalHeaders(req, true)
	if signedWithTok != "content-type;host;x-amz-date;x-amz-security-token;x-amz-target" {
		t.Fatalf("signedWithTok = %q", signedWithTok)
	}
	if !strings.Contains(canonWithTok, "x-amz-security-token:tok with spaces\n") {
		t.Fatalf("canonical with token did not collapse spaces: %q", canonWithTok)
	}
}

func TestCanonicalURIAndCryptoHelpersP38(t *testing.T) {
	if got := canonicalURI(""); got != "/" {
		t.Fatalf("canonicalURI(\"\") = %q, want /", got)
	}
	if got := canonicalURI("/"); got != "/" {
		t.Fatalf("canonicalURI(\"/\") = %q, want /", got)
	}
	if got := canonicalURI("/v1/keys/abc"); got != "/v1/keys/abc" {
		t.Fatalf("canonicalURI(\"/v1/keys/abc\") = %q", got)
	}

	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got := hexSHA256(nil); got != emptySHA256 {
		t.Fatalf("hexSHA256(nil) = %q, want %q", got, emptySHA256)
	}
	if hexSHA256Str("sample") != hexSHA256([]byte("sample")) {
		t.Fatalf("hexSHA256Str mismatch with hexSHA256")
	}

	baseKey := hex.EncodeToString(signingKey("sec-a", "20260501", "us-east-1", "kms"))
	if len(baseKey) != 64 {
		t.Fatalf("signingKey hex length = %d, want 64", len(baseKey))
	}
	if hex.EncodeToString(signingKey("sec-b", "20260501", "us-east-1", "kms")) == baseKey {
		t.Fatalf("signingKey did not change with secret")
	}
	if hex.EncodeToString(signingKey("sec-a", "20260502", "us-east-1", "kms")) == baseKey {
		t.Fatalf("signingKey did not change with date")
	}
	if hex.EncodeToString(signingKey("sec-a", "20260501", "eu-central-1", "kms")) == baseKey {
		t.Fatalf("signingKey did not change with region")
	}
	if hex.EncodeToString(signingKey("sec-a", "20260501", "us-east-1", "sts")) == baseKey {
		t.Fatalf("signingKey did not change with service")
	}
}

func TestSignBodySensitivityAndEmptyPathP38(t *testing.T) {
	ts := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	creds := Credentials{
		AccessKeyID:     "TESTACCESSKEYID0003",
		SecretAccessKey: "test-" + "secret-body-p38",
	}

	reqA, err := http.NewRequest(http.MethodPost, "https://kms.eu-west-1.amazonaws.com", nil)
	if err != nil {
		t.Fatalf("new reqA: %v", err)
	}
	reqB, err := http.NewRequest(http.MethodPost, "https://kms.eu-west-1.amazonaws.com", nil)
	if err != nil {
		t.Fatalf("new reqB: %v", err)
	}

	Sign(reqA, []byte("payload-a"), "kms", "eu-west-1", creds, ts)
	Sign(reqB, []byte("payload-b"), "kms", "eu-west-1", creds, ts)

	authA := reqA.Header.Get("Authorization")
	authB := reqB.Header.Get("Authorization")
	if authA == "" || authB == "" {
		t.Fatalf("expected non-empty Authorization headers")
	}
	if authA == authB {
		t.Fatalf("expected different payloads to produce distinct signatures")
	}
}
