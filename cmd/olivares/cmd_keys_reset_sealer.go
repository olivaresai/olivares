// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
)

// `olivares keys reset-sealer`: the way out when the key file of a sealer other than the
// secret store's (reset-store) is lost, empty or cut short and no backup holds it.
//
// The start that found it made no new key, since the store keeps values sealed under the
// lost one (sealerkeys.go). This command, run on the server with the engine stopped, by a
// named actor for a stated reason and with --confirm-lost-key, sets the unusable file aside,
// puts a new key in its place, on the disk before it returns, and writes one entry in the
// audit ledger. For the TOTP key it removes the authenticator app enrollments nothing can
// verify any more, so their people sign in with their password and enroll again.

type resetSealerFlags struct {
	key                  string
	dataDir, engine, dsn string
	actor, reason        string
	confirm              bool
}

func keysResetSealerCmd() *cobra.Command {
	var f resetSealerFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "reset-sealer",
		Short:       "Start over with a new sealer key when the old one is lost (engine stopped)",
		Long: "reset-sealer is the way out when a sealer key file is missing, empty or cut short (a power cut\n" +
			"in the first seconds after the first start of a release up to 1.0.5 could leave it so) and no\n" +
			"backup holds it. The engine then starts with that feature off and says so: in its log, in\n" +
			"`olivares doctor` and in the console. Run this on the server with the engine stopped.\n\n" +
			"--key names the sealer:\n" +
			"  totp      the key of the authenticator app enrollments (totp-seed.key). Every enrollment\n" +
			"            and its recovery codes are removed: nothing can verify them any more. Their\n" +
			"            people sign in with their password and enroll their authenticator app again.\n" +
			"  sso       the key of the single sign-on secrets (sso-secret.key). Enter the client secret or\n" +
			"            the service provider key of each configuration again.\n" +
			"  eventing  the key of the event subscription secrets (eventing-secret.key). Give each\n" +
			"            subscription a new signing secret and its delivery credential again.\n" +
			"For the secret store's key, use `olivares keys reset-store`.\n\n" +
			"The unusable file is kept beside the new key as <name>.unusable-<time>; an empty one is removed.\n" +
			"One entry is written in the audit ledger with --actor, --reason and what was removed.\n" +
			"While the key file holds a whole key, it changes nothing and says so.\n\n" +
			"If a backup holds the key, put that key back instead (`olivares dr restore`, or a copy of the\n" +
			"file, mode 0600, owned by the engine's account); this command cannot be undone.\n\n" + textOnlyOutputHelp,
		Example: "  olivares keys reset-sealer --key totp --data-dir /var/lib/olivares --" + resetStoreConfirmFlag + " --actor ops-oncall --reason \"totp-seed.key empty after a power cut\"",
		Args:    cobra.NoArgs,
		// A refusal here is one sentence that says what to do; the flag list under it
		// would bury it.
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runKeysResetSealer(cmd, f)
		},
	}
	cmd.Flags().StringVar(&f.key, "key", "", "REQUIRED: the sealer whose key is lost: totp, sso or eventing")
	addServiceStoreFlags(cmd, &f.dataDir, &f.engine, &f.dsn)
	addLocalActorFlags(cmd, &f.actor, &f.reason)
	cmd.Flags().BoolVar(&f.confirm, resetStoreConfirmFlag, false,
		"REQUIRED: the key is lost and no backup holds it; start over with a new one, which cannot be undone")
	return cmd
}

// keysBoot is auditBoot for the key commands that replace a lost key: they print their own
// account of what they did, and the engine's report of the key they are about to replace (a
// sealer unavailable, the listener's posture) is not theirs to print, so it is not printed
// unless OLIVARES_LOG_LEVEL asks for it. A boot that fails still says why, as the command's error.
func keysBoot(cmd *cobra.Command, dataDir, engineName, dsn string) (*engine, error) {
	eng, err := bootServiceStore(cmd, bootConfig{
		DataDir: dataDir, Engine: engineName, DSN: dsn, Logger: cliBootLogger(slog.LevelError + 4),
		NoImplicitInstall: true, LostKeyConfirmed: true,
	})
	if err != nil {
		return nil, err
	}
	if err := requireStoreWriter(eng); err != nil {
		_ = eng.Close()
		return nil, err
	}
	return eng, nil
}

