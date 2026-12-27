// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// Package keyguard keeps a private key on this server. A private key signs a sign-in; no
// service is ever sent the key itself. Every HTTP client of a connector goes through
// Transport, so a key given to a setting that is sent as it is stays here.
package keyguard

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

// ErrPrivateKey is the refusal of a request that carries a private key.
var ErrPrivateKey error = &contentsource.PublicError{
	Text: "a private key is never sent: this setting takes a token, a password or an API key",
}

// Transport returns base, refusing the requests that carry a private key in a header or in
// the URL. A body is not looked at: it can be a person's own document. A nil base is
// http.DefaultTransport, read at each call.
func Transport(base http.RoundTripper) http.RoundTripper { return transport{base: base} }

// DefaultClient is http.DefaultClient behind Transport.
var DefaultClient = &http.Client{Transport: Transport(nil)}

type transport struct{ base http.RoundTripper }

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := Check(req); err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(req)
}

// Check returns ErrPrivateKey when a header or the URL of req carries a private key.
func Check(req *http.Request) error {
	for _, values := range req.Header {
		for _, value := range values {
			if headerHasKey(value) {
				return ErrPrivateKey
			}
		}
	}
	if req.URL == nil {
		return nil
	}
	for _, segment := range strings.Split(req.URL.EscapedPath(), "/") {
		if name, err := url.PathUnescape(segment); err == nil && isKey(name, hasPEMLine) {
			return ErrPrivateKey
		}
	}
	if req.URL.RawQuery != "" {
		if query, err := url.QueryUnescape(req.URL.RawQuery); err == nil && hasPEMLine(query) {
			return ErrPrivateKey
		}
		for _, values := range req.URL.Query() {
			for _, value := range values {
				if isKey(value, hasPEMLine) {
					return ErrPrivateKey
				}
			}
		}
	}
	return nil
}

func headerHasKey(value string) bool {
	if IsPrivateKey(value) {
		return true
	}
	scheme, credential, ok := strings.Cut(value, " ")
	if !ok {
		return false
	}
	if IsPrivateKey(credential) {
		return true
	}
	if !strings.EqualFold(scheme, "Basic") {
		return false
	}
	pair, err := base64.StdEncoding.DecodeString(strings.TrimSpace(credential))
	if err != nil {
		return false
	}
	user, password, _ := strings.Cut(string(pair), ":")
	return IsPrivateKey(user) || IsPrivateKey(password)
}

// IsPrivateKey reports whether s is or holds a private key: a PEM block, one with its line
// breaks lost, or the base64 text of either form on one line.
func IsPrivateKey(s string) bool { return isKey(s, hasMarker) }

func isKey(s string, marked func(string) bool) bool {
	if marked(s) {
		return true
	}
	der, ok := decodeBase64(s)
	return ok && (marked(string(der)) || parseDER(der) != nil)
}

// hasMarker is for a credential, which never holds these words unless it is a key.
func hasMarker(s string) bool { return strings.Contains(s, "PRIVATE KEY") }

// hasPEMLine is for a URL, which can name a document: "PRIVATE KEY POLICY.md" is not a key.
// It looks for the end of the first or the last line of a PEM block.
func hasPEMLine(s string) bool {
	return strings.Contains(s, "PRIVATE KEY-----") || strings.Contains(s, "PRIVATE KEY BLOCK-----")
}

// decodeBase64 decodes s when it is long enough to be a key: the shortest one, Ed25519 in
// PKCS#8, is 48 bytes.
func decodeBase64(s string) ([]byte, bool) {
	s = strings.Join(strings.Fields(s), "")
	if len(s) < 64 {
		return nil, false
	}
	s = strings.TrimRight(s, "=")
	for _, encoding := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		if der, err := encoding.DecodeString(s); err == nil {
			return der, true
		}
	}
	return nil, false
}

func parseDER(der []byte) any {
	if key, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		return key
	}
	if key, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return key
	}
	if key, err := x509.ParseECPrivateKey(der); err == nil {
		return key
	}
	return nil
}

// ParseRSA reads the RSA private key a vendor's sign-in is signed with. It takes the forms a
// secret store gives back: PEM (PKCS#1 or PKCS#8), PEM whose line breaks became "\n", and
// base64 on one line. Its errors carry nothing of the key.
func ParseRSA(s string) (*rsa.PrivateKey, error) {
	s = strings.TrimSpace(s)
	if !hasMarker(s) {
		der, ok := decodeBase64(s)
		if !ok {
			return nil, errors.New("the private key is not a PEM private key")
		}
		if !hasMarker(string(der)) {
			return rsaKey(parseDER(der))
		}
		s = string(der)
	}
	if strings.Contains(s, "ENCRYPTED") {
		return nil, errors.New("the private key is protected with a passphrase: store it without one")
	}
	block, _ := pem.Decode([]byte(strings.ReplaceAll(s, `\n`, "\n")))
	if block == nil {
		return nil, errors.New("the private key is not a complete PEM private key: store it with its first and last lines and its line breaks")
	}
	return rsaKey(parseDER(block.Bytes))
}

// minRSABits is the shortest RSA key the vendors take.
const minRSABits = 2048

func rsaKey(parsed any) (*rsa.PrivateKey, error) {
	switch key := parsed.(type) {
	case *rsa.PrivateKey:
		if key.N.BitLen() < minRSABits {
			return nil, errors.New("the private key is too short: use an RSA key of at least 2048 bits")
		}
		return key, nil
	case *ecdsa.PrivateKey, ed25519.PrivateKey:
		return nil, errors.New("the private key is not an RSA key")
	}
	return nil, errors.New("the private key could not be read")
}
