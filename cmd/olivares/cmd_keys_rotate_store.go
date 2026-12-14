// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// `olivares keys rotate-store`: IT changes the key every stored secret is sealed
// under, with the engine stopped. The same AES-256-GCM seal and scope binding as
// before, under a new key.
//
// The steps, each one safe to interrupt:
//
//  0. A backup taken before the rotation is checked and stated in the output. No
//     backup, no rotation.
//  1. The next key is written beside the current one (secretStoreNextKeyFile, 0600):
//     under a staged name first, synced, then linked to its name, so that name only
//     ever holds a whole key. From here until step 3 the engine does not start
//     (cmd_serve.go) and builds no sealer (secretwire.go).
//  2. ONE database transaction opens every stored secret with the current key,
//     seals it again with the next key and writes the record's entry
//     (core/auth/secret_rekey.go). Before its commit every secret opens with the
//     current key; after it every secret opens with the next one.
//  3. The next key file is renamed over the key file (atomic) and the directory is
//     synced. The old key is then nowhere but in the backup of step 0.
//
// A run that finds the next key file was interrupted. It reads which key opens the
// stored secrets and says which of two things is true: nothing was sealed again
// (it goes on from step 0, or --abandon removes the next key and the old one
// stays), or every secret was sealed again (it does step 3). There is no state in
// which it cannot tell. A next key file that holds no whole key (a disk that lost
// it, a hand edit) is read the same way with the key in effect alone: when that key
// opens every stored secret, the lost key sealed none, since step 2 is one
// transaction and nothing else writes the store beside the file; otherwise the
// secrets are sealed with the lost key and only the backup of step 0 brings them
// back, which the refusal says.
//
// When the key comes from OLIVARES_SECRET_STORE_KEY this command cannot change it.
// It writes the next key to a file IT names, seals the secrets again only when IT
// confirms every node will get that key, and the variable is IT's to set.

// The points an interruption test ends the process at; the sealer of the next key,
// which such a test wraps to end it inside the transaction; and the check of the
// backup taken first, for which the PostgreSQL legs of the tests stand in (their
// estates have no role pg_dump can dump with). Production never assigns any of them.
var (
	rotateStoreStep        = func(string) {}
	rotateStoreSealer      = secretSealerFromKey
	rotateStoreCheckBackup = (*rotateStoreRun).backupTakenFirst
)

// The steps rotateStoreStep is told about, each named after what is already durable.
const (
	rotateStoreStepNextKeyStaged  = "next-key-staged"
	rotateStoreStepNextKeyWritten = "next-key-written"
	rotateStoreStepSealedAgain    = "secrets-sealed-again"
	rotateStoreStepKeySwitched    = "key-switched"
)

const rotateStoreConfirmNodesFlag = "confirm-every-node-gets-the-next-key"

// rotateStoreProbeTimeout bounds the one connection attempt that asks whether an
// engine is serving the data directory.
const rotateStoreProbeTimeout = 3 * time.Second

type rotateStoreFlags struct {
	dataDir, engine, dsn string
	backup               string
	kek                  kekFlags
	abandon              bool
	nextKeyFile          string
	confirmNodes         bool
	actor, reason        string
}

