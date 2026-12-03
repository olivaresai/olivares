// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"sync"

	"github.com/olivaresai/olivares/core/model"
)

// Domain-separation labels for deriving per-subsystem HMAC fingerprint keys from
// each engine sealer's 32-byte root key.
const (
	SecretStoreFingerprintDomain = "olivares:secret-store:fingerprint-key:v1"
	FederationFingerprintDomain  = "olivares:federation-sso:fingerprint-key:v1"
	TOTPFingerprintDomain        = "olivares:totp-seed:fingerprint-key:v1"
)

// SecretFingerprinter is implemented by engine sealers so that every stored
// display hint is a keyed MAC bound to the server's own key, the scope and the
// secret's logical name rather than an unsalted digest of the value.
type SecretFingerprinter interface {
	Fingerprint(scope model.TenantID, label string, plaintext []byte) string
}

// DeriveSecretFingerprintKey derives a 32-byte HMAC key from a 32-byte root sealer
// key and a non-empty domain-separation label.
func DeriveSecretFingerprintKey(rootKey []byte, domain string) []byte {
	if len(rootKey) != 32 {
		panic("auth: fingerprint root key must be 32 bytes")
	}
	if domain == "" {
		panic("auth: fingerprint domain is required")
	}
	mac := hmac.New(sha256.New, rootKey)
	_, _ = mac.Write([]byte(domain))
	return mac.Sum(nil)
}

// KeyedSecretFingerprint computes the 12-hex-character display fingerprint of a
// secret under a 32-byte derived HMAC key, unambiguously framing scope, label and
// plaintext so neither cross-server nor cross-name correlation is possible.
func KeyedSecretFingerprint(fpKey []byte, scope model.TenantID, label string, plaintext []byte) string {
	if len(fpKey) != 32 {
		panic("auth: derived fingerprint key must be 32 bytes")
	}
	mac := hmac.New(sha256.New, fpKey)
	writeLenPrefixed(mac, []byte("olivares.secret.fingerprint.v1"))
	writeLenPrefixed(mac, []byte(scope.String()))
	writeLenPrefixed(mac, []byte(label))
	writeLenPrefixed(mac, plaintext)
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum[:6])
}

func writeLenPrefixed(mac interface{ Write([]byte) (int, error) }, b []byte) {
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(b)))
	_, _ = mac.Write(n[:])
	_, _ = mac.Write(b)
}

// fallbackFingerprint provides a random per-service HMAC key when a unit-test
// sealer double does not implement SecretFingerprinter, ensuring unsalted hashes
// are never emitted on any code path.
type fallbackFingerprint struct {
	once sync.Once
	key  [32]byte
}

func (f *fallbackFingerprint) get() []byte {
	f.once.Do(func() {
		if _, err := rand.Read(f.key[:]); err != nil {
			panic("auth: mint fallback fingerprint key: " + err.Error())
		}
	})
	return f.key[:]
}

func secretFingerprintWith(sealer any, fb *fallbackFingerprint, scope model.TenantID, label string, plaintext []byte) string {
	if fp, ok := sealer.(SecretFingerprinter); ok {
		return fp.Fingerprint(scope, label, plaintext)
	}
	return KeyedSecretFingerprint(fb.get(), scope, label, plaintext)
}

// isHexFingerprintHint reports whether hint has the 12-character lowercase hex
// shape of a computed value fingerprint (as opposed to a vault item kind such as
// "login", "login+totp", "note", "totp", or empty).
func isHexFingerprintHint(hint string) bool {
	if len(hint) != 12 {
		return false
	}
	for i := 0; i < len(hint); i++ {
		c := hint[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func isVaultKindHint(hint string) bool {
	switch hint {
	case VaultLogin, VaultLogin + "+" + VaultTOTP, VaultNote, VaultTOTP:
		return true
	default:
		return false
	}
}

func unsaltedSHA256Prefix(plaintext []byte) string {
	sum := sha256.Sum256(plaintext)
	return hex.EncodeToString(sum[:6])
}

// reconciledHexHint computes the replacement hint for a stored row during startup
// reconciliation, returning (nextHint, true) only when the row must be updated.
//
//   - Non-hex hints (empty or vault item kinds like "login") are left untouched.
//   - A hex hint whose sealed value cannot be opened is cleared to "" so a legacy
//     unopenable row never retains an unsalted SHA-256 prefix.
//   - Under a production SecretFingerprinter, any hex hint that differs from the
//     server-keyed MAC is replaced with the keyed MAC (converging in one pass and
//     writing nothing on later starts).
//   - Under a test sealer without SecretFingerprinter, only a legacy unsalted
//     sha256(value)[:12] hint is replaced so random fallback keys do not churn
//     already-keyed hints across restarts.
func reconciledHexHint(sealer any, fb *fallbackFingerprint, scope model.TenantID, label string, plaintext []byte, openErr error, currentHint string) (string, bool) {
	if isVaultKindHint(currentHint) || !isHexFingerprintHint(currentHint) {
		return currentHint, false
	}
	if openErr != nil {
		return "", true
	}
	if fp, ok := sealer.(SecretFingerprinter); ok {
		want := fp.Fingerprint(scope, label, plaintext)
		if currentHint != want {
			return want, true
		}
		return currentHint, false
	}
	if currentHint == unsaltedSHA256Prefix(plaintext) {
		return KeyedSecretFingerprint(fb.get(), scope, label, plaintext), true
	}
	return currentHint, false
}
