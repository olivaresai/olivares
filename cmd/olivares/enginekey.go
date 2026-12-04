// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/secure"
)

// The engine-held 32-byte key every build keeps: the eventing module seals its subscription
// secrets with it (eventingwire.go), the Web Push application server derives its own key from
// it (webpushwire.go), and DR backs it up (cmd_dr.go). The names keep the module's, as the
// published environment variable and key file do. The AEAD key-file helpers below are the
// other sealers' too (secretwire.go, ssosealer.go, totpwire.go, erasurewiring.go).

const (
	// eventingSecretKeyEnv supplies the 32-byte base64 key directly (the HA path: every node
	// must seal/open with the SAME key, like the shared audit signing key). Unset => a
	// per-node key file in the data dir.
	eventingSecretKeyEnv = dr.EventingSecretKeyEnv
	// eventingSecretKeyFile is the on-disk key minted on first boot (0600, fail-closed on
	// wider permissions — the secure package's posture).
	eventingSecretKeyFile = dr.EventingSecretKeyFile
)

// eventingKeyMaterial is the engine-held 32-byte key of the eventing module: the env value
// when set (the HA path, one key on every node), else the key file minted on first boot. The
// sealer uses it as it is; the Web Push application server derives its own key from it
// (webpushwire.go), so the engine keeps one key to back up for both.
func eventingKeyMaterial(dataDir string, getenv func(string) string) ([]byte, error) {
	if raw := strings.TrimSpace(getenv(eventingSecretKeyEnv)); raw != "" {
		k, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(k) != 32 {
			return nil, fmt.Errorf("eventing: %s must be 32 base64-encoded bytes", eventingSecretKeyEnv)
		}
		return k, nil
	}
	return loadOrCreateAEADKey(filepath.Join(dataDir, eventingSecretKeyFile))
}

// loadOrCreateAEADKey loads the 32-byte sealer key at path, or mints and
// persists one (0600) on first boot. Like the secure package's secret reads, it
// fails closed if an existing key file is more permissive than owner-only.
func loadOrCreateAEADKey(path string) ([]byte, error) {
	if fi, err := os.Stat(path); err == nil {
		if fi.Mode().Perm()&0o077 != 0 {
			return nil, fmt.Errorf("eventing: key file %q is group/world accessible (%v); refusing to use it", path, fi.Mode().Perm())
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("eventing: read key file: %w", err)
		}
		return decodeAEADKeyFile(path, b)
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, fmt.Errorf("eventing: mint sealer key: %w", err)
	}
	// This runs BEFORE auditBoot on the `eventing subscriptions create/test` paths,
	// so it can be the first thing to put key material in the data directory. Ensure
	// the directory's VCS exclusion here too, or a failure between this write and the
	// boot would leave a private key with nothing excluding it (sol-max
	// contrast). Cheap and idempotent when the marker is already there.
	if err := secure.EnsureDataDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(k) + "\n"
	if err := os.WriteFile(path, []byte(enc), 0o600); err != nil {
		return nil, fmt.Errorf("eventing: persist sealer key: %w", err)
	}
	return k, nil
}

// decodeAEADKeyFile decodes the contents b of the sealer key file at path. DR
// backup checks a key with it before it seals the file into a bundle.
func decodeAEADKeyFile(path string, b []byte) ([]byte, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(k) != 32 {
		return nil, fmt.Errorf("eventing: %q is not a valid sealer key file", path)
	}
	return k, nil
}
