// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/envconfig"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/dr"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

// newDRCmd is the disaster-recovery command group (docs/DR-RUNBOOK.md): a
// LEDGER-CONTINUITY-SAFE backup/restore for the evidence ledger. Unlike a raw
// database dump it (1) captures the signing keys under the operator's KEK so the
// restored ledger is verifiable, (2) records the per-tenant chain tips so a
// restore is provably complete, and (3) re-verifies the whole chain + per-event
// signatures + checkpoints after a restore. `restore` and `verify` exit non-zero
// unless the restored ledger is green.
func newDRCmd() *cobra.Command {
	root := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "dr",
		Short:       "Disaster recovery: ledger-continuity-safe backup and restore",
		Example: "  olivares dr inspect --in /srv/backups/olivares-2026-07-14.drbundle\n" +
			"  olivares dr verify --in /srv/backups/olivares-2026-07-14.drbundle --passphrase-file /run/secrets/dr-passphrase\n" +
			"  olivares dr drill --events 100",
		Long: "dr backs up and restores the engine in a way that preserves the audit\n" +
			"ledger's hash-chain continuity and signing-key custody — not a naive database\n" +
			"dump (docs/DR-RUNBOOK.md). The backup bundle carries the store snapshot, the\n" +
			"signing keys encrypted under your key-encryption key (KEK), and a manifest of\n" +
			"the per-tenant chain tips; restore re-verifies the chain end to end.\n\n" +
			"The engine's backup schedule (the console's Backups page) asks for the administrative\n" +
			"step-up, which an API token never meets, for every registration or change of its backup\n" +
			"disk (`olivares dr target`) and for every registration, change or removal of its offsite\n" +
			"target: its endpoint, region, prefix, bucket or credential, a credential rotation that keeps\n" +
			"the bucket included, whatever the GFS counts. Each is recorded in the system ledger with the\n" +
			"old and new target; for the credential, only that it changed. With no endpoint, the region\n" +
			"takes letters, digits and hyphens only, since it then names the host.",
	}
	root.AddCommand(drBackupCmd(), drRestoreCmd(), drRestoreFolderCmd(), drVerifyCmd(), drInspectCmd(),
		drPushCmd(), drPullCmd(), drListCmd(), drPruneCmd(), drDrillCmd(), drRestoreStatusCmd(), drStatusCmd(), drTargetCmd(),
		drTreePackCmd(), drTreeUnpackCmd())
	return root
}

// drFlags are the store-location flags shared with the audit/serve commands.
type drFlags struct {
	dataDir, engineKind, dsn, adminDSN string
	// ownerDSN (Postgres only) is the owner role that runs DDL. `dr` was the ONE
	// boot path in the binary that never carried it — serve, config, db check,
	// db init, eventing egress and eventing fence all do — so in the
	// least-privilege owner/app split the whole DR surface ran on a connection
	// that is denied schema CREATE by design, and every documented command failed
	// with SQLSTATE 42501: logical backup, logical restore, and the PITR companion
	// on both sides. Empty means the single-role posture, where the application
	// role owns the schema and is its own DDL connection.
	ownerDSN string
}

func addDRStoreFlags(cmd *cobra.Command, f *drFlags) {
	cmd.Flags().StringVar(&f.dataDir, "data-dir", "", "data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares)")
	cmd.Flags().StringVar(&f.engineKind, "engine", "sqlite", "store engine: sqlite or postgres")
	cmd.Flags().StringVar(&f.dsn, "dsn", "", "store DSN (default a SQLite file in the data dir)")
	cmd.Flags().StringVar(&f.ownerDSN, "owner-dsn", "", "Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE). It runs the migrations AND is the pg_restore target, so the restored objects are owned by the owner exactly as the source's are. Accepts a file:/env: reference")
	cmd.Flags().StringVar(&f.adminDSN, "admin-dsn", "", "Postgres only: NOSUPERUSER BYPASSRLS role DSN. REQUIRED to run pg_dump directly (it keeps row_security=off and ABORTS as the application role under FORCE RLS); also used for the cross-tenant org list, without which a backup may MISS tenants; see deploy/postgres/01-app-role.sql")
}

// kekFlags carry the operator's key-encryption-key source. Exactly one of a
// passphrase (Argon2id-derived) or a raw 32-byte key file (the KMS-wrapped path)
// must be supplied.
type kekFlags struct {
	passphraseFile string
	keyFile        string
}

func addKEKFlags(cmd *cobra.Command, f *kekFlags) {
	cmd.Flags().StringVar(&f.passphraseFile, "passphrase-file", envconfig.Get("OLIVARES_DR_PASSPHRASE_FILE"), "file holding the backup passphrase (Argon2id-derived KEK); or $OLIVARES_DR_PASSPHRASE_FILE")
	cmd.Flags().StringVar(&f.keyFile, "kek-key-file", envconfig.Get("OLIVARES_DR_KEK_FILE"), "file holding a raw/base64 32-byte key-encryption key (the KMS-unwrapped path); or $OLIVARES_DR_KEK_FILE")
}

// backupCipher builds a fresh KeyCipher for a backup (new salt for a passphrase).
func (f kekFlags) backupCipher() (*dr.KeyCipher, error) {
	switch {
	case f.passphraseFile != "" && f.keyFile != "":
		return nil, fmt.Errorf("use exactly one of --passphrase-file or --kek-key-file")
	case f.passphraseFile != "":
		pass, err := readPassphrase(f.passphraseFile)
		if err != nil {
			return nil, err
		}
		return dr.NewPassphraseCipher(pass)
	case f.keyFile != "":
		key, err := readRawKEK(f.keyFile)
		if err != nil {
			return nil, err
		}
		return dr.NewRawKeyCipher(key)
	default:
		return nil, fmt.Errorf("a KEK is required: pass --passphrase-file or --kek-key-file (DR bundles never store keys in the clear)")
	}
}

// restoreCipher rebuilds the KeyCipher from the bundle's recorded KDF params.
func (f kekFlags) restoreCipher(params dr.KDFParams) (*dr.KeyCipher, error) {
	switch {
	case f.passphraseFile != "" && f.keyFile != "":
		return nil, fmt.Errorf("use exactly one of --passphrase-file or --kek-key-file")
	case f.passphraseFile != "":
		pass, err := readPassphrase(f.passphraseFile)
		if err != nil {
			return nil, err
		}
		return dr.OpenCipher(pass, params)
	case f.keyFile != "":
		key, err := readRawKEK(f.keyFile)
		if err != nil {
			return nil, err
		}
		return dr.OpenCipher(key, params)
	default:
		return nil, fmt.Errorf("a KEK is required to decrypt the bundle's signing keys: pass --passphrase-file or --kek-key-file")
	}
}

func readPassphrase(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read passphrase file: %w", err)
	}
	// Trim only a trailing newline so a passphrase may contain spaces.
	return []byte(strings.TrimRight(string(b), "\r\n")), nil
}

// readRawKEK reads a 32-byte KEK from a file, accepting raw bytes or base64.
func readRawKEK(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read kek file: %w", err)
	}
	if len(b) == 32 {
		return b, nil
	}
	if dec, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b))); derr == nil && len(dec) == 32 {
		return dec, nil
	}
	return nil, fmt.Errorf("kek file must hold 32 raw bytes or base64 of 32 bytes")
}

// resolveDSNRefs turns any file:/env: DSN reference into the literal DSN, ONCE,
// before anything on the Postgres path uses one.
//
// boot() already resolves these (the same helper, the same three labels), but
// boot is the LAST thing a DR command does. Everything before it — the occupancy
// probe that decides whether a declaration is required, the authority preflight,
// and pg_restore's --dbname — was handed the raw flag, so `--dsn file:/run/
// secrets/db.dsn` reached pg_restore as the eleven bytes "file:/run/…". Resolving
// here makes the DSN the command JUDGES and the DSN it USES the same STRING,
// which is what the pre-flight's coherence check needs in order to be about the
// invocation at all. It is a string, not a session: see the routing precondition
// on preflightPostgresDR for what that does and does not bind.
//
// It is idempotent by construction: resolveDSNRef returns a value that is not a
// reference unchanged, so boot resolving the already-resolved string is a no-op.
// The store-backed schemes are refused there as they always were — the store is
// the database about to be opened.
func (f *drFlags) resolveDSNRefs(ctx context.Context) error {
	for _, r := range []struct {
		label string
		dst   *string
	}{{"--dsn", &f.dsn}, {"--owner-dsn", &f.ownerDSN}, {"--admin-dsn", &f.adminDSN}} {
		resolved, err := resolveDSNRef(ctx, r.label, *r.dst, osGetenv)
		if err != nil {
			return err
		}
		*r.dst = resolved
	}
	if f.engineKind == "sqlite" {
		return checkCMEKSQLiteStore(f.dsn)
	}
	return nil
}

// drBoot opens an engine (store + signer, modules registered for their schema but
// not started) on a data dir, the same composition root the serve/audit commands use.
func drBoot(ctx context.Context, f drFlags) (*engine, error) {
	return boot(ctx, bootConfig{
		DataDir: f.dataDir, Engine: f.engineKind, DSN: f.dsn, AdminDSN: f.adminDSN,
		// OwnerDSN is the field this boot path used to leave zero. bootConfig,
		// store.Config and the migration lock already consumed it everywhere else;
		// nothing below this line needed changing for the split to work.
		OwnerDSN: f.ownerDSN,
		Version:  version, Logger: slog.Default(),
		// DR has already selected the dump/restore format before this boot.
		storeEngineExplicit: true,
		// A DR boot opens the store to read or verify it. It never starts the
		// runtime: ApplyModuleProfile is not enough, because a snapshot copy or a
		// restore target has no node profile and then runs every module, including
		// the unselected models module whose availability writer appends an event
		// to the tenant chain after the manifest tip was read (or before the verify
		// read), so the bundle never verified.
		NoIngest: true,
		DRVerify: true,
	})
}

// drBackupRetention is what retention ACTUALLY did during this backup, per tier.
// All three slices are always present and never null, so a caller can read
// `.retention.local | length` without first testing for the key.
//
// Local entries are full PATHS in the --out directory and offsite entries are
// OBJECT names on the mirror — one shape per field, whichever retention flag the
// caller passed (see applyGFSLocal for why that had to be said out loud).
//
// Skipped names the tiers whose prune WAS NOT ATTEMPTED (it could not be, or the bundle
// lacks a sealer key an earlier one may hold), and it is the field
// that makes an empty list readable. Without it, "retention ran and removed
// nothing" and "retention was asked for and never ran" are the same document, and
// the second is the one that matters: it is how a volume fills up under a policy
// its operator believes is being enforced. It is NOT inferrable from the flags the
// caller passed — that was the claim this type used to make, and it is false the
// moment the offsite mirror cannot be listed. The human pane says which and why in
// its `warning: … prune skipped` line; this says THAT it happened, in a field.
type drBackupRetention struct {
	Local   []string `json:"local"`
	Offsite []string `json:"offsite"`
	Skipped []string `json:"skipped"`
}

// recordLocal and recordOffsite fold one tier's outcome into the document. There
// are two methods, one per tier, rather than one taking the tier as an argument:
// with a single entry point the pairing of "which slice" with "which tier name"
// becomes a parameter, and a swapped pair is invisible on the happy path.
func (r *drBackupRetention) recordLocal(o retentionOutcome) {
	r.Local = append(r.Local, o.Deleted...)
	r.noteSkip(o, "local")
}

func (r *drBackupRetention) recordOffsite(o retentionOutcome) {
	r.Offsite = append(r.Offsite, o.Deleted...)
	r.noteSkip(o, "offsite")
}

func (r *drBackupRetention) noteSkip(o retentionOutcome, tier string) {
	if o.Skipped {
		r.Skipped = append(r.Skipped, tier)
	}
}

// drBackupResult is what `dr backup -o json` reports, and it is the most valuable
// document in this lot.
//
// The text form packs FIVE facts into one Fprintf (cmd_dr.go, the line that begins
// "DR bundle written:"): the bundle path, the instant the snapshot was taken, the
// engine kind, the tenant count and the key count. TakenAt is the one that matters
// most and is the least parseable: it is the RPO BASIS — at a disaster, the
// recovery point objective actually achieved is (time of disaster − TakenAt of the
// newest good bundle). A scheduled backup job that wants to alarm on "the newest
// bundle is older than our RPO" has, today, to regex a sentence for it.
//
// The counts are counts, not the lists: the manifest inside the bundle carries the
// per-tenant chain tips and `dr inspect -o json` prints it. Duplicating the tenant
// ids here would create a second place for them to be wrong.
type drBackupResult struct {
	// THE KEY IS `out`, THE FLAG THAT NAMED IT. Measured across cmd/olivares: every
	// other leaf that reports a file it just wrote keys it by the flag the caller
	// passed — keys wrap, keys rotate, keys rewrap, keys seal and ddil export all
	// spell it `out`, and `dr pull` (same lot, same family, a bundle written at
	// --out) spells it `out` too, with `dr push` spelling its source `in`. `bundle`
	// was the one place that broke the rule, so following a bundle through
	// backup → push → pull meant reading .bundle, then .in, then .out for the same
	// kind of value. It also reads better beside its sibling: `out` is the local
	// copy, `offsite` is the off-box one.
	Bundle  string `json:"out"`
	TakenAt string `json:"taken_at"`
	Engine  string `json:"engine"`
	Tenants int    `json:"tenants"`
	Keys    int    `json:"keys"`
	// ExternalKeyCustody is true when the data dir held NO signing key because the
	// customer custodies it (BYOK/CMEK) and the bundle therefore escrows no signing
	// key — the condition the text form reports as a "note:" line. A restore
	// from such a bundle needs the key provisioned from the customer's Secret/KMS
	// envelope FIRST, so a fleet-wide check for bundles that cannot be verified
	// stand-alone is exactly the query this field answers.
	ExternalKeyCustody bool `json:"external_key_custody"`
	// UnknownContent are the paths of the data directory the backup has no rule for, which the
	// bundle does not carry (dr.Manifest.UnknownContent); the command then exits 7. Absent when
	// there is none.
	UnknownContent []string `json:"unknown_content,omitempty"`
	// Offsite is null when no offsite target was configured. When it is not null,
	// the replication SUCCEEDED: a failed push fails the whole command (an operator
	// who asked for offsite must not be left believing a local-only copy is 3-2-1).
	Offsite   *drOffsiteRef     `json:"offsite"`
	Retention drBackupRetention `json:"retention"`
}

