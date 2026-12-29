// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/readyzprobe"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/store"
)

// A backup reads every stored secret value to mask it out of the copies it carries of the
// tools' homes, and it is one audited act: it records one ledger entry for itself, naming who
// took it, the bundle's file name and how many stored values it read for masking (a count,
// never a name or a value). The openings are not recorded one by one: no value leaves.
//
// The CLI writes nothing to a store an engine serves. While an engine answers for the data
// directory, the entry is recorded through it (POST /v1/console/dr/backup/cli), as the account
// the CLI reaches it with; with the engine stopped, the CLI appends the entry to the system
// ledger itself, through the store and hash chain the engine uses, as the account that runs it.
// So it does beside an engine that stands by, which records nothing and signs nobody in: a backup
// on any server of a database is a backup of all of them.
// A backup whose entry cannot be written is refused, and the refusal names the step that
// fixes it.

// drBackupRecorder writes the entry of one backup; it is ready before the backup reads a
// value, and writes the entry before the bundle is published.
type drBackupRecorder func(cmd *cobra.Command, bundle string, masking dr.Masking) error

// drBackupRecordRefused starts every refusal of this step.
const drBackupRecordRefused = "backup refused, no bundle was published: its ledger entry cannot be written"

// prepareDRBackupRecord checks, before anything is read or written, that this backup's entry
// can be written where it must be, and returns the recorder.
func prepareDRBackupRecord(cmd *cobra.Command, flags *authClientFlags, dataDir string, sf drFlags) (drBackupRecorder, error) {
	throughEngine := func(cmd *cobra.Command, origin, bundle string, masking dr.Masking) error {
		err := recordDRBackupThroughEngine(cmd, flags, dataDir, origin, bundle, masking)
		var refusal *apiRefusal
		if errors.As(err, &refusal) && refusal.code == "not_leader" {
			return appendDRBackupEntry(cmd, dataDir, sf, bundle, masking) // it lost the lead meanwhile
		}
		return err
	}
	origin := engineServingDataDir(cmd.Context(), dataDir)
	standsBy := origin != "" && engineStandsBy(cmd.Context(), dataDir, origin)
	if origin != "" && !standsBy {
		if err := drBackupEngineReachable(cmd, flags, dataDir, origin); err != nil {
			return nil, err
		}
		if err := drBackupCredentialAdmitted(cmd, flags, dataDir, origin); err != nil {
			return nil, err
		}
		return func(cmd *cobra.Command, bundle string, masking dr.Masking) error {
			return throughEngine(cmd, origin, bundle, masking)
		}, nil
	}
	if _, err := drBackupLocalOperator(); err != nil {
		return nil, fmt.Errorf("%s: %w", drBackupRecordRefused, err)
	}
	return func(cmd *cobra.Command, bundle string, masking dr.Masking) error {
		// An engine that started meanwhile holds the store: the entry goes through it.
		if !standsBy {
			if origin := engineServingDataDir(cmd.Context(), dataDir); origin != "" {
				return throughEngine(cmd, origin, bundle, masking)
			}
		}
		return appendDRBackupEntry(cmd, dataDir, sf, bundle, masking)
	}, nil
}

// engineStandsBy reports whether the engine at origin says that another server of its database leads.
func engineStandsBy(ctx context.Context, dataDir, origin string) bool {
	_, caCert, _ := localEngineAt(dataDir, nil)
	said, err := readyzprobe.Check(ctx, readyzprobe.Config{Origin: origin, CACert: caCert, Timeout: rotateStoreProbeTimeout})
	return err == nil && said.Standby
}

// appendDRBackupEntry writes the entry into the store of dataDir, as the account that runs the CLI.
func appendDRBackupEntry(cmd *cobra.Command, dataDir string, sf drFlags, bundle string, masking dr.Masking) error {
	op, err := drBackupLocalOperator()
	if err != nil {
		return fmt.Errorf("%s: %w", drBackupRecordRefused, err)
	}
	st, err := openDRBackupLedger(cmd, dataDir, sf)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	if err := appendLocalAuditStore(cmd.Context(), st, op, "dr.backup.created", "core.dr_backup", drBackupEntryMeta(bundle, masking, "cli")); err != nil {
		return fmt.Errorf("%s: %w", drBackupRecordRefused, err)
	}
	return nil
}

// drBackupLedgerOpens checks, with the engine stopped and a SQLite store, that this binary can
// open the store to write the entry, before the backup copies it: a store another edition wrote
// refuses before it is touched. A PostgreSQL store is checked when the entry is written, before
// the bundle is published, after the flags and a supplied dump are checked without a dial.
func drBackupLedgerOpens(cmd *cobra.Command, dataDir string, sf drFlags) error {
	if store.Engine(sf.engineKind) != store.EngineSQLite || engineServingDataDir(cmd.Context(), dataDir) != "" {
		return nil
	}
	st, err := openDRBackupLedger(cmd, dataDir, sf)
	if err != nil {
		return err
	}
	return st.Close()
}

