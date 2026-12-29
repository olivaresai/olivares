// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// totpkeyrotation.go: what a start does with an interrupted `olivares keys rotate-totp`.
//
// The command writes the new key beside the old one (totpSeedNextKeyFile), seals every enrollment
// again in one transaction, and puts the new key in the old one's file. A run that was cut leaves the
// new key's file, and the store says which side of the transaction it was cut on: every enrollment
// opens with the old key (the new one is removed) or with the new one (it takes the old one's name).
// The start settles it before it builds the sealer, so people sign in with their app either way.
// With no such file, which is every other start, this is one look at a name and nothing else.

// totpKeySettled is what settling an interrupted rotation did.
type totpKeySettled int

const (
	totpKeyNothing  totpKeySettled = iota // no next key: no rotation was interrupted
	totpKeyKept                           // nothing was sealed under the next key, which was removed
	totpKeySwitched                       // every enrollment was sealed under the next key, which is in effect now
)

func (s totpKeySettled) String() string {
	switch s {
	case totpKeyKept:
		return "it stopped before any authenticator app enrollment was sealed again, so the key in effect stays and the new one was removed"
	case totpKeySwitched:
		return "it stopped after every authenticator app enrollment was sealed again, so the new key is now the key in effect"
	default:
		return "no rotation was interrupted"
	}
}

// settleTOTPKeyRotation settles an interrupted rotation at a start that may write.
func (b *bootState) settleTOTPKeyRotation(ctx context.Context) {
	next := filepath.Join(b.cfg.DataDir, totpSeedNextKeyFile)
	if _, err := os.Lstat(next); errors.Is(err, fs.ErrNotExist) || b.cfg.ReadOnly || b.cfg.DRVerify {
		return
	}
	defer secure.LockDir(b.cfg.DataDir)() // a rotation that runs now holds it until it ends
	switch settled, err := settleTOTPNextKey(ctx, b.st, b.cfg.DataDir, osGetenv); {
	case err != nil:
		b.log.Error("totp: a rotation of the key of the authenticator app enrollments was interrupted and is not settled", "err", err)
	case settled != totpKeyNothing:
		b.log.Warn("totp: a rotation of the key of the authenticator app enrollments was interrupted: " + settled.String())
	}
}

// settleTOTPNextKey is settleTOTPKeyRotation for a caller that holds the lock of dataDir. An error
// leaves both files as they are.
func settleTOTPNextKey(ctx context.Context, st store.Store, dataDir string, getenv func(string) string) (totpKeySettled, error) {
	nextPath := filepath.Join(dataDir, totpSeedNextKeyFile)
	nextKey, err := readAEADKeyFile(nextPath)
	defer clear(nextKey)
	whole := err == nil
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return totpKeyNothing, nil
	case err != nil && !errors.Is(err, errKeyFileNotWhole):
		return totpKeyNothing, err
	}
	key, fromEnv, err := totpKeyInEffect(dataDir, getenv)
	defer clear(key)
	if err != nil {
		return totpKeyNothing, err
	}
	if whole && hmac.Equal(nextKey, key) { // cut after the new key was in effect
		return totpKeySwitched, removeNextAEADKeyFile(nextPath, key)
	}
	current, err := totpSealerFromKey(key)
	if err != nil {
		return totpKeyNothing, err
	}
	var next auth.TOTPSeedSealer
	if whole {
		if next, err = totpSealerFromKey(nextKey); err != nil {
			return totpKeyNothing, err
		}
	}
	state, err := auth.TOTPSeedKeyState(ctx, st, current, next)
	if err != nil {
		return totpKeyNothing, err
	}
	switch {
	case state.Next > 0 && state.Current > 0:
		return totpKeyNothing, fmt.Errorf("%d enrollment(s) open with the key in effect and %d with %s: stop the engine and run `olivares keys rotate-totp` to finish", state.Current, state.Next, nextPath)
	case state.Next > 0 && fromEnv:
		return totpKeyNothing, fmt.Errorf("%d enrollment(s) open with %s only, and %s supplies another key: set the variable to the key in that file, then remove the file", state.Next, nextPath, totpSeedKeyEnv)
	case state.Next > 0:
		return totpKeySwitched, promoteNextStoreKey(nextPath, filepath.Join(dataDir, totpSeedKeyFile))
	case !whole && state.Current == 0 && len(state.Unopenable) > 0:
		return totpKeyNothing, fmt.Errorf("%s holds no whole key and %d enrollment(s) do not open with the key in effect: restore a backup taken before that rotation", nextPath, len(state.Unopenable))
	}
	if err := os.Remove(nextPath); err != nil {
		return totpKeyNothing, err
	}
	return totpKeyKept, secure.SyncDir(dataDir)
}

// totpKeyInEffect is the key the engine seals the enrollments with: the variable's value, or the
// key file. It mints nothing: a missing file is fs.ErrNotExist.
func totpKeyInEffect(dataDir string, getenv func(string) string) (key []byte, fromEnv bool, err error) {
	raw := strings.TrimSpace(getenv(totpSeedKeyEnv))
	if raw == "" {
		key, err = readAEADKeyFile(filepath.Join(dataDir, totpSeedKeyFile))
		return key, false, err
	}
	if key, err = base64.StdEncoding.DecodeString(raw); err != nil || len(key) != 32 {
		clear(key)
		return nil, true, fmt.Errorf("totp: %s must be 32 base64-encoded bytes", totpSeedKeyEnv)
	}
	return key, true, nil
}

// refuseBackupBesideTOTPKeyRotation refuses a backup while an interrupted rotation is not settled:
// the bundle would carry the old key beside enrollments that may be sealed under the new one.
func refuseBackupBesideTOTPKeyRotation(dataDir string) error {
	next := filepath.Join(dataDir, totpSeedNextKeyFile)
	if _, err := os.Lstat(next); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("%s is left from an interrupted `olivares keys rotate-totp`: start the engine, which settles it, or run that command again, and then take the backup", next)
}
