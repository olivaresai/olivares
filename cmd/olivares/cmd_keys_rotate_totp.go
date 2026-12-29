// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// `olivares keys rotate-totp`: a new key for the authenticator app enrollments, with the engine
// stopped. Each step can be cut and the next start settles it (totpkeyrotation.go):
//
//  1. The new key is written beside the one in effect (totpSeedNextKeyFile, 0600) and synced.
//  2. ONE transaction opens every enrollment with the key in effect, seals it again with the new
//     key and writes the record's entry (core/auth/totp_rekey.go).
//  3. The key file is written with the new key, in one step and synced, and the file of step 1 goes.
//
// The lock of the data directory is held from 1 to 3, so a start in between waits for the end. One
// that waited too long (secure.LockDir) may remove the file of step 1, so step 3 writes the key
// this run holds and does not need that file. Run by root, each file is given to the engine's
// account before it has its name.

// rotateTOTPStep is told each step an interruption test ends the process at.
var rotateTOTPStep = func(string) {}

const (
	rotateTOTPStepNextKeyWritten = "next-key-written"
	rotateTOTPStepBeforeCommit   = "before-the-commit"
	rotateTOTPStepSealedAgain    = "sealed-again"
	rotateTOTPStepKeyWritten     = "key-written"
	rotateTOTPStepKeySwitched    = "key-switched"
)

// rotateTOTPOldBundles is what the output says about the backups taken before.
const rotateTOTPOldBundles = "A backup taken before this rotation holds the old key, and restoring it brings that key back: run this command again after such a restore."

type rotateTOTPFlags struct {
	dataDir, engine, dsn string
	nextKeyFile          string
	confirmNodes         bool
	actor, reason        string
}

func keysRotateTOTPCmd() *cobra.Command {
	var f rotateTOTPFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "rotate-totp",
		Short:       "Change the key of the authenticator app enrollments (engine stopped)",
		Long: "rotate-totp replaces the key that the authenticator app enrollments are sealed under\n" +
			"(" + totpSeedKeyFile + "): each one is opened with the key in effect and sealed again with a new\n" +
			"one, in one database transaction. Every person keeps the authenticator app and the recovery\n" +
			"codes they have. Run it on the server with the engine stopped. It works on SQLite and on\n" +
			"PostgreSQL.\n\n" +
			"An interrupted run needs nothing from you: the next start of the engine finishes it, or drops\n" +
			"the new key when nothing was sealed with it.\n\n" +
			rotateTOTPOldBundles + "\n\n" +
			"When other nodes use the same database, stop all of them first. Nodes that share this data\n" +
			"directory share the key; give the new one to a node with a data directory of its own before\n" +
			"it starts. When the key comes from " + totpSeedKeyEnv + " the command cannot\n" +
			"change it: it writes the new key to --next-key-file (mode 0600, never to the terminal) and\n" +
			"seals the enrollments again only with --" + rotateStoreConfirmNodesFlag + ".\n\n" + textOnlyOutputHelp,
		Example: "  olivares keys rotate-totp --data-dir /var/lib/olivares --actor ops-oncall --reason \"the key may have been read\"",
		Args:    cobra.NoArgs,
		// A refusal here is one sentence that says what to do; the flag list under it
		// would bury it.
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runKeysRotateTOTP(cmd, f)
		},
	}
	addServiceStoreFlags(cmd, &f.dataDir, &f.engine, &f.dsn)
	addLocalActorFlags(cmd, &f.actor, &f.reason)
	cmd.Flags().StringVar(&f.nextKeyFile, "next-key-file", "", "key from "+totpSeedKeyEnv+" only: the file the new key is written to (created with mode 0600) and then read from")
	cmd.Flags().BoolVar(&f.confirmNodes, rotateStoreConfirmNodesFlag, false, "key from "+totpSeedKeyEnv+" only: seal the enrollments again now; every node must get the key in --next-key-file before it starts, or it verifies no authenticator app code")
	return cmd
}

