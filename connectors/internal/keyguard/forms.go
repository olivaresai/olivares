// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package keyguard

import (
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// unarmored reports whether s is a private key in a form that has no "PRIVATE KEY" line: a
// PuTTY key file, the body of an OpenSSH key, a private JWK, or the DER of a key, of an
// encrypted key or of a PKCS#12 file. Each is known by its own structure, never by how random
// it looks, so a token, a public key, a certificate or a shared secret is none of them.
func unarmored(s string) bool {
	return puttyKey.MatchString(s) || strings.Contains(s, opensshMagic) || isPrivateJWK(s) || isKeyDER([]byte(s))
}

// puttyKey is the first line of a .ppk file, which always holds the private part.
var puttyKey = regexp.MustCompile(`PuTTY-User-Key-File-[0-9]+:`)

// opensshMagic starts the private key format of OpenSSH. Its public keys do not have it.
const opensshMagic = "openssh-key-v1\x00"

// isPrivateJWK reports whether s is a JSON Web Key (RFC 7517) with its private part, or a set
// that has one. A public key has the same "kty" and none of the members asked for here.
func isPrivateJWK(s string) bool {
	if !strings.HasPrefix(strings.TrimSpace(s), "{") {
		return false
	}
	var key struct {
		Kty  string            `json:"kty"`
		D    string            `json:"d"`
		P    string            `json:"p"`
		Q    string            `json:"q"`
		K    string            `json:"k"`
		Keys []json.RawMessage `json:"keys"`
	}
	if json.Unmarshal([]byte(s), &key) != nil {
		return false
	}
	switch key.Kty {
	case "RSA":
		return isKeyMember(key.D) || isKeyMember(key.P) || isKeyMember(key.Q)
	case "EC", "OKP":
		return isKeyMember(key.D)
	case "oct":
		return isKeyMember(key.K)
	}
	return slices.ContainsFunc(key.Keys, func(one json.RawMessage) bool { return isPrivateJWK(string(one)) })
}

// isKeyMember reports whether v is the value of a private member: base64url of at least 128
// bits, the shortest key there is. Other JSON can use the same short names.
func isKeyMember(v string) bool {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(v, "="))
	return err == nil && len(b) >= 16
}

// isKeyDER reports whether der is a private key, an encrypted one or a PKCS#12 file.
// ponytail: DER only; a PKCS#12 file in BER with indefinite lengths is not known. Read it here
// if a tool that still writes one turns up.
func isKeyDER(der []byte) bool {
	if len(der) == 0 || der[0] != 0x30 { // every form is a SEQUENCE
		return false
	}
	return parseDER(der) != nil || isPKCS8(der) || isEncryptedPKCS8(der) || isPKCS12(der)
}

// isPKCS8 knows a PrivateKeyInfo (RFC 5958) by its structure, so that the key of an algorithm
// crypto/x509 does not read (Ed448, secp256k1, ML-DSA) is one too.
func isPKCS8(der []byte) bool {
	var key struct {
		Version   int
		Algorithm pkix.AlgorithmIdentifier
		Key       []byte
	}
	return parses(der, &key) && (key.Version == 0 || key.Version == 1) && len(key.Key) > 0
}

// isEncryptedPKCS8 knows an EncryptedPrivateKeyInfo by the scheme it names: a digest in a
// signature has the same structure.
func isEncryptedPKCS8(der []byte) bool {
	var key struct {
		Algorithm pkix.AlgorithmIdentifier
		Data      []byte
	}
	return parses(der, &key) && len(key.Data) > 0 && isPasswordEncryption(key.Algorithm.Algorithm.String())
}

// isPasswordEncryption reports whether oid is PBES2 or one of the PBES1 schemes (RFC 8018), or
// one of PKCS#12's own (RFC 7292, appendix C).
func isPasswordEncryption(oid string) bool {
	switch oid {
	case "1.2.840.113549.1.5.13",
		"1.2.840.113549.1.5.1", "1.2.840.113549.1.5.3", "1.2.840.113549.1.5.4",
		"1.2.840.113549.1.5.6", "1.2.840.113549.1.5.10", "1.2.840.113549.1.5.11":
		return true
	}
	return strings.HasPrefix(oid, "1.2.840.113549.1.12.1.")
}

// isPKCS12 knows a PFX (RFC 7292) by its version, always 3, and the PKCS#7 content it holds:
// data, signed data or encrypted data. What is inside is encrypted, so a file with only
// certificates is refused with the rest: nothing takes one as a credential.
func isPKCS12(der []byte) bool {
	var pfx struct {
		Version  int
		AuthSafe struct {
			Type    asn1.ObjectIdentifier
			Content asn1.RawValue `asn1:"tag:0,explicit"`
		}
	}
	if !parses(der, &pfx) || pfx.Version != 3 {
		return false
	}
	switch pfx.AuthSafe.Type.String() {
	case "1.2.840.113549.1.7.1", "1.2.840.113549.1.7.2", "1.2.840.113549.1.7.6":
		return true
	}
	return false
}

// parses reads der into v and reports whether it is that structure, with nothing after it.
func parses(der []byte, v any) bool {
	rest, err := asn1.Unmarshal(der, v)
	return err == nil && len(rest) == 0
}