func keysRotateStoreCmd() *cobra.Command {
	var f rotateStoreFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "rotate-store",
		Short:       "Change the key every stored secret is sealed under (engine stopped)",
		Long: "rotate-store replaces the key of the secret store: provider keys, secrets that agents\n" +
			"use, connection and MCP credentials and vault items are opened with the key in effect and\n" +
			"sealed again with a new one, in one database transaction. Run it on the server with the\n" +
			"engine stopped. It works on SQLite and on PostgreSQL.\n\n" +
			"It needs a backup taken first: pass the bundle `olivares dr backup` just wrote with\n" +
			"--backup and its --passphrase-file (or --kek-key-file). The command checks that bundle,\n" +
			"states it in its output before it changes anything and again at the end, and names it in\n" +
			"the record. That backup restores the store as it was, with the old key; a backup taken\n" +
			"after the rotation is the first one that holds the new key.\n\n" +
			"An interrupted run is safe to repeat: run the command again and it says whether any secret\n" +
			"was sealed again, then finishes. With --abandon it removes the new key instead, when no\n" +
			"secret was sealed with it. Until one of the two is done the engine does not start.\n\n" +
			"When the key comes from " + secretStoreKeyEnv + " the command cannot change it: it writes\n" +
			"the new key to --next-key-file (mode 0600, never to the terminal) and seals the secrets\n" +
			"again only with --" + rotateStoreConfirmNodesFlag + ". Set the variable on every node from\n" +
			"that file before you start any of them.\n\n" + textOnlyOutputHelp,
		Example: "  olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase\n" +
			"  olivares keys rotate-store --data-dir /var/lib/olivares --backup /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase --actor ops-oncall --reason scheduled-rotation\n" +
			"  olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/after-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase",
		Args: cobra.NoArgs,
		// A refusal here is one sentence that says what to do; the flag list under it
		// would bury it.
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runKeysRotateStore(cmd, f)
		},
	}
	addStoreFlags(cmd, &f.dataDir, &f.engine, &f.dsn)
	addKEKFlags(cmd, &f.kek)
	addLocalActorFlags(cmd, &f.actor, &f.reason)
	cmd.Flags().StringVar(&f.backup, "backup", "", "the bundle 'olivares dr backup' wrote for this server right before this rotation; checked, stated in the output and named in the record")
	cmd.Flags().BoolVar(&f.abandon, "abandon", false, "give up an interrupted rotation: remove the new key and keep the old one, only when no stored secret was sealed with the new key")
	cmd.Flags().StringVar(&f.nextKeyFile, "next-key-file", "", "key from "+secretStoreKeyEnv+" only: the file the new key is written to (created with mode 0600) and then read from")
	cmd.Flags().BoolVar(&f.confirmNodes, rotateStoreConfirmNodesFlag, false, "key from "+secretStoreKeyEnv+" only: seal the stored secrets again now; every node must get the key in --next-key-file before it starts, or it opens no stored secret")
	return cmd
}

// rotateStoreRefusal is a refusal that changed nothing: one sentence and the exit
// code of a request that contradicts the current state.
func rotateStoreRefusal(format string, args ...any) error {
	return exitcode.New(exitcode.Conflict, fmt.Errorf(format, args...))
}

func runKeysRotateStore(cmd *cobra.Command, f rotateStoreFlags) error {
	if err := requireTextOutput(cmd); err != nil {
		return err
	}
	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	dataDir, err := resolveDataDir(f.dataDir)
	if err != nil {
		return err
	}
	if abs, aerr := filepath.Abs(dataDir); aerr == nil {
		dataDir = abs
	}
	fromEnv := strings.TrimSpace(osGetenv(secretStoreKeyEnv)) != ""
	if err := f.validate(fromEnv); err != nil {
		return err
	}
	if origin := engineServingDataDir(ctx, dataDir); origin != "" {
		return rotateStoreRefusal("an engine is serving this data directory (it answers at %s). Stop it and run this command again; nothing was changed", origin)
	}
	pending, err := storeKeyRotationPending(dataDir)
	if err != nil {
		return err
	}
	nextPath := filepath.Join(dataDir, secretStoreNextKeyFile)
	if fromEnv && pending {
		return rotateStoreRefusal("%s is left from an interrupted rotation of the key file, and the store's key now comes from %s. Unset the variable and run this command again to finish or abandon that rotation first; nothing was changed", nextPath, secretStoreKeyEnv)
	}
	if f.abandon && !pending {
		staged, err := removeStagedSealerKeys(nextPath)
		if err != nil {
			return err
		}
		if staged > 0 {
			if _, err := fmt.Fprintf(out, "An interrupted run had begun writing a new key; it never became the next key, sealed nothing and was removed.\n"); err != nil {
				return err
			}
		}
		_, err = fmt.Fprintf(out, "No rotation of the store's key is under way in %s: there is nothing to abandon.\n", dataDir)
		return err
	}

	// The key in effect, read without minting one: a data directory with no store
	// key has nothing sealed under it, and this command must not be what creates it.
	currentKey, err := storeKeyInEffect(dataDir, fromEnv)
	if err != nil {
		return err
	}
	defer clear(currentKey)
	current, err := secretSealerFromKey(currentKey)
	if err != nil {
		return err
	}

	eng, err := auditBoot(cmd, dataDir, f.engine, f.dsn)
	if err != nil {
		return err
	}
	defer func() { _ = eng.Close() }()
	// On PostgreSQL a serving node holds the writer lease, so this boot is a standby.
	if !eng.store.Leader().Active() {
		return rotateStoreRefusal("another node is serving this store. Stop every node and run this command again; nothing was changed")
	}
	actor, err := requireLocalActor(viaCLIKeys, f.actor, f.reason)
	if err != nil {
		return err
	}
	run := &rotateStoreRun{cmd: cmd, out: out, f: f, eng: eng, dataDir: dataDir, actor: actor, currentKey: currentKey, current: current}
	if fromEnv {
		return run.fromEnvironment(ctx)
	}
	return run.fromKeyFile(ctx, pending, nextPath)
}

