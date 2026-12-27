// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudemanagedagents

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// webhookSecretPrefix is the documented prefix on a CMA webhook signing secret (a 32-byte
// secret shown once at endpoint creation). The bytes after it are base64-encoded.
const webhookSecretPrefix = "whsec_"

// The headers every CMA delivery carries (the Standard Webhooks scheme): the event id, the
// unix second at which this ATTEMPT was signed (a retry is stamped again), and the signature
// list (platform.claude.com/docs/en/managed-agents/webhooks, read 2026-12-22).
const (
	webhookIDHeader        = "webhook-id"
	webhookTimestampHeader = "webhook-timestamp"
	webhookSignatureHeader = "webhook-signature"
)

// webhookSigHeader carries a signature over the body alone. Anthropic does not send it; it is
// what earlier versions of this receiver verified, so a relay that signs that way keeps
// working. It is read only when the delivery carries no webhook-signature.
const webhookSigHeader = "X-Webhook-Signature"

// deriveWebhookKey turns a whsec_-prefixed signing secret into the HMAC key. Per the
// Standard-Webhooks scheme the bytes after the prefix are base64; the key is those decoded
// bytes. If the remainder is not valid base64 (a non-standard secret), the raw remainder
// bytes are used so a valid round-trip is still possible — over-acceptance of the key
// encoding never weakens the signature check itself (a wrong key simply never verifies).
func deriveWebhookKey(secret string) []byte {
	rem := strings.TrimPrefix(strings.TrimSpace(secret), webhookSecretPrefix)
	if rem == "" {
		return nil
	}
	if b, err := base64.StdEncoding.DecodeString(rem); err == nil && len(b) > 0 {
		return b
	}
	if b, err := base64.RawStdEncoding.DecodeString(rem); err == nil && len(b) > 0 {
		return b
	}
	return []byte(rem)
}

// signedContent is what a CMA delivery signs: "{webhook-id}.{webhook-timestamp}.{body}".
func signedContent(id, timestamp string, body []byte) []byte {
	return append([]byte(id+"."+timestamp+"."), body...)
}

// verifyStandardWebhook reports whether one of the "v1,<base64>" signatures of a delivery
// authenticates its id, its timestamp and its body under key. It is FAIL-CLOSED: a missing
// key, id, timestamp or signature is false, and a signature of another version is not read.
func verifyStandardWebhook(key []byte, id, timestamp string, body []byte, signatures string) bool {
	if len(key) == 0 || id == "" || timestamp == "" {
		return false
	}
	want := computeWebhookMAC(key, signedContent(id, timestamp, body))
	for _, tok := range strings.Fields(signatures) {
		sig, ok := strings.CutPrefix(tok, "v1,")
		if !ok {
			continue
		}
		if got, err := base64.StdEncoding.DecodeString(sig); err == nil && hmac.Equal(got, want) {
			return true
		}
	}
	return false
}

// computeWebhookMAC is the raw HMAC-SHA256 of content keyed by key.
func computeWebhookMAC(key, content []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(content)
	return mac.Sum(nil)
}

// verifyWebhookSignature reports whether an X-Webhook-Signature value authenticates body under key. It is
// FAIL-CLOSED: an empty key or header is false (an unsigned payload is never trusted). The
// X-Webhook-Signature value may be a space-separated list (key rotation) of tokens, each
// optionally prefixed with a scheme id (e.g. "v1,<sig>" Standard-Webhooks, or "sha256=<sig>");
// each candidate signature is decoded as base64 (std/raw) or hex and compared in constant
// time (hmac.Equal). Any one match accepts.
func verifyWebhookSignature(key, body []byte, headerVal string) bool {
	if len(key) == 0 || strings.TrimSpace(headerVal) == "" {
		return false
	}
	want := computeWebhookMAC(key, body)
	for _, tok := range strings.Fields(headerVal) {
		sig := tok
		// Strip a scheme prefix: "v1,<sig>" (Standard Webhooks) or "sha256=<sig>".
		if i := strings.IndexByte(sig, ','); i >= 0 {
			sig = sig[i+1:]
		}
		sig = strings.TrimPrefix(sig, "sha256=")
		if got, err := base64.StdEncoding.DecodeString(sig); err == nil && hmac.Equal(got, want) {
			return true
		}
		if got, err := base64.RawStdEncoding.DecodeString(sig); err == nil && hmac.Equal(got, want) {
			return true
		}
		if got, err := hex.DecodeString(sig); err == nil && hmac.Equal(got, want) {
			return true
		}
	}
	return false
}

// signWebhookBody is the test/helper inverse of verifyWebhookSignature: it produces the
// "v1,<base64>" X-Webhook-Signature value of body under the given whsec_ secret.
func signWebhookBody(secret string, body []byte) string {
	mac := computeWebhookMAC(deriveWebhookKey(secret), body)
	return "v1," + base64.StdEncoding.EncodeToString(mac)
}
