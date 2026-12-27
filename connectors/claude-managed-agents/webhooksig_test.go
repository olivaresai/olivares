// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudemanagedagents

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"testing"
)

// a realistic whsec_ secret: the bytes after the prefix are base64.
const testSecret = "whsec_" + "c2VjcmV0LWtleS0zMi1ieXRlcy1sb25nLWVub3VnaCE=" // base64("secret-key-32-bytes-long-enough!")

func TestVerifyWebhookSignatureRoundTrip(t *testing.T) {
	body := []byte(`{"type":"event","id":"event_1","data":{"type":"session.status_idled","id":"sesn_1"}}`)
	key := deriveWebhookKey(testSecret)
	if len(key) == 0 {
		t.Fatal("derived key is empty")
	}
	header := signWebhookBody(testSecret, body)
	if !verifyWebhookSignature(key, body, header) {
		t.Fatalf("a correctly signed body must verify; header=%q", header)
	}
}

func TestVerifyWebhookSignatureRejectsTamperedBody(t *testing.T) {
	body := []byte(`{"type":"event","id":"event_1"}`)
	key := deriveWebhookKey(testSecret)
	header := signWebhookBody(testSecret, body)
	tampered := []byte(`{"type":"event","id":"event_HIJACK"}`)
	if verifyWebhookSignature(key, tampered, header) {
		t.Fatal("a tampered body must NOT verify against the original signature")
	}
}

func TestVerifyWebhookSignatureRejectsWrongKey(t *testing.T) {
	body := []byte(`{"a":"b"}`)
	header := signWebhookBody(testSecret, body)
	wrong := deriveWebhookKey("whsec_" + base64.StdEncoding.EncodeToString([]byte("a-different-32-byte-secret-key!!!")))
	if verifyWebhookSignature(wrong, body, header) {
		t.Fatal("a signature under a different key must NOT verify (fail closed)")
	}
}

func TestVerifyWebhookSignatureFailClosedOnEmpty(t *testing.T) {
	body := []byte(`{}`)
	key := deriveWebhookKey(testSecret)
	if verifyWebhookSignature(nil, body, signWebhookBody(testSecret, body)) {
		t.Error("an empty key must never verify")
	}
	if verifyWebhookSignature(key, body, "") {
		t.Error("an empty signature header must never verify (unsigned payload not trusted)")
	}
	if verifyWebhookSignature(key, body, "   ") {
		t.Error("a blank signature header must never verify")
	}
}

// TestVerifyWebhookSignatureAcceptsAlternateEncodings proves the verifier tolerates the
// documented framings: bare base64, "v1,<base64>" (Standard Webhooks), "sha256=<hex>", and a
// space-separated list (key rotation) where only one entry matches.
func TestVerifyWebhookSignatureAcceptsAlternateEncodings(t *testing.T) {
	body := []byte(`payload-bytes`)
	key := deriveWebhookKey(testSecret)
	mac := hmac.New(sha256.New, key)
	mac.Write(body)
	sum := mac.Sum(nil)
	b64 := base64.StdEncoding.EncodeToString(sum)
	hx := hex.EncodeToString(sum)

	cases := map[string]string{
		"bare base64":       b64,
		"v1 prefixed":       "v1," + b64,
		"sha256 hex prefix": "sha256=" + hx,
		"rotation list":     "v1,AAAA " + "v1," + b64, // first entry bogus, second valid
	}
	for name, header := range cases {
		if !verifyWebhookSignature(key, body, header) {
			t.Errorf("%s: header %q should verify", name, header)
		}
	}
}

func TestDeriveWebhookKeyRequiresPrefix(t *testing.T) {
	if k := deriveWebhookKey("whsec_"); k != nil {
		t.Error("an empty secret body yields no key")
	}
	if k := deriveWebhookKey(""); k != nil {
		t.Error("an empty secret yields no key")
	}
	// A non-base64 remainder falls back to raw bytes (a valid key, just not base64).
	if k := deriveWebhookKey("whsec_not-base64-!!!"); len(k) == 0 {
		t.Error("a non-base64 secret body should fall back to raw bytes, not an empty key")
	}
}

// TestVerifyStandardWebhookKnownAnswer pins the documented signed content with a signature
// computed outside this package: HMAC-SHA256 over "{webhook-id}.{webhook-timestamp}.{body}".
func TestVerifyStandardWebhookKnownAnswer(t *testing.T) {
	const (
		id    = "whe_1"
		stamp = "1770000000"
		sig   = "v1,k/1dBYKgeNjUCV56HrifjOcjU0Ft63vLNsoZzzH7mcs="
	)
	key := deriveWebhookKey(testSecret)
	body := []byte(`{"type":"event","id":"whe_1"}`)
	if !verifyStandardWebhook(key, id, stamp, body, "v1,AAAA v1a,AAAA "+sig) {
		t.Fatal("the documented signature must verify, also inside a list")
	}
	for name, ok := range map[string]bool{
		"another id":            verifyStandardWebhook(key, "whe_2", stamp, body, sig),
		"another timestamp":     verifyStandardWebhook(key, id, "1770000001", body, sig),
		"another body":          verifyStandardWebhook(key, id, stamp, []byte(`{}`), sig),
		"no id":                 verifyStandardWebhook(key, "", stamp, body, sig),
		"no timestamp":          verifyStandardWebhook(key, id, "", body, sig),
		"no signature":          verifyStandardWebhook(key, id, stamp, body, ""),
		"no key":                verifyStandardWebhook(nil, id, stamp, body, sig),
		"no version":            verifyStandardWebhook(key, id, stamp, body, sig[len("v1,"):]),
		"a body-only signature": verifyStandardWebhook(key, id, stamp, body, signWebhookBody(testSecret, body)),
	} {
		if ok {
			t.Errorf("%s: must not verify", name)
		}
	}
}