// validate refuses flag combinations before anything is read or opened.
func (f rotateStoreFlags) validate(fromEnv bool) error {
	usage := func(format string, args ...any) error {
		return exitcode.New(exitcode.Usage, fmt.Errorf(format, args...))
	}
	switch {
	case f.abandon && (f.backup != "" || f.nextKeyFile != "" || f.confirmNodes):
		return usage("--abandon takes no other rotation flag: it only removes the new key of an interrupted rotation")
	case !fromEnv && (f.nextKeyFile != "" || f.confirmNodes):
		return usage("--next-key-file and --%s are for a store key that comes from %s; this store's key is the file in the data directory, which this command replaces itself", rotateStoreConfirmNodesFlag, secretStoreKeyEnv)
	case fromEnv && f.abandon:
		return usage("--abandon is for the key file in the data directory; with the key in %s, delete the --next-key-file you no longer want", secretStoreKeyEnv)
	case fromEnv && f.nextKeyFile == "":
		return usage("the store's key comes from %s, which this command cannot change. Run it with --next-key-file <path>: it writes the new key there (mode 0600, never to the terminal) and seals nothing yet", secretStoreKeyEnv)
	}
	return nil
}

// engineServingDataDir is the address of an engine that answers for dataDir, or ""
// when none does. It asks the address `serve` recorded there (console.json): a
// listener at that address is taken for the engine, since a wrong "stopped" would
// let this command write beside it. On PostgreSQL the writer lease is the second
// check (runKeysRotateStore).
func engineServingDataDir(ctx context.Context, dataDir string) string {
	origin, _, _ := localEngineAt(dataDir, nil)
	if origin == "" {
		return ""
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return ""
	}
	dialer := net.Dialer{Timeout: rotateStoreProbeTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", u.Host)
	if err != nil {
		return ""
	}
	_ = conn.Close()
	return origin
}

// storeKeyInEffect is the 32-byte key the engine seals with: the variable's value,
// or the key file. It mints nothing.
func storeKeyInEffect(dataDir string, fromEnv bool) ([]byte, error) {
	if fromEnv {
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(osGetenv(secretStoreKeyEnv)))
		if err != nil || len(key) != 32 {
			clear(key)
			return nil, fmt.Errorf("secret-store: %s must be 32 base64-encoded bytes", secretStoreKeyEnv)
		}
		return key, nil
	}
	path := filepath.Join(dataDir, secretStoreKeyFile)
	key, err := readSealerKeyFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, exitcode.New(exitcode.NotFound, fmt.Errorf("%s holds no store key (%s): nothing is sealed under one, so there is nothing to rotate", dataDir, secretStoreKeyFile))
	}
	return key, err
}

// rotateStoreRun is one invocation after its refusals: the open store, the actor
// and the key in effect.
type rotateStoreRun struct {
	cmd        *cobra.Command
	out        io.Writer
	f          rotateStoreFlags
	eng        *engine
	dataDir    string
	actor      auth.Principal
	currentKey []byte
	current    auth.SecretSealer
}

func (r *rotateStoreRun) say(format string, args ...any) error {
	_, err := fmt.Fprintf(r.out, format+"\n", args...)
	return err
}