func drBackupCmd() *cobra.Command {
	var sf drFlags
	var kf kekFlags
	var of offsiteFlags
	var gf gfsFlags
	var out, notes string
	var allowUnverified, immutable bool
	var pgDumpPath, snapshotFile, pitrRef string
	var retainDays int
	engineFlags := &authClientFlags{}
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "backup",
		Short:       "Write a ledger-continuity-safe DR bundle",
		Long: "backup snapshots the configured store, verifies tenant audit chains, seals local signing\n" +
			"keys under the supplied KEK and writes a continuity-safe DR bundle. Optional offsite and\n" +
			"retention flags replicate and prune the completed backup.\n\n" +
			"The tools' homes are carried as masked copies: every file that holds a stored secret value\n" +
			"or a session's token is masked in the copy, and no file of a home is written. The backup\n" +
			"records one entry in the system ledger: who took it, the bundle's file name and how many\n" +
			"stored values it read to mask them, never a name or a value. While the engine serves the\n" +
			"data directory it records the entry, as the account the CLI reaches it with (a saved\n" +
			"sign-in, or the local operator's credential); with the engine stopped the CLI writes it,\n" +
			"as the account that runs it. A backup whose entry cannot be written is refused.",
		Example: `  olivares dr backup --out /srv/backups/olivares-$(date +%F).drbundle \
    --passphrase-file /run/secrets/dr-passphrase --data-dir /var/lib/olivares`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) (runErr error) {
			defer func() { runErr = explainBackupError(runErr) }()
			if out == "" {
				return fmt.Errorf("--out is required")
			}
			if err := checkBackupOutput(out); err != nil {
				return err
			}
			// The immutable writer sizes each bundle's lock from the finest GFS
			// period, so both are checked before any work is done.
			lockSpan := gf.policy().WriterLockSpan()
			if immutable && !of.configured() {
				return fmt.Errorf("--offsite-immutable needs an offsite target: pass --offsite-bucket (and endpoint/creds)")
			}
			if immutable && lockSpan == 0 {
				return fmt.Errorf("--offsite-immutable needs a GFS period tier (--gfs-daily, --gfs-weekly, --gfs-monthly or --gfs-yearly) to size each bundle's Object Lock")
			}
			// Resolved ONCE, before anything is written: every human line this
			// command emits goes here — stdout in text mode (byte-for-byte what it
			// printed before) and stderr under -o json, where stdout carries only the
			// JSON document. Deciding it per-line is how one forgotten Fprintf would
			// corrupt the document.
			human, err := commentaryOut(cmd)
			if err != nil {
				return err
			}
			cipher, err := kf.backupCipher()
			if err != nil {
				return err
			}
			dataDir, err := resolveDataDir(sf.dataDir)
			if err != nil {
				return err
			}
			sf.dataDir = dataDir
			if err := useServerConfiguration(cmd, dataDir); err != nil {
				return err
			}
			if err := sf.resolveDSNRefs(cmd.Context()); err != nil {
				return err
			}
			// A backup is one audited act: where its entry is written, and that it can be, is
			// settled before anything is read (dr_backup_record.go).
			record, err := prepareDRBackupRecord(cmd, engineFlags, dataDir, sf)
			if err != nil {
				return err
			}

			// Seal the installation custody in the data dir.
			sealed, keyRefs, probes, err := sealSigningKeys(dataDir, cipher)
			if err != nil {
				return err
			}
			// The license of this server, sealed beside the keys (dr_license.go).
			licenseSealed, licenseCustody, licenseLeft, err := sealLicenseCustody(dataDir, cipher, osGetenv)
			if err != nil {
				return err
			}
			for file, blob := range licenseSealed {
				sealed[file] = blob
			}
			unprobed := slices.DeleteFunc(unprobedSealers(probes), func(name string) bool {
				// Named with what is not included in the bundle (unwholeSealerFiles).
				file, _, _ := strings.Cut(name, " ")
				return slices.ContainsFunc(unwholeSealerFiles(dataDir), func(n dr.NotIncluded) bool { return n.Name == file })
			})
			if len(unprobed) > 0 {
				fmt.Fprintf(human, "note: no valid sealer key in effect for %s, so the bundle cannot vouch for it and a restore will name it: run dr backup with the OLIVARES_*_KEY variables serve uses\n",
					strings.Join(unprobed, ", "))
			}
			// A signing key is a ref with a public fingerprint. The communication
			// keyrings and the sealer keys have none and are carried whatever the
			// signing-key custody, so they do not count here.
			signingKeys := 0
			for _, kr := range keyRefs {
				if kr.PubSHA256 != "" {
					signingKeys++
				}
			}
			if signingKeys == 0 {
				// Under EXTERNAL custody (BYOK shared Secret/env; CMEK sealed
				// envelope) the data dir holds no key BY DESIGN and the bundle
				// must NOT escrow it — the customer custodies the key, and the
				// manifest signer still resolves it from the environment. Without
				// external custody, zero keys means the data dir is wrong: fail.
				if !externalKeyCustodyConfigured() {
					return fmt.Errorf("no installation signing keys found in %s: run the engine once to create keys, point --data-dir at the live data dir, or configure external custody for BYOK/CMEK keys", dataDir)
				}
				fmt.Fprintln(human, "note: signing keys are externally custodied (BYOK/CMEK) — the bundle escrows NO signing key; at restore time provision the key from your Secret/KMS envelope before verifying")
			}
			// The SAME predicate the note above is printed under, so the document and
			// the note cannot disagree about whether this bundle escrows a signing key.
			// Zero signing keys is enough here: the branch above already REFUSED the
			// run when there were none and no external custody was configured, so
			// reaching this line with none means the custody is external.
			externalKeyCustody := signingKeys == 0
			if err := drBackupLedgerOpens(cmd, dataDir, sf); err != nil {
				return err
			}

			// Refuse to back up a data directory left half-written by an interrupted restore.
			if err := dr.CheckRestoreInProgress(dataDir); err != nil {
				return err
			}
			// The scratch folder holds the store's snapshot (the trees are sealed beside the
			// bundle): on SQLite about the store's size; a PostgreSQL dump's size is not known
			// before it is taken.
			var snapshotNeed uint64
			if store.Engine(sf.engineKind) == store.EngineSQLite {
				srcDB := sf.dsn
				if srcDB == "" {
					srcDB = filepath.Join(dataDir, "olivares.db")
				}
				snapshotNeed = drFileBytes(srcDB) + drFileBytes(srcDB+"-wal")
			}
			scr, err := drScratch(cmd.Context(), "olivares-dr-backup-", snapshotNeed, dataDir)
			if err != nil {
				return err
			}
			defer scr.Remove()
			work := scr.Dir

			var (
				m            *dr.Manifest
				snapshotPath string
			)
			now := time.Now()
			switch store.Engine(sf.engineKind) {
			case store.EngineSQLite:
				m, snapshotPath, err = backupSQLite(cmd.Context(), sf, work, keyRefs, notes, now)
			case store.EnginePostgres:
				m, snapshotPath, err = backupPostgres(cmd.Context(), sf, work, keyRefs, notes, now, pgOpts{
					pgDumpPath: pgDumpPath, snapshotFile: snapshotFile, pitrRef: pitrRef,
				})
			default:
				return fmt.Errorf("unknown --engine %q (sqlite|postgres)", sf.engineKind)
			}
			if err != nil {
				return err
			}
			m.SealerProbes = probes
			// On stderr, as the other notes: the text stdout of this command is a published form.
			if note := operatorAuditKeyNote(m); note != "" {
				drNote(cmd, note)
			}
			// A key that does not open the store is refused before the bundle is
			// written or sent (the Business distribution). SQLite is checked on the
			// snapshot the bundle carries; PostgreSQL on the store it was dumped from.
			checked := sf
			if store.Engine(sf.engineKind) == store.EngineSQLite {
				checked.dsn = snapshotPath
			}
			if err := drBackupConfirmStoreKey(cmd, checked); err != nil {
				return err
			}
			// Refuse to certify a backup over a chain that is NOT already green — a
			// corrupt ledger must never be captured as if it were a good restore point.
			if bad := unverifiedTenants(m); len(bad) > 0 && !allowUnverified {
				if line := auditEventSigFailureLine(m, dataDir); line != "" {
					return errors.New(line)
				}
				return fmt.Errorf("backup ABORTED: %d tenant chain(s) did not verify at backup time (%s); fix the ledger or pass --allow-unverified to capture anyway", len(bad), strings.Join(bad, ", "))
			}

			// The files the database does not hold: the data directory's sign-ins and
			// homes, and the registered folders. The folder list is read from the very
			// snapshot the bundle carries, on either engine.
			carriedFiles := drCarriedFileSet(dataDir, store.Engine(sf.engineKind), sf.dsn, keyRefs, licenseCustody)
			sources, left, err := drTreeSources(cmd.Context(), dataDir, drStoreSnapshot{
				engine: store.Engine(sf.engineKind), path: snapshotPath, pgRestore: drRestoreClientForDump(pgDumpPath),
				carriedFiles: carriedFiles,
			})
			if err != nil {
				return err
			}
			// The network folders' mount units live under /etc, outside the data directory.
			hostSources, hostLeft, err := drNetfolderTrees(work)
			if err != nil {
				return err
			}
			sources, left = append(sources, hostSources...), append(left, hostLeft...)
			// Every backup carries a masked copy of every tool's home it packs in this process:
			// with every value the store this bundle carries holds, read without writing (the
			// engine may be serving). With no store key in effect, the data trees are left out,
			// named with the step.
			sources, homesLeft, masking, err := maskToolHomes(cmd.Context(), sources, dataDir, cliBackupValues(cmd, checked))
			if err != nil {
				return err
			}
			left = append(left, homesLeft...)
			// The tools' files whose mask is unproven, as information, on stderr with the other
			// notes: stdout is the command's published form.
			if note, err := unprovenToolFilesNote(dataDir); err != nil {
				return fmt.Errorf("backup refused, nothing was written: %w", err)
			} else if note != "" {
				drNote(cmd, note)
			}
			// Sealed beside the bundle, where there is room for it, not in the temp dir; the
			// accounts tree, persons' homes included, in a child of its own (dr_tree_child.go).
			packed, missing, err := dr.CollectTreesWith(cipher, sources, filepath.Dir(out), drPackTree)
			if err != nil {
				return err
			}
			defer func() {
				for _, p := range packed {
					p.Remove()
				}
			}()
			m.DurationMS = time.Since(now).Milliseconds()

			f, commit, abort, err := openBundleOutput(out)
			if err != nil {
				return err
			}
			m.Masking = &masking
			m.License = licenseCustody
			bundleInput := dr.BundleInput{
				Manifest: m, KEK: cipher.Params(), SnapshotPath: snapshotPath, SealedKeys: sealed,
				Trees: packed, NotIncluded: dr.UniqueNotIncluded(licenseCustody.DropCarried(append(append(left, missing...), licenseLeft...))),
			}
			if err := dr.WriteAuthenticatedBundle(f, bundleInput, cipher); err != nil {
				abort()
				return err
			}
			// Its one ledger entry, before the bundle is published: none, no bundle.
			if err := record(cmd, out, masking); err != nil {
				abort()
				return err
			}
			if err := commit(); err != nil {
				return err
			}
			fmt.Fprintf(human, "DR bundle written: %s\n  taken: %s (RPO basis)\n  engine: %s  tenants: %d  keys: %d\n",
				out, m.CreatedAt, m.EngineKind, len(m.Tenants), len(m.Keys))
			if line := drTreesSummary(m); line != "" {
				fmt.Fprintln(human, line)
			}
			// On stderr: the text stdout of this command is a published form.
			if line := m.NotIncludedLine(); line != "" {
				drNote(cmd, line)
			}
			if line := drLicenseBackupLine(m.License); line != "" {
				drNote(cmd, line)
			}
			// Built from the SAME values the line above formats, at the same point in
			// the run. Populated here rather than at the end because the offsite and
			// retention steps below can fail or be skipped, and the five facts of the
			// bundle are true the moment the file closed.
			result := drBackupResult{
				Bundle: out, TakenAt: m.CreatedAt, Engine: m.EngineKind,
				Tenants: len(m.Tenants), Keys: len(m.Keys),
				ExternalKeyCustody: externalKeyCustody,
				UnknownContent:     drPaths(m.UnknownContent()),
				Retention: drBackupRetention{
					Local: []string{}, Offsite: []string{}, Skipped: []string{},
				},
			}

			// Offsite replication (the "1" of 3-2-1): push the just-written bundle
			// off-box. A push failure FAILS the command — an operator who asked for
			// offsite must not be left with a false sense of safety (only a local copy).
			var offsiteCli *dr.OffsiteClient
			if of.configured() {
				if immutable {
					offsiteCli, err = of.newClient(lockSpan)
				} else {
					offsiteCli, err = of.client()
				}
				if err != nil {
					return fmt.Errorf("offsite: %w", err)
				}
				if immutable {
					// A lock header on a bucket without Object Lock is refused by
					// S3, or silently dropped by a lesser store: check first.
					st, err := offsiteCli.LockStatus(cmd.Context())
					if err != nil {
						return fmt.Errorf("offsite replication: %w", err)
					}
					if !st.Enabled {
						return fmt.Errorf("offsite replication: bucket %s has no Object Lock, so --offsite-immutable cannot lock the copy; create the bucket with Object Lock enabled", of.bucket)
					}
				}
				if err := pushBundleOffsite(cmd.Context(), offsiteCli, out); err != nil {
					return fmt.Errorf("offsite replication: %w", err)
				}
				fmt.Fprintf(human, "replicated offsite: %s → bucket %s\n", filepath.Base(out), of.bucket)
				if immutable {
					fmt.Fprintf(human, "locked offsite in COMPLIANCE mode for %s\n", lockSpan)
				}
				// Set only AFTER the push succeeded, which is what makes a non-null
				// offsite in the document mean "this bundle IS off-box".
				result.Offsite = &drOffsiteRef{Object: filepath.Base(out), Bucket: of.bucket, Prefix: of.prefix}
			}

			// Retention: a GFS policy (grandfather-father-son) applied to BOTH the
			// local directory and the offsite mirror, or the legacy age-based
			// --retain-days. GFS takes precedence when any tier is set. Pruning is
			// self-contained (no shell): the engine image is distroless, so a scheduled
			// backup Job runs this single binary.
			lost := dr.SealerKeysNotCarried(dataDir, m.NotIncluded, osGetenv)
			whose, next := "an earlier one may be the only copy of it", "`olivares doctor` says what is lost and how to recover"
			if len(lost) == 0 && (gf.any() || retainDays > 0) {
				if lost = sealerKeysOnlyEarlierBundlesHold(dataDir, out, osGetenv); len(lost) > 0 {
					whose = "an earlier one beside it does"
					next = "if the server reads it from its variable, set that variable for this command too; if not, the file is gone, and " + next
				}
			}
			if len(lost) > 0 {
				// An earlier bundle, here or offsite, may be the only copy of the key.
				if gf.any() || retainDays > 0 {
					result.Retention.recordLocal(retentionOutcome{Skipped: true})
					if gf.any() && offsiteCli != nil && !immutable {
						result.Retention.recordOffsite(retentionOutcome{Skipped: true})
					}
					note := fmt.Sprintf("retention skipped, no earlier backup is deleted: this bundle does not carry %s, and %s; %s", strings.Join(lost, ", "), whose, next)
					if immutable {
						note += "; until then do not run `olivares dr prune --offsite` either"
					}
					drNote(cmd, note)
				}
			} else if gf.any() {
				policy := gf.policy()
				result.Retention.recordLocal(applyGFSLocal(filepath.Dir(out), filepath.Base(out), policy, now, human))
				if immutable {
					fmt.Fprintln(human, "offsite prune left to `olivares dr prune --offsite` with its own credential: the immutable writer never deletes")
				} else if offsiteCli != nil {
					result.Retention.recordOffsite(applyGFSOffsite(cmd.Context(), offsiteCli, filepath.Base(out), policy, now, false, human))
				}
			} else if retainDays > 0 {
				result.Retention.recordLocal(pruneOldBundles(filepath.Dir(out), out, retainDays, now, human))
			}
			if err := renderJSONOnly(cmd, result); err != nil {
				return err
			}
			// Content of the data directory no rule names: the bundle is written and kept, and
			// the command says it is not the whole server, with each path, and exits 7.
			if unknown := m.UnknownContent(); len(unknown) > 0 {
				return exitcode.New(exitcode.Degraded, drUnknownContentError(unknown))
			}
			return nil
		},
	}
	addDRStoreFlags(cmd, &sf)
	addKEKFlags(cmd, &kf)
	addOffsiteFlags(cmd, &of)
	addGFSFlags(cmd, &gf)
	// The engine serving the data directory records the backup's entry: the CLI reaches it
	// as every client command does (a saved sign-in, or the local operator's credential).
	engineFlags.add(cmd)
	cmd.Flags().StringVar(&out, "out", "", "path to write the DR bundle to (required)")
	cmd.Flags().StringVar(&notes, "notes", "", "free-form operator note recorded in the manifest (no secrets)")
	cmd.Flags().BoolVar(&immutable, "offsite-immutable", false, "append-only offsite writer: lock the replicated bundle in S3 Object Lock COMPLIANCE mode for the finest --gfs-* period and never delete offsite (prune with dr prune --offsite and a separate credential)")
	cmd.Flags().BoolVar(&allowUnverified, "allow-unverified", false, "capture even if a tenant chain fails verification at backup time (NOT recommended)")
	cmd.Flags().StringVar(&pgDumpPath, "pg-dump", "pg_dump", "pg_dump executable (Postgres engine only)")
	cmd.Flags().StringVar(&snapshotFile, "snapshot-file", "", "Postgres only: use this pre-made dump as the store snapshot instead of running pg_dump (e.g. produced by a postgres-client sidecar)")
	cmd.Flags().StringVar(&pitrRef, "pitr-ref", "", "Postgres only: build a keys+manifest companion bundle for a point-in-time-recovery archive (no store bytes); the value is a human pointer to the WAL archive")
	cmd.Flags().IntVar(&retainDays, "retain-days", 0, "after a successful write, prune sibling *.drbundle files older than N days in the --out directory (0 = keep all). The offsite mirror keeps longer (3-2-1)")
	_ = cmd.MarkFlagRequired("out")
	return cmd
}