func runKeysRotateTOTP(cmd *cobra.Command, f rotateTOTPFlags) error {
	if err := requireTextOutput(cmd); err != nil {
		return err
	}
	ctx := cmd.Context()
	say := func(format string, args ...any) error {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), format+"\n", args...)
		return err
	}
	dataDir, err := resolveDataDir(f.dataDir)
	if err != nil {
		return err
	}
	if abs, aerr := filepath.Abs(dataDir); aerr == nil {
		dataDir = abs
	}
	// The key can be named in the service's configuration only.
	if err := useServerConfigurationToChange(cmd, dataDir); err != nil {
		return err
	}
	if origin := engineServingDataDir(ctx, dataDir); origin != "" {
		return rotateStoreRefusal("an engine is serving this data directory (it answers at %s). Stop it and run this command again; nothing was changed", origin)
	}
	// Read before the boot below, which would make a key where there is none.
	currentKey, fromEnv, err := totpKeyInEffect(dataDir, osGetenv)
	defer func() { clear(currentKey) }()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return exitcode.New(exitcode.NotFound, fmt.Errorf("%s holds no %s: nothing is sealed under one, so there is nothing to rotate", dataDir, totpSeedKeyFile))
	case err != nil:
		return err
	case !fromEnv && (f.nextKeyFile != "" || f.confirmNodes):
		return exitcode.New(exitcode.Usage, fmt.Errorf("--next-key-file and --%s are for a key that comes from %s; this server's key is the file in the data directory, which this command replaces itself", rotateStoreConfirmNodesFlag, totpSeedKeyEnv))
	case fromEnv && f.nextKeyFile == "":
		return exitcode.New(exitcode.Usage, fmt.Errorf("the key comes from %s, which this command cannot change. Run it with --next-key-file <path>: it writes the new key there (mode 0600, never to the terminal) and seals nothing yet", totpSeedKeyEnv))
	}
	actor, err := requireLocalActor(viaCLIKeys, f.actor, f.reason)
	if err != nil {
		return err
	}
	if fromEnv {
		return rotateTOTPFromEnvironment(cmd, f, dataDir, currentKey, actor, say)
	}

	keyPath, nextPath := filepath.Join(dataDir, totpSeedKeyFile), filepath.Join(dataDir, totpSeedNextKeyFile)
	interrupted, err := readAEADKeyFile(nextPath)
	defer clear(interrupted)
	wasInterrupted := !errors.Is(err, fs.ErrNotExist)
	// This boot settles an interrupted run, as every start does.
	eng, err := auditBoot(cmd, dataDir, f.engine, f.dsn)
	if err != nil {
		return err
	}
	defer func() { _ = eng.Close() }()
	if wasInterrupted {
		clear(currentKey)
		if currentKey, _, err = totpKeyInEffect(dataDir, osGetenv); err != nil {
			return err
		}
		if len(interrupted) > 0 && hmac.Equal(currentKey, interrupted) {
			if err := say("An earlier run was interrupted: %s. There is nothing left to do for it.", totpKeySwitched); err != nil {
				return err
			}
			return rotateTOTPClosing(say, eng, dataDir)
		}
	}
	current, err := totpSealerFromKey(currentKey)
	if err != nil {
		return err
	}

	owner, err := dataowner.For(dataDir, cmd.CommandPath()+" …")
	if err != nil {
		return err
	}
	defer secure.LockDir(dataDir)()
	// A next key that is still there is one the boot could not settle: enrollments are sealed under
	// both keys, and sealing the rest under it ends that.
	nextKey, err := readAEADKeyFile(nextPath)
	if errors.Is(err, fs.ErrNotExist) {
		nextKey = make([]byte, 32)
		if _, err = rand.Read(nextKey); err == nil {
			err = putAEADKeyFile(nextPath, nextKey, owner)
		}
	}
	defer clear(nextKey)
	if err != nil {
		return fmt.Errorf("write the new key, so nothing was changed: %w", err)
	}
	rotateTOTPStep(rotateTOTPStepNextKeyWritten)
	next, err := totpSealerFromKey(nextKey)
	if err != nil {
		return err
	}
	resealed, err := auth.RekeyTOTPSeeds(ctx, eng.store, current, next, actor, map[string]any{"key_source": "file"}, func() error {
		rotateTOTPStep(rotateTOTPStepBeforeCommit)
		there, err := readAEADKeyFile(nextPath)
		defer clear(there)
		if err == nil && !hmac.Equal(there, nextKey) {
			err = errors.New("another process replaced it")
		}
		if err != nil {
			return fmt.Errorf("the new key %s: %w", nextPath, err)
		}
		return nil
	})
	if err != nil {
		cause := rotateTOTPRefusal(err)
		settled, serr := settleTOTPNextKey(context.WithoutCancel(ctx), eng.store, dataDir, osGetenv)
		if serr != nil {
			return fmt.Errorf("%w. The next start of the engine settles what this run left", cause)
		}
		return fmt.Errorf("%w. This run ended: %s", cause, settled)
	}
	rotateTOTPStep(rotateTOTPStepSealedAgain)
	if err := putAEADKeyFile(keyPath, nextKey, owner); err != nil {
		return fmt.Errorf("every enrollment is sealed with the new key, but it could not be made the key in effect: %w. The next start of the engine does it", err)
	}
	rotateTOTPStep(rotateTOTPStepKeyWritten)
	if err := removeNextAEADKeyFile(nextPath, nextKey); err != nil {
		return fmt.Errorf("the new key is in effect, but its copy could not be removed: %w. The next start of the engine does it", err)
	}
	rotateTOTPStep(rotateTOTPStepKeySwitched)
	if err := say("The key of the authenticator app enrollments was replaced: %d enrollment(s) were sealed again with the new key. Every person keeps the authenticator app they have.", resealed); err != nil {
		return err
	}
	return rotateTOTPClosing(say, eng, dataDir)
}