// fromKeyFile rotates the key file of the data directory.
func (r *rotateStoreRun) fromKeyFile(ctx context.Context, pending bool, nextPath string) error {
	keyPath := filepath.Join(r.dataDir, secretStoreKeyFile)
	var nextKey []byte
	defer func() { clear(nextKey) }()

	// notWhole: the interrupted run's next key file holds no whole key, and the key in
	// effect opens every stored secret. The file is then replaced like a fresh run's.
	notWhole := false
	if pending {
		var err error
		nextKey, err = readSealerKeyFile(nextPath)
		if errors.Is(err, errKeyFileNotWhole) {
			opened, err := r.nextKeyNotWhole(ctx, nextPath)
			if err != nil {
				return err
			}
			if r.f.abandon {
				return r.abandonNextKey(nextPath, opened)
			}
			notWhole, pending = true, false
		} else if err != nil {
			return fmt.Errorf("the new key of the interrupted rotation cannot be read, so nothing was changed: %w", err)
		}
	}
	if pending {
		next, err := secretSealerFromKey(nextKey)
		if err != nil {
			return err
		}
		state, err := auth.SecretStoreKeyState(ctx, r.eng.store, r.current, next)
		if err != nil {
			return err
		}
		if len(state.Unopenable) > 0 {
			return unopenableRefusal(state.Unopenable)
		}
		sealedAgain := state.Next > 0
		switch {
		case !sealedAgain:
			if err := r.say("The rotation of the store's key was interrupted before any secret was sealed again."); err != nil {
				return err
			}
		case state.Current == 0:
			if err := r.say("The rotation of the store's key was interrupted after every secret was sealed again."); err != nil {
				return err
			}
		default:
			if err := r.say("The rotation of the store's key was interrupted: %d stored secrets are sealed with the new key and %d with the old one.", state.Next, state.Current); err != nil {
				return err
			}
		}
		if r.f.abandon {
			if sealedAgain {
				return rotateStoreRefusal("this rotation cannot be abandoned: %d stored secrets are already sealed with the new key. Run `olivares keys rotate-store` without --abandon to finish it; nothing was changed", state.Next)
			}
			return r.abandonNextKey(nextPath, state.Current)
		}
		if sealedAgain && state.Current == 0 {
			// Step 2 committed in the interrupted run, with its entry in the record.
			if err := r.resealRunValues(ctx, next); err != nil {
				return err
			}
			if err := promoteNextStoreKey(nextPath, keyPath); err != nil {
				return err
			}
			rotateStoreStep(rotateStoreStepKeySwitched)
			if err := r.say("Finished: the new key is now the store's key, and all %d stored secrets open with it.", state.Next); err != nil {
				return err
			}
			backup, known := r.recordedBackup(ctx)
			return r.closing(backup, known, false)
		}
	} else if !notWhole {
		// Before anything is written: an entry the key in effect does not open would
		// be lost to the rotation, so it stops here and names it.
		state, err := auth.SecretStoreKeyState(ctx, r.eng.store, r.current, nil)
		if err != nil {
			return err
		}
		if len(state.Unopenable) > 0 {
			return unopenableRefusal(state.Unopenable)
		}
	}

	backup, err := rotateStoreCheckBackup(r, ctx, true)
	if err != nil {
		return err
	}
	if err := r.say("%s", backup.statement(false)); err != nil {
		return err
	}
	created := false
	if !pending {
		if notWhole {
			if err := os.Remove(nextPath); err != nil {
				return fmt.Errorf("remove the next key file that holds no whole key, so nothing was changed: %w", err)
			}
		}
		if nextKey, err = writeNewSealerKeyFile(nextPath, func() { rotateStoreStep(rotateStoreStepNextKeyStaged) }); err != nil {
			return fmt.Errorf("write the new key, so nothing was changed: %w", err)
		}
		created = true
	}
	rotateStoreStep(rotateStoreStepNextKeyWritten)
	next, err := rotateStoreSealer(nextKey)
	if err != nil {
		return err
	}
	res, err := auth.RekeySecretStore(ctx, r.eng.store, r.current, next, r.actor, backup.recordMeta("file"))
	if err != nil {
		return r.rolledBack(ctx, err, nextPath, created)
	}
	if err := r.resealRunValues(ctx, next); err != nil {
		return err
	}
	rotateStoreStep(rotateStoreStepSealedAgain)
	if err := promoteNextStoreKey(nextPath, keyPath); err != nil {
		return fmt.Errorf("every stored secret is sealed with the new key, but it could not be made the store's key: %w. Run `olivares keys rotate-store` again to finish", err)
	}
	rotateStoreStep(rotateStoreStepKeySwitched)
	if err := r.say("The store's key was rotated: %d stored secrets were sealed again with the new key, and the old key opens none of them.", res.Resealed+res.AlreadyNext); err != nil {
		return err
	}
	return r.closing(backup, true, false)
}