// sealerKeysOnlyEarlierBundlesHold names the sealer keys that have neither a file in dataDir nor
// a variable this command sees, and that a bundle beside out carries. No start has recorded such
// a key as lost: the server may read it from a variable only the server has, or may still run
// with a key whose file is gone. Nothing here tells which, so that bundle may be its only copy.
func sealerKeysOnlyEarlierBundlesHold(dataDir, out string, getenv func(string) string) []string {
	var missing []string
	for _, k := range dr.SealerKeyFiles {
		if _, err := os.Lstat(filepath.Join(dataDir, k.Name)); errors.Is(err, fs.ErrNotExist) && strings.TrimSpace(getenv(k.Env)) == "" {
			missing = append(missing, k.Name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	held := map[string]bool{}
	bundles, _ := filepath.Glob(filepath.Join(filepath.Dir(out), "*.drbundle"))
	for _, path := range bundles {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		m, err := dr.ReadBundleManifest(f, false)
		_ = f.Close()
		if err != nil {
			continue // it restores nothing, so it is no copy of a key
		}
		for _, k := range m.Keys {
			held[k.Name] = true
		}
	}
	return slices.DeleteFunc(missing, func(name string) bool { return !held[name] })
}

// pruneOldBundles deletes sibling *.drbundle files in dir whose mtime is older
// than retainDays days, never touching the bundle just written (keep). It is the
// shell-free, distroless-safe replacement for `find -mtime +N -delete`. Errors are
// non-fatal: a backup must not be reported as failed because a stale file could
// not be pruned — the run already produced a valid bundle.
//
// It returns the paths it deleted (VER-06), for the reason written on
// applyGFSLocal: retention that only reports itself in prose cannot be checked by
// the scheduled job that ran it. The printed lines are unchanged.
//
// retainDays <= 0 is NOT a skip: it means no retention was asked for on this tier,
// and the only caller already guards on it. A skip is a tier the caller DID ask for
// that could not run — here, a listing that failed.
func pruneOldBundles(dir, keep string, retainDays int, now time.Time, out io.Writer) retentionOutcome {
	if retainDays <= 0 {
		return retentionOutcome{}
	}
	cutoff := now.Add(-time.Duration(retainDays) * 24 * time.Hour)
	matches, err := filepath.Glob(filepath.Join(dir, "*.drbundle"))
	if err != nil {
		fmt.Fprintf(out, "warning: bundle prune skipped (%v)\n", err)
		return retentionOutcome{Skipped: true}
	}
	var pruned []string
	keepAbs, _ := filepath.Abs(keep)
	for _, m := range matches {
		if mAbs, _ := filepath.Abs(m); mAbs == keepAbs {
			continue
		}
		info, err := os.Stat(m)
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			if err := os.Remove(m); err != nil {
				fmt.Fprintf(out, "warning: could not prune %s (%v)\n", m, err)
				continue
			}
			fmt.Fprintf(out, "pruned bundle older than %dd: %s\n", retainDays, m)
			pruned = append(pruned, m)
		}
	}
	return retentionOutcome{Deleted: pruned}
}

// pgOpts selects how a Postgres backup obtains its store snapshot.
type pgOpts struct {
	// pgDumpPath is the pg_dump executable (used only when snapshotFile and pitrRef
	// are both empty).
	pgDumpPath string
	// snapshotFile, when set, is a pre-made dump to bundle as-is (no pg_dump run).
	snapshotFile string
	// pitrRef, when set, produces a keys+manifest companion bundle for PITR (no
	// store bytes); its value is a pointer to the external WAL archive.
	pitrRef string
}

// backupSQLite snapshots the SQLite store with VACUUM INTO and builds the manifest
// from an offline read of that exact snapshot, so the tips match the bundle bytes
// (TipExact). It never opens the LIVE engine, so it is safe to run while serve is
// up (WAL allows the concurrent read).
func backupSQLite(ctx context.Context, sf drFlags, work string, keyRefs []dr.KeyRef, notes string, now time.Time) (*dr.Manifest, string, error) {
	srcDB := sf.dsn
	if srcDB == "" {
		srcDB = filepath.Join(sf.dataDir, "olivares.db")
	}
	snap := filepath.Join(work, "snapshot.db")
	if err := dr.SnapshotSQLite(ctx, srcDB, snap); err != nil {
		return nil, "", err
	}
	payload, err := classifyDRPayload(ctx, "sqlite", dr.MethodVacuumInto, snap, "")
	if err != nil {
		return nil, "", err
	}
	sum, size := payload.sum, payload.size

	// Read the bundled snapshot itself with existing custody. No runtime boot,
	// migrations, key minting or connector construction is needed to export it.
	eng, err := drReadBoot(ctx, sf.dataDir, snap)
	if err != nil {
		return nil, "", fmt.Errorf("open snapshot to build manifest: %w", err)
	}
	defer func() { _ = eng.Close() }()

	cpv, err := eng.signer.CheckpointVerifier(ctx)
	if err != nil {
		return nil, "", err
	}
	m, err := dr.BuildManifestFromReader(ctx, eng.ledger, eng.signer.PublicKey(), cpv, dr.BuildOptions{
		EngineKind: string(store.EngineSQLite), Version: version, Edition: thisEdition.name,
		Store: dr.StoreSnapshot{Method: dr.MethodVacuumInto, File: "store/olivares.db", SizeBytes: size, SHA256: sum},
		Keys:  keyRefs, PriorKeys: eng.signer.PriorKeys(),
		TipMatch: dr.TipExact, Now: now, Notes: notes,
	})
	if err != nil {
		return nil, "", err
	}
	if err := payload.unchanged(); err != nil {
		return nil, "", err
	}
	return m, snap, nil
}

// backupPostgres dumps the Postgres store with pg_dump (custom format, a single
// consistent snapshot) and builds the manifest from the LIVE store (TipAdvisory:
// the live read may trail the dump by the online-backup window; the chain
// self-verification on restore is the real guarantee). For point-in-time recovery
// (near-zero RPO) the runbook uses pg_basebackup + WAL archiving instead; this
// command captures the logical-dump tier.
func backupPostgres(ctx context.Context, sf drFlags, work string, keyRefs []dr.KeyRef, notes string, now time.Time, opt pgOpts) (*dr.Manifest, string, error) {
	if sf.dsn == "" {
		return nil, "", fmt.Errorf("--dsn is required for a Postgres backup")
	}

	// Pick the store snapshot source: a PITR companion (no bytes), a pre-made dump,
	// or a pg_dump we run here.
	var (
		snapMeta     dr.StoreSnapshot
		snapshotPath string
	)
	switch {
	case opt.pitrRef != "":
		// Keys + manifest companion for point-in-time recovery: the store is
		// recovered out of band from the WAL archive; this bundle carries the
		// signing keys and the per-tenant tips needed to verify continuity after.
		if err := validatePITRRef(opt.pitrRef); err != nil {
			return nil, "", err
		}
		snapMeta = dr.StoreSnapshot{Method: dr.MethodPITR, File: opt.pitrRef}
	case opt.snapshotFile != "":
		// Classify the private copy that will be hashed and bundled, rather than
		// an operator path that another process may replace during this backup.
		snapshotPath = filepath.Join(work, "dump.pgcustom")
		if err := dr.CopyFile(opt.snapshotFile, snapshotPath); err != nil {
			return nil, "", fmt.Errorf("stage --snapshot-file: %w", err)
		}
		snapMeta = dr.StoreSnapshot{Method: dr.MethodPgDump, File: "store/dump.pgcustom"}
	default:
		// The direct dump runs on the ADMIN (BYPASSRLS) DSN, never the application
		// DSN: pg_dump keeps row_security=off by default and ABORTS as a role that
		// cannot bypass the FORCE ROW LEVEL SECURITY policies on every tenant
		// table — the app-DSN invocation cannot produce a dump at all. This is the
		// same invariant the Helm chart and the Operator hold for their pg_dump
		// initContainers; requiring it here keeps the binary's own default path
		// from being the one broken variant.
		if sf.adminDSN == "" {
			return nil, "", fmt.Errorf("--admin-dsn is required to run pg_dump directly: pg_dump aborts under FORCE ROW LEVEL SECURITY as the NOBYPASSRLS application role (alternatively, supply --snapshot-file with a dump produced by deploy/postgres/backup/pg-dump.sh)")
		}
		snap := filepath.Join(work, "dump.pgcustom")
		if err := pgDumpRunner(ctx, opt.pgDumpPath, sf.adminDSN, snap); err != nil {
			return nil, "", err
		}
		snapMeta = dr.StoreSnapshot{Method: dr.MethodPgDump, File: "store/dump.pgcustom"}
		snapshotPath = snap
	}
	payload, err := classifyPGBackup(ctx, opt, snapMeta.Method, snapshotPath)
	if err != nil {
		return nil, "", err
	}
	if payload != nil {
		snapMeta.SHA256, snapMeta.SizeBytes = payload.sum, payload.size
	}

	// The same preflight the restore path runs, and it is placed HERE rather than
	// at the top of this function for a reason worth stating: a backup writes
	// nothing to the target, so there is no destructive step to get in front of.
	// What it buys is the message. Without it, a backup in the split posture dies
	// inside the boot below with `create contract probe "olv_k3p_epoch" …
	// permission denied for schema public (SQLSTATE 42501)` — a per-boot directory
	// probe an operator has no reason to have heard of, naming neither the cause
	// nor --owner-dsn. Failing one line earlier with the flag named is the whole
	// difference between a recoverable outage and a call.
	//
	// Below the dump, not above it, so the dump path's own credential invariant
	// (pg_dump runs on --admin-dsn, never the app role) keeps being exercised by
	// the test that pins it.
	if err := preflightPostgresDR(ctx, sf, "backup"); err != nil {
		return nil, "", err
	}
	eng, err := drBoot(ctx, sf)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = eng.Close() }()
	if sf.adminDSN == "" {
		slog.Default().Warn("postgres backup without --admin-dsn: the org list (hence the tenant set captured in the manifest) may be RLS-limited and INCOMPLETE; provision a BYPASSRLS admin role for a complete backup")
	}
	cpv, err := eng.signer.CheckpointVerifier(ctx)
	if err != nil {
		return nil, "", err
	}
	// The chain tips are read through a read-only snapshot of their own, not through
	// the engine booted above: beside a serving node that engine is a standby, and
	// its Custody door refuses standbys. TipAdvisory already names the window:
	// the manifest is built from the live store.
	ledger, err := coreengine.OpenAuditReader(ctx, store.Config{
		Engine: store.EnginePostgres, DSN: sf.dsn, OwnerDSN: sf.ownerDSN, MaxConns: 2,
	})
	if err != nil {
		return nil, "", fmt.Errorf("open the ledger reader: %w", err)
	}
	defer func() { _ = ledger.Close() }()
	m, err := dr.BuildManifest(ctx, eng.store, eng.signer.PublicKey(), cpv, dr.BuildOptions{
		EngineKind: string(store.EnginePostgres), Version: version, Edition: thisEdition.name,
		Store: snapMeta,
		Keys:  keyRefs, PriorKeys: eng.signer.PriorKeys(),
		TipMatch: dr.TipAdvisory, Now: now, Notes: notes,
		Ledger: ledger,
	})
	if err != nil {
		return nil, "", err
	}
	if err := payload.unchanged(); err != nil {
		return nil, "", err
	}
	return m, snapshotPath, nil
}

func drRestoreCmd() *cobra.Command {
	var sf drFlags
	var kf kekFlags
	var decl restoreDeclaration
	var in, filesRoot, folder string
	var force, inPlace, allowLegacyUnsigned bool
	var pgRestorePath, pgDumpPath, superuserDSN string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "restore",
		Short:       "Restore a DR bundle and verify ledger continuity (non-zero exit if not safe)",
		Long: "restore validates a DR bundle, decrypts its signing keys, restores the matching store\n" +
			"snapshot and verifies the complete ledger before reporting success. For SQLite, --in-place\n" +
			"stages and verifies the restore before replacing a live data directory.",
		Example: `  olivares dr restore --in /srv/backups/olivares-2026-07-14.drbundle \
    --passphrase-file /run/secrets/dr-passphrase --data-dir /srv/olivares-restored`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) (err error) {
			if in == "" {
				return fmt.Errorf("--in is required")
			}
			if folder != "" {
				return runDRRestoreFolder(cmd, drRestoreFolderOpts{
					sf:                  sf,
					kf:                  kf,
					decl:                decl,
					in:                  in,
					folder:              folder,
					filesRoot:           filesRoot,
					force:               force,
					inPlace:             inPlace,
					allowLegacyUnsigned: allowLegacyUnsigned,
					pgRestoreChanged:    cmd.Flags().Changed("pg-restore"),
					pgDumpChanged:       cmd.Flags().Changed("pg-dump"),
					superuserDSN:        superuserDSN,
				})
			}
			resolvedDataDir, err := resolveDataDir(sf.dataDir)
			if err != nil {
				return err
			}
			sf.dataDir = resolvedDataDir
			if err := useServerConfiguration(cmd, resolvedDataDir); err != nil {
				return err
			}
			if err := sf.resolveDSNRefs(cmd.Context()); err != nil {
				return err
			}

			// Never beside the engine that has this data directory open: it would keep
			// serving, and writing, the files a restore replaces under it, and the
			// service would come back on a mix of both. The check is the one
			// `keys rotate-store` makes: the address `serve` recorded there answers.
			if origin := engineServingDataDir(cmd.Context(), sf.dataDir); origin != "" {
				return exitcode.New(exitcode.Conflict, fmt.Errorf(
					"an engine is serving this data directory (it answers at %s): stop it first (on a package install or Olivares AI Server: sudo systemctl stop olivares; in a container: stop the container), run this command again, and start the engine once the restore is verified (sudo systemctl start olivares); nothing was changed",
					origin))
			}
			// The files that another account's number gives the engine's account are named last,
			// after every other line, also of a restore that fails and leaves them on the disk
			// (dr_restore_source.go).
			var owners restoredOwners
			var restoredTrees dr.TreeRestoreReport
			defer func() {
				if line := owners.taken(restoredTrees); line != "" {
					drNote(cmd, line)
				}
			}()
			// Run by root, the restore gives what it writes to the account that owns
			// the data directory, the one the engine runs as (dr_restore_handover_unix.go).
			// It reads that account before anything is written, and gives the files on
			// every way out, a failed restore's too.
			storeFile := ""
			if store.Engine(sf.engineKind) == store.EngineSQLite {
				storeFile = sf.dsn
			}
			handover, err := dataowner.Begin(sf.dataDir, "olivares dr restore …", dataowner.StoreFile(sf.dataDir, storeFile)...)
			if err != nil {
				return err
			}
			defer func() { err = handover.Finish(func(line string) { drNote(cmd, line) }, err) }()
			// On an SELinux host what the restore wrote gets the policy's labels on every way out, as the
			// package's relabel gives the engine's own files (dr_restore_selinux.go): the restored folders
			// outside the data directory with it. A restore refused before it modifies on-disk state leaves
			// every label as it is.
			var restoredOutside []string
			wrote := false
			defer func() {
				if wrote {
					err = relabelRestored(cmd, sf.dataDir, restoredOutside, err)
				}
			}()

			// BEFORE anything is read, decrypted or written: if this restore would
			// REPLACE an existing estate, it is the one destructive act in the
			// product that the console's two-person gate cannot see. It has
			// to name an operator and a reason, which are sealed into the restored
			// ledger once the restore is proven safe. A restore into a clean target
			// destroys nothing and is deliberately left untouched.
			//
			// The verdict asks the TARGET, not only the filesystem, and fails closed
			// when it cannot be read: the filesystem says nothing about a
			// Postgres estate at the far end of a DSN, and believing it did let a
			// live database be modified with nothing required and nothing sealed.
			replaces, why := restoreTarget{
				engineKind: sf.engineKind, dsn: sf.dsn, dataDir: sf.dataDir,
			}.replacesAnEstate(cmd.Context())
			if replaces {
				if err := decl.require(why); err != nil {
					return err
				}
			}

			// A forced restore replaces the DATABASE only when the database itself holds
			// an estate: keys in the data dir alone make `replaces` true, and a restore
			// onto an empty database with --force has always needed neither a safety copy
			// nor --admin-dsn. An unreadable target is not an empty one. Whether this
			// bundle carries a logical dump to restore (a PITR companion carries none, so
			// nothing is replaced) is decided below, once the bundle is open.
			dbOccupied := false
			if replaces && force && store.Engine(sf.engineKind) == store.EnginePostgres && strings.TrimSpace(sf.dsn) != "" {
				occupied, perr := coreengine.ProbeTargetOccupied(cmd.Context(), store.Config{Engine: store.EnginePostgres, DSN: sf.dsn})
				dbOccupied = perr != nil || occupied
			}

			// AUTHORITY, asked here because everything after this point writes.
			//
			// Position is the whole finding (dr_preflight.go): the store's boot guard
			// asks the same privilege question and refuses correctly, but boot runs
			// AFTER pg_restore, so its refusal arrives with the estate already
			// written. Here the target database and the data dir are still untouched
			// — no custody installed, nothing preserved, no bundle extracted — so a
			// refusal costs an operator a re-run and nothing else.
			//
			// It goes AFTER the declaration gate on purpose. That gate is the
			// operator's INTENT ("this restore replaces an estate: name yourself and
			// say why"), it is fail-closed on an unreadable target, and it is already
			// reviewed; putting a privilege check in front of it would change which
			// refusal an operator sees for a live target and would answer a question
			// nobody had asked yet.
			if err := preflightPostgresDR(cmd.Context(), sf, "restore"); err != nil {
				return err
			}

			scr, err := drRestoreScratch(cmd.Context(), "olivares-dr-restore-", drFileBytes(in), sf.dataDir)
			if err != nil {
				return err
			}
			defer scr.Remove()
			work := scr.Dir
			m, kek, err := openAndCheckBundle(in, work)
			if err != nil {
				return err
			}
			if m.EngineKind != sf.engineKind {
				return fmt.Errorf("bundle engine is %q but --engine is %q; restore to the matching engine", m.EngineKind, sf.engineKind)
			}
			cipher, err := kf.restoreCipher(kek)
			if err != nil {
				return err
			}
			if err := dr.CheckImportCompatibility(m, version); err != nil {
				return err
			}
			if err := dr.VerifyBundleIntegrity(work, m, kek, cipher, allowLegacyUnsigned); err != nil {
				return err
			}
			if w := m.UnsealedSnapshotWarning(); w != "" {
				drNote(cmd, "warning: "+w)
			}
			// What becomes of the license (dr_license.go), said once every check has passed and before
			// anything is written, so a restore refused by a check never promised it.
			licensePlan := planLicenseRestore(m, sf.dataDir)
			// A store the census declares here, or a file of the server's own, that the bundle neither
			// carries nor names as left out: a bundle taken by a version that did not carry it.
			// Said before anything is written; the rest restores as it is.
			for _, line := range drNotCarried(m, sf.dataDir) {
				drNote(cmd, "warning: "+line)
			}
			licenseLast := func() {
				applied, _, failed := licensePlan.apply(work, sf.dataDir, cipher)
				if line := licensePlan.after(sf.dataDir, applied, failed, thisEdition.name != "community", osGetenv); line != "" {
					drNote(cmd, line)
				}
			}
			// Authentication is necessary, but it does not make operational
			// coordination restorable data. Even the legacy exception passes this
			// classifier before preservation, custody installation or import.
			payload, err := classifyDRPayload(cmd.Context(), m.EngineKind, m.Store.Method, filepath.Join(work, m.Store.File), pgRestorePath)
			if err != nil {
				return err
			}
			if payload != nil && (payload.sum != m.Store.SHA256 || payload.size != m.Store.SizeBytes) {
				return fmt.Errorf("store payload changed after bundle authentication")
			}
			if err := payload.unchanged(); err != nil {
				return err
			}
			// The files the bundle carries are placed before anything is written: a
			// destination that already holds files is refused here, not after the store
			// has been replaced.
			// What the restore needs outside the data directory is settled here too: a folder
			// this account cannot make, a label it cannot give (dr_restore_plan.go). Both are
			// settled before the identity check below reads the store, so a refusal here leaves the
			// data directory as it found it.
			treeTargets, err := dr.PlanTreeRestore(m, sf.dataDir, filesRoot, force, inPlace)
			var unwritable *dr.UnwritableFoldersError
			if err != nil && !errors.As(err, &unwritable) {
				return err
			}
			// This run's name for what it sets aside, *.pre-restore-<ts>. A file it replaces in a
			// folder is kept beside it the same way until the restore completes, so a restore that
			// fails part way puts it back (dr_restore_undo.go); the room check counts it.
			ts := time.Now().UTC().Format("20060102-150405")
			for i := range treeTargets {
				treeTargets[i].Keep = ".pre-restore-" + ts
			}
			// A missing mount first: a folder that cannot be made there would otherwise be named
			// with the commands that make it on the disk underneath.
			if err := planRestoreWrites(sf, m, treeTargets, inPlace, force, func(line string) { drNote(cmd, line) }); err != nil {
				return err
			}
			if err := planRestoreOutside(sf.dataDir, treeTargets, unwritable); err != nil {
				return err
			}
			// The data directory as this restore finds it, taken before anything here opens
			// its store: a SQLite restore that fails once it has written puts it back.
			var before restoreBefore
			if store.Engine(sf.engineKind) == store.EngineSQLite {
				storeFile := sf.dsn
				if inPlace {
					storeFile = ""
				}
				if before, err = takeRestoreBefore(sf.dataDir, storeFile); err != nil {
					return err
				}
			}
			// The identity of the server that took the backup, asked before anything is
			// written, so that a refusal changes nothing (dr_environment.go).
			bundleEnv, err := drBundleEnvironment(work, m, cipher)
			if err != nil {
				return err
			}
			if err := checkRestoreEnvironment(cmd.Context(), sf, bundleEnv); err != nil {
				return err
			}
			if err := checkRestoreAuditKey(m); err != nil {
				return err
			}
			drRestorePlanned()

			// Every tree gives the entries the engine owned where the backup was taken to the
			// account, whatever its numeric ids on this machine, the registered folders outside
			// the data directory too (dr_restore_source.go); the entries the backup recorded as
			// root's or another account's stay theirs.
			uid, gid, ok := handover.Account()
			if owners, err = giveRestoredTrees(cipher, work, m, sf.dataDir, treeTargets, uid, gid, ok); err != nil {
				return err
			}
			restoreFiles := func(ts string) error {
				var err error
				restoredTrees, err = restoreTreeFiles(cmd, cipher, work, treeTargets, inPlace, ts)
				handover.Keep(restoredTrees.RootOwned...)
				if line := owners.note(restoredTrees); line != "" && err == nil {
					drNote(cmd, line)
				}
				restoredOutside = restoredFoldersOutside(treeTargets, sf.dataDir)
				return err
			}

			var inventoryDSN string
			if superuserDSN != "" && !strings.HasPrefix(superuserDSN, "file:") && !strings.HasPrefix(superuserDSN, "env:") {
				return fmt.Errorf("--superuser-dsn requires a file: or env: reference; keep the credential out of command arguments")
			}
			if superuserDSN != "" && (sf.engineKind != "postgres" || m.Store.Method != dr.MethodPgDump) {
				return fmt.Errorf("--superuser-dsn is only supported for logical PostgreSQL restore")
			}
			if payload != nil && payload.inventory {
				if superuserDSN == "" {
					return fmt.Errorf("this backup contains the isolated directory inventory; restore requires --superuser-dsn file:/env: reference to a DBA connection on the target database")
				}
				inventoryDSN, err = resolveDSNRef(cmd.Context(), "--superuser-dsn", superuserDSN, osGetenv)
				if err != nil {
					return err
				}
				if err := coreengine.CheckPostgresInventoryRestoreAuthority(cmd.Context(), store.Config{Engine: store.EnginePostgres, DSN: sf.dsn, OwnerDSN: sf.ownerDSN}, inventoryDSN); err != nil {
					return superuserDSNRefusal(sf.dsn, err)
				}
			}

			if line := licensePlan.before(); line != "" {
				drNote(cmd, line)
			}

			// --in-place: replace a LIVE data dir SAFELY. Stage the restore, verify the
			// staged ledger BEFORE touching production, auto-preserve the current
			// store/keys, then promote atomically. A failed verify leaves the live data
			// dir untouched. (SQLite only; Postgres restores into a live DB via pg_restore.)
			if inPlace {
				if store.Engine(sf.engineKind) != store.EngineSQLite {
					return fmt.Errorf("--in-place is supported for the sqlite engine only (postgres restores into a live DB with pg_restore; see docs/DR-RUNBOOK.md)")
				}
				if m.Store.Method == dr.MethodPITR {
					return fmt.Errorf("--in-place does not apply to a PITR companion bundle")
				}
				putBack := func(cause error) error {
					changed, uerr := before.putBack(ts, restoredTrees)
					if !changed && uerr == nil {
						return cause
					}
					wrote = true
					restoredOutside = nil
					if uerr == nil {
						restoredTrees = dr.TreeRestoreReport{}
					}
					return restoreUndone(cause, uerr, sf.dataDir, ts)
				}
				if err := restoreInPlaceSQLite(cmd.Context(), cmd, work, sf.dataDir, m, cipher, ts,
					declaredRestore{required: replaces, decl: decl, bundle: in, verdict: why}, payload, treeTargets...); err != nil {
					return putBack(err)
				}
				wrote = true
				if err := restoreFiles(ts); err != nil {
					return putBack(err)
				}
				if err := markRestoredHomes(sf.dataDir, treeTargets); err != nil {
					return putBack(fmt.Errorf("the store and files were restored but the record that moves the sessions' homes to this data directory could not be written: %w", err))
				}
				commitRestoredTrees(cmd, restoredTrees, ts)
				drNotIncludedNote(cmd, m)
				drEnvironmentNote(cmd, bundleEnv)
				licenseLast()
				if err := dr.ClearRestoreInProgress(sf.dataDir); err != nil {
					return fmt.Errorf("clear %s after restore completed: %w", dr.RestoreInProgressMarker, err)
				}
				return nil
			}

			// 0) Everything below this point is destructive and IRREVERSIBLE, and the
			// declaration is only sealed at the very end — so a failure in between
			// (a full audit spool in block mode is the measured one) ends with the
			// estate replaced and no record of it. The staged discipline that makes
			// --in-place safe cannot be lifted here; what CAN be is the loss. Take the
			// same automatic pre-restore copy --in-place takes, so the previous state
			// stays recoverable (the P2 of the sol-max contrast).
			//
			// Gated on --force because the guards below are what refuse an
			// unintentional overwrite: preserving first would move the very files
			// those guards test for, and a safety copy must not disable a refusal.
			// With --force the operator has already said "overwrite", so the only
			// question left is whether the old bytes survive it.
			// Asked before anything below writes the data dir: for an older bundle it
			// is what tells the source's own sealer keys from another installation's.
			// The safety copy of a database about to be replaced is taken BEFORE the keys
			// are touched, so a failure here leaves the data dir exactly as it was.
			// What the restore writes in the data directory before its store is in place, noted before
			// the first write: a restore that stops before then takes it back (dr_restore_undo.go).
			writes := noteRestoreWrites(sf.dataDir, m, restoreStorePath(sf.engineKind, sf.dsn, sf.dataDir))
			replaceDB := dbOccupied && m.Store.Method != dr.MethodPITR
			var safety string
			if replaceDB {
				ts := time.Now().UTC().Format("20060102-150405")
				var serr error
				if safety, serr = safetyDumpPostgres(cmd.Context(), sf, pgDumpPath, sf.dataDir, ts); serr != nil {
					return serr
				}
				wrote = true
			}
			same := dr.SameInstallation(sf.dataDir, m)
			// A SQLite restore that fails once it has written puts the state before it back.
			// A PostgreSQL store is replaced in one transaction by pg_restore, and its safety
			// copy is the pg_dump named above: what follows a failure there is unchanged.
			sqlite := store.Engine(sf.engineKind) == store.EngineSQLite
			closeEng := func() {}
			putBack := func(cause error) error {
				if !sqlite {
					return cause
				}
				closeEng()
				changed, uerr := before.putBack(ts, restoredTrees)
				if !changed && uerr == nil {
					return cause
				}
				// The folders it wrote are given back, not labeled for the engine.
				restoredOutside = nil
				if uerr == nil {
					restoredTrees = dr.TreeRestoreReport{}
				}
				return restoreUndone(cause, uerr, sf.dataDir, ts)
			}
			var preserved map[string]string
			interrupted := dr.CheckRestoreInProgress(sf.dataDir)
			if !force && interrupted != nil {
				return interrupted
			}
			if replaces && force {
				wrote = true
				if err := dr.MarkRestoreInProgress(sf.dataDir, filepath.Base(in)); err != nil {
					return putBack(err)
				}
				var perr error
				preserved, perr = preserveCurrent(sf.dataDir, m, ts)
				if perr != nil {
					rerr := rollbackPreserved(preserved)
					if rerr == nil && interrupted == nil {
						rerr = dr.ClearRestoreInProgress(sf.dataDir)
					}
					return putBack(fmt.Errorf("preserve the state this restore would overwrite: %w", errors.Join(perr, rerr)))
				}
				if len(preserved) > 0 {
					drNote(cmd, preservedNote(sf.dataDir, ts, movedAside(preserved)))
				}
			}

			// undoIfTheStoreWasNeverTouched puts the preserved custody back. It is only
			// ever called BEFORE the store is in place (a copy a full disk cut short is
			// not the store: the previous one is still aside), which is what makes it
			// safe: rolling keys back after the store was replaced would leave custody
			// that does not match the estate, which is worse than either end state.
			//
			// It exists because the keys are installed FIRST and the store second, so a
			// store restore that fails — most sharply a pg_restore that conflicts and
			// rolls its own transaction back — used to leave the live estate running on
			// the BUNDLE's signing keys, with no rollback and no sealed record. The
			// database was untouched and the custody was silently replaced (the
			// contrast's B-03).
			//
			// What this restore wrote before the store (the keys, the markers, the data directory's VCS
			// exclusion, a store copy a full disk cut short) is taken back first, so a refused restore
			// leaves the target as it found it.
			undoIfTheStoreWasNeverTouched := func(err error) error {
				err = restoreDiskFull(sf.dataDir, m, err)
				if sqlite {
					return putBack(err)
				}
				// The previous files first: the marker is the last thing takeBack removes, and it
				// stays if one of them could not be put back, so no server starts without its keys.
				if rerr := rollbackPreserved(preserved); rerr != nil {
					return fmt.Errorf("%w; the store was NOT touched, but the previous signing keys could not all be put back: %w; they are kept as *.pre-restore-%s in %s", err, rerr, ts, sf.dataDir)
				}
				tookBack := writes.takeBack()
				if len(preserved) == 0 {
					if tookBack {
						return fmt.Errorf("%w; nothing was restored: what this restore had written was taken back, and the data directory is as it was", err)
					}
					return err
				}
				return fmt.Errorf("%w; the store was NOT touched, so the previous signing keys were put back", err)
			}

			// The store's destination is checked BEFORE the first key or marker is written:
			// a restore without --force into a data directory that already holds a database
			// used to install the bundle's keys and its markers there and only then refuse,
			// leaving the refused target changed.
			sqliteDest := ""
			switch store.Engine(sf.engineKind) {
			case store.EngineSQLite:
				if m.Store.Method == dr.MethodPITR {
					return undoIfTheStoreWasNeverTouched(fmt.Errorf("PITR companion bundle is for the Postgres engine, not sqlite"))
				}
				sqliteDest = sf.dsn
				if sqliteDest == "" {
					sqliteDest = filepath.Join(sf.dataDir, "olivares.db")
				}
				if _, err := statRestoreStore(sqliteDest, sf.dataDir); err == nil && !force {
					return undoIfTheStoreWasNeverTouched(fmt.Errorf("%s already exists; restore into an empty data dir or pass --force", sqliteDest))
				}
				// A write-ahead log or shared memory left beside the destination belongs
				// to another database, and SQLite replays it into the restored one at
				// the next open. --force moves the data directory's aside with its
				// database (preserveCurrent); any other is refused before the write.
				for _, side := range []string{"-wal", "-shm", "-journal"} {
					if _, err := os.Lstat(sqliteDest + side); err == nil {
						return undoIfTheStoreWasNeverTouched(fmt.Errorf("%s%s is beside where the restore writes the database: it belongs to another database and would be replayed into the restored one; stop the engine that wrote it and move it away (or restore with --force into the data directory, which keeps it aside as *.pre-restore-*), then run this command again; the store was not written", sqliteDest, side))
					}
				}
			case store.EnginePostgres:
				if sf.dsn == "" {
					return undoIfTheStoreWasNeverTouched(fmt.Errorf("--dsn is required for a Postgres restore"))
				}
			}

			// 1) Mark restore in progress (so a crash or SIGKILL mid-way refuses subsequent
			// `olivares serve` on a half-written data directory) and restore the signing keys
			// under custody (fail-closed on overwrite; every destination is checked before the
			// first one is written).
			wrote = true
			if err := dr.MarkRestoreInProgress(sf.dataDir, filepath.Base(in)); err != nil {
				return undoIfTheStoreWasNeverTouched(err)
			}
			if err := restoreKeys(work, sf.dataDir, m, cipher, force); err != nil {
				return undoIfTheStoreWasNeverTouched(err)
			}
			if err := payload.unchanged(); err != nil {
				return undoIfTheStoreWasNeverTouched(err)
			}
			// Before the store is replaced: should this run end before its replay, the
			// next serve boot applies the erasures again before it opens the service.
			if err := dr.MarkErasureReplay(sf.dataDir); err != nil {
				return undoIfTheStoreWasNeverTouched(err)
			}
			// And the sessions it brings back start stopped, never resumed by themselves.
			if err := dr.MarkRestoredSessions(sf.dataDir); err != nil {
				return undoIfTheStoreWasNeverTouched(err)
			}
			// 2) Restore the store snapshot. A PITR companion bundle carries no store
			// bytes — the operator recovered Postgres out of band via WAL replay — so
			// we skip straight to the continuity verification against that live store.
			if m.Store.Method == dr.MethodPITR {
				fmt.Fprintln(cmd.OutOrStdout(), "PITR companion bundle: keys restored; verifying against the out-of-band-recovered store…")
			}
			switch store.Engine(sf.engineKind) {
			case store.EngineSQLite:
				before.storeWritten = true
				copyStore := dr.CopyFile
				if dataowner.Inside(sqliteDest, sf.dataDir) {
					copyStore = dr.CopyFileNoFollow
				}
				if err := copyStore(filepath.Join(work, m.Store.File), sqliteDest); err != nil {
					// The previous store, if any, is still aside: the copy is not the store yet.
					return undoIfTheStoreWasNeverTouched(restoreDiskFull(filepath.Dir(sqliteDest), m, err))
				}
			case store.EnginePostgres:
				if m.Store.Method != dr.MethodPITR {
					// THE OWNER RUNS THE RESTORE WHEN THERE IS ONE, and this line used
					// to be sf.dsn unconditionally. Two things follow from the change,
					// and both were measured: the app role in the split has no CREATE,
					// so as it pg_restore cannot create the first function and the
					// restore dies whole; and the objects a restore creates are owned by
					// the role that created them, so restoring as the owner is what
					// reproduces the SOURCE's ownership and therefore the source's
					// append-only ACL posture. drDDLDSN is the single place that
					// fallback is written, so the pre-flight judged THE SAME RESOLVED
					// DSN this line hands pg_restore.
					//
					// ⛔ THE SAME DSN, NOT THE SAME SESSION, and an earlier version of
					// this comment said "cannot diverge". pg_restore is a separate
					// process that dials again; the pre-flight's connection is closed by
					// then. Under a balancer free to answer that dial with another
					// backend, nothing here re-checks it. What the pre-flight rules out
					// is a static misconfiguration — the wrong credential, the wrong
					// database, a read-only or standby target — vetted on one DSN and
					// used on another. Binding the check to the session that performs
					// the write is a different design and is not attempted here.
					//
					// It is never the admin DSN: that role is the read-only cross-tenant
					// reader, and the preflight refuses a run that points a write here.
					//
					// No test seam here, deliberately: the property is not "which string
					// was passed" but "which role created the objects", and that is only
					// observable in the catalog of a real server. The round-trip cell
					// asserts pg_get_userbyid(relowner) on every restored table, which is
					// what kills the mutant that puts sf.dsn back.
					//
					// replaces && force is the operator saying "overwrite" about a target
					// that holds an estate (and having declared who and why, above). That
					// is the one case where pg_restore drops what the dump replaces; every
					// other restore meets an occupied target with a whole-transaction
					// failure, as before.
					restoreCtx, stopRestoreSignals := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
					err := runPgRestoreInto(restoreCtx, pgRestorePath, drDDLDSN(sf), filepath.Join(work, m.Store.File), replaceDB)
					stopRestoreSignals()
					if err != nil {
						if safety != "" {
							// Kept, not removed: a failure of the client does not prove the
							// server rolled back (a dropped connection at COMMIT, a killed
							// pg_restore), and this copy is then the only one of the old estate.
							err = fmt.Errorf("%w; the safety copy of the database taken before the replacement is kept as %s: remove it once you have confirmed the database is unchanged", err, safety)
						}
						// When the server outcome is unknown (connection dropped at COMMIT or
						// interrupted mid-restore), do not put the previous signing keys back
						// behind a database that may already have committed.
						if errors.Is(err, errPgRestoreOutcomeUnknown) {
							return err
						}
						// --single-transaction means no object and no row of the backup
						// reached the database, so the estate is exactly where it was —
						// EXCEPT for the custody this command already replaced.
						return undoIfTheStoreWasNeverTouched(err)
					}
					if safety != "" {
						drNote(cmd, fmt.Sprintf("previous database preserved as %s (a pg_dump, mode 0600; remove it once satisfied)", safety))
					}
					if err := restorePostgresAuthority(cmd.Context(), sf, inventoryDSN); err != nil {
						return err
					}
				}
			default:
				return fmt.Errorf("unknown --engine %q", sf.engineKind)
			}

			// 3) Boot the restored store and PROVE continuity before returning.
			eng, err := drBoot(cmd.Context(), sf)
			if err != nil {
				return putBack(fmt.Errorf("boot restored store: %w", err))
			}
			var closeOnce sync.Once
			closeEng = func() { closeOnce.Do(func() { _ = eng.Close() }) }
			defer closeEng()
			cpv, err := eng.signer.CheckpointVerifier(cmd.Context())
			if err != nil {
				return putBack(err)
			}
			rep, err := dr.RestoreVerify(cmd.Context(), eng.store, m, eng.signer.PublicKey(), cpv, eng.signer.PriorKeys()...)
			if err != nil {
				return putBack(err)
			}
			if err := printReport(cmd, rep); err != nil {
				return putBack(err)
			}
			if !rep.OK {
				return putBack(fmt.Errorf("restore is NOT ledger-continuity-safe: %s", strings.Join(rep.Problems, "; ")))
			}
			keyRetired, err := retiredRestoreKey(cmd.Context(), eng, sf.dataDir, replaces)
			if err != nil {
				return putBack(err)
			}
			// After the continuity verification, which compares the tip with the
			// manifest, and before the declaration, which is sealed into what this
			// restore leaves. With a retired key the marker stays for the next start.
			if keyRetired {
				drNote(cmd, retiredRestoreKeyNote)
			} else if err := replayErasures(cmd.Context(), eng.erasureRecords, sf.dataDir, func(line string) {
				drNote(cmd, line)
			}); err != nil {
				return putBack(err)
			}
			// Setup is what the backed-up server had: a store with an administrator retires
			// the token the replacement machine minted at its own first start.
			holdsAccount, err := restoredStoreHoldsAccount(cmd.Context(), eng.store)
			if err != nil {
				return putBack(fmt.Errorf("read the restored store's accounts: %w", err))
			}
			setupToken, err := restoreSetupToken(sf.dataDir, holdsAccount, true)
			if err != nil {
				return putBack(err)
			}
			drNote(cmd, setupTokenNote(setupToken, sf.dataDir))
			// Seal the declaration into the estate that now exists. It goes AFTER the
			// continuity verification so it never perturbs the tip the verifier
			// compares against the manifest, and it goes into the RESTORED store
			// because anything written before promotion is overwritten by the
			// promotion itself.
			if replaces {
				if err := sealRestoreDeclaration(cmd.Context(), cmd, eng.store, decl, restoreEvidence{
					engine: sf.engineKind, bundle: filepath.Base(in), takenAt: m.CreatedAt,
					targetVerdict: why, preservedAs: movedAside(preserved), setupToken: setupToken,
				}); err != nil {
					if sqlite {
						return putBack(err)
					}
					if len(preserved) > 0 {
						return fmt.Errorf("%w. The state this replaced is still on disk as *.pre-restore-* in %s, "+
							"so this is recoverable — do not delete those files until the record exists", err, sf.dataDir)
					}
					return err
				}
			}
			if err := restoreFiles(""); err != nil {
				return putBack(err)
			}
			if err := relocateRestoredActivation(cmd.Context(), newProductSettings(eng.store, sf.dataDir), treeTargets, keyRetired); err != nil {
				return putBack(fmt.Errorf("the store and files were restored but their activation could not be refreshed: %w", err))
			}
			if err := markRestoredHomes(sf.dataDir, treeTargets); err != nil {
				return putBack(fmt.Errorf("the store and files were restored but the record that moves the sessions' homes to this data directory could not be written: %w", err))
			}
			commitRestoredTrees(cmd, restoredTrees, ts)
			drNote(cmd, restoreCustodyNote("restore verified", m, sf.dataDir, same))
			drTLSNote(cmd, m, sf.dataDir)
			drNotIncludedNote(cmd, m)
			drEnvironmentNote(cmd, bundleEnv)
			licenseLast()
			if err := dr.ClearRestoreInProgress(sf.dataDir); err != nil {
				return fmt.Errorf("clear %s after restore completed: %w", dr.RestoreInProgressMarker, err)
			}
			return nil
		},
	}
	addDRStoreFlags(cmd, &sf)
	addKEKFlags(cmd, &kf)
	addRestoreDeclarationFlags(cmd, &decl)
	cmd.Flags().StringVar(&in, "in", "", "DR bundle to restore (required)")
	cmd.Flags().StringVar(&folder, "folder", "", "restore only one registered folder (by ref, tree ID, or registered path) atomically without touching the store, signing keys, or other workspaces")
	cmd.Flags().StringVar(&filesRoot, "files-root", "", "restore the registered folders under this directory (one subdirectory each) instead of their registered paths, for a new host")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite existing keys / store file in the data dir. Postgres: also replace the objects of an occupied target database, in one transaction (needs --operator and --reason; without it an occupied target is refused)")
	cmd.Flags().BoolVar(&inPlace, "in-place", false, "replace a LIVE data dir safely: stage + verify BEFORE promoting, auto-preserving the current store/keys as *.pre-restore-<ts> (sqlite only)")
	cmd.Flags().BoolVar(&allowLegacyUnsigned, "allow-legacy-unsigned", false, "accept a separately authenticated bundle without the keyed manifest signature (migration exception)")
	cmd.Flags().StringVar(&pgRestorePath, "pg-restore", "pg_restore", "pg_restore executable (Postgres engine only)")
	cmd.Flags().StringVar(&pgDumpPath, "pg-dump", "pg_dump", "pg_dump executable for the safety copy taken before --force replaces an occupied Postgres database (needs --admin-dsn)")
	cmd.Flags().StringVar(&superuserDSN, "superuser-dsn", "", "Postgres logical restore only: explicit DBA connection to the target database, used solely to restore isolated directory inventory authority; accepts a file:/env: reference")
	_ = cmd.MarkFlagRequired("in")
	return cmd
}

