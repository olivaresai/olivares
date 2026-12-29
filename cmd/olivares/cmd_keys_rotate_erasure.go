// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

// `olivares keys rotate-erasure`: a new key for the log of erasures, with the engine stopped. The
// log and its key are two files, so the order of the steps says at every moment which key opens
// the log, and settle reads it from the log itself:
//
//  1. The new key is written beside the one in effect (erasureTombstoneNextKeyFile), then the log
//     sealed again under it (erasureTombstoneNextFile), both 0600 and synced. The log in use still
//     opens with the old key.
//  2. The new log is renamed over the log: from here it opens with the new key only.
//  3. The key file is written with the new key, in one step and synced, and the next key goes.
//
// Run by root, each file is given to the engine's account before it has its name.
//
// The record holds the request before step 1 and the end after step 3, as for the server's own
// authority: with the first alone, the change was asked for and is not known to be done.

const (
	erasureTombstoneNextKeyFile = "erasure-tombstone-next.key"
	erasureTombstoneNextFile    = "erasure-tombstones-next.jsonl"
)

// rotateErasureStep is told each step an interruption test ends the process at.
var rotateErasureStep = func(string) {}

const (
	rotateErasureStepNextKeyWritten = "next-key-written"
	rotateErasureStepNextLogWritten = "next-log-written"
	rotateErasureStepLogSwitched    = "log-switched"
	rotateErasureStepKeyWritten     = "key-written"
	rotateErasureStepKeySwitched    = "key-switched"
)

// settle settles an interrupted rotation of the log's key, and says what it did ("" when there was
// none, which costs one look at a name). An error leaves every file as it is.
func (l *erasureTombstoneLog) settle() (string, error) {
	if _, err := os.Lstat(filepath.Join(l.dir, erasureTombstoneNextKeyFile)); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	defer secure.LockDir(l.dir)() // a rotation that runs now holds it until it ends
	return l.settleLocked()
}

