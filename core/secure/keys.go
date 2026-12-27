// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

// LoadOrCreateSigningKey loads the Ed25519 audit signing key at path, or mints
// and persists one (0600) on first boot. It fails closed if an existing key file
// is more permissive than owner-only. created reports whether a new key was
// generated (the operator may want to back it up). The returned key may be backed
// by an HSM/KMS in a hardened deployment by supplying it through the audit
// signer instead of this on-disk path.
func LoadOrCreateSigningKey(path string) (ed25519.PrivateKey, bool, error) {
	if fileExists(path) {
		k, err := LoadExistingSigningKey(path)
		return k, false, err
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, false, fmt.Errorf("secure: generate signing key: %w", err)
	}
	enc := base64.StdEncoding.EncodeToString(priv)
	// Created once, on the disk before anything is signed with it, and never over a key that
	// is there: a process that minted at the same moment wins, and this one signs with its key.
	if err := CreateSecretFile(path, []byte(enc+"\n")); errors.Is(err, fs.ErrExist) {
		k, err := LoadExistingSigningKey(path)
		return k, false, err
	} else if err != nil {
		return nil, false, err
	}
	return priv, true, nil
}

// LoadExistingSigningKey loads the engine-owned key LoadOrCreateSigningKey wrote at
// path and NEVER mints one: a missing file is an error, so a read-only command
// cannot create a key in the gap between its own existence check and this read.
// It keeps the owner-only permission check of the local key (readSecret), unlike
// LoadSigningKey, which reads a group-readable mounted Secret.
func LoadExistingSigningKey(path string) (ed25519.PrivateKey, error) {
	b, err := readSecret(path)
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("secure: %s is not a valid Ed25519 private key", path)
	}
	return ed25519.PrivateKey(raw), nil
}

// LoadSigningKey loads an EXISTING Ed25519 signing key from path and NEVER mints
// one. It is the HA-safe counterpart to LoadOrCreateSigningKey: in an
// active-passive cluster every node must sign with the SAME key, so the audit
// hash-chain does not fork at failover and one verification key checks the whole
// ledger. The key is therefore provisioned out of band — a shared Kubernetes
// Secret, mounted read-only into every replica — and a MISSING or empty file is a
// configuration error the node must fail closed on, never a cue to silently mint a
// fresh per-node key (which would fork the chain the moment a standby took over).
// It enforces the same owner-only permission check as every other secret read, so
// the shared Secret must be mounted at mode 0400/0600 (the chart sets this). This
// is the decoupling seam BYOK/HSM-derived key plugs into next.
func LoadSigningKey(path string) (ed25519.PrivateKey, error) {
	if !fileExists(path) {
		return nil, fmt.Errorf("secure: audit signing key %q not found: HA mode requires the shared key to be provisioned (a mounted Secret); refusing to mint a per-node key that would fork the ledger at failover", path)
	}
	// Shared-secret read: the key is a mounted, read-only Secret owned root:fsGroup,
	// so the non-root engine reads it via the group bit — owner-only would reject it.
	b, err := readSharedSecret(path)
	if err != nil {
		return nil, err
	}
	k, err := DecodeSigningKey(string(b))
	if err != nil {
		return nil, fmt.Errorf("signing key file %s: %w", path, err)
	}
	return k, nil
}

// DecodeSigningKey parses an Ed25519 private key in either form an operator holds
// one: the standard PKCS#8 PEM («-----BEGIN PRIVATE KEY-----», what
// `openssl genpkey -algorithm ed25519` writes), or the base64 of the 64-byte key
// (seed and public key) that LoadOrCreateSigningKey writes. It is exported so the
// shared key can also be supplied directly through an environment variable, not
// only a file, without duplicating the decode-and-validate logic.
//
// The postgres-prod profile asks IT for this key, IT made it the standard
// way, and the engine read only the base64 form, so the server crash-looped on a
// key it had been told was fine.
func DecodeSigningKey(value string) (ed25519.PrivateKey, error) {
	text := strings.TrimSpace(value)
	if strings.HasPrefix(text, "-----BEGIN") {
		block, rest := pem.Decode([]byte(text))
		if block != nil && block.Type == "PRIVATE KEY" && len(strings.TrimSpace(string(rest))) == 0 {
			if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
				if priv, ok := key.(ed25519.PrivateKey); ok {
					return priv, nil
				}
			}
		}
		return nil, errSigningKeyForm
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return nil, errSigningKeyForm
	}
	return ed25519.PrivateKey(raw), nil
}

// errSigningKeyForm names the forms DecodeSigningKey reads and how to make one.
var errSigningKeyForm = errors.New("secure: value is not an Ed25519 private key: give a PKCS#8 PEM " +
	"(make one with `openssl genpkey -algorithm ed25519 -out <file>`) or the base64 of the " +
	"64-byte key the engine writes in its data directory")