// nextKeyNotWhole reads an interrupted rotation whose next key file holds no whole
// key. The key in effect must open every stored secret: the re-seal is one
// transaction, so had it committed, every secret would be sealed with the lost key,
// and no other writer runs beside the file (the engine does not start). It says so
// and returns how many secrets the key in effect opens; otherwise it refuses, since
// only the backup taken before the rotation still opens those secrets.
func (r *rotateStoreRun) nextKeyNotWhole(ctx context.Context, nextPath string) (int, error) {
	state, err := auth.SecretStoreKeyState(ctx, r.eng.store, r.current, nil)
	if err != nil {
		return 0, err
	}
	if n := len(state.Unopenable); n > 0 {
		return 0, rotateStoreRefusal("%s holds no whole key, and %d stored secret(s) do not open with the key in effect: the interrupted rotation sealed them with the key that file lost. Restore the backup taken before this rotation with `olivares dr restore` (it holds the old key), then rotate again; nothing was changed", nextPath, n)
	}
	if err := r.say("The rotation of the store's key was interrupted before any secret was sealed again."); err != nil {
		return 0, err
	}
	return state.Current, r.say("Its new key in %s is not whole; every stored secret (%d) opens with the key in effect, so no secret was sealed with it.", nextPath, state.Current)
}

// abandonNextKey removes the next key of an interrupted rotation no secret was
// sealed with, and what a run staged beside it. opened is how many stored secrets
// the key in effect opens.
func (r *rotateStoreRun) abandonNextKey(nextPath string, opened int) error {
	if err := os.Remove(nextPath); err != nil {
		return fmt.Errorf("remove the new key %s: %w", nextPath, err)
	}
	if _, err := removeStagedSealerKeys(nextPath); err != nil {
		return err
	}
	if err := syncDir(r.dataDir); err != nil {
		return err
	}
	if err := r.say("Abandoned: the new key was removed. The key in effect before the rotation stays, and all %d stored secrets open with it.", opened); err != nil {
		return err
	}
	return r.say("Next: start the engine.")
}

// rolledBack reports a rotation whose transaction did not report success. When the
// store confirms that no secret is sealed with the new key and this run wrote that
// key, the key is removed and the data directory is as it was; otherwise it stays
// for the next run, which reads the same state.
func (r *rotateStoreRun) rolledBack(ctx context.Context, cause error, nextPath string, created bool) error {
	var unopenable *auth.RekeyUnopenableError
	if errors.As(cause, &unopenable) {
		cause = unopenableRefusal(unopenable.Entries)
	}
	if !created {
		return fmt.Errorf("%w. The interrupted rotation is as it was; run `olivares keys rotate-store` again, or with --abandon", cause)
	}
	nextKey, err := readSealerKeyFile(nextPath)
	if err != nil {
		return fmt.Errorf("%w. Run `olivares keys rotate-store` again: it reads whether any secret was sealed again", cause)
	}
	defer clear(nextKey)
	next, err := secretSealerFromKey(nextKey)
	if err != nil {
		return cause
	}
	state, err := auth.SecretStoreKeyState(context.WithoutCancel(ctx), r.eng.store, r.current, next)
	if err != nil || state.Next > 0 {
		return fmt.Errorf("%w. Run `olivares keys rotate-store` again: it reads whether any secret was sealed again", cause)
	}
	if err := os.Remove(nextPath); err != nil {
		return fmt.Errorf("%w. No secret was sealed again; run `olivares keys rotate-store --abandon` to remove the new key", cause)
	}
	_ = syncDir(r.dataDir)
	return fmt.Errorf("%w. No secret was sealed again and the new key was removed: the store is as it was", cause)
}