func (l *erasureTombstoneLog) settleLocked() (string, error) {
	keyPath, nextPath := filepath.Join(l.dir, erasureTombstoneKeyFile), filepath.Join(l.dir, erasureTombstoneNextKeyFile)
	next, err := readAEADKeyFile(nextPath)
	defer clear(next)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	case err != nil && !errors.Is(err, errKeyFileNotWhole):
		return "", err
	}
	current, err := readAEADKeyFile(keyPath)
	defer clear(current)
	if err != nil {
		return "", err
	}
	if len(next) > 0 && hmac.Equal(next, current) { // cut after the new key was in effect
		return "it stopped after the log of erasures was sealed again, and the new key is the key in effect", removeNextAEADKeyFile(nextPath, next)
	}
	all, err := l.All()
	if err != nil {
		return "", err
	}
	withCurrent, withNext := 0, 0
	for _, t := range all {
		opens, err := complianceschema.TombstoneOpensWith(t, current)
		if err != nil {
			return "", err
		}
		if opens {
			withCurrent++
			continue
		}
		if opens, err = complianceschema.TombstoneOpensWith(t, next); err != nil {
			return "", err
		}
		if opens {
			withNext++
		}
	}
	switch {
	case withNext > 0 && withCurrent == 0:
		if err := promoteNextStoreKey(nextPath, keyPath); err != nil {
			return "", err
		}
		return "it stopped after the log of erasures was sealed again, so the new key is now the key in effect", nil
	case withNext > 0 || len(all) > 0 && withCurrent == 0:
		return "", fmt.Errorf("of %d erasure(s) in %s, %d open with %s and %d with %s: put back the copy of the log and the key that belong together", len(all), filepath.Join(l.dir, erasureTombstoneFile), withCurrent, keyPath, withNext, nextPath)
	}
	for _, name := range []string{erasureTombstoneNextFile, erasureTombstoneNextKeyFile} {
		if err := os.Remove(filepath.Join(l.dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return "it stopped before the log of erasures was sealed again, so the key in effect stays and the new one was removed", secure.SyncDir(l.dir)
}

// settleErasureKeyRotation settles an interrupted rotation at a start that may write.
func (b *bootState) settleErasureKeyRotation() {
	if b.cfg.ReadOnly || b.cfg.DRVerify {
		return
	}
	switch settled, err := (&erasureTombstoneLog{dir: b.cfg.DataDir}).settle(); {
	case err != nil:
		b.log.Error("erasure: a rotation of the key of the log of erasures was interrupted and is not settled", "err", err)
	case settled != "":
		b.log.Warn("erasure: a rotation of the key of the log of erasures was interrupted: " + settled)
	}
}

// rotate gives the log a new key and returns how many erasures it sealed again. The caller holds
// the lock of the data directory. An error before the log is switched leaves the log and its key
// in effect. owner is the account the engine runs as (dataowner.For).
func (l *erasureTombstoneLog) rotate(owner *dataowner.Owner) (int, error) {
	keyPath, logPath := filepath.Join(l.dir, erasureTombstoneKeyFile), filepath.Join(l.dir, erasureTombstoneFile)
	nextKeyPath, nextLogPath := filepath.Join(l.dir, erasureTombstoneNextKeyFile), filepath.Join(l.dir, erasureTombstoneNextFile)
	current, err := readAEADKeyFile(keyPath)
	defer clear(current)
	if err != nil {
		return 0, err
	}
	all, err := l.All()
	if err != nil {
		return 0, err
	}
	next := make([]byte, 32)
	defer clear(next)
	if _, err := rand.Read(next); err != nil {
		return 0, err
	}
	var log bytes.Buffer
	for i, t := range all {
		again, err := complianceschema.ResealTombstone(t, current, next)
		if err != nil {
			return 0, rotateStoreRefusal("erasure %d of %d in %s does not open with %s (%v): put back the copy of the log and the key that belong together, and run this command again; nothing was changed", i+1, len(all), logPath, keyPath, err)
		}
		line, err := json.Marshal(again)
		if err != nil {
			return 0, err
		}
		log.Write(append(line, '\n'))
	}
	if err := putAEADKeyFile(nextKeyPath, next, owner); err != nil {
		return 0, err
	}
	rotateErasureStep(rotateErasureStepNextKeyWritten)
	if len(all) > 0 {
		if err := writeAtomicOwned(nextLogPath, log.Bytes(), 0o600, owner); err != nil {
			return 0, err
		}
		rotateErasureStep(rotateErasureStepNextLogWritten)
		if err := os.Rename(nextLogPath, logPath); err != nil {
			return 0, err
		}
		if err := secure.SyncDir(l.dir); err != nil {
			return 0, err
		}
		rotateErasureStep(rotateErasureStepLogSwitched)
	}
	if err := putAEADKeyFile(keyPath, next, owner); err != nil {
		return 0, err
	}
	rotateErasureStep(rotateErasureStepKeyWritten)
	if err := removeNextAEADKeyFile(nextKeyPath, next); err != nil {
		return 0, err
	}
	rotateErasureStep(rotateErasureStepKeySwitched)
	return len(all), nil
}

type rotateErasureFlags struct {
	dataDir, engine, dsn string
	actor, reason        string
}

func keysRotateErasureCmd() *cobra.Command {
	var f rotateErasureFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "rotate-erasure",
		Short:       "Change the key of the log of erasures (engine stopped)",
		Long: "rotate-erasure replaces the key that protects the log of erasures (" + erasureTombstoneKeyFile + ").\n" +
			"That log (" + erasureTombstoneFile + ") makes a restored backup erase again the people who\n" +
			"were erased after the backup was taken. Every entry is opened with the key in effect and\n" +
			"sealed again with a new one; none is lost, and backups of any age go on erasing again what\n" +
			"was erased. Run it on the server with the engine stopped.\n\n" +
			"An interrupted run needs nothing from you: the next start of the engine finishes it, or drops\n" +
			"the new key when the log was not sealed with it.\n\n" +
			"The log and its key are in no backup. If you keep a copy of the two files for a restore on\n" +
			"another host, copy both again: the old log and the new key do not open each other. When\n" +
			"other nodes use the same database, stop all of them first. Nodes that share this data\n" +
			"directory share the log and the key; run the command also on a node with a data directory\n" +
			"of its own.\n\n" + textOnlyOutputHelp,
		Example: "  olivares keys rotate-erasure --data-dir /var/lib/olivares --actor ops-oncall --reason \"the key may have been read\"",
		Args:    cobra.NoArgs,
		// A refusal here is one sentence that says what to do; the flag list under it
		// would bury it.
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runKeysRotateErasure(cmd, f)
		},
	}
	addServiceStoreFlags(cmd, &f.dataDir, &f.engine, &f.dsn)
	addLocalActorFlags(cmd, &f.actor, &f.reason)
	return cmd
}

