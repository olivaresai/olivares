// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
)

// `olivares keys reset-store`: the way out when the store's key is lost.
//
// A store that records its key's check value refuses a node with another key, and no
// backup or node may hold the key any more. This command, run on the server with the
// engine stopped, by a named actor for a stated reason and with --confirm-lost-key,
// removes in one transaction every stored secret the key in effect does not open
// (nothing can open them any more) and the store's check value, and writes one entry
// in the record that names the actor, the reason and what was removed (names and
// counts, never a value). The next start records the key in effect. IT then enters the
// removed secrets again under the same names.

const resetStoreConfirmFlag = "confirm-lost-key"

type resetStoreFlags struct {
	dataDir, engine, dsn string
	actor, reason        string
	confirm              bool
}

func keysResetStoreCmd() *cobra.Command {
	var f resetStoreFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "reset-store",
		Short:       "Remove the stored secrets a lost store key sealed (engine stopped)",
		Long: "reset-store is the way out when the key the stored secrets are sealed under is lost:\n" +
			"no node has it and no backup holds it, so the engine refuses to start with the key it\n" +
			"has now. Run it on the server with the engine stopped. It works on SQLite and on PostgreSQL.\n\n" +
			"In one database transaction it removes every stored secret the key in effect does not\n" +
			"open (provider keys, secrets that agents use, connection and MCP credentials, vault\n" +
			"items: nothing can open them any more) and the store's record of its key, and writes one\n" +
			"entry in the audit ledger with --actor, --reason and what was removed, by name and kind,\n" +
			"never a value. What the key in effect opens is kept. While the key in effect is the one\n" +
			"the store records, it removes nothing and says so. With no key in effect it writes a new\n" +
			"key file first.\n\n" +
			"Then start the engine, which records the key in effect, and enter the removed secrets\n" +
			"again under the same names: what was granted by name finds them. Take a backup after:\n" +
			"backups taken before hold the removed secrets under the lost key.\n\n" +
			"If the key is not lost, give the node the store's key instead (`olivares doctor` says\n" +
			"where it reads it); this command cannot be undone.\n\n" + textOnlyOutputHelp,
		Example: "  olivares keys reset-store --data-dir /var/lib/olivares --" + resetStoreConfirmFlag + " --actor ops-oncall --reason \"store key lost with the old server\"",
		Args:    cobra.NoArgs,
		// A refusal here is one sentence that says what to do; the flag list under it
		// would bury it.
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runKeysResetStore(cmd, f)
		},
	}
	addServiceStoreFlags(cmd, &f.dataDir, &f.engine, &f.dsn)
	addLocalActorFlags(cmd, &f.actor, &f.reason)
	cmd.Flags().BoolVar(&f.confirm, resetStoreConfirmFlag, false,
		"REQUIRED: the store's key is lost; remove every stored secret it sealed, which cannot be undone")
	return cmd
}