func drVerifyCmd() *cobra.Command {
	var kf kekFlags
	var in string
	var allowLegacyUnsigned bool
	var scratchDSN, pgRestorePath string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "verify",
		Short:       "Test a DR bundle WITHOUT touching the live data dir (the DR drill)",
		Long: "verify extracts a bundle to a throwaway location, decrypts its keys and restores +\n" +
			"verifies the full chain there, so you can prove a backup is restorable on a\n" +
			"cadence (docs/DR-RUNBOOK.md) without disturbing production. For SQLite the\n" +
			"throwaway location is a directory. For PostgreSQL it is a throwaway database with\n" +
			"its own roles, created and removed through --scratch-dsn; without it a PostgreSQL\n" +
			"bundle is checked for its digest and keys only, and the output says so.",
		Example: "  olivares dr verify --in /srv/backups/olivares-2026-07-14.drbundle --passphrase-file /run/secrets/dr-passphrase\n" +
			"  olivares dr verify --in /srv/backups/olivares-pg.drbundle --passphrase-file /run/secrets/dr-passphrase --scratch-dsn file:/run/secrets/scratch.dsn",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkCMEKInstall(""); err != nil {
				return err
			}
			if in == "" {
				return fmt.Errorf("--in is required")
			}
			scr, err := drScratch(cmd.Context(), "olivares-dr-verify-", drFileBytes(in), "")
			if err != nil {
				return err
			}
			defer scr.Remove()
			work := scr.Dir
			m, cipher, err := openVerifiedBundle(in, work, kf, allowLegacyUnsigned)
			if err != nil {
				return err
			}
			for _, line := range drNotCarried(m, "") {
				drNote(cmd, "warning: "+line)
			}
			if w := m.UnsealedSnapshotWarning(); w != "" {
				drNote(cmd, "warning: "+w)
			}
			if m.Store.Method == dr.MethodPITR {
				// A PITR companion carries no store bytes; verifying its chain needs the
				// out-of-band-recovered Postgres, so here we prove only that the bundle is
				// intact and the keys decrypt.
				if _, _, derr := decryptAllKeys(work, m, cipher); derr != nil {
					return derr
				}
				drNote(cmd, "PITR companion bundle: integrity OK (keys decrypt). Full chain verification requires the out-of-band-recovered Postgres (see docs/DR-RUNBOOK.md).")
				return printManifest(cmd, m)
			}
			if m.EngineKind != string(store.EngineSQLite) {
				// A Postgres chain check needs a scratch Postgres. Without one we prove
				// the bundle is intact and the keys decrypt, say what was not checked,
				// and surface the manifest.
				if _, _, err := decryptAllKeys(work, m, cipher); err != nil {
					return err
				}
				if scratchDSN == "" {
					drNote(cmd, "bundle integrity OK (digest + keys decrypt). The ledger was NOT restored or re-verified: pass --scratch-dsn (a file:/env: reference to a superuser maintenance DSN of the server) to restore the bundle into a throwaway database and verify the chain there (docs/DR-RUNBOOK.md).")
					return printManifest(cmd, m)
				}
				// An interrupt cancels the restore and lets the drop below run.
				if err := checkRestoreAuditKey(m); err != nil {
					return err
				}
				ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
				defer stop()
				maintenance, err := resolveScratchDSN(ctx, "--scratch-dsn", scratchDSN)
				if err != nil {
					return err
				}
				payload, err := classifyDRPayload(ctx, m.EngineKind, m.Store.Method, filepath.Join(work, m.Store.File), pgRestorePath)
				if err != nil {
					return err
				}
				if payload.sum != m.Store.SHA256 || payload.size != m.Store.SizeBytes {
					return fmt.Errorf("store payload changed after bundle authentication")
				}
				scratch, err := provisionScratchPostgres(ctx, maintenance)
				if err != nil {
					return err
				}
				rep, err := restoreVerifyScratch(ctx, work, m, cipher, scratch, pgRestorePath, payload)
				// The throwaway database goes whatever the verdict was; a leftover is an
				// error of its own, never silent.
				if dropErr := scratch.drop(ctx); dropErr != nil {
					err = errors.Join(err, dropErr)
				}
				if err != nil {
					return err
				}
				if err := printReport(cmd, rep); err != nil {
					return err
				}
				if !rep.OK {
					return fmt.Errorf("DR drill FAILED: bundle is not restorable to a safe ledger: %s", strings.Join(rep.Problems, "; "))
				}
				if err := drUnknownContentVerdict(m); err != nil {
					return err
				}
				drNote(cmd, "DR drill PASSED: bundle restores to a continuity-safe ledger")
				return nil
			}
			if err := checkRestoreAuditKey(m); err != nil {
				return err
			}
			rep, err := verifySQLiteBundle(cmd.Context(), work, m, cipher)
			if err != nil {
				return err
			}
			if err := printReport(cmd, rep); err != nil {
				return err
			}
			if !rep.OK {
				return fmt.Errorf("DR drill FAILED: bundle is not restorable to a safe ledger: %s", strings.Join(rep.Problems, "; "))
			}
			if err := drUnknownContentVerdict(m); err != nil {
				return err
			}
			drNote(cmd, "DR drill PASSED: bundle restores to a continuity-safe ledger")
			return nil
		},
	}
	addKEKFlags(cmd, &kf)
	cmd.Flags().StringVar(&in, "in", "", "DR bundle to verify (required)")
	cmd.Flags().BoolVar(&allowLegacyUnsigned, "allow-legacy-unsigned", false, "accept a separately authenticated bundle without the keyed manifest signature (migration exception)")
	cmd.Flags().StringVar(&scratchDSN, "scratch-dsn", "", "PostgreSQL bundle only: a superuser maintenance DSN of the server (the role olivares setup uses), where a throwaway database and roles are created and dropped and the tenant inventory is restored, to restore the bundle there and verify the full chain; accepts a file:/env: reference only")
	cmd.Flags().StringVar(&pgRestorePath, "pg-restore", "pg_restore", "pg_restore executable (PostgreSQL bundle with --scratch-dsn only)")
	_ = cmd.MarkFlagRequired("in")
	return cmd
}

