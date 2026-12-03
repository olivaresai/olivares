// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOperatorSigningKeyReadsTheStandardPEMForm: IT makes the audit key
// of the postgres-prod profile the standard way, `openssl genpkey -algorithm ed25519`,
// which writes a PKCS#8 PEM. The engine read only the base64 of the 64-byte Go key, so
// setup accepted the file and the server crash-looped on it. Both forms load to the same
// key; anything else is refused with a message that names the forms and how to make one.
func TestOperatorSigningKeyReadsTheStandardPEMForm(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	forms := map[string][]byte{
		"pkcs8.pem": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}),
		"raw.key":   []byte(base64.StdEncoding.EncodeToString(priv) + "\n"),
	}
	for name, body := range forms {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := LoadSigningKey(path)
		if err != nil {
			t.Fatalf("%s: LoadSigningKey: %v", name, err)
		}
		if !got.Public().(ed25519.PublicKey).Equal(pub) {
			t.Fatalf("%s: loaded a different key", name)
		}
		inline, err := DecodeSigningKey(string(body))
		if err != nil {
			t.Fatalf("%s: DecodeSigningKey: %v", name, err)
		}
		if !inline.Equal(priv) {
			t.Fatalf("%s: inline value decoded to a different key", name)
		}
	}

	// Not an Ed25519 key: refused, naming the two forms and the command that makes one.
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, err := x509.MarshalPKCS8PrivateKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		"p256.pem": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: other}),
		"junk.key": []byte("not a key\n"),
	} {
		_, err := DecodeSigningKey(string(body))
		if err == nil {
			t.Fatalf("%s: accepted", name)
		}
		for _, want := range []string{"PKCS#8 PEM", "openssl genpkey -algorithm ed25519"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("%s: error %q does not say %q", name, err, want)
			}
		}
	}
}