func runKeysResetSealer(cmd *cobra.Command, f resetSealerFlags) error {
	if err := requireTextOutput(cmd); err != nil {
		return err
	}
	spec, ok := sealerKeySpecFor(strings.TrimSpace(f.key))
	switch {
	case f.key == "secret-store":
		return exitcode.New(exitcode.Usage, fmt.Errorf("the secret store's key is reset with `olivares keys reset-store`; nothing was changed"))
	case !ok:
		return exitcode.New(exitcode.Usage, fmt.Errorf("--key must be totp, sso or eventing; nothing was changed"))
	case !f.confirm:
		return exitcode.New(exitcode.Usage, fmt.Errorf("reset-sealer puts a new %s in place of the lost one and cannot be undone: run it with --%s, or put back the key from a backup instead; nothing was changed", spec.file, resetStoreConfirmFlag))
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
	// The key can be named in the service's configuration only.
	if err := useServerConfigurationToChange(cmd, dataDir); err != nil {
		return err
	}
	if origin := engineServingDataDir(ctx, dataDir); origin != "" {
		return rotateStoreRefusal("an engine is serving this data directory (it answers at %s). Stop it and run this command again; nothing was changed", origin)
	}
	if strings.TrimSpace(osGetenv(spec.env)) != "" {
		return rotateStoreRefusal("this node reads the key from %s, not from a file: set it to the key the other nodes use; nothing was changed", spec.env)
	}
	path := filepath.Join(dataDir, spec.file)
	state := sealerKeyFileState(path)
	_, markErr := os.Lstat(path + lostKeyMarkerExt)
	switch {
	case state == keyFileWhole:
		return rotateStoreRefusal("%s holds a whole key, so nothing is lost and nothing was changed. If the engine reports it as lost, start it once: it sees the key is back", path)
	case state == keyFileUnusable:
		return rotateStoreRefusal("%s cannot be used as it is (its mode or its type; the engine's log says which): correct that instead; nothing was changed", path)
	case state == keyFileMissing && markErr != nil && !installationExistsAt(dataDir):
		return rotateStoreRefusal("%s holds no installation, so no key is lost: the engine makes %s at its first start; nothing was changed", dataDir, spec.file)
	}
	actor, err := requireLocalActor(viaCLIKeys, f.actor, f.reason)
	if err != nil {
		return err
	}

	eng, err := keysBoot(cmd, dataDir, f.engine, f.dsn)
	if err != nil {
		return err
	}
	defer func() { _ = eng.Close() }()
	// The boot above weighed the key as every start does (settleSealerKeys): with nothing
	// sealed under it, a new key is there already, and a second one would only set it aside.
	if sealerKeyFileState(path) == keyFileWhole {
		return say("%s held no whole key and nothing was sealed under it, so this start of the engine put a new key there (mode 0600), on the disk. Nothing was removed and nothing has to be entered again.", path)
	}
	sealed, uncounted := spec.count(ctx, storeSealedReader(eng.store))
	if uncounted != nil {
		sealed = -1
	}
	// The store first: run again after a failure below, this finds the key still lost and
	// removes nothing twice.
	removed, err := auth.ResetSealerKey(ctx, eng.store, actor, spec.purpose, map[string]any{
		"key_state": state, "sealed": sealed,
	})
	if err != nil {
		return err
	}
	aside, err := replaceSealerKey(ctx, eng.store, spec, path, actor)
	if err != nil {
		return fmt.Errorf("put a new key at %s: %w", path, err)
	}
	if err := say("A new key is in %s (mode 0600), on the disk.", path); err != nil {
		return err
	}
	if aside != "" {
		if err := say("The unusable file was kept as %s.", aside); err != nil {
			return err
		}
	}
	if spec.purpose == "totp" {
		if err := say("Removed the authenticator app enrollment of %d account(s), which nothing could verify any more.", len(removed)); err != nil {
			return err
		}
	} else if uncounted != nil {
		if err := say("The %s sealed under the lost key cannot be opened any more; how many could not be counted: %v.", spec.sealed, uncounted); err != nil {
			return err
		}
	} else if err := say("%d %s sealed under the lost key cannot be opened any more.", sealed, spec.sealed); err != nil {
		return err
	}
	if err := say("Recorded in the audit ledger as %s, by %s.", auth.SealerKeyResetAction, f.actor); err != nil {
		return err
	}
	return say("Next: start the engine; then %s. Take a backup after: backups taken before hold what was sealed under the lost key, not the new one.", spec.after)
}
