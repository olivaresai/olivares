// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// Package signintest helps the tests that stand in for a vendor: a key pair, the check of a
// JWT signed with it, and a server that fails the test when a credential reaches it.
package signintest

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"strings"
	"testing"
)

// Key is a private key in the forms a secret store gives back.
type Key struct {
	*rsa.PrivateKey
	// PEM has its line breaks. OneLine is the same key as base64 on one line.
	PEM, OneLine string
}

// NewKey returns a new RSA key.
func NewKey(t testing.TB) Key {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return Key{
		PrivateKey: key,
		PEM:        string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE " + "KEY", Bytes: der})),
		OneLine:    base64.StdEncoding.EncodeToString(der),
	}
}

// Claims returns the claims of an RS256 JWT that this key signed; ok is false for any other
// text.
func (k Key) Claims(token string) (claims map[string]any, ok bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, false
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&k.PublicKey, crypto.SHA256, digest[:], signature) != nil {
		return nil, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(payload, &claims) != nil {
		return nil, false
	}
	return claims, true
}

// Server starts a stand-in that fails the test when a request to it holds one of secrets.
func Server(t testing.TB, handler http.Handler, secrets ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		dump, err := httputil.DumpRequest(r, true)
		if err != nil {
			t.Errorf("read the request: %v", err)
		}
		for _, secret := range secrets {
			if secret != "" && bytes.Contains(dump, []byte(strings.TrimSpace(secret))) {
				t.Errorf("%s %s was sent the credential itself", r.Method, r.URL.Path)
			}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}