// openVerifiedBundle extracts the bundle at in under work, opens its cipher with
// the operator's KEK and authenticates it: the steps every bundle test starts with.
func openVerifiedBundle(in, work string, kf kekFlags, allowLegacyUnsigned bool) (*dr.Manifest, *dr.KeyCipher, error) {
	m, kek, err := openAndCheckBundle(in, work)
	if err != nil {
		return nil, nil, err
	}
	cipher, err := kf.restoreCipher(kek)
	if err != nil {
		return nil, nil, err
	}
	if err := dr.CheckImportCompatibility(m, version); err != nil {
		return nil, nil, err
	}
	if err := dr.VerifyBundleIntegrity(work, m, kek, cipher, allowLegacyUnsigned); err != nil {
		return nil, nil, err
	}
	return m, cipher, nil
}

// verifySQLiteBundle restores an authenticated SQLite bundle into a throwaway
// directory under work and re-verifies its ledger there. It starts no engine and
// opens no network connection: the snapshot is only read.
func verifySQLiteBundle(ctx context.Context, work string, m *dr.Manifest, cipher *dr.KeyCipher) (*dr.RestoreReport, error) {
	payload, err := classifyDRPayload(ctx, m.EngineKind, m.Store.Method, filepath.Join(work, m.Store.File), "")
	if err != nil {
		return nil, err
	}
	if payload.sum != m.Store.SHA256 || payload.size != m.Store.SizeBytes {
		return nil, fmt.Errorf("store payload changed after bundle authentication")
	}
	// The store is copied once more, into the throwaway directory: the bundle unpacked in work
	// already took its room.
	if err := drScratchRoom(work, uint64(max(m.Store.SizeBytes, 0))); err != nil {
		return nil, err
	}
	vdir, err := os.MkdirTemp(work, "scratch-")
	if err != nil {
		return nil, err
	}
	if err := restoreKeys(work, vdir, m, cipher, true); err != nil {
		return nil, err
	}
	if err := payload.unchanged(); err != nil {
		return nil, err
	}
	if err := dr.CopyFile(filepath.Join(work, m.Store.File), filepath.Join(vdir, "olivares.db")); err != nil {
		return nil, err
	}
	eng, err := drReadBoot(ctx, vdir, filepath.Join(vdir, "olivares.db"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = eng.Close() }()
	cpv, err := eng.signer.CheckpointVerifier(ctx)
	if err != nil {
		return nil, err
	}
	rep, err := dr.RestoreVerifyFromReader(ctx, eng.ledger, m, eng.signer.PublicKey(), cpv, eng.signer.PriorKeys()...)
	if err != nil {
		return nil, err
	}
	return rep, nil
}

func drInspectCmd() *cobra.Command {
	var in string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "inspect",
		Short:       "Print a DR bundle's manifest (no KEK needed; no secrets shown)",
		Long:        "inspect reads and prints a DR bundle's non-secret manifest without requiring or decrypting its KEK-protected signing keys.",
		Example:     "  olivares dr inspect --in /srv/backups/olivares-2026-07-14.drbundle",
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if in == "" {
				return fmt.Errorf("--in is required")
			}
			f, err := os.Open(in)
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			// The whole bundle is read and checked as a restore extracts it, and nothing
			// is written: inspect needs no scratch folder.
			m, err := dr.ReadBundleManifest(f, true)
			if err != nil {
				return err
			}
			if w := m.UnsealedSnapshotWarning(); w != "" {
				drNote(cmd, "warning: "+w)
			}
			if line := m.NotIncludedLine(); line != "" {
				drNote(cmd, line)
			}
			return printManifest(cmd, m)
		},
	}
	cmd.Flags().StringVar(&in, "in", "", "DR bundle to inspect (required)")
	_ = cmd.MarkFlagRequired("in")
	return cmd
}

// --- shared helpers ---------------------------------------------------------

// validatePITRRef rejects a PITR pointer that looks like a filesystem path
// escape. The value is metadata (a pointer to an external WAL archive), never used
// as a path on restore, but keeping it inert defends a future consumer and an
// operator from a surprising manifest. Control characters are also rejected.
func validatePITRRef(ref string) error {
	if strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "../") || strings.Contains(ref, "/../") || ref == ".." {
		return fmt.Errorf("--pitr-ref must be a pointer (e.g. a URI), not a filesystem path: %q", ref)
	}
	for _, r := range ref {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("--pitr-ref contains a control character")
		}
	}
	return nil
}

// resolveDataDir returns d, or the engine's default when d is empty. It returns
// an error rather than a guess: since the default is a per-user directory,
// and the one location that is never an acceptable fallback is the working
// directory the operator happened to be standing in (see defaultDataDir).
func resolveDataDir(d string) (string, error) {
	if err := checkCMEKInstall(d); err != nil {
		return "", err
	}
	return resolveExistingDataDir(d)
}

// superuserDSNRefusal is the refusal of a --superuser-dsn that cannot restore the
// bundle's directory inventory: a role that is not a superuser, or a connection to
// another database than the one the restore writes. It says what the connection must
// be; err, the check's own words, follows as the cause.
func superuserDSNRefusal(appDSN string, err error) error {
	c, perr := pgx.ParseConfig(appDSN)
	if perr != nil || c.Database == "" {
		return fmt.Errorf("--superuser-dsn must connect as a PostgreSQL superuser to the database --dsn names, and the restore run again (%v); nothing was restored", err)
	}
	return fmt.Errorf("--superuser-dsn must connect as a PostgreSQL superuser to database %q, the one --dsn names: give it the superuser connection of setup with /%s in place of /postgres, and run the restore again (%v); nothing was restored", c.Database, c.Database, err)
}