// drBackupSchemaRegistrar is the schema this binary registers, with which the entry's store is
// opened.
var drBackupSchemaRegistrar = bootSchemaRegistrar

// drOtherEditionStep is the step of a store this binary cannot open to write an act's entry:
// another edition (a fuller module census) wrote it.
const drOtherEditionStep = "run the %[1]s with the olivares of the edition that wrote this store, or start its engine so it records the %[1]s"

// openDRBackupLedger opens the store of dataDir for a backup's one entry, with no engine of this
// host that writes to it. A backup never changes the server's state: the store is opened with the schema a
// boot registers and the engine's own event signer but no boot, so no key is minted and nothing
// else is written. A store this binary cannot open (another edition wrote it) is refused, with
// the step, and so is a signing key that store's ledger retired: the entry would never verify.
func openDRBackupLedger(cmd *cobra.Command, dataDir string, sf drFlags) (store.Store, error) {
	return openDRLedger(cmd, dataDir, sf, drBackupRecordRefused, "backup")
}

// openDRLedger is openDRBackupLedger for the DR act named act ("backup", "restore"): refused
// starts its refusals.
func openDRLedger(cmd *cobra.Command, dataDir string, sf drFlags, refused, act string) (store.Store, error) {
	if err := refuseBusinessCustodyInCommunity(); err != nil {
		return nil, fmt.Errorf("%s: %w", refused, err)
	}
	cfg, dir, err := offlineStoreConfig(cmd, dataDir, sf.engineKind, sf.dsn, sf.ownerDSN)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", refused, err)
	}
	if cfg.Engine == store.EnginePostgres {
		adminRef := sf.adminDSN
		if adminRef == "" && sf.dsn == "" {
			if adminFile := filepath.Join(dir, "postgres", "admin.dsn"); fileExistsAt(adminFile) {
				adminRef = "file:" + adminFile
			}
		}
		if adminRef != "" {
			cfg.AdminDSN, err = resolveDSNRef(cmd.Context(), "--admin-dsn", adminRef, osGetenv)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", refused, err)
			}
		}
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	registrar, err := drBackupSchemaRegistrar(quiet)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", refused, err)
	}
	// Signed as the engine signs every event: with its own audit key, never a minted one.
	key, err := loadAuditSigningKey(dataDir, quiet, withoutMinting())
	if err != nil {
		return nil, fmt.Errorf("%s: the engine's audit signing key could not be loaded to sign it (%w); start the engine and run the %s again, so the engine records it", refused, err, act)
	}
	// The off-box key signs nothing here: it says whether the audit key was retired.
	var opts []audit.Option
	offBox, err := buildCheckpointKey(quiet)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", refused, err)
	}
	if offBox != nil {
		opts = append(opts, audit.WithCheckpointKey(offBox))
	}
	signer, err := audit.NewSigner(key.priv, opts...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", refused, err)
	}
	cfg.SignEvent = signer.SignEvent
	st, err := coreengine.Open(cmd.Context(), cfg, registrar)
	if err != nil {
		return nil, fmt.Errorf("%s: the store could not be opened to write it (%w); %s", refused, err, drLedgerOpenStep(err, act))
	}
	if err := refuseRetiredAuditKey(cmd.Context(), st, signer, key.mode, dir, slog.Default()); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("%s: %w", refused, err)
	}
	return st, nil
}

// drLedgerOpenStep is the step that lets the entry's store open for act, by why it did not.
func drLedgerOpenStep(err error, act string) string {
	var coded interface{ Code() int }
	code := -1
	if errors.As(err, &coded) {
		code = coded.Code() & 0xff
	}
	msg := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, coreengine.ErrGuardManifestNoEdge):
		return fmt.Sprintf(drOtherEditionStep, act)
	// SQLITE_BUSY, SQLITE_LOCKED: another connection holds the database.
	case code == 5 || code == 6 || strings.Contains(msg, "database is locked") || strings.Contains(msg, "sqlite_busy"):
		return "another olivares is using this store: stop it, and run the " + act + " again"
	// SQLITE_CORRUPT, SQLITE_NOTADB: the file is not a sound database.
	case code == 11 || code == 26 || strings.Contains(msg, "malformed") || strings.Contains(msg, "file is not a database"):
		return "the store is damaged: restore it from its last good bundle with `olivares dr restore`, and run the " + act + " again"
	default:
		return "start the engine and run the " + act + " again, so the engine records it"
	}
}

