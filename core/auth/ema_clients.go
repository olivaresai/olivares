// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
)

// EMAClientSecrets is the EMAClientAuthenticator core ships: the token-endpoint clients and
// their secrets (client_secret_basic). It keeps the SHA-256 of each secret, never the secret,
// and compares with SecretMatches, so the time does not depend on either secret's length.
//
// An unknown client id runs the same hash and compare against a dummy digest of the same
// length, and every refusal is the same bare ErrEMAInvalidClient, so neither the time nor the
// answer tells a registered id from an unknown one.
type EMAClientSecrets struct {
	digests map[string][]byte
}

// NewEMAClientSecrets registers clients by id and secret, keeping only each secret's
// SHA-256. An empty id or secret is refused.
func NewEMAClientSecrets(secrets map[string]string) (*EMAClientSecrets, error) {
	digests := make(map[string][]byte, len(secrets))
	for id, secret := range secrets {
		if id == "" || secret == "" {
			return nil, errors.New("auth: an EMA client needs a non-empty id and secret")
		}
		digests[id] = hashSecret(secret)
	}
	return &EMAClientSecrets{digests: digests}, nil
}

// AuthenticateClient returns nil only when clientSecret is the secret registered for
// clientID, and otherwise the bare ErrEMAInvalidClient.
func (c *EMAClientSecrets) AuthenticateClient(_ context.Context, clientID, clientSecret string) error {
	var digest []byte
	known := false
	if c != nil {
		digest, known = c.digests[clientID]
	}
	if !known {
		digest = dummySecretHash[:]
	}
	// One compare on every path; the result counts only for a registered id.
	if matched := SecretMatches(clientSecret, digest); !matched || !known {
		return ErrEMAInvalidClient
	}
	return nil
}
