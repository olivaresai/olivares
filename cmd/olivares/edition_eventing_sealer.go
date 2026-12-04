// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/olivaresai/olivares/core/model"
)

const eventingSealPrefix = "v1:"

// newEventingSealer builds the AES-256-GCM sealer over the engine-held key:
// from the environment (HA shared key) or from a 0600 key file in the data dir
// (minted on first boot). Fail-closed: a malformed env key or an unreadable/
// over-permissive key file is an error, never a silent downgrade.
func newEventingSealer(dataDir string, getenv func(string) string) (*eventingSealer, error) {
	key, err := eventingKeyMaterial(dataDir, getenv)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("eventing: sealer cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("eventing: sealer aead: %w", err)
	}
	return &eventingSealer{aead: aead}, nil
}

// eventingSealer is AES-256-GCM with the tenant bound as AAD, so a sealed
// secret cannot be replayed across tenants. The sealed form is versioned
// ("v1:" + base64(nonce||ciphertext)) for future agility.
type eventingSealer struct{ aead cipher.AEAD }

// aad binds a ciphertext to its tenant and purpose.
func (s *eventingSealer) aad(tenant model.TenantID) []byte {
	return []byte("eventing.subscription.secret|" + tenant.String())
}

// Seal encrypts plaintext under the eventing key bound to tenant.
func (s *eventingSealer) Seal(_ context.Context, tenant model.TenantID, plaintext []byte) (string, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("eventing: seal nonce: %w", err)
	}
	ct := s.aead.Seal(nil, nonce, plaintext, s.aad(tenant))
	return eventingSealPrefix + base64.StdEncoding.EncodeToString(append(nonce, ct...)), nil
}

// Open decrypts a sealed value produced by Seal for tenant.
func (s *eventingSealer) Open(_ context.Context, tenant model.TenantID, sealed string) ([]byte, error) {
	raw, ok := strings.CutPrefix(sealed, eventingSealPrefix)
	if !ok {
		return nil, fmt.Errorf("eventing: unknown sealed-secret version")
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) < s.aead.NonceSize() {
		return nil, fmt.Errorf("eventing: malformed sealed secret")
	}
	nonce, ct := b[:s.aead.NonceSize()], b[s.aead.NonceSize():]
	pt, err := s.aead.Open(nil, nonce, ct, s.aad(tenant))
	if err != nil {
		return nil, fmt.Errorf("eventing: sealed secret does not open (wrong key or tenant)")
	}
	return pt, nil
}