// rotateTOTPRefusal names the accounts whose enrollment no key opens and what to do about them.
func rotateTOTPRefusal(err error) error {
	var unopenable *auth.TOTPUnopenableError
	if !errors.As(err, &unopenable) {
		return err
	}
	ids := make([]string, 0, len(unopenable.Accounts))
	for _, id := range unopenable.Accounts {
		ids = append(ids, id.String())
	}
	return rotateStoreRefusal("the authenticator app enrollment of %d account(s) does not open with the key in effect: %s. Start the engine, remove each one with `olivares users totp-reset <user-id>` (that person enrolls again), and run this command again; nothing was changed", len(ids), strings.Join(ids, ", "))
}

// rotateTOTPClosing is the end of every finished rotation of the key file.
func rotateTOTPClosing(say func(string, ...any) error, eng *engine, dataDir string) error {
	if eng.store.Engine() != store.EngineSQLite {
		if err := say("If another node of this database has a data directory of its own, copy %s there before you start it (mode 0600, owned by the engine's account): a node with the old key verifies no authenticator app code.", filepath.Join(dataDir, totpSeedKeyFile)); err != nil {
			return err
		}
	}
	if err := say("%s", rotateTOTPOldBundles); err != nil {
		return err
	}
	return say("Start the engine, then take a new backup: it is the first one that holds the new key.")
}

// rotateTOTPFromEnvironment rotates a key the variable supplies: the variable holds the key in
// effect, --next-key-file the new one.
func rotateTOTPFromEnvironment(cmd *cobra.Command, f rotateTOTPFlags, dataDir string, currentKey []byte, actor auth.Principal, say func(string, ...any) error) error {
	ctx := cmd.Context()
	nextFile, err := filepath.Abs(f.nextKeyFile)
	if err != nil {
		return err
	}
	wait := func(state string) error {
		return say("The new key is in %s (mode 0600); it was not printed. %s\nWith every node stopped and %s still holding the old key here, run:\n  olivares keys rotate-totp --data-dir %s --next-key-file %s --%s --actor <who> --reason <why>\nThen set the variable on every node from that file and start them.",
			nextFile, state, totpSeedKeyEnv, shellQuote(dataDir), shellQuote(nextFile), rotateStoreConfirmNodesFlag)
	}
	nextKey, err := readSealerKeyFile(nextFile)
	if errors.Is(err, fs.ErrNotExist) {
		if nextKey, err = writeNewSealerKeyFile(nextFile, nil); err == nil {
			clear(nextKey)
			return wait("No enrollment was sealed again.")
		}
	}
	defer clear(nextKey)
	if err != nil {
		return fmt.Errorf("the new key in %s, so nothing was changed: %w", nextFile, err)
	}
	if hmac.Equal(nextKey, currentKey) {
		return say("%s already holds the key in %s: there is no other key to seal with. To rotate again, name a --next-key-file that does not exist yet.", totpSeedKeyEnv, nextFile)
	}
	if !f.confirmNodes {
		return wait("No enrollment was sealed again: this command waits for --" + rotateStoreConfirmNodesFlag + ".")
	}
	current, err := totpSealerFromKey(currentKey)
	if err != nil {
		return err
	}
	next, err := totpSealerFromKey(nextKey)
	if err != nil {
		return err
	}
	eng, err := auditBoot(cmd, dataDir, f.engine, f.dsn)
	if err != nil {
		return err
	}
	defer func() { _ = eng.Close() }()
	resealed, err := auth.RekeyTOTPSeeds(ctx, eng.store, current, next, actor, map[string]any{"key_source": "environment"}, func() error { return nil })
	if err != nil {
		return rotateTOTPRefusal(err)
	}
	if err := say("The key of the authenticator app enrollments was replaced: %d enrollment(s) are sealed with the key in %s. Every person keeps the authenticator app they have.", resealed, nextFile); err != nil {
		return err
	}
	if err := say("Set %s on every node from that file before you start any of them: a node with the old value verifies no authenticator app code.", totpSeedKeyEnv); err != nil {
		return err
	}
	if err := say("Keep the old key as long as you keep the backups taken before: their enrollments open with it only."); err != nil {
		return err
	}
	return say("Start the engine, then take a new backup.")
}