// drBackupEntryMeta is what the entry records of a backup; never a name or a value.
func drBackupEntryMeta(bundle string, masking dr.Masking, via string) map[string]any {
	meta := map[string]any{"bundle": filepath.Base(bundle), "secret_values_read": masking.SecretValuesRead,
		"secret_values_short": masking.SecretValuesShort, "via": via}
	if len(masking.DataTreesLeftOut) > 0 {
		meta["data_trees_left_out"] = masking.DataTreesLeftOut
	}
	return meta
}

// drBackupLocalOperator is the account that runs the CLI, the operator of a backup whose entry the
// CLI writes itself: the account that holds the data directory, the store and its keys.
func drBackupLocalOperator() (auth.Principal, error) {
	return localOperator(viaCLIDRBackup, localOperatorOwner(), "disaster-recovery backup")
}

// drBackupEngineReachable resolves the credential the CLI reaches the engine with and checks
// that it reaches the engine serving dataDir, not another one a saved sign-in names.
func drBackupEngineReachable(cmd *cobra.Command, flags *authClientFlags, dataDir, origin string) error {
	resolved, err := flags.resolve(cmd)
	if err != nil {
		return fmt.Errorf("%s: %w", drBackupRecordRefused, err)
	}
	if resolved.Token == "" {
		return fmt.Errorf("%s: the engine serving %s records it, and no credential reaches it; %s", drBackupRecordRefused, dataDir, drBackupCredentialSteps(cmd, flags, resolved, dataDir, origin))
	}
	if !sameLocalEngineServer(dataDir, origin, resolved.Server) {
		return fmt.Errorf("%s: the engine serving %s answers at %s, and the CLI's sign-in reaches %s: run the backup with --server %s", drBackupRecordRefused, dataDir, origin, resolved.Server, origin)
	}
	return nil
}

// processEUID is the effective uid signInCommand reads; a test sets it.
var processEUID = os.Geteuid

// signInCommand is the command that signs this account in to origin, as the person who
// ran this one types it. When a bare `olivares login` reaches origin (bare: the engine this
// host records for the account, or a saved sign-in to it), that is the command: it finds
// the engine and trusts the certificate the engine generated, or the trust saved with the
// sign-in, where `--server <origin>` alone refuses that certificate as untrusted (exit 6,
// measured on Community 1.0.0). A sign-in belongs to
// the account that runs the CLI, so under sudo it is the account sudo ran this command
// as: `sudo olivares dr backup` needs `sudo olivares login`, and the bare `olivares login`
// signs in the person's own account, which the backup run as root never reads.
func signInCommand(origin string, bare bool) string {
	login := "olivares login --server " + origin
	if bare {
		login = "olivares login"
	}
	account := ""
	if u, err := user.Current(); err == nil {
		account = u.Username
	}
	return sudoReach(processEUID(), os.Getenv("SUDO_USER"), account) + login
}

// sameCLIServer reports whether a and b name the same engine once normalized.
func sameCLIServer(a, b string) bool {
	na, aerr := normalizeCLIServer(a)
	nb, berr := normalizeCLIServer(b)
	return aerr == nil && berr == nil && a != "" && na == nb
}

// sameLocalEngineServer reports whether server reaches the engine serving dataDir at origin:
// either the same normalized origin, or another address of that same engine on this machine
// (loopback, its declared host, or a certificate name resolving only to this machine).
func sameLocalEngineServer(dataDir, origin, server string) bool {
	if sameCLIServer(server, origin) {
		return true
	}
	if dataDir == "" || server == "" {
		return false
	}
	engine := servedEngineAt(dataDir, nil)
	if !sameCLIServer(engine.origin, origin) {
		return false
	}
	_, ok := servedEngineMatches(server, engine)
	return ok
}

// sudoReach is what reaches the account a command runs as from the person who ran it
// under sudo: "sudo " for root, "sudo -u <account> " for another account, and nothing
// outside sudo or when sudo kept the person's own account.
func sudoReach(euid int, sudoUser, account string) string {
	switch {
	case sudoUser == "":
		return ""
	case euid == 0:
		return "sudo "
	case account != "" && account != sudoUser:
		return "sudo -u " + account + " "
	default:
		return ""
	}
}

