// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// RefusalTokenPrefix identifies compact Ed25519-signed refusal proofs (`orf2.…`).
const RefusalTokenPrefix = "orf2."

// RefusalTokenType domain-separates refusal proofs from channel tokens and license blobs
// signed under the same Ed25519 key.
const RefusalTokenType = "refresh_refusal"

// RefusalTokenTTL is the default validity window of a signed refusal proof.
const RefusalTokenTTL = 5 * time.Minute

const maxRefusalTokenLen = 2048

// RefusalTokenClaims are the signed claims inside a compact `orf2.<b64url(json)>.<b64url(sig)>`
// proof authorizing a final /connect/v2/refresh refusal.
type RefusalTokenClaims struct {
	Version     int    `json:"v"`
	Type        string `json:"typ"`
	Subject     string `json:"sub"`
	Reason      string `json:"reason"`
	Fingerprint string `json:"fp"`
	Credential  string `json:"cred"`
	IssuedAt    int64  `json:"iat"`
	ExpiresAt   int64  `json:"exp"`
}

func isValidLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

var (
	// ErrRefusalTokenMalformed indicates a syntactically invalid or structurally malformed orf2 proof.
	ErrRefusalTokenMalformed = errors.New("refusal proof malformed")
	// ErrRefusalTokenUntrusted indicates the Ed25519 signature did not verify under any trusted key.
	ErrRefusalTokenUntrusted = errors.New("refusal proof signature untrusted")
	// ErrRefusalTokenMismatch indicates the signed sub, reason, fp, or cred does not match the refusal being applied.
	ErrRefusalTokenMismatch = errors.New("refusal proof claims mismatch")
	// ErrRefusalTokenExpired indicates the refusal proof is outside [iat - ClockSkew, exp + ClockSkew).
	ErrRefusalTokenExpired = errors.New("refusal proof expired or not yet valid")
)

// VerifyRefusalToken verifies a compact `orf2.<b64url(json)>.<b64url(sig)>` refusal proof strictly
// against the provided Ed25519 public keys, expected instance ID, expected final refusal reason,
// expected server fingerprint, expected presented credential (refresh_token or activation key),
// and wall clock `now`.
func VerifyRefusalToken(raw string, keys []ed25519.PublicKey, expectedInstanceID, expectedReason, expectedFingerprint, expectedCredential string, now time.Time) error {
	token := strings.TrimSpace(raw)
	if token == "" || len(token) > maxRefusalTokenLen || !strings.HasPrefix(token, RefusalTokenPrefix) {
		return ErrRefusalTokenMalformed
	}
	if len(keys) == 0 {
		return ErrRefusalTokenUntrusted
	}
	rest := strings.TrimPrefix(token, RefusalTokenPrefix)
	dot := strings.IndexByte(rest, '.')
	if dot <= 0 || dot == len(rest)-1 || strings.IndexByte(rest[dot+1:], '.') >= 0 {
		return ErrRefusalTokenMalformed
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(rest[:dot])
	if err != nil {
		return fmt.Errorf("%w: payload base64url", ErrRefusalTokenMalformed)
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(rest[dot+1:])
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return fmt.Errorf("%w: signature", ErrRefusalTokenMalformed)
	}
	verified := false
	for _, pub := range keys {
		if len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, payloadBytes, sigBytes) {
			verified = true
			break
		}
	}
	if !verified {
		return ErrRefusalTokenUntrusted
	}
	var claims RefusalTokenClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return fmt.Errorf("%w: claims json", ErrRefusalTokenMalformed)
	}
	if claims.Version != 2 || claims.Type != RefusalTokenType || !isValidInstanceID(claims.Subject) ||
		!IsFinalRefusal(claims.Reason) || !isValidLowerHex64(claims.Fingerprint) || !isValidLowerHex64(claims.Credential) ||
		claims.ExpiresAt <= claims.IssuedAt {
		return ErrRefusalTokenMalformed
	}
	if expectedFingerprint == "" || expectedCredential == "" {
		return ErrRefusalTokenMismatch
	}
	credSum := sha256.Sum256([]byte(expectedCredential))
	expectedCredHex := hex.EncodeToString(credSum[:])
	if claims.Subject != expectedInstanceID ||
		claims.Reason != expectedReason ||
		subtle.ConstantTimeCompare([]byte(claims.Fingerprint), []byte(expectedFingerprint)) != 1 ||
		subtle.ConstantTimeCompare([]byte(claims.Credential), []byte(expectedCredHex)) != 1 {
		return ErrRefusalTokenMismatch
	}
	skewSec := int64(ClockSkew / time.Second)
	nowUnix := now.Unix()
	if nowUnix < claims.IssuedAt-skewSec || nowUnix >= claims.ExpiresAt+skewSec {
		return ErrRefusalTokenExpired
	}
	return nil
}