// fromEnvironment rotates a key the variable supplies: the variable holds the key
// in effect, --next-key-file the new one.
func (r *rotateStoreRun) fromEnvironment(ctx context.Context) error {
	nextFile, err := filepath.Abs(r.f.nextKeyFile)
	if err != nil {
		return err
	}
	again := fmt.Sprintf("olivares keys rotate-store --next-key-file %s --%s --backup <bundle> --passphrase-file <file> --actor <who> --reason <why>", nextFile, rotateStoreConfirmNodesFlag)
	nextKey, err := readSealerKeyFile(nextFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if nextKey, err = writeNewSealerKeyFile(nextFile, nil); err != nil {
			return fmt.Errorf("write the new key, so nothing was changed: %w", err)
		}
		clear(nextKey)
		if err := r.say("The store's key comes from %s, which this command cannot change.", secretStoreKeyEnv); err != nil {
			return err
		}
		if err := r.say("The new key is in %s (mode 0600); it was not printed. No stored secret was sealed again.", nextFile); err != nil {
			return err
		}
		return r.say("Next: with every node stopped and the variable still holding the old key here, take a backup (olivares dr backup) and run:\n  %s\nThen set %s on every node from that file and start them.", again, secretStoreKeyEnv)
	case err != nil:
		return fmt.Errorf("the new key cannot be read, so nothing was changed: %w", err)
	}
	defer clear(nextKey)
	if hmac.Equal(nextKey, r.currentKey) {
		return r.say("%s already holds the key in %s: there is no other key to seal with. To rotate again, name a --next-key-file that does not exist yet.", secretStoreKeyEnv, nextFile)
	}
	plain, err := secretSealerFromKey(nextKey)
	if err != nil {
		return err
	}
	state, err := auth.SecretStoreKeyState(ctx, r.eng.store, r.current, plain)
	if err != nil {
		return err
	}
	if len(state.Unopenable) > 0 {
		return unopenableRefusal(state.Unopenable)
	}
	setVariable := fmt.Sprintf("Set %s on every node from %s before you start any of them: a node started with the old value opens no stored secret.", secretStoreKeyEnv, nextFile)
	if state.Current == 0 && state.Next > 0 {
		if err := r.resealRunValues(ctx, plain); err != nil {
			return err
		}
		if err := r.say("Every stored secret (%d) is already sealed with the key in %s.", state.Next, nextFile); err != nil {
			return err
		}
		if err := r.say("%s", setVariable); err != nil {
			return err
		}
		backup, known := r.recordedBackup(ctx)
		return r.closing(backup, known, true)
	}
	if !r.f.confirmNodes {
		if err := r.say("The new key is in %s. No stored secret was sealed again: this command waits for --%s.", nextFile, rotateStoreConfirmNodesFlag); err != nil {
			return err
		}
		return r.say("Next: with every node stopped and the variable still holding the old key here, take a backup (olivares dr backup) and run:\n  %s\nThen set %s on every node from that file and start them.", again, secretStoreKeyEnv)
	}
	backup, err := rotateStoreCheckBackup(r, ctx, false)
	if err != nil {
		return err
	}
	if err := r.say("%s", backup.statement(true)); err != nil {
		return err
	}
	rotateStoreStep(rotateStoreStepNextKeyWritten)
	next, err := rotateStoreSealer(nextKey)
	if err != nil {
		return err
	}
	res, err := auth.RekeySecretStore(ctx, r.eng.store, r.current, next, r.actor, backup.recordMeta("environment"))
	if err != nil {
		var unopenable *auth.RekeyUnopenableError
		if errors.As(err, &unopenable) {
			return unopenableRefusal(unopenable.Entries)
		}
		return fmt.Errorf("%w. Run this command again: it reads whether any secret was sealed again", err)
	}
	if err := r.resealRunValues(ctx, next); err != nil {
		return err
	}
	rotateStoreStep(rotateStoreStepSealedAgain)
	if err := r.say("The store's key was rotated: %d stored secrets were sealed again with the key in %s, and the old key opens none of them.", res.Resealed+res.AlreadyNext, nextFile); err != nil {
		return err
	}
	if err := r.say("%s", setVariable); err != nil {
		return err
	}
	return r.closing(backup, true, true)
}

// resealRunValues seals again under next the values each session's run keeps sealed for the mask
// of its tool's files (sessions.ResealRunValues), so the next start and a backup still open them
// once the key changed. Run again, it leaves what next already opens.
func (r *rotateStoreRun) resealRunValues(ctx context.Context, next auth.SecretSealer) error {
	resealed, unopened, err := sessions.ResealRunValues(ctx, r.dataDir, r.current, next)
	if err != nil {
		return fmt.Errorf("every stored secret is sealed with the new key, but the values a session keeps sealed for the mask of its tool's files could not all be sealed again: %w. Run this command again: it reads what was sealed again", err)
	}
	if resealed > 0 {
		if err := r.say("The values that %d session(s) keep sealed for the mask of their tools' files were sealed again with the new key.", resealed); err != nil {
			return err
		}
	}
	if unopened > 0 {
		return r.say("The values that %d session(s) keep sealed for the mask of their tools' files open with neither key; they stay as they are, and the next start lists the files they may be in.", unopened)
	}
	return nil
}

