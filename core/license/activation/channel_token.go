// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ChannelTokenPrefix identifies compact Ed25519-signed channel tokens (`och2.…`).
const ChannelTokenPrefix = "och2."

const maxChannelTokenLen = 2048

// ClockSkew is how far this server's clock may run behind the license service's for what the
// service just issued (a channel token, a renewed license).
const ClockSkew = 5 * time.Minute

// ChannelTokenClaims are the signed claims inside a compact `och2.<b64url(json)>.<b64url(sig)>`
// package/download channel credential (~220 bytes, 24-hour TTL).
type ChannelTokenClaims struct {
	Version   int    `json:"v"`
	Subject   string `json:"sub"`
	LicenseID string `json:"lic"`
	Set       string `json:"set"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

var (
	// ErrChannelTokenMalformed indicates a syntactically invalid och2 token.
	ErrChannelTokenMalformed = errors.New("channel token malformed")
	// ErrChannelTokenUntrusted indicates the Ed25519 signature did not verify under any trusted key.
	ErrChannelTokenUntrusted = errors.New("channel token signature untrusted")
	// ErrChannelTokenExpired indicates the channel token is outside [iat, exp).
	ErrChannelTokenExpired = errors.New("channel token expired or not yet valid")
)

// VerifyChannelToken verifies a compact `och2.<b64url(json)>.<b64url(sig)>` token strictly
// against the provided Ed25519 public keys and wall clock `now`.
func VerifyChannelToken(raw string, keys []ed25519.PublicKey, now time.Time) (ChannelTokenClaims, error) {
	token := strings.TrimSpace(raw)
	if token == "" || len(token) > maxChannelTokenLen || !strings.HasPrefix(token, ChannelTokenPrefix) {
		return ChannelTokenClaims{}, ErrChannelTokenMalformed
	}
	if len(keys) == 0 {
		return ChannelTokenClaims{}, ErrChannelTokenUntrusted
	}
	rest := strings.TrimPrefix(token, ChannelTokenPrefix)
	dot := strings.IndexByte(rest, '.')
	if dot <= 0 || dot == len(rest)-1 || strings.IndexByte(rest[dot+1:], '.') >= 0 {
		return ChannelTokenClaims{}, ErrChannelTokenMalformed
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(rest[:dot])
	if err != nil {
		return ChannelTokenClaims{}, fmt.Errorf("%w: payload base64url", ErrChannelTokenMalformed)
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(rest[dot+1:])
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return ChannelTokenClaims{}, fmt.Errorf("%w: signature", ErrChannelTokenMalformed)
	}
	verified := false
	for _, pub := range keys {
		if len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, payloadBytes, sigBytes) {
			verified = true
			break
		}
	}
	if !verified {
		return ChannelTokenClaims{}, ErrChannelTokenUntrusted
	}
	var claims ChannelTokenClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return ChannelTokenClaims{}, fmt.Errorf("%w: claims json", ErrChannelTokenMalformed)
	}
	if claims.Version != 2 || !isValidInstanceID(claims.Subject) ||
		strings.TrimSpace(claims.LicenseID) == "" || !validPaidSet(claims.Set) || claims.ExpiresAt <= claims.IssuedAt {
		return ChannelTokenClaims{}, ErrChannelTokenMalformed
	}
	// A token is issued at the service's clock: one this server reads a little before its iat
	// (a clock a few minutes behind) is still the token the service just issued.
	nowUnix := now.Unix()
	if nowUnix < claims.IssuedAt-int64(ClockSkew/time.Second) || nowUnix >= claims.ExpiresAt {
		return ChannelTokenClaims{}, ErrChannelTokenExpired
	}
	return claims, nil
}

func isValidInstanceID(s string) bool {
	if !strings.HasPrefix(s, "inst_") {
		return false
	}
	hexPart := strings.TrimPrefix(s, "inst_")
	if len(hexPart) < 24 || len(hexPart) > 32 {
		return false
	}
	for i := 0; i < len(hexPart); i++ {
		c := hexPart[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func validPaidSet(set string) bool {
	if set == "eng" || set == "biz" || set == "ent" {
		return true
	}
	return strings.HasPrefix(set, "biz+")
}

// SetMatchesEdition reports whether the signed channel token `set` matches a paid license edition.
func SetMatchesEdition(channelSet, edition string) bool {
	switch edition {
	case "engineer":
		return channelSet == "eng"
	case "business":
		return channelSet == "biz" || strings.HasPrefix(channelSet, "biz+")
	case "enterprise":
		return channelSet == "ent"
	default:
		return false
	}
}