func runKeysResetStore(cmd *cobra.Command, f resetStoreFlags) error {
	if err := requireTextOutput(cmd); err != nil {
		return err
	}
	if !f.confirm {
		return exitcode.New(exitcode.Usage, fmt.Errorf("reset-store removes every stored secret the lost key sealed and cannot be undone: run it with --%s, or give the node the store's key instead (`olivares doctor` says where it reads it); nothing was changed", resetStoreConfirmFlag))
	}
	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	say := func(format string, args ...any) error {
		_, err := fmt.Fprintf(out, format+"\n", args...)
		return err
	}
	dataDir, err := resolveDataDir(f.dataDir)
	if err != nil {
		return err
	}
	if abs, aerr := filepath.Abs(dataDir); aerr == nil {
		dataDir = abs
	}
	// The store's key can be named in the service's configuration only.
	if err := useServerConfigurationToChange(cmd, dataDir); err != nil {
		return err
	}
	if origin := engineServingDataDir(ctx, dataDir); origin != "" {
		return rotateStoreRefusal("an engine is serving this data directory (it answers at %s). Stop it and run this command again; nothing was changed", origin)
	}
	if pending, err := storeKeyRotationPending(dataDir); err != nil {
		return err
	} else if pending {
		return rotateStoreRefusal("%s is left from an interrupted rotation of the store's key: finish it or give it up with `olivares keys rotate-store` first; nothing was changed", filepath.Join(dataDir, secretStoreNextKeyFile))
	}
	actor, err := requireLocalActor(viaCLIKeys, f.actor, f.reason)
	if err != nil {
		return err
	}

	// The key in effect: the variable, or the key file. A file that holds no whole key is set
	// aside, never overwritten, and a new key takes its name, so the store is reset to a key
	// this node holds.
	from, file := filepath.Join(dataDir, secretStoreKeyFile), true
	if strings.TrimSpace(osGetenv(secretStoreKeyEnv)) != "" {
		from, file = secretStoreKeyEnv, false
	}
	whole := func() bool {
		state := sealerKeyFileState(from)
		return state == keyFileWhole || state == keyFileUnusable // the sealer below refuses the second
	}
	minted := file && !whole()

	eng, err := keysBoot(cmd, dataDir, f.engine, f.dsn)
	if err != nil {
		return err
	}
	defer func() { _ = eng.Close() }()

	// With nothing stored under the lost key, the boot above made the new one itself
	// (settleSealerKeys). What is written here belongs to the data directory's account once
	// the engine closes.
	aside := ""
	if file && !whole() {
		if aside, err = setAsideKeyFile(from); err != nil {
			return err
		}
		if err := sealerKeyReplaced(from); err != nil {
			return err
		}
	}
	sealer, err := newSecretSealer(dataDir, osGetenv)
	if err != nil {
		return err
	}
	if aside != "" {
		if err := say("The store key in %s held no whole key: it was kept as %s.", from, aside); err != nil {
			return err
		}
	}
	if minted {
		if err := say("No usable store key was in %s: a new one was written there (mode 0600), on the disk.", from); err != nil {
			return err
		}
	}

	res, err := auth.ResetSecretStoreKey(ctx, eng.store, sealer, actor, map[string]any{"key_from": resetKeySource(from)})
	if errors.Is(err, auth.ErrSecretStoreKeyNotLost) && minted {
		return say("Nothing was stored under the lost key, so nothing was removed. Next: start the engine, then take a backup.")
	}
	if errors.Is(err, auth.ErrSecretStoreKeyNotLost) {
		return rotateStoreRefusal("the key in %s is the store's key, so nothing is lost and nothing was removed. If the engine refuses to start, `olivares doctor` says which key it reads", from)
	}
	if err != nil {
		return err
	}

	if err := say("Removed %d stored secret(s) that the lost key sealed, which nothing could open any more:", len(res.Removed)); err != nil {
		return err
	}
	for _, e := range res.Removed {
		if err := say("  %q in scope %s", e.Name, e.Scope); err != nil {
			return err
		}
	}
	kinds := res.RemovedByKind()
	names := make([]string, 0, len(kinds))
	for k := range kinds {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if err := say("  %s: %d", k, kinds[k]); err != nil {
			return err
		}
	}
	if err := say("Kept %d stored secret(s) that the key in %s opens.", res.Kept, from); err != nil {
		return err
	}
	if res.CheckValueCleared {
		if err := say("Removed the store's record of its lost key."); err != nil {
			return err
		}
	}
	if err := say("Recorded in the audit ledger as %s, by %s.", auth.SecretStoreKeyResetAction, f.actor); err != nil {
		return err
	}
	return say("Next: start the engine; it records the key in %s as the store's. Enter the removed secrets again under the same names, then take a backup: backups taken before hold them under the lost key.", from)
}

// resetKeySource names where the key in effect comes from for the record: the
// variable or the key file, never the key.
func resetKeySource(from string) string {
	if from == secretStoreKeyEnv {
		return "environment"
	}
	return "file"
}