// unopenableRefusal names the entries no key opens, never a value.
func unopenableRefusal(entries []auth.RekeyEntry) error {
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		where := "an organization's secret, scope " + e.Scope.String()
		if e.Scope == auth.GlobalSecretScope {
			where = "a deployment-wide secret"
		}
		names = append(names, fmt.Sprintf("%q (%s)", e.Name, where))
	}
	return rotateStoreRefusal("%d stored secret(s) open with neither the store's key nor the new one: %s. Replace or remove each of them, then run this command again; nothing was changed",
		len(entries), strings.Join(names, ", "))
}

// promoteNextStoreKey makes the next key the store's key: one rename, then the
// directory is synced so the rename survives a power loss.
func promoteNextStoreKey(nextPath, keyPath string) error {
	if err := os.Rename(nextPath, keyPath); err != nil {
		return fmt.Errorf("replace %s: %w", keyPath, err)
	}
	return syncDir(filepath.Dir(keyPath))
}

// rotateStoreBackup is the backup taken before a rotation, as the output states it
// and the record names it.
type rotateStoreBackup struct {
	path        string
	madeAt      string
	storeSHA256 string
	// ledgerChecked is false for a PostgreSQL bundle: its digest and keys were
	// checked, its ledger was not restored here.
	ledgerChecked bool
}

// statement is the line about the backup. fromEnv says whether the old key is in
// the bundle (a key file is) or only in the variable IT holds.
func (b rotateStoreBackup) statement(fromEnv bool) string {
	s := fmt.Sprintf("Backup taken before this rotation: %s, made %s.", b.path, b.madeAt)
	if fromEnv {
		s += " It opens only with the old key, which is not in it: keep that key with it, or discard both once a backup taken after the rotation is safe."
	} else {
		s += " It holds the old key and restores the store as it was, with that key: keep it until a backup taken after the rotation is safe."
	}
	if !b.ledgerChecked {
		s += " Its digest and keys were checked; its ledger was not restored here (olivares dr verify --scratch-dsn does that)."
	}
	return s
}

// recordMeta is what the record's entry says about the backup and where the key
// comes from. Paths, a time and the snapshot's digest: never key material.
func (b rotateStoreBackup) recordMeta(keySource string) map[string]any {
	return map[string]any{
		"key_source":            keySource,
		"backup":                b.path,
		"backup_made_at":        b.madeAt,
		"backup_store_sha256":   b.storeSHA256,
		"backup_ledger_checked": b.ledgerChecked,
	}
}

