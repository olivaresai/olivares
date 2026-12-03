// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"testing"
)

// TestSPKISHA256MatchesX509 holds SPKISHA256 to the key ID crypto/x509 gives the same key, for a
// real key and for byte strings of other lengths, so every signer ID recorded before keeps
// naming the same signer.
func TestSPKISHA256MatchesX509(t *testing.T) {
	generated, _, err := ed25519.GenerateKey(bytes.NewReader(bytes.Repeat([]byte{7}, 64)))
	if err != nil {
		t.Fatal(err)
	}
	keys := []ed25519.PublicKey{generated, {}, bytes.Repeat([]byte{0xff}, 31), bytes.Repeat([]byte{0x01}, 64), bytes.Repeat([]byte{0x80}, 200)}
	for _, key := range keys {
		der, err := x509.MarshalPKIXPublicKey(key)
		if err != nil {
			t.Fatalf("x509 refused a %d-byte key: %v", len(key), err)
		}
		sum := sha256.Sum256(der)
		if want, got := hex.EncodeToString(sum[:]), SPKISHA256(key); got != want {
			t.Errorf("SPKISHA256 of a %d-byte key = %s, x509 gives %s", len(key), got, want)
		}
	}
}