func runKeysRotateErasure(cmd *cobra.Command, f rotateErasureFlags) error {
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
	if err := useServerConfigurationToChange(cmd, dataDir); err != nil {
		return err
	}
	if origin := engineServingDataDir(ctx, dataDir); origin != "" {
		return rotateStoreRefusal("an engine is serving this data directory (it answers at %s). Stop it and run this command again; nothing was changed", origin)
	}
	keyPath := filepath.Join(dataDir, erasureTombstoneKeyFile)
	switch sealerKeyFileState(keyPath) {
	case keyFileWhole:
	case keyFileMissing:
		return exitcode.New(exitcode.NotFound, fmt.Errorf("%s holds no %s: this server has recorded no erasure under one, so there is nothing to rotate", dataDir, erasureTombstoneKeyFile))
	default:
		return rotateStoreRefusal("%s holds no key this command can use: put back the copy that belongs to the log of erasures; nothing was changed", keyPath)
	}
	actor, err := requireLocalActor(viaCLIKeys, f.actor, f.reason)
	if err != nil {
		return err
	}
	// This boot settles an interrupted run, as every start does.
	eng, err := auditBoot(cmd, dataDir, f.engine, f.dsn)
	if err != nil {
		return err
	}
	defer func() { _ = eng.Close() }()
	log := &erasureTombstoneLog{dir: dataDir}
	owner, err := dataowner.For(dataDir, cmd.CommandPath()+" …")
	if err != nil {
		return err
	}
	defer secure.LockDir(dataDir)()
	if err := auth.RecordSealerKeyRotation(ctx, eng.store, actor, auth.SealerKeyRotateRequestedAction, "erasure", nil); err != nil {
		return fmt.Errorf("record the request, so nothing was changed: %w", err)
	}
	resealed, err := log.rotate(owner)
	if err != nil {
		settled, serr := log.settleLocked()
		switch {
		case serr != nil:
			return fmt.Errorf("%w. The next start of the engine settles what this run left", err)
		case settled != "":
			return fmt.Errorf("%w. This run ended: %s", err, settled)
		}
		return err
	}
	if err := auth.RecordSealerKeyRotation(context.WithoutCancel(ctx), eng.store, actor, auth.SealerKeyRotateAction, "erasure", map[string]any{"erasures_resealed": resealed}); err != nil {
		return fmt.Errorf("the key was replaced and the log of erasures opens with it, but the end could not be recorded: %w", err)
	}
	if err := say("The key of the log of erasures was replaced: %d erasure(s) were sealed again with the new key. A backup of any age still erases them again when it is restored on this server.", resealed); err != nil {
		return err
	}
	if err := say("If you keep a copy of %s and %s for a restore on another host, copy both again.", erasureTombstoneFile, erasureTombstoneKeyFile); err != nil {
		return err
	}
	if eng.store.Engine() != store.EngineSQLite {
		if err := say("If another node of this database has a data directory of its own, it has its own log and key: run this command there too."); err != nil {
			return err
		}
	}
	return say("Start the engine.")
}
