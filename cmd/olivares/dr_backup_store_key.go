// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/modules/sessions"
)

// drBackupConfirmStoreKey refuses a backup whose secret-store key is not the
// store's, before its bundle is written or sent; sf.dsn names the store to check.
// A bundle sealed beside a key that does not open the store restores a store
// nobody can open: no backup at all. This is the check a start makes
// (confirmSecretStoreKey), read only:
//
//   - the key in effect (OLIVARES_SECRET_STORE_KEY, else the data dir's file) must
//     give the store's recorded check value or, on a store without one, open a
//     stored secret;
//   - a key file left on the volume never stands in for the variable the engine
//     reads: it is the key in effect only when the variable is unset, and then it
//     is checked like any other.
//
// Only a key that is PRESENT and does not open the store is refused. With no key
// in effect (the variable lives with serve only, or a rotation was interrupted)
// the bundle vouches for no store key and a restore names it
// (dr.SealerKeyInEffect); that is not refused here.
// The refusal names where the key was read from, never the key.
func drBackupConfirmStoreKey(cmd *cobra.Command, sf drFlags) error {
	key, from, err := dr.SealerKeyInEffect(sf.dataDir, secretStoreKeyFile, secretStoreKeyEnv, osGetenv)
	defer clear(key)
	if errors.Is(err, dr.ErrStoreKeyRotationInterrupted) {
		return nil
	}
	if err != nil || key == nil {
		// No key in effect, or a key file that is not a key: nothing PRESENT to
		// judge here. The bundle vouches for no store key and a restore names it
		// (an unreadable file is refused earlier, where the probes are taken).
		return nil
	}
	sealer, serr := secretSealerFromKey(key)
	if serr != nil {
		return serr
	}
	cfg, _, cerr := offlineStoreConfig(cmd, sf.dataDir, sf.engineKind, sf.dsn, sf.ownerDSN)
	if cerr != nil {
		return cerr
	}
	reader, oerr := coreengine.OpenAuthReader(cmd.Context(), cfg)
	if oerr != nil {
		return fmt.Errorf("backup refused: the store cannot be opened to check its secret-store key: %w", oerr)
	}
	defer func() { _ = reader.Close() }()
	_, cherr := auth.CheckSecretStoreKey(cmd.Context(), reader, sealer)
	switch {
	case cherr == nil:
		return nil
	case !errors.Is(cherr, auth.ErrSecretStoreKeyMismatch):
		return fmt.Errorf("backup refused: the store's secret-store key cannot be checked: %w", cherr)
	default:
		return exitcode.New(exitcode.Conflict, fmt.Errorf("backup refused, nothing was written: %w: this backup reads it from %s. %s",
			auth.ErrSecretStoreKeyMismatch, from, drBackupStoreKeyRemedy))
	}
}

// drBackupStoreKeyRemedy is what to do when a backup is refused for its key.
const drBackupStoreKeyRemedy = "Run dr backup with the key the engine uses: set " + secretStoreKeyEnv +
	" as the engine has it, or give it the data directory whose " + secretStoreKeyFile + " the engine reads."

// cliBackupValues reads, for a backup the CLI takes, every value the store sf names holds
// (the snapshot the bundle carries, for SQLite) and every value a session's run keeps sealed
// (sessions.KeptRunValues), with the key the engine uses, read-only: the
// CLI may run beside a serving engine, so it writes nothing, the record included. A store that
// holds a secret and no key to open it refuses the backup (maskToolHomes).
func cliBackupValues(cmd *cobra.Command, sf drFlags) func(context.Context) ([][]byte, int, error) {
	return func(ctx context.Context) ([][]byte, int, error) {
		key, _, err := dr.SealerKeyInEffect(sf.dataDir, secretStoreKeyFile, secretStoreKeyEnv, osGetenv)
		defer clear(key)
		if errors.Is(err, dr.ErrStoreKeyRotationInterrupted) {
			return nil, 0, fmt.Errorf("the secret-store key is being rotated: %w", err)
		}
		var sealer auth.SecretSealer
		if err == nil && key != nil {
			s, serr := secretSealerFromKey(key)
			if serr != nil {
				return nil, 0, serr
			}
			sealer = s
		}
		cfg, _, err := offlineStoreConfig(cmd, sf.dataDir, sf.engineKind, sf.dsn, sf.ownerDSN)
		if err != nil {
			return nil, 0, err
		}
		reader, err := coreengine.OpenAuthReader(ctx, cfg)
		if err != nil {
			return nil, 0, err
		}
		defer func() { _ = reader.Close() }()
		var values [][]byte
		read, err := auth.OpenEveryStoredValue(ctx, reader, sealer, func(v []byte) {
			values = append(values, bytes.Clone(v))
		})
		if err != nil {
			return values, read, err
		}
		// The values each session was handed, kept sealed in its run's account: the very
		// values, whatever became of the server's environment or the store since.
		kept, err := sessions.KeptRunValues(ctx, sf.dataDir, sealer)
		return append(values, kept...), read, err
	}
}