// signingKeyFiles returns installation custody carried by the encrypted bundle.
// TLS material and setup tokens stay outside this set.
func signingKeyFiles(dir string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "*-signing.key"))
	if err != nil {
		return nil, err
	}
	communicationKeys := 0
	for _, name := range []string{memoryPortabilityKeyFile, localCommunicationContentKeyFile, localCommunicationCursorKeyFile} {
		path := filepath.Join(dir, name)
		if _, err := os.Lstat(path); err == nil {
			matches = append(matches, path)
			if name != memoryPortabilityKeyFile {
				communicationKeys++
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	if communicationKeys == 1 {
		return nil, fmt.Errorf("local communication custody is incomplete: restore both content and cursor keyrings before backup")
	}
	return matches, nil
}

// sealerKeyFiles are the AEAD keys the engine mints in the data dir on first boot,
// each with the variable that supplies it instead. What one sealed (provider keys
// and runtime secrets, TOTP seeds, SSO secrets, eventing secrets) opens under no
// other key, so the bundle carries every one the data dir holds.
var sealerKeyFiles = dr.SealerKeyFiles

// custodyKeyFiles is everything the encrypted bundle carries from dir: the
// signing keys, the sealer keys present and the server's TLS files present. A
// sealer key its variable supplies is left out, as the engine ignores the file
// then: a stale file in the bundle would make a restore without the variable claim
// a custody it does not have.
func custodyKeyFiles(dir string) ([]string, error) {
	all, err := signingKeyFiles(dir)
	if err != nil {
		return nil, err
	}
	// A signing key whose variable supplies it is left out the same way: the file is
	// the one the first boot minted, not the key the ledger is signed with.
	held := externallyHeldSigningKeys()
	var files []string
	for _, path := range all {
		if !held[filepath.Base(path)] {
			files = append(files, path)
		}
	}
	for _, k := range sealerKeyFiles {
		if strings.TrimSpace(osGetenv(k.Env)) != "" {
			continue
		}
		path := filepath.Join(dir, k.Name)
		if _, err := os.Lstat(path); err == nil {
			files = append(files, path)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	// The execution-environment identity binds the provider accounts to this server
	// (providerprofiles.go), and a restore is this server moved: it travels sealed with
	// the keys (dr_environment.go). A variable that supplies it leaves the file out, as
	// it does a sealer key's.
	if strings.TrimSpace(osGetenv(envExecutionEnvironmentID)) == "" {
		path := filepath.Join(dir, executionEnvironmentFile)
		if _, err := os.Lstat(path); err == nil {
			files = append(files, path)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	for _, name := range drCustodyStateFiles {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		switch {
		case err == nil && info.Mode().IsRegular():
			files = append(files, path)
		case err != nil && !os.IsNotExist(err):
			return nil, err
		}
	}
	// The certificate the server serves, its own authority, and its own pair kept while a
	// company certificate is served: every browser that reaches the server trusts one of
	// them, and a restore is this server moved (journey 1). Files the deployment names
	// elsewhere (--tls-cert, --tls-key) stay the deployment's. Only a regular file is
	// carried: a name the data directory merely links is not followed, since a backup run
	// as root must not seal whatever the link points at.
	for _, f := range dataDirTLSCustody(dir) {
		info, err := os.Lstat(f.Path)
		switch {
		case err == nil && info.Mode().IsRegular():
			files = append(files, f.Path)
		case err != nil && !os.IsNotExist(err):
			return nil, err
		}
	}
	return files, nil
}

// dataDirTLSCustody are the TLS files the engine keeps in dir when the deployment names
// none (cmd_serve.go: tls.crt and tls.key in the data directory).
func dataDirTLSCustody(dir string) []secure.TLSFile {
	files := secure.TLSCustodyFiles(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"))
	// The ACME settings, account key and credential namespace the server keeps beside that
	// certificate when it renews it by itself (server_acme.go): without them a restored server
	// serves the certificate until it expires and renews nothing.
	for _, name := range acmeCustodyFiles {
		files = append(files, secure.TLSFile{Path: filepath.Join(dir, name)})
	}
	return files
}

// acmeCustodyFiles are the files of the ACME renewal beside the certificate (newServerACME,
// secure.ACMECredentialNamespace).
var acmeCustodyFiles = []string{"acme.json", "acme-account.key", "acme-credential-namespace"}

// upgradeAuditLogFile is the downgrade audit log written by `olivares upgrade --force-rollback`
// (cmd_upgrade.go): operator evidence that a downgrade was deliberate, carried sealed in backups.
const upgradeAuditLogFile = "upgrade-audit.log"

// drCustodyStateFiles are the other files of the data directory the bundle carries sealed, as
// they are: the SFTP listener's host key, so its clients find the same server, the audit
// records an activation command made with the server stopped (activation_release.go), and the
// forced-downgrade audit log (cmd_upgrade.go).
var drCustodyStateFiles = []string{sessionSFTPHostKeyFile, activationAuditJournalFile, activationAuditDrainingFile, upgradeAuditLogFile}

// tlsCustodyFile is the TLS file of the data directory named name, or ok false.
func tlsCustodyFile(name string) (secure.TLSFile, bool) {
	for _, f := range dataDirTLSCustody("") {
		if filepath.Base(f.Path) == name {
			return f, true
		}
	}
	return secure.TLSFile{}, false
}

// bundleCarriesTLS reports whether m carries any of the server's TLS files.
func bundleCarriesTLS(m *dr.Manifest) bool {
	for _, kr := range m.Keys {
		if _, ok := tlsCustodyFile(kr.Name); ok {
			return true
		}
	}
	return false
}

// machineTLSFiles are the TLS files of dataDir that m does not carry: when m carries the
// server's, these are the machine's own, which a restore sets aside so the server's are the
// only ones the next start reads. The ACME files stay with a bundle from before 1.0.6 (no
// edition): it holds the certificate but not what renews it, so setting this server's aside
// left nothing that renews it (drMissingFiles says so).
func machineTLSFiles(dataDir string, m *dr.Manifest) []string {
	carried := map[string]bool{}
	for _, kr := range m.Keys {
		carried[kr.Name] = true
	}
	var names []string
	add := func(path string) {
		name := filepath.Base(path)
		if carried[name] {
			return
		}
		if _, err := os.Lstat(filepath.Join(dataDir, name)); err == nil {
			names = append(names, name)
		}
	}
	for _, f := range dataDirTLSCustody(dataDir) {
		if m.Edition == "" && slices.Contains(acmeCustodyFiles, filepath.Base(f.Path)) {
			continue
		}
		add(f.Path)
	}
	for _, path := range secure.TLSWorkFiles(filepath.Join(dataDir, "tls.crt"), filepath.Join(dataDir, "tls.key")) {
		add(path)
	}
	return names
}

// drTLSNote tells the person restoring, when the bundle carries no TLS files, that the
// restored server serves this machine's own certificate and what brings back the address
// people trust. On STDERR, as every drNote.
func drTLSNote(cmd *cobra.Command, m *dr.Manifest, dataDir string) {
	if bundleCarriesTLS(m) {
		drRestoredAuthorityNote(cmd, dataDir)
		return
	}
	drNote(cmd, "the bundle carries no TLS certificate (the server's was not in its data directory): this server serves "+
		"its own, made for this machine's names. To be reached as before, upload the company certificate again in "+
		"Settings › Server address › Certificate, or have each computer trust this server's authority from its /trust page")
}

// drRestoredAuthorityNote names, after a restore that put the server's own certificate back, the
// names that certificate answers at: those its authority was made for. A machine with other names
// serves it at those, so IT points them at this machine, and every computer that trusted the
// server reaches it as before. A company certificate, or an authority from before the limit,
// names nothing here.
func drRestoredAuthorityNote(cmd *cobra.Command, dataDir string) {
	cert := filepath.Join(dataDir, "tls.crt")
	if _, _, own := secure.LocalCAOfFile(cert); !own {
		return
	}
	names, limited, ok := secure.CAScopeOfFile(cert + ".ca")
	if !ok || !limited || len(names) == 0 {
		return
	}
	drNote(cmd, "the server's own certificate is restored: it answers at "+strings.Join(names, ", ")+
		", the names its authority was made for. Point those names at this machine and every computer that trusted "+
		"the server reaches it as before; to reach it at another name, replace the authority in "+
		"Settings › Server address (each computer then trusts the new one once) or upload the company certificate there")
}

// sealerProbes probes each sealer key in effect in dir, so a restore can check
// the key it runs with against the source's without the bundle carrying it. A
// sealer with no valid key in effect gets an empty probe, which vouches for
// nothing: serve mints or reads every sealer key at boot, so no key here means
// dr backup ran without serve's variable, not that nothing was sealed. Every
// sealer keeps its entry, so such a bundle is never taken for an older one.
func sealerProbes(dir string) []dr.SealerProbe {
	var probes []dr.SealerProbe
	for _, k := range sealerKeyFiles {
		p := dr.SealerProbe{Name: k.Name}
		if key, _, err := dr.SealerKeyInEffect(dir, k.Name, k.Env, osGetenv); err == nil && key != nil {
			p.Probe = dr.SealerKeyProbe(key, k.Name)
			wipeCommunicationContentBytes(key)
		}
		probes = append(probes, p)
	}
	return probes
}

// unprobedSealers names each sealer key with an empty probe, as "<file> (<VARIABLE>)".
func unprobedSealers(probes []dr.SealerProbe) []string {
	var names []string
	for _, k := range sealerKeyFiles {
		for _, p := range probes {
			if p.Name == k.Name && p.Probe == "" {
				names = append(names, k.Name+" ("+k.Env+")")
			}
		}
	}
	return names
}

// restoreCustodyNote uses the same custody report as the console restore.
func restoreCustodyNote(verdict string, m *dr.Manifest, dataDir string, same bool) string {
	return dr.RestoreCustodyNote(verdict, m, dataDir, same, osGetenv)
}

func roleForKey(name string) string {
	switch {
	case strings.HasPrefix(name, "audit-"):
		return dr.RoleAudit
	case strings.HasPrefix(name, "catalog-"):
		return dr.RoleCatalog
	default:
		return dr.RoleOther
	}
}

// sealSigningKeys seals the installation custody in dir (custodyKeyFiles) under
// the bundle cipher, and returns the sealer probes the manifest records.
func sealSigningKeys(dir string, cipher *dr.KeyCipher) (map[string][]byte, []dr.KeyRef, []dr.SealerProbe, error) {
	if err := refuseBackupBesideTOTPKeyRotation(dir); err != nil {
		return nil, nil, nil, err
	}
	files, err := custodyKeyFiles(dir)
	if err != nil {
		return nil, nil, nil, err
	}
	sealed := map[string][]byte{}
	var refs []dr.KeyRef
	for _, path := range files {
		name := filepath.Base(path)
		var b []byte
		var fp string
		switch name {
		case localCommunicationContentKeyFile, localCommunicationCursorKeyFile:
			b, err = readCheckedCommunicationKeyring(name, path)
		case secretStoreKeyFile, totpSeedKeyFile, federationSecretKeyFile, eventingSecretKeyFile:
			b, err = os.ReadFile(path)
			if err == nil {
				k, notWhole := decodeAEADKeyFile(path, b)
				wipeCommunicationContentBytes(k)
				if notWhole != nil {
					// It opens nothing, so there is nothing to carry. The server runs with that
					// feature off (sealerkeys.go), and its backups name the file (unwholeSealerFiles).
					wipeCommunicationContentBytes(b)
					continue
				}
			}
		case executionEnvironmentFile:
			// The same check serve's boot makes: an unusable identity is the operator's
			// to repair, and a backup must not carry it to another server.
			if _, err = readExecutionEnvironmentFile(path); err == nil {
				b, err = os.ReadFile(path)
			}
		case sessionSFTPHostKeyFile, activationAuditJournalFile, activationAuditDrainingFile, upgradeAuditLogFile:
			// Sealed as the engine wrote them, read without following a link.
			b, err = readRegularNoFollow(path)
		default:
			if _, tls := tlsCustodyFile(name); tls {
				// Certificates, their keys and the authority's record, sealed as the engine
				// wrote them: the start that reads them back checks them (secure.EnsureTLSCertForHost).
				// Read without following a link, so a name swapped for one after
				// custodyKeyFiles looked is refused, not sealed.
				b, err = readRegularNoFollow(path)
				break
			}
			b, err = os.ReadFile(path)
			if err == nil {
				fp, err = dr.PubFingerprintFromSigningKey(b)
			}
		}
		if err != nil {
			wipeCommunicationContentBytes(b)
			return nil, nil, nil, fmt.Errorf("%s: %w", path, err)
		}

		blob, err := cipher.Seal(b)
		wipeCommunicationContentBytes(b)
		if err != nil {
			return nil, nil, nil, err
		}
		bundlePath := "keys/" + name + ".enc"
		sealed[bundlePath] = blob
		refs = append(refs, dr.KeyRef{File: bundlePath, Name: name, Role: roleForKey(name), PubSHA256: fp})
	}
	return sealed, refs, sealerProbes(dir), nil
}

// restoreInPlaceSQLite replaces a LIVE SQLite data dir safely: it stages the
// restored keys + store in work, the command's own scratch folder, boots and fully
// re-verifies that staged ledger BEFORE touching production, and only then copies them
// beside the live ones (dr.StageFiles) and promotes
// — first moving the current store/keys aside as *.pre-restore-<ts> (an automatic
// pre-restore backup), then atomically renaming the staged files into place. If the
// staged verification fails, the live data dir is left completely untouched; if a
// promotion rename fails, the preserved files are rolled back. This is the
// production restore path for an operator who cannot take the dir empty first.
func restoreInPlaceSQLite(ctx context.Context, cmd *cobra.Command, work, dataDir string, m *dr.Manifest, cipher *dr.KeyCipher, ts string, dr601 declaredRestore, payload *drPayloadProof, treeTargets ...dr.TreeTarget) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	same := dr.SameInstallation(dataDir, m)
	// Not in dataDir: its account could put a link in the place of the folder while root writes there.
	staging := filepath.Join(work, "staged")
	if err := os.Mkdir(staging, 0o700); err != nil {
		return fmt.Errorf("create staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()

	if err := restoreKeys(work, staging, m, cipher, true); err != nil {
		return err
	}
	if err := payload.unchanged(); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(work, m.Store.File), filepath.Join(staging, "olivares.db")); err != nil {
		return err
	}
	// The staged engine replays the live data dir's erasure tombstones, so the
	// restore it promotes already holds them applied. Promotion moves only the
	// bundle's files: these copies go with the staging dir.
	if _, err := (&erasureTombstoneLog{dir: dataDir}).settle(); err != nil {
		return fmt.Errorf("the key of the erasure tombstones: %w; the live data dir was left UNTOUCHED", err)
	}
	for _, name := range []string{erasureTombstoneFile, erasureTombstoneKeyFile} {
		raw, err := readRegularNoFollow(filepath.Join(dataDir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(staging, name), raw, 0o600)
		}
		if err != nil {
			return fmt.Errorf("%w; the live data dir was left UNTOUCHED", err)
		}
	}
	if err := dr.MarkErasureReplay(staging); err != nil {
		return err
	}

	// Prove the STAGED restore is continuity-safe before promoting anything.
	eng, err := drBoot(ctx, drFlags{dataDir: staging, engineKind: string(store.EngineSQLite)})
	if err != nil {
		return fmt.Errorf("boot staged restore: %w", err)
	}
	cpv, err := eng.signer.CheckpointVerifier(ctx)
	if err != nil {
		_ = eng.Close()
		return err
	}
	rep, err := dr.RestoreVerify(ctx, eng.store, m, eng.signer.PublicKey(), cpv, eng.signer.PriorKeys()...)
	if err != nil {
		_ = eng.Close()
		return err
	}
	var keyRetired bool
	if rep.OK {
		if keyRetired, err = retiredRestoreKey(ctx, eng, dataDir, dr601.required); err != nil {
			_ = eng.Close()
			return fmt.Errorf("%w; the live data dir was left UNTOUCHED", err)
		}
	}
	if keyRetired {
		// The staged copy's marker goes with the staging dir: the next start needs one here.
		if err := dr.MarkErasureReplay(dataDir); err != nil {
			_ = eng.Close()
			return fmt.Errorf("leave the erasures to the next start: %w", err)
		}
		drNote(cmd, retiredRestoreKeyNote)
	} else if rep.OK {
		if err := replayErasures(ctx, eng.erasureRecords, staging, func(line string) {
			drNote(cmd, line)
		}); err != nil {
			_ = eng.Close()
			return fmt.Errorf("%w; the live data dir was left UNTOUCHED", err)
		}
	}
	// What the promotion and the file restore after it move aside, named before
	// either runs: the record below is sealed first.
	names, nerr := preservedNames(dataDir, m)
	if nerr != nil {
		_ = eng.Close()
		return fmt.Errorf("list the state the promotion would move aside: %w; the live data dir was left UNTOUCHED", nerr)
	}
	aside := append(preservedAs(names, ts), preservedTreesAs(treeTargets, ts)...)
	sort.Strings(aside)

	// What the restore will do with the live setup token, decided from the STAGED store's
	// accounts before the record is sealed; the token is retired once the staged estate
	// is promoted, and not at all if it is not.
	var setupToken string
	if rep.OK {
		holdsAccount, herr := restoredStoreHoldsAccount(ctx, eng.store)
		if herr != nil {
			_ = eng.Close()
			return fmt.Errorf("read the staged store's accounts: %w; the live data dir was left UNTOUCHED", herr)
		}
		setupToken, _ = restoreSetupToken(dataDir, holdsAccount, false)
	}
	if rep.OK && dr601.required {
		// Seal the declaration into the STAGED estate, after its verification and
		// before it becomes the live one: promotion renames these very bytes into
		// place, so a record written anywhere else would be overwritten by it. A
		// staged restore that cannot be accounted for is not promoted at all.
		if derr := sealRestoreDeclaration(ctx, cmd, eng.store, dr601.decl, restoreEvidence{
			engine: string(store.EngineSQLite), bundle: filepath.Base(dr601.bundle),
			takenAt: m.CreatedAt, inPlace: true, preservedAs: aside, setupToken: setupToken,
		}); derr != nil {
			_ = eng.Close()
			return fmt.Errorf("%w; the live data dir was left UNTOUCHED", derr)
		}
	}
	if rep.OK {
		if err := relocateRestoredActivation(ctx, newProductSettings(eng.store, staging), treeTargets, keyRetired); err != nil {
			_ = eng.Close()
			return fmt.Errorf("refresh staged activation: %w; the live data dir was left UNTOUCHED", err)
		}
	}
	_ = eng.Close()
	// The report is checked here for the same reason the other two call sites check it
	// (:656, :764) and this one did not: it is the ONLY account of the staged restore the
	// operator gets, and the next thing this function does is PROMOTE — move the live data
	// files aside and replace them. A failed render that is discarded means promoting on
	// an unseen verdict, so a render failure has to stop the promote, not decorate it.
	if err := printReport(cmd, rep); err != nil {
		return fmt.Errorf("%w; the live data dir was left UNTOUCHED (the staged restore was not promoted, because its report could not be rendered)", err)
	}
	if !rep.OK {
		return fmt.Errorf("staged restore is NOT ledger-continuity-safe; the live data dir was left UNTOUCHED: %s", strings.Join(rep.Problems, "; "))
	}

	// On the filesystem of the live files, so that the promotion renames are atomic.
	staged, err := dr.StageFiles(staging, dataDir, promotedNames(staging, m))
	if err != nil {
		return fmt.Errorf("%w; the live data dir was left UNTOUCHED", err)
	}
	defer staged.Close()

	// Promote. Write the restore-in-progress marker first (so a crash or SIGKILL between
	// promotion and finishing tree/license restore leaves serve refusing to boot half-written
	// data), then move the current live files aside (auto pre-restore backup). On a failure the caller
	// puts the rest of the state back and removes the marker last (restoreBefore.putBack).
	if err := dr.MarkRestoreInProgress(dataDir, filepath.Base(dr601.bundle)); err != nil {
		return err
	}
	// The sessions the store brings back start stopped, never resumed by themselves. In the live
	// data dir and before the store: promotion moves only the bundle's files, and the start that
	// stops them reads it there.
	if err := dr.MarkRestoredSessions(dataDir); err != nil {
		return err
	}
	moved, err := preserveCurrent(dataDir, m, ts)
	if err != nil {
		return fmt.Errorf("preserve current state: %w", errors.Join(err, rollbackPreserved(moved)))
	}
	if err := staged.Promote(); err != nil {
		if rerr := rollbackPreserved(moved); rerr != nil {
			return fmt.Errorf("promote staged restore: %w; rolling back to the pre-restore state failed too: %w", err, rerr)
		}
		return fmt.Errorf("promote staged restore (rolled back to the pre-restore state): %w", err)
	}
	if setupToken == "retired" {
		if _, err := restoreSetupToken(dataDir, true, true); err != nil {
			return err
		}
	}
	drNote(cmd, setupTokenNote(setupToken, dataDir))
	fmt.Fprintln(cmd.OutOrStdout(), restoreCustodyNote("restore verified and promoted in place", m, dataDir, same))
	drTLSNote(cmd, m, dataDir)
	fmt.Fprintln(cmd.OutOrStdout(), preservedNote(dataDir, ts, aside))
	return nil
}

// preserveCurrent renames the current store file and every existing signing key in
// dataDir to <name>.pre-restore-<ts>, returning original→preserved for rollback.
func preserveCurrent(dataDir string, m *dr.Manifest, ts string) (map[string]string, error) {
	moved := map[string]string{}
	names, err := preservedNames(dataDir, m)
	if err != nil {
		return moved, err
	}
	for _, name := range names {
		orig := filepath.Join(dataDir, name)
		dst := orig + ".pre-restore-" + ts
		if err := os.Rename(orig, dst); err != nil {
			return moved, err
		}
		moved[orig] = dst
	}
	return moved, nil
}

// preservedNames is what preserveCurrent moves aside from dataDir, in order: the
// names that exist there now, a link that leads to nothing included. The in-place
// path seals its record before it promotes, so it names the same files from here.
func preservedNames(dataDir string, m *dr.Manifest) ([]string, error) {
	var names []string
	seen := map[string]bool{}
	add := func(name string) error {
		if seen[name] {
			return nil
		}
		if _, err := os.Lstat(filepath.Join(dataDir, name)); os.IsNotExist(err) {
			return nil // nothing to preserve (fresh dir)
		} else if err != nil {
			return err
		}
		seen[name] = true
		names = append(names, name)
		return nil
	}
	// The store's write-ahead log and shared memory go with it: left beside the
	// restored database, the old estate's olivares.db-wal is replayed into it at the
	// next open and the image is malformed.
	for _, name := range []string{"olivares.db", "olivares.db-wal", "olivares.db-shm", "olivares.db-journal"} {
		if err := add(name); err != nil {
			return nil, err
		}
	}
	if err := add(activationManifestFile); err != nil {
		return nil, err
	}
	for _, kr := range m.Keys {
		if err := add(kr.Name); err != nil {
			return nil, err
		}
	}
	// When the bundle carries the server's TLS files, the machine's own that it does not
	// carry are set aside with them, so the next start reads the server's alone.
	if bundleCarriesTLS(m) {
		for _, name := range machineTLSFiles(dataDir, m) {
			if err := add(name); err != nil {
				return nil, err
			}
		}
	}
	// Preserve any signing key present in the dir but NOT in the manifest, so a key
	// the bundle does not carry is not silently shadowed by the restore.
	if extra, _ := signingKeyFiles(dataDir); extra != nil {
		for _, p := range extra {
			name := filepath.Base(p)
			if strings.Contains(name, ".pre-restore-") {
				continue
			}
			if err := add(name); err != nil {
				return nil, err
			}
		}
	}
	return names, nil
}

// preservedAs is each name as preserveCurrent leaves it, <name>.pre-restore-<ts>.
func preservedAs(names []string, ts string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, n+".pre-restore-"+ts)
	}
	return out
}

// preservedTreesAs is each data tree dr.PreserveDataTrees moves aside before an
// in-place restore writes its files, as it will be named.
func preservedTreesAs(targets []dr.TreeTarget, ts string) []string {
	var out []string
	for _, tg := range targets {
		if tg.Tree.Kind != dr.TreeKindData {
			continue
		}
		if _, err := os.Lstat(tg.Dest); err != nil {
			continue
		}
		out = append(out, filepath.Base(tg.Dest)+".pre-restore-"+ts)
	}
	return out
}

// movedAside is the preserved names of what preserveCurrent moved, sorted.
func movedAside(moved map[string]string) []string {
	out := make([]string, 0, len(moved))
	for _, dst := range moved {
		out = append(out, filepath.Base(dst))
	}
	sort.Strings(out)
	return out
}

// preservedNote tells the operator what the restore moved aside, by name.
func preservedNote(dataDir, ts string, aside []string) string {
	return fmt.Sprintf("previous state preserved as *.pre-restore-%s in %s (remove once satisfied): %s",
		ts, dataDir, strings.Join(aside, ", "))
}

// promotedNames are the files of staging that become the live data dir's, in the order of their
// promotion: the store and the keys of m, and what the staged engine left there for the live one.
func promotedNames(staging string, m *dr.Manifest) []string {
	names := []string{"olivares.db"}
	for _, kr := range m.Keys {
		names = append(names, kr.Name)
	}
	// The replay leaves its marker when it could not clear the staged store's own files of what it
	// erased: the next start of the live directory tries again.
	for _, name := range []string{activationManifestFile, dr.ErasureReplayMarker} {
		if _, err := os.Lstat(filepath.Join(staging, name)); err == nil {
			names = append(names, name)
		}
	}
	return names
}

// rollbackPreserved gives the preserved files their names back after a restore that failed.
func rollbackPreserved(moved map[string]string) error {
	var errs []error
	for orig, preserved := range moved {
		errs = append(errs, os.Rename(preserved, orig))
	}
	return errors.Join(errs...)
}

// openBundleOutput opens the destination of dr backup and dr pull. A new or regular file is
// written beside --out and renamed over it by commit, so a failure while sealing or
// writing (a full temp directory, say) leaves an earlier bundle of the same name
// intact and never leaves a half-written one that a following `dr push` would upload.
// Anything else (a device, a pipe) is written through, as before. Call exactly one of
// commit and abort.
func openBundleOutput(out string) (f *os.File, commit func() error, abort func(), err error) {
	info, statErr := os.Lstat(out)
	if statErr != nil && !os.IsNotExist(statErr) {
		return nil, nil, nil, statErr
	}
	if statErr == nil && !info.Mode().IsRegular() {
		f, err = os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, nil, nil, err
		}
		return f, f.Close, func() { _ = f.Close() }, nil
	}
	f, err = os.CreateTemp(filepath.Dir(out), ".drbundle-*")
	if err != nil {
		return nil, nil, nil, err
	}
	abort = func() { _ = f.Close(); _ = os.Remove(f.Name()) }
	if statErr == nil {
		if err := f.Chmod(info.Mode().Perm()); err != nil {
			abort()
			return nil, nil, nil, err
		}
	}
	commit = func() error {
		// On the disk before it replaces an earlier bundle: a power cut after a backup that
		// reported success must not leave an empty file where the earlier one was.
		err := secure.SyncFile(f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(f.Name(), out)
		}
		if err != nil {
			_ = os.Remove(f.Name())
			return err
		}
		// A directory this account may write but not read cannot be flushed by it.
		if err := secure.SyncDir(filepath.Dir(out)); err != nil && !errors.Is(err, fs.ErrPermission) {
			return err
		}
		return nil
	}
	return f, commit, abort, nil
}

// openAndCheckBundle extracts a bundle and, for a legacy unsigned bundle, verifies the
// snapshot digest against the manifest. A signed manifest is not trusted yet (nothing
// has checked its keyed authentication, so its Store.File and digest are attacker
// input) and its snapshot may be sealed, so dr.VerifyBundleIntegrity, which every
// caller runs next with the KEK, makes that check after authenticating the manifest.
func openAndCheckBundle(in, work string) (*dr.Manifest, dr.KDFParams, error) {
	f, err := os.Open(in)
	if err != nil {
		return nil, dr.KDFParams{}, err
	}
	defer func() { _ = f.Close() }()
	m, kek, err := dr.ExtractBundle(f, work)
	if err != nil {
		return nil, dr.KDFParams{}, err
	}
	if m.Store.SHA256 != "" && m.Authentication.Algorithm == "" {
		sum, _, err := dr.FileSHA256(filepath.Join(work, m.Store.File))
		if err != nil {
			return nil, dr.KDFParams{}, err
		}
		if sum != m.Store.SHA256 {
			return nil, dr.KDFParams{}, fmt.Errorf("bundle snapshot digest mismatch (corrupt or tampered bundle): got %s, manifest %s", sum, m.Store.SHA256)
		}
	}
	return m, kek, nil
}

func decryptAllKeys(work string, m *dr.Manifest, cipher *dr.KeyCipher) (map[string][]byte, []dr.KeyRef, error) {
	out := map[string][]byte{}
	for _, kr := range m.Keys {
		blob, err := os.ReadFile(filepath.Join(work, kr.File))
		if err != nil {
			return nil, nil, err
		}
		plain, err := cipher.Open(blob)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", kr.Name, err)
		}
		out[kr.Name] = plain
	}
	return out, m.Keys, nil
}

// restoreKeys decrypts each bundled signing key into dataDir (0600), fail-closed
// on an existing file unless force.
func restoreKeys(work, dataDir string, m *dr.Manifest, cipher *dr.KeyCipher, force bool) error {
	// EnsureDataDir rather than a bare MkdirAll: this function writes PRIVATE KEYS,
	// and it runs before the boot that would otherwise have created the directory's
	// VCS exclusion. A restore that fails after this point — or an --in-place
	// promotion, which moves the keys but not the marker — used to leave that key
	// material with nothing excluding it (found by the sol-max contrast).
	keys, _, err := decryptAllKeys(work, m, cipher)
	if err != nil {
		return err
	}
	// Every destination is checked before the data directory is made or the first key
	// is written: a refusal used to come after the keys that sorted before it in the map
	// were already written, so a refused restore left part of the bundle's custody behind.
	if !force {
		names := make([]string, 0, len(keys))
		for name := range keys {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			dest := filepath.Join(dataDir, name)
			if _, err := os.Stat(dest); err == nil {
				return fmt.Errorf("%s already exists; restore into an empty data dir or pass --force", dest)
			}
		}
	}
	if err := secure.EnsureDataDir(dataDir); err != nil {
		return err
	}
	// The server's TLS files come back whole: the machine's own (a clean install's authority,
	// the names it left out, a stage it did not finish) would otherwise sit beside them and
	// the next start would read a mix. preserveCurrent already set them aside when it ran.
	if force && bundleCarriesTLS(m) {
		for _, name := range machineTLSFiles(dataDir, m) {
			if err := os.Remove(filepath.Join(dataDir, name)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	for name, plain := range keys {
		dest := filepath.Join(dataDir, name)
		if _, err := os.Stat(dest); err == nil && !force {
			return fmt.Errorf("%s already exists; restore into an empty data dir or pass --force", dest)
		}
		mode := os.FileMode(0o600)
		if f, ok := tlsCustodyFile(name); ok && f.Certificate {
			mode = 0o644
		}
		if err := writeKeyNoFollow(dest, plain, mode); err != nil {
			return err
		}
	}
	// The restored keys are on the disk, names and bytes, before anything is sealed or
	// signed with them.
	return secure.SyncDir(dataDir)
}

// writeKeyNoFollow writes a restored key at dest in the data directory itself, never
// through a link there: the open refuses a symbolic link (O_NOFOLLOW) and anything that is
// not a regular file, and the mode is set on the open file before the key is written, so
// no window lets a link swapped in after a check redirect the write or the chmod.
func writeKeyNoFollow(dest string, plain []byte, mode os.FileMode) error {
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, mode) //nolint:gosec // a restored key in the data directory the operator named
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return fmt.Errorf("%s is a symbolic link; refusing to write a restored key through a link", dest)
		}
		return err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file; refusing to write a restored key there", dest)
	}
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		_, err = f.Write(plain)
	}
	if err == nil {
		err = secure.SyncFile(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// readRegularNoFollow reads path only when it is a regular file, opened without following
// a link (O_NOFOLLOW) and without blocking on a FIFO.
func readRegularNoFollow(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // a TLS file of the data directory the operator named
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return io.ReadAll(f)
}

// unwholeSealerFiles are the sealer key files of dir that hold no whole key: a backup leaves
// each out and names it, with what a restore of the bundle cannot open.
func unwholeSealerFiles(dir string) []dr.NotIncluded {
	var out []dr.NotIncluded
	for _, k := range sealerKeyFiles {
		if strings.TrimSpace(osGetenv(k.Env)) != "" {
			continue
		}
		path := filepath.Join(dir, k.Name)
		if state := sealerKeyFileState(path); state == keyFileEmpty || state == keyFileNotWhole {
			out = append(out, dr.NotIncluded{Kind: dr.TreeKindData, Name: k.Name, Path: path,
				Reason: "it holds no whole key, so what was sealed under it cannot be opened, here or after a restore of this bundle; `olivares doctor` says what is lost and how to recover"})
		}
	}
	return out
}

// missingSealerFiles are the sealer key files missing from dir, the data directory of a serving
// engine: its start read or made each one no variable supplies, so a missing one is lost, whether
// or not a start has seen it. The server's own backups leave each out and name it, as one that
// holds no whole key. A command cannot tell: the variable may be one only the server has.
func missingSealerFiles(dir string) []dr.NotIncluded {
	var out []dr.NotIncluded
	for _, k := range sealerKeyFiles {
		path := filepath.Join(dir, k.Name)
		if strings.TrimSpace(osGetenv(k.Env)) == "" && sealerKeyFileState(path) == keyFileMissing {
			out = append(out, dr.NotIncluded{Kind: dr.TreeKindData, Name: k.Name, Path: path,
				Reason: "it is missing, so a restore of this bundle cannot open what was sealed under it; `olivares doctor` says what is lost and how to recover"})
		}
	}
	return out
}

func unverifiedTenants(m *dr.Manifest) []string {
	var bad []string
	for _, t := range m.Tenants {
		if !t.VerifiedAtBackup {
			bad = append(bad, fmt.Sprintf("%s:%s", short(t.Tenant), t.VerifyReason))
		}
	}
	return bad
}

func short(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

// printReport renders the DR report through the shared renderer, and RETURNS the
// error rather than discarding it: a report that failed to render is a command
// that produced nothing, and swallowing that turns it into a silent success.
func printReport(cmd *cobra.Command, rep *dr.RestoreReport) error {
	return renderReportOut(cmd, rep)
}

// printManifest goes through the renderer too. It marshaled directly until the
// sol-max contrast pointed out that `-o text` did nothing here.
func printManifest(cmd *cobra.Command, m *dr.Manifest) error {
	return renderReportOut(cmd, m)
}

// drNotIncludedNote tells the person restoring what the bundle did not carry (a
// folder registered with backup off, a network folder's SMB credential), since that
// is what they have to bring back by hand. On STDERR, as every drNote.
func drNotIncludedNote(cmd *cobra.Command, m *dr.Manifest) {
	if line := m.NotIncludedLine(); line != "" {
		drNote(cmd, line)
	}
}

// drNote writes a human status sentence to STDERR.
//
// It exists because these commands used to render the machine report to stdout
// and then append a sentence like "restore verified: …" to the SAME stream — so
// `dr restore -o json | jq` received a JSON document followed by prose and could
// not parse it. The sentence is worth keeping; it just is not part of the
// payload.
func drNote(cmd *cobra.Command, msg string) {
	fmt.Fprintln(cmd.ErrOrStderr(), msg)
}

// pgDumpRunner is the indirection the credential-selection test replaces. It
// exists so a test can assert WHICH DSN reaches pg_dump, not merely that the
// missing-flag guard fires: a mutation that keeps the guard and passes sf.dsn
// again would otherwise go unnoticed, which is the whole defect being fixed.
var pgDumpRunner = runPgDump

// runPgDump is runPgDumpInto the file at out, made (0600) or emptied for the dump.
func runPgDump(ctx context.Context, bin, dsn, out string) error {
	if _, err := postgresServiceEntry(dsn); err != nil {
		return err // before there is a file
	}
	dump, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("pg_dump: open the dump's file: %w", err)
	}
	return errors.Join(runPgDumpInto(ctx, bin, dsn, dump), dump.Close())
}

// pgDumpIntoRunner is the same indirection for the safety copy of a database.
var pgDumpIntoRunner = runPgDumpInto

// runPgDumpInto captures a consistent Postgres logical dump (custom format). pg_dump's
// default single transaction is consistent, so the chain and its head are dumped
// at one instant. NOT exercised by CI here (no live Postgres); the mechanism is
// the standard, supported one (docs/DR-RUNBOOK.md).
//
// The engine opens dump itself and pg_dump writes the dump on its standard
// output: under SELinux pg_dump runs in a domain of its own (runPgClient), which may
// write the descriptor it is handed but open no file of the backups.
func runPgDumpInto(ctx context.Context, bin, dsn string, dump *os.File) error {
	serviceFile, cleanup, err := postgresServiceFile(dsn)
	if err != nil {
		return err
	}
	defer cleanup()
	args := []string{"--format=custom", "--no-owner", "--no-privileges"}
	for _, object := range coreengine.DRCoordinationObjects() {
		if object.Kind == "TABLE" {
			// pg_dump accepts identifier patterns. Quoted schema/name components
			// match this relation literally rather than matching customer prefixes.
			quote := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
			args = append(args, "--exclude-table="+quote(object.Schema)+"."+quote(object.Name))
		}
	}
	args = append(args, "--dbname", "service=olivares")
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- configured tool; exclusion identities come from the compiled inventory
	cmd.Env = postgresClientEnv(serviceFile)
	cmd.Stdout = dump
	// pg_dump's own words still reach the operator, and the last of them say why it failed.
	stderr := &tailBuffer{max: 4 << 10}
	cmd.Stderr = io.MultiWriter(os.Stderr, stderr)
	if err := runPgClient(cmd); err != nil {
		return pgClientFailure("pg_dump", bin, err, stderr)
	}
	return nil
}

// pgClientFailure says why a PostgreSQL client program failed: that it is not there (and how to name
// it), or its exit and the last line it wrote on standard error, which names the cause (a refused
// connection, a permission, a version mismatch).
func pgClientFailure(name, bin string, err error, stderr *tailBuffer) error {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s: %q is not found: install the PostgreSQL client programs of the server's major version, or name the program's path (%w)", name, bin, err)
	}
	var last string
	for _, line := range strings.Split(strings.TrimSpace(stderr.String()), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			last = line
		}
	}
	if last == "" {
		return fmt.Errorf("%s: %w, and it wrote no error", name, err)
	}
	return fmt.Errorf("%s: %w: %s", name, err, last)
}

// restorePostgresAuthority closes the authority a logical restore leaves open.
// pg_restore strips function ACLs along with source role names, so the recognized
// compiled H functions are closed under the target owner before Open can publish a
// Store. A refusal leaves the restored estate in place for operator recovery.
// inventoryDSN, when set, is the DBA connection that restores the isolated
// directory inventory. Target restore DSNs (sf.dsn, sf.ownerDSN) must be direct
// PostgreSQL primary connections, never a transaction pooler, and deliberately do
// not inherit the live serving process's OLIVARES_PG_DIRECT_DSN.
func restorePostgresAuthority(ctx context.Context, sf drFlags, inventoryDSN string) error {
	cfg := store.Config{Engine: store.EnginePostgres, DSN: sf.dsn, OwnerDSN: sf.ownerDSN}
	if err := coreengine.RestorePostgresUserAuthorityPrivileges(ctx, cfg); err != nil {
		return fmt.Errorf("close restored User authority privileges: %w", err)
	}
	if inventoryDSN != "" {
		if err := coreengine.RestorePostgresDirectoryInventory(ctx, cfg, inventoryDSN); err != nil {
			return fmt.Errorf("restore directory inventory authority: %w", err)
		}
	}
	return nil
}

// runPgRestore restores a custom-format dump into the target database. The target
// should be an empty database (a fresh DR target).
//
// --single-transaction is a SAFETY flag here, not a tuning one, and it was added
// because the absence of it had been reasoned about instead of measured.
// pg_restore is not atomic by default: without it, a restore that hits conflicts
// applies whatever did not conflict and exits non-zero. MEASURED against
// PostgreSQL 16.14 with the previous argv, against a live database already holding
// the dump's schema plus rows created after the copy — rc 1, four errors, and the
// backup's rows INSERTED into both pre-existing tables, live rows still there. The
// command reported a failure and had already replaced part of an estate.
//
// With --single-transaction the same run exits 1 and NONE of the dump's objects or
// rows land, and a restore into an empty target still exits 0 with everything
// restored (both measured on the same server; the two properties are pinned by
// cmd_dr_postgres_test.go against a real one, because no double reproduces
// pg_restore's partial-effect semantics).
//
// THE EXACT CLAIM, because the first version of this comment overreached and an
// external contrast measured it down. "Single transaction" is not "the target is
// untouched": a few Postgres effects are not transactional and survive the
// rollback — sequence advances (nextval/setval) most sharply, and anything a
// pre-existing event trigger or a VOLATILE side effect does while the restore
// runs. The contrast forced exactly that: an event trigger on the target bumped a
// live sequence, pg_restore exited 1, the dump's table was rolled back and the
// SEQUENCE STAYED ADVANCED. So what this buys is precise and worth having — no
// object and no row of the backup is written into a live estate by a failed
// restore — and it is not a promise that nothing at all happened.
//
// What it costs: --single-transaction implies --exit-on-error, so a restore that
// used to limp to a partial success now fails whole. That is the intended trade —
// a DR restore that "mostly worked" is the worst outcome available, because the
// ledger it produces is neither the old estate nor the backup. It also rules out
// parallel restore (--jobs), which this wrapper never asked for.
func runPgRestore(ctx context.Context, bin, dsn, in string) error {
	return runPgRestoreInto(ctx, bin, dsn, in, false)
}

// pgRestoreListWithoutProvisioned writes the dump's list of contents less the routines
// `olivares db init` installs in the database it prepares (coreengine.ProvisionedRoutines),
// and returns its path for pg_restore's --use-list, or "" when the dump holds none of them.
//
// Those routines are the provisioning's, not the estate's: db init creates each one in the
// target and hands it to its own NOLOGIN role, and a dump of a split-role estate carries the
// source's copy. Restored as it is, that copy collides with the target's (pg_restore: the
// function already exists, and the single transaction fails whole) or, with --clean,
// replaces it with one owned by the restoring role, which the release then refuses as not
// the routine this build declares. A target db init did not prepare gets none, as db init
// would have given it none; db init run on it installs them.
//
// A dump whose list cannot be read is restored as it is: the restore then fails whole on
// the same archive, in its one transaction, and says why.
func pgRestoreListWithoutProvisioned(ctx context.Context, bin, in string) (string, func(), error) {
	noop := func() {}
	cmd := exec.CommandContext(ctx, bin, "--list", in) // #nosec G204 -- bin is the operator-configured pg_restore path; all other args are fixed flags
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var out drTOCBuffer
	cmd.Stdout, cmd.Stderr = &out, io.Discard
	if err := runPgClient(cmd); err != nil {
		return "", noop, nil
	}
	kept, dropped := dropProvisionedRoutines(out.buffer.String(), coreengine.ProvisionedRoutines())
	if dropped == 0 {
		return "", noop, nil
	}
	f, err := os.CreateTemp("", "olivares-restore-list-*")
	if err != nil {
		return "", noop, fmt.Errorf("write the restore's list of contents: %w; nothing was restored", err)
	}
	drop := func() { _ = os.Remove(f.Name()) }
	if _, err := f.WriteString(kept); err != nil {
		_ = f.Close()
		drop()
		return "", noop, fmt.Errorf("write the restore's list of contents: %w; nothing was restored", err)
	}
	if err := f.Close(); err != nil {
		drop()
		return "", noop, fmt.Errorf("write the restore's list of contents: %w; nothing was restored", err)
	}
	return f.Name(), drop, nil
}

// dropProvisionedRoutines returns list (pg_restore --list output) without the entries of
// the routines named in public: the routine itself, its privileges and its comment. It
// returns how many entries it dropped.
func dropProvisionedRoutines(list string, routines []string) (string, int) {
	var kept strings.Builder
	dropped := 0
	for _, line := range strings.SplitAfter(list, "\n") {
		if provisionedRoutineEntry(line, routines) {
			dropped++
			continue
		}
		kept.WriteString(line)
	}
	return kept.String(), dropped
}

// provisionedRoutineEntry reports whether one line of pg_restore --list is an entry of a
// routine in routines: "<id>; <catalog> <oid> FUNCTION public <name>(…", or the same
// routine's ACL or COMMENT entry. Comment lines (";") and every other entry are kept.
func provisionedRoutineEntry(line string, routines []string) bool {
	_, rest, ok := strings.Cut(strings.TrimSpace(line), "; ")
	if !ok || strings.HasPrefix(strings.TrimSpace(line), ";") {
		return false
	}
	fields := strings.SplitN(rest, " ", 3)
	if len(fields) != 3 {
		return false
	}
	desc := fields[2]
	for _, routine := range routines {
		for _, prefix := range []string{"FUNCTION public ", "ACL public FUNCTION ", "COMMENT public FUNCTION "} {
			if strings.HasPrefix(desc, prefix+routine+"(") {
				return true
			}
		}
	}
	return false
}

// tailBuffer keeps the last max bytes written to it: enough to find the one
// message the caller cares about, however much a tool prints.
type tailBuffer struct {
	buf []byte
	max int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string { return string(b.buf) }

// safetyDumpPostgres takes a pg_dump of the database a forced restore is about to
// replace and leaves it in dir as database.pgcustom.pre-restore-<ts>, beside the
// previous signing keys: the SQLite restore keeps its previous store the same way,
// and a replacement that destroys the only copy of the old estate is not a restore
// anyone can take back. pg_dump runs on the admin (BYPASSRLS) role, as for a backup.
//
// The file is created exclusively with mode 0600 BEFORE pg_dump writes a byte, so the
// data is never readable by anyone else and an existing file or a planted symlink is
// refused rather than written through; it is dumped under a .partial name and renamed
// only when pg_dump succeeded, so a killed dump never leaves a truncated file under
// the name an operator would trust. pg_dump writes in the file made here, whatever has
// its name by then: dir is the data directory, and its account can put a link there.
// It is a plain pg_dump, not a DR bundle: not encrypted, without the coordination
// tables, without owners and privileges.
func safetyDumpPostgres(ctx context.Context, sf drFlags, pgDump, dir, ts string) (string, error) {
	if strings.TrimSpace(sf.adminDSN) == "" {
		return "", fmt.Errorf("replacing an occupied PostgreSQL database needs --admin-dsn so a safety copy of it can be taken first (pg_dump runs as the BYPASSRLS role); nothing was changed")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create %s for the safety copy: %w; nothing was changed", dir, err)
	}
	final := filepath.Join(dir, "database.pgcustom.pre-restore-"+ts)
	if _, err := os.Lstat(final); err == nil {
		return "", fmt.Errorf("%s already exists; nothing was changed", final)
	}
	partial := final + ".partial"
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("create the safety copy: %w; nothing was changed", err)
	}
	dumpErr := pgDumpIntoRunner(ctx, pgDump, sf.adminDSN, f)
	written, statErr := f.Stat()
	if err := errors.Join(dumpErr, statErr, f.Close()); err != nil {
		_ = os.Remove(partial)
		return "", fmt.Errorf("take a safety copy of the database before replacing it: %w; nothing was changed", err)
	}
	if err := os.Rename(partial, final); err != nil {
		_ = os.Remove(partial)
		return "", err
	}
	if now, err := os.Lstat(final); err != nil || !os.SameFile(written, now) {
		return "", fmt.Errorf("%s is not the safety copy that was just written: something else took its place; nothing was changed", final)
	}
	return final, nil
}

// runPgRestoreInto is runPgRestore with the choice of what to do with a target
// that is not empty. replace=false is the contract above: the dump meets what is
// there and the whole restore fails. replace=true is for a declared, forced
// restore over an occupied estate (`dr restore --force`): pg_restore drops each
// object of the dump that exists (--clean --if-exists) and creates the dump's in
// its place, still in the one transaction, so the old estate is replaced whole or
// not at all. Objects the dump does not contain are left alone; one that blocks a
// drop (a foreign key from a table of the live estate that the backup predates)
// fails the restore whole.
func runPgRestoreInto(ctx context.Context, bin, dsn, in string, replace bool) error {
	serviceFile, cleanup, err := postgresServiceFile(dsn)
	if err != nil {
		return err
	}
	defer cleanup()
	args := []string{"--no-owner", "--no-privileges", "--single-transaction"}
	if replace {
		args = append(args, "--clean", "--if-exists")
	}
	list, dropList, err := pgRestoreListWithoutProvisioned(ctx, bin, in)
	if err != nil {
		return err
	}
	defer dropList()
	if list != "" {
		args = append(args, "--use-list", list)
	}
	args = append(args, "--dbname", "service=olivares", in)
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- bin is the operator-configured pg_restore path; all other args are fixed flags
	cmd.Env = postgresClientEnv(serviceFile)
	cmd.WaitDelay = 5 * time.Second
	// Buffer the direct attempt's stderr until we know whether it triggers the
	// PostgreSQL 17->16 compatibility fallback, so a succeeding fallback does not
	// print the retried transaction_timeout error to the operator's terminal.
	stderr := &tailBuffer{max: 64 << 10}
	cmd.Stderr = stderr
	if err := runPgClient(cmd); err != nil {
		errText := stderr.String()
		restoreErr := pgClientFailure("pg_restore", bin, err, stderr)
		// A PostgreSQL 17+ pg_restore emits "SET transaction_timeout = 0;" in its
		// preamble, which PostgreSQL 15/16 servers reject before applying any object
		// (the single transaction rolls back untouched). Retry atomically via the
		// companion psql client with that directive stripped from the leading session
		// preamble.
		outcomeUnknown := false
		if isUnsupportedTransactionTimeoutError(errText) {
			fmt.Fprintln(os.Stderr, "pg_restore: target server does not support transaction_timeout; retrying restore atomically through psql")
			var fallbackStderr string
			fallbackStderr, outcomeUnknown, restoreErr = runPgRestoreViaFilteredPsql(ctx, bin, serviceFile, in, list, replace)
			if restoreErr == nil {
				return nil
			}
			errText = fallbackStderr
		} else {
			if errText != "" {
				_, _ = io.WriteString(os.Stderr, errText)
			}
			outcomeUnknown = restoreCommitOutcomeInDoubt(errText, ctx.Err() != nil)
		}
		hint := ""
		if replace && strings.Contains(errText, "max_locks_per_transaction") {
			// Dropping and recreating every relation in one transaction holds more
			// locks than creating them in an empty database.
			hint = " Replacing an estate holds more locks in its one transaction than a restore into an empty database: raise max_locks_per_transaction by setting max_locks_per_transaction = 256 in the server's postgresql.conf (run SHOW config_file as a PostgreSQL superuser on the database server to find it) and restart PostgreSQL"
			if outcomeUnknown {
				hint += ". Run the restore again only after the inspection shows that it did not commit (docs/DR-RUNBOOK.md §7)."
			} else {
				hint += ", and run the same restore again (docs/DR-RUNBOOK.md §7)."
			}
		}
		if outcomeUnknown {
			return fmt.Errorf("%w (%w). "+
				"The restore ran in a SINGLE TRANSACTION, but the connection or COMMIT failed or was interrupted, so the server outcome is UNKNOWN: "+
				"the restore may have committed on the server even though the client returned an error. Inspect the target database before retrying or reusing signing keys (docs/DR-RUNBOOK.md).%s", restoreErr, errPgRestoreOutcomeUnknown, hint)
		}
		return fmt.Errorf("%w. "+
			"The restore ran in a SINGLE TRANSACTION, so NONE of the backup's objects or rows were written and nothing was dropped; "+
			"effects Postgres does not roll back (an advanced sequence, anything a pre-existing event trigger did) can still have happened.%s", restoreErr, hint)
	}
	if out := stderr.String(); out != "" {
		_, _ = io.WriteString(os.Stderr, out)
	}
	return nil
}

// replayErasures applies the erasure tombstones again when a restore left its
// marker in dataDir, says what it did, and removes the marker. A legal hold in
// the restored store stops an erasure as it stops a live one; the marker then
// stays and the caller fails, so nothing serves the estate before an operator
// reviews the hold (docs/DR-RUNBOOK.md). The marker also stays, and the caller goes
// on, while the store's own files could not be cleared of what the erasures deleted:
// the person is out of every table, and the next start clears the files. Every edition
// replays: the records are modules/schema/compliance, which a build without the
// compliance module carries.
func replayErasures(ctx context.Context, records *complianceschema.Records, dataDir string, say func(string)) error {
	marker := filepath.Join(dataDir, dr.ErasureReplayMarker)
	if _, err := os.Stat(marker); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if records == nil {
		return fmt.Errorf("a restore left %s, and this engine holds no compliance records to apply the erasures again", marker)
	}
	// A restore on another host finds no file unless the operator copied it.
	if _, err := os.Stat(filepath.Join(dataDir, erasureTombstoneFile)); errors.Is(err, fs.ErrNotExist) {
		say("erasure replay: no erasure tombstones in " + dataDir)
	}
	rep, err := records.ReplayErasures(ctx)
	if err != nil {
		return fmt.Errorf("erasure replay after a restore: %w", err)
	}
	line := fmt.Sprintf("erasure replay: %d reapplied, %d already in the backup", rep.Reapplied, rep.Present)
	if rep.Absent > 0 {
		line += fmt.Sprintf(", %d of a tenant the backup does not hold", rep.Absent)
	}
	say(line)
	if rep.Unreclaimed != nil {
		say(fmt.Sprintf("erasure replay: what the erasures deleted may still be readable in the database's own files (%v); "+
			"the next start tries to clear them again", rep.Unreclaimed))
	}
	if len(rep.Held) > 0 {
		return fmt.Errorf("erasure replay: a legal hold in the restored store stops %d erasure(s) (%s); review the hold, then erase again",
			len(rep.Held), strings.Join(rep.Held, ", "))
	}
	if rep.Unreclaimed != nil {
		return nil // the marker stays: the replay runs again at the next start
	}
	return os.Remove(marker)
}

// restoredStoreHoldsAccount reports whether a restored store holds any account: the truth
// setup's state is decided from (POST /v1/setup and first-boot read the same).
func restoredStoreHoldsAccount(ctx context.Context, st store.Store) (bool, error) {
	var exists bool
	err := st.AuthView(ctx, func(as store.AuthScope) error {
		users, _, err := as.Users().List(ctx, model.Query{Limit: 1})
		exists = len(users) > 0
		return err
	})
	return exists, err
}

// restoreSetupToken decides, and when retire is set does, what a restore does with the data
// directory's setup token. The restore how-to installs the package on the new machine first,
// and its engine mints a token at that first start; a restored store that holds an account
// has completed setup, so the token is retired ("retired"). A store with no account keeps it
// ("kept"): setup is still open, as it was on the server that took the backup. No token on
// disk is "none". The answer goes on the restore's record.
func restoreSetupToken(dataDir string, holdsAccount, retire bool) (string, error) {
	tok := secure.NewSetupToken(filepath.Join(dataDir, "setup.token"))
	switch {
	case !tok.Exists():
		return "none", nil
	case !holdsAccount:
		return "kept", nil
	}
	if retire {
		if err := tok.Consume(); err != nil {
			return "", fmt.Errorf("the restored store holds an administrator, but the setup token this machine minted could not be retired (%w): delete %s before starting the engine",
				err, filepath.Join(dataDir, "setup.token"))
		}
	}
	return "retired", nil
}

// setupTokenNote is the one line the restore says about the setup token.
func setupTokenNote(outcome, dataDir string) string {
	path := filepath.Join(dataDir, "setup.token")
	switch outcome {
	case "retired":
		return "setup token retired: the restored store holds an administrator, so setup is complete; " + path + " (minted by this machine's own first start) is gone"
	case "kept":
		return "setup token kept: the restored store holds no account, so setup is still open, as on the server that took the backup"
	default:
		return "no setup token on disk: setup's state is the restored store's"
	}
}