// recordDRBackupThroughEngine records the entry through the engine serving dataDir.
func recordDRBackupThroughEngine(cmd *cobra.Command, flags *authClientFlags, dataDir, origin, bundle string, masking dr.Masking) error {
	if err := drBackupEngineReachable(cmd, flags, dataDir, origin); err != nil {
		return err
	}
	client := bootstrapClient{flags: flags, surface: "dr backup"}
	raw, err := client.expect(cmd, http.MethodPost, drBackupRecordPath,
		map[string]any{"bundle": filepath.Base(bundle), "secret_values_read": masking.SecretValuesRead,
			"secret_values_short": masking.SecretValuesShort, "data_trees_left_out": masking.DataTreesLeftOut}, http.StatusCreated)
	if err != nil {
		if exitcode.From(err) == exitcode.Auth {
			return drBackupCredentialRefused(cmd, flags, dataDir, origin, err)
		}
		return fmt.Errorf("%s: the engine serving %s did not record it (%w); it needs a superadmin's credential", drBackupRecordRefused, dataDir, err)
	}
	var recorded struct {
		Seq int64 `json:"seq"`
	}
	if err := json.Unmarshal(raw, &recorded); err != nil || recorded.Seq == 0 {
		return fmt.Errorf("%s: the engine's answer names no ledger entry", drBackupRecordRefused)
	}
	return nil
}

// drBackupRecordPath is the engine's route that records a backup the CLI took beside it.
const drBackupRecordPath = "/v1/console/dr/backup/cli"

// drBackupCredentialAdmitted asks the engine serving dataDir, before the backup reads anything,
// whether the credential the CLI reaches it with passes the record route's own gate (a superadmin,
// system:admin across the whole server). The request names no bundle, so an admitted credential is
// answered 400 and nothing is recorded; a refused one gets the refusal the entry would get after the
// whole bundle was built (measured on Community 1.0.1: an owner's organization token, exit 3 after
// 34 s), with the same words. An engine that cannot answer the question (an older one, the DR
// service off) leaves it to the entry, as before.
func drBackupCredentialAdmitted(cmd *cobra.Command, flags *authClientFlags, dataDir, origin string) error {
	client := bootstrapClient{flags: flags, surface: "dr backup"}
	// The refusal comes back as bootstrapClient.expect gives it at the entry: the same words.
	_, status, _, err := client.do(cmd, http.MethodPost, drBackupRecordPath, map[string]any{}, http.StatusBadRequest)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return drBackupCredentialRefused(cmd, flags, dataDir, origin, err)
	case err != nil && status == 0:
		// The engine could not be reached at all: the entry could not be written either.
		return fmt.Errorf("%s: the engine serving %s could not be reached (%w)", drBackupRecordRefused, dataDir, err)
	}
	return nil
}

// drBackupCredentialRefused is the refusal of a credential the engine serving dataDir will not
// record a backup for, before the backup runs and, the same words, if it is refused at the entry.
func drBackupCredentialRefused(cmd *cobra.Command, flags *authClientFlags, dataDir, origin string, cause error) error {
	resolved, rerr := flags.resolve(cmd)
	if rerr != nil {
		resolved = cliResolvedConfig{}
	}
	return exitcode.New(exitcode.Auth, fmt.Errorf("%s: the engine serving %s refuses the credential the CLI reaches it with (%v); %s",
		drBackupRecordRefused, dataDir, cause, drBackupCredentialSteps(cmd, flags, resolved, dataDir, origin)))
}

// drBackupCredentialSteps names what works for a backup beside a running engine: a superadmin's
// sign-in or API token, or the account that runs the engine (the local operator, whose credential the
// engine leaves in its data directory). An organization's token, whatever its role, is not enough:
// the entry is the whole server's.
func drBackupCredentialSteps(cmd *cobra.Command, flags *authClientFlags, resolved cliResolvedConfig, dataDir, origin string) string {
	// A bare `olivares login` reaches origin when the CLI fell back to the engine this host
	// records, or when the saved sign-in names origin (logout keeps its server and trust) and no
	// --server was passed.
	bare := sameCLIServer(flags.localOrigin, origin) ||
		(!cmd.Flags().Changed("server") && sameLocalEngineServer(dataDir, origin, resolved.Server))
	steps := fmt.Sprintf("it is recorded for a superadmin: run `%s` and sign in as a superadmin (or pass --token-file with a superadmin's API token, from `olivares tokens issue --superadmin --name <name>`)", signInCommand(origin, bare))
	if account := drBackupEngineAccount(dataDir); account != "" {
		steps += fmt.Sprintf(", or run the backup as %s, the account that runs the engine: `sudo -u %s olivares dr backup …`", account, account)
	}
	return steps + ", and run the backup again"
}

// drBackupEngineAccount is the name of the account that owns dataDir, the one the engine runs as and
// whose own credential reaches it, when that is not the account running this command; "" otherwise.
// A variable so a test can stand for a server whose engine runs as its own account.
var drBackupEngineAccount = func(dataDir string) string {
	info, err := os.Stat(dataDir)
	if err != nil {
		return ""
	}
	uid, known := infoOwner(info)
	if !known || uid == processEUID() {
		return ""
	}
	u, err := user.LookupId(fmt.Sprint(uid))
	if err != nil {
		return ""
	}
	return u.Username
}