// backupTakenFirst checks the bundle IT names the way `olivares dr verify` does and
// refuses to go on without one. needsKeyFile is true when the key is the file in
// the data directory: after the rotation that key is nowhere but in this bundle.
func (r *rotateStoreRun) backupTakenFirst(ctx context.Context, needsKeyFile bool) (rotateStoreBackup, error) {
	take := fmt.Sprintf("olivares dr backup --data-dir %s --out <file>.drbundle --passphrase-file <file>", r.dataDir)
	if r.eng.store.Engine() != store.EngineSQLite {
		take += " (with the --engine, --dsn and --admin-dsn of this store)"
	}
	if r.f.backup == "" {
		return rotateStoreBackup{}, rotateStoreRefusal("this command changes the key every stored secret is sealed under, so it needs a backup taken first. With the engine stopped run `%s`, then this command again with --backup <file>.drbundle and the same --passphrase-file; nothing was changed", take)
	}
	path, err := filepath.Abs(r.f.backup)
	if err != nil {
		return rotateStoreBackup{}, err
	}
	unusable := func(why string) error {
		return rotateStoreRefusal("the backup %s cannot stand before this rotation: %s. Take a new one with `%s` and run this command again; nothing was changed", path, why, take)
	}
	work, err := os.MkdirTemp("", "olivares-rotate-store-")
	if err != nil {
		return rotateStoreBackup{}, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	m, cipher, err := openVerifiedBundle(path, work, r.f.kek, false)
	if err != nil {
		return rotateStoreBackup{}, unusable("it does not verify (" + err.Error() + ")")
	}
	if m.Store.Method == dr.MethodPITR {
		return rotateStoreBackup{}, unusable("it is a point-in-time companion that holds no copy of the store")
	}
	if m.EngineKind != string(r.eng.store.Engine()) {
		return rotateStoreBackup{}, unusable(fmt.Sprintf("it is a backup of a %s store and this store is %s", m.EngineKind, r.eng.store.Engine()))
	}
	probe := ""
	for _, p := range m.SealerProbes {
		if p.Name == secretStoreKeyFile {
			probe = p.Probe
		}
	}
	if probe == "" {
		return rotateStoreBackup{}, unusable("it does not vouch for a store key (an older release wrote it, or it was made with no valid store key)")
	}
	if !hmac.Equal([]byte(dr.SealerKeyProbe(r.currentKey, secretStoreKeyFile)), []byte(probe)) {
		return rotateStoreBackup{}, unusable("it was not made by this server under the store key in effect")
	}
	keys, _, err := decryptAllKeys(work, m, cipher)
	_, holdsKey := keys[secretStoreKeyFile]
	for _, k := range keys {
		clear(k)
	}
	if err != nil {
		return rotateStoreBackup{}, unusable("its keys do not decrypt (" + err.Error() + ")")
	}
	if needsKeyFile && !holdsKey {
		return rotateStoreBackup{}, unusable("it does not hold the store's key file, which after the rotation would exist nowhere else")
	}
	b := rotateStoreBackup{path: path, madeAt: m.CreatedAt, storeSHA256: m.Store.SHA256}
	if m.EngineKind == string(store.EngineSQLite) {
		rep, err := verifySQLiteBundle(ctx, work, m, cipher)
		if err != nil {
			return rotateStoreBackup{}, unusable("its ledger does not restore (" + err.Error() + ")")
		}
		if !rep.OK {
			return rotateStoreBackup{}, unusable("it does not restore to a safe ledger (" + strings.Join(rep.Problems, "; ") + ")")
		}
		b.ledgerChecked = true
	}
	return b, nil
}

// recordedBackup is the backup the record's last rotation entry names: what a run
// that only finishes an interrupted rotation states, since the interrupted run
// checked the bundle and wrote the entry. A walk of the record carries no meta (the
// stored canonical string is the authority), so the entry's meta is read through
// the store's canonical walker. ok is false when the record could not be read that
// way or holds no such entry.
func (r *rotateStoreRun) recordedBackup(ctx context.Context) (backup rotateStoreBackup, ok bool) {
	var last map[string]any
	err := r.eng.store.AuthView(ctx, func(as store.AuthScope) error {
		walker, canonical := as.Audit().(store.CanonicalWalker)
		if !canonical {
			return errors.New("the record does not give its stored meta")
		}
		return walker.WalkCanonical(ctx, 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != auth.SecretStoreRekeyAction {
				return nil
			}
			var entry map[string]any
			if err := json.Unmarshal([]byte(meta), &entry); err != nil {
				return err
			}
			last, ok = entry, true
			return nil
		})
	})
	if err != nil || !ok {
		return rotateStoreBackup{}, false
	}
	// Only what the entry says in so many words: an entry whose meta cannot be read
	// is "not known".
	path, _ := last["backup"].(string)
	madeAt, _ := last["backup_made_at"].(string)
	if path == "" || madeAt == "" {
		return rotateStoreBackup{}, false
	}
	sum, _ := last["backup_store_sha256"].(string)
	checked, _ := last["backup_ledger_checked"].(bool)
	return rotateStoreBackup{path: path, madeAt: madeAt, storeSHA256: sum, ledgerChecked: checked}, true
}

// closing is the end of every finished rotation: the backup taken before it, again,
// and the next command. known is false when the record did not give that backup.
func (r *rotateStoreRun) closing(backup rotateStoreBackup, known, fromEnv bool) error {
	if known {
		if err := r.say("%s", backup.statement(fromEnv)); err != nil {
			return err
		}
	} else if err := r.say("The record could not be read for the backup taken before this rotation: `olivares audit ls` shows it in the entry %s.", auth.SecretStoreRekeyAction); err != nil {
		return err
	}
	take := fmt.Sprintf("olivares dr backup --data-dir %s --out <new file>.drbundle --passphrase-file <file>", r.dataDir)
	if r.eng.store.Engine() != store.EngineSQLite {
		take += " (with the --engine, --dsn and --admin-dsn of this store)"
	}
	return r.say("Next: take a new backup, the first one that holds the new key:\n  %s\nThen start the engine.", take)
}
