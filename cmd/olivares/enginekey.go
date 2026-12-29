// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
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

// loadOrCreateAEADKey loads the 32-byte sealer key at path, or mints one when there is no
// file at path. Like the secure package's secret reads, it fails closed if the file is more
// permissive than owner-only, and a file that holds no whole key is refused (errKeyFileNotWhole):
// it is never replaced here, since what was sealed under the key it should hold is the start's
// to weigh (settleSealerKeys). A key that start found lost is refused in its words, and no key
// is minted where a start recorded that one was lost (path.lost).
//
// A minted key is on the disk, its bytes and its name, before it is returned: everything the
// caller seals with it is sealed under a key a power cut cannot take (secure.CreateSecretFile).
// Through 1.0.5 it was written without a flush, and a cut in the seconds after the first start
// left the file empty and the secrets sealed in those seconds unreadable. A process that minted
// the same key at the same moment wins, and this one returns the key it wrote.
func loadOrCreateAEADKey(path string) ([]byte, error) {
	if err := lostSealerKey(path); err != nil {
		return nil, err
	}
	key, err := readAEADKeyFile(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return key, err
	}
	if _, err := os.Lstat(path + lostKeyMarkerExt); err == nil {
		next := "`olivares doctor` says what is lost"
		for _, spec := range sealerKeySpecs {
			if spec.file == filepath.Base(path) {
				next += "; with no backup of the key, start over with `" + spec.recoverCommand(filepath.Dir(path)) + "`"
			}
		}
		return nil, fmt.Errorf("%s: %s is missing and a start recorded that it is lost, so no new key is made (%s says why): %s", keyComponent(path), path, path+lostKeyMarkerExt, next)
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, fmt.Errorf("%s: mint sealer key: %w", keyComponent(path), err)
	}
	err = createAEADKeyFile(path, k)
	if errors.Is(err, fs.ErrExist) {
		clear(k)
		return readAEADKeyFile(path)
	}
	if err != nil {
		clear(k)
		return nil, err
	}
	return k, nil
}

// createAEADKeyFile writes key at path in the key file's form (base64 and a newline, mode
// 0600), on the disk before it returns, and never over a file that is there (fs.ErrExist).
func createAEADKeyFile(path string, key []byte) error {
	// This can be the first thing to put key material in the data directory. Ensure the
	// directory's VCS exclusion here too, or a failure after this write would leave a
	// private key with nothing excluding it. Cheap and idempotent when the marker is
	// already there.
	if err := secure.EnsureDataDir(filepath.Dir(path)); err != nil {
		return err
	}
	enc := []byte(base64.StdEncoding.EncodeToString(key) + "\n")
	err := secure.CreateSecretFile(path, enc)
	clear(enc)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s: persist sealer key: %w", keyComponent(path), err)
	}
	return err
}

// putAEADKeyFile writes key at path in the key file's form, in place of a file that is there, for a
// command that rotates a key. The file is given to owner (dataowner.For), the account the engine
// runs as, before it has its name: a run of root's that is cut at any instant leaves no key file
// the engine cannot read.
func putAEADKeyFile(path string, key []byte, owner *dataowner.Owner) error {
	enc := []byte(base64.StdEncoding.EncodeToString(key) + "\n")
	defer clear(enc)
	return writeAtomicOwned(path, enc, 0o600, owner)
}

// removeNextAEADKeyFile removes the next key of a rotation at path once key, which it held, is the
// key in effect. A file that is gone, or that holds another key, is not this rotation's.
func removeNextAEADKeyFile(path string, key []byte) error {
	there, err := readAEADKeyFile(path)
	defer clear(there)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !hmac.Equal(there, key) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return secure.SyncDir(filepath.Dir(path))
}

// readAEADKeyFile reads the sealer key at path. A missing file is fs.ErrNotExist; a file
// other accounts can read is refused; a file that holds no whole key (empty, cut short, not a
// key) is errKeyFileNotWhole. The path is followed as it always was, so a key file an operator
// links into the data directory reads as before.
func readAEADKeyFile(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s: key file %q is group/world accessible (%v); refusing to use it; repair it with: %s", keyComponent(path), path, fi.Mode().Perm(), secure.RepairCommand(path, 0o600))
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrPermission) {
		return nil, fmt.Errorf("%s: read key file: %w; repair it with: %s", keyComponent(path), err, secure.RepairCommand(path, 0o600))
	}
	if err != nil {
		return nil, fmt.Errorf("%s: read key file: %w", keyComponent(path), err)
	}
	key, err := decodeAEADKeyFile(path, b)
	clear(b)
	if err != nil {
		return nil, fmt.Errorf("%w (%w): `olivares doctor` says what was sealed under it and how to recover", err, errKeyFileNotWhole)
	}
	return key, nil
}

// keyComponent names the part of the engine whose sealer key file path is, for its errors:
// the secret store's, SSO's, TOTP's and the erasure tombstones' keys are read and minted here
// as the eventing key is, and an error names the one it is about.
func keyComponent(path string) string {
	switch filepath.Base(path) {
	case secretStoreKeyFile, secretStoreNextKeyFile:
		return "secret-store"
	case federationSecretKeyFile:
		return "federation"
	case totpSeedKeyFile, totpSeedNextKeyFile:
		return "totp"
	case eventingSecretKeyFile:
		return "eventing"
	case erasureTombstoneKeyFile, erasureTombstoneNextKeyFile:
		return "erasure"
	default:
		return "sealer"
	}
}

// decodeAEADKeyFile decodes the contents b of the sealer key file at path. DR
// backup checks a key with it before it seals the file into a bundle.
func decodeAEADKeyFile(path string, b []byte) ([]byte, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(k) != 32 {
		return nil, fmt.Errorf("%s: %q is not a valid sealer key file", keyComponent(path), path)
	}
	return k, nil
}
