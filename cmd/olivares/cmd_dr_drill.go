// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// drDrillCmd is the reproducible DR drill (docs/DR-RUNBOOK.md §8): an
// UNTESTED backup is not a backup. It runs the whole round trip in a throwaway
// scratch directory — seed a signed, checkpointed ledger → back it up → DESTROY the
// live estate → restore into a clean dir → re-verify chain + per-event signatures +
// checkpoints + tip continuity — and reports the MEASURED RTO. It never touches a
// real data dir, so it is safe to wire into CI (a clean container) and to run on a
// cadence. A non-zero exit means the backup does not restore to a continuity-safe
// ledger — a DR incident.
func drDrillCmd() *cobra.Command {
	var events int
	var keepArtifacts, noRecord bool
	var scratchDSN, pgDumpPath, pgRestorePath, from string
	var rtoTarget, rpoTarget time.Duration
	var sf drFlags
	var kf kekFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "drill",
		Short:       "Drill synthetic-ledger continuity and print measured RTO",
		Long: "drill checks backup, restore and ledger continuity on a synthetic signed\n" +
			"ledger in a scratch directory, then prints the measured RTO (restore + boot +\n" +
			"verify). With --scratch-dsn it runs the same round trip on PostgreSQL, in\n" +
			"throwaway databases it creates and removes, and prints that RTO next to the\n" +
			"SQLite one. It does not check grants, key custody or effects after the restore\n" +
			"point, and it never touches a real data directory (docs/DR-RUNBOOK.md §8).\n\n" +
			"With --from it drills a REAL SQLite bundle instead: the bundle is restored into a\n" +
			"throwaway directory with no engine and no network, its whole ledger is re-verified,\n" +
			"and the report (measured RTO, the RPO the bundle gives now, both against the targets\n" +
			"you pass) is sealed as a signed `dr.drill` event in this estate's audit ledger, where\n" +
			"the audit archive and the evidence bundle carry it. Exit 7: it restored but missed a\n" +
			"target.",
		Example: "  olivares dr drill --events 100\n" +
			"  olivares dr drill --events 100 --scratch-dsn env:OLIVARES_SCRATCH_DSN\n" +
			"  olivares dr drill --from /srv/backups/olivares-2026-07-14.drbundle --passphrase-file /run/secrets/dr-passphrase --rto-target 30m --rpo-target 24h",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkCMEKInstall(""); err != nil {
				return err
			}
			if from != "" {
				return drillFromBundle(cmd, drDrillFromOpts{
					from: from, kf: kf, sf: sf, rtoTarget: rtoTarget, rpoTarget: rpoTarget, noRecord: noRecord, scratchDSN: scratchDSN,
				})
			}
			ctx := cmd.Context()
			w := cmd.OutOrStdout()
			if events <= 0 {
				events = 1
			}

			// A synthetic estate of a few ledger events: its size is not known before it is seeded.
			scr, err := drScratch(ctx, "olivares-dr-drill-", 0, "")
			if err != nil {
				return err
			}
			root := scr.Dir
			if keepArtifacts {
				// Renamed out of the scratch folders' names, so a later drill does not take
				// it for one a killed drill left behind (dr.MakeScratch) and remove it.
				kept := filepath.Join(filepath.Dir(root), "olivares-dr-drill-kept-"+strings.TrimPrefix(filepath.Base(root), "olivares-dr-drill-"))
				if err := os.Rename(root, kept); err != nil {
					scr.Remove()
					return err
				}
				scr.Keep()
				root = kept
				fmt.Fprintf(w, "drill artifacts kept in %s\n", root)
			} else {
				defer scr.Remove()
			}
			src := filepath.Join(root, "estate")
			restored := filepath.Join(root, "restored")
			bundle := filepath.Join(root, "drill.drbundle")

			// 1) Seed an ephemeral estate with a real signed, checkpointed ledger.
			seed, err := seedDrillEstate(ctx, bootConfig{DataDir: src, Engine: string(store.EngineSQLite), Version: version}, events)
			if err != nil {
				return fmt.Errorf("drill seed: %w", err)
			}
			fmt.Fprintf(w, "seeded ephemeral estate: %d ledger events, %d tenant(s)\n", seed.businessEvents, seed.tenants)

			// 2) Backup with an ephemeral in-memory passphrase (the bundle is discarded
			// at the end — the drill proves restorability, not key custody).
			pass := make([]byte, 32)
			if _, err := rand.Read(pass); err != nil {
				return err
			}
			cipher, err := dr.NewPassphraseCipher(pass)
			if err != nil {
				return err
			}
			sealed, refs, _, err := sealSigningKeys(src, cipher)
			if err != nil {
				return err
			}
			backupWork, err := os.MkdirTemp(root, "backup-")
			if err != nil {
				return err
			}
			m, snapshotPath, err := backupSQLite(ctx, drFlags{dataDir: src, engineKind: string(store.EngineSQLite)}, backupWork, refs, "dr drill", time.Now())
			if err != nil {
				return fmt.Errorf("drill backup: %w", err)
			}
			if err := writeDrillBundle(bundle, m, snapshotPath, sealed, cipher); err != nil {
				return err
			}
			bundleSize := fileSizeOr0(bundle)
			fmt.Fprintf(w, "backed up: %s (%d bytes)\n", filepath.Base(bundle), bundleSize)

			// 3) DISASTER: obliterate the live estate. Everything now depends on the bundle.
			if err := os.RemoveAll(src); err != nil {
				return fmt.Errorf("drill destroy estate: %w", err)
			}
			fmt.Fprintln(w, "destroyed the live estate (simulated total host loss)")

			// 4) RESTORE + VERIFY — measured. RTO = extract + digest + decrypt + copy +
			// boot + full ledger re-verification, exactly the production restore path.
			t0 := time.Now()
			restoreWork, err := os.MkdirTemp(root, "restore-")
			if err != nil {
				return err
			}
			rm, kek, err := openAndCheckBundle(bundle, restoreWork)
			if err != nil {
				return fmt.Errorf("drill open bundle: %w", err)
			}
			rcipher, err := dr.OpenCipher(pass, kek)
			if err != nil {
				return err
			}
			if err := dr.VerifyBundleIntegrity(restoreWork, rm, kek, rcipher, false); err != nil {
				return fmt.Errorf("drill verify bundle authentication: %w", err)
			}
			if err := restoreKeys(restoreWork, restored, rm, rcipher, true); err != nil {
				return err
			}
			if err := dr.CopyFile(filepath.Join(restoreWork, rm.Store.File), filepath.Join(restored, "olivares.db")); err != nil {
				return err
			}
			eng, err := drBoot(ctx, drFlags{dataDir: restored, engineKind: string(store.EngineSQLite)})
			if err != nil {
				return fmt.Errorf("drill boot restored: %w", err)
			}
			cpv, err := eng.signer.CheckpointVerifier(ctx)
			if err != nil {
				_ = eng.Close()
				return err
			}
			rep, err := dr.RestoreVerify(ctx, eng.store, rm, eng.signer.PublicKey(), cpv, eng.signer.PriorKeys()...)
			_ = eng.Close()
			if err != nil {
				return err
			}
			rto := time.Since(t0)

			// 5) Report. TipExact means the restored tips MUST equal the manifest tips,
			// so rep.OK already proves the event counts are byte-identical after restore.
			var restoredEvents int64
			for _, tv := range rep.Tenants {
				restoredEvents += tv.RestoredSeq
			}
			// A drill whose report could not be rendered has not been drilled: the
			// artifact of this command IS the report, and reportDRDrillSuccess below
			// would otherwise announce a passing drill nobody can read.
			if err := printReport(cmd, rep); err != nil {
				return fmt.Errorf("DR drill could not be reported: %w", err)
			}
			if !rep.OK {
				return fmt.Errorf("DR drill FAILED: bundle does not restore to a continuity-safe ledger: %s", strings.Join(rep.Problems, "; "))
			}
			if err := reportDRDrillSuccess(w, restoredEvents, rto); err != nil {
				return err
			}
			return drillPostgres(cmd, scratchDSN, events, pgDumpPath, pgRestorePath)
		},
	}
	cmd.Flags().IntVar(&events, "events", 500, "ledger events to seed in the ephemeral estate")
	cmd.Flags().BoolVar(&keepArtifacts, "keep-artifacts", false, "keep the scratch dir instead of removing it (debugging)")
	cmd.Flags().StringVar(&scratchDSN, "scratch-dsn", "", "also run the drill on PostgreSQL: a superuser maintenance DSN of the server (the role olivares setup uses), where throwaway databases and roles are created and dropped and the tenant inventory is restored; accepts a file:/env: reference only")
	cmd.Flags().StringVar(&pgDumpPath, "pg-dump", "pg_dump", "pg_dump executable (with --scratch-dsn only)")
	cmd.Flags().StringVar(&pgRestorePath, "pg-restore", "pg_restore", "pg_restore executable (with --scratch-dsn only)")
	cmd.Flags().StringVar(&from, "from", "", "drill this real SQLite DR bundle in a throwaway directory instead of a synthetic ledger, and seal the report in the audit ledger")
	cmd.Flags().DurationVar(&rtoTarget, "rto-target", 0, "with --from: the RTO the restore must meet, for example 30m (0 sets none)")
	cmd.Flags().DurationVar(&rpoTarget, "rpo-target", 0, "with --from: the oldest restore point you accept, for example 24h (0 sets none)")
	cmd.Flags().BoolVar(&noRecord, "no-record", false, "with --from: a dry run, do not seal the report in the audit ledger")
	addKEKFlags(cmd, &kf)
	addDRStoreFlags(cmd, &sf)
	return cmd
}

// writeDrillBundle seals the snapshot and the signing keys into an authenticated
// bundle at path.
func writeDrillBundle(path string, m *dr.Manifest, snapshotPath string, sealed map[string][]byte, cipher *dr.KeyCipher) error {
	bf, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := dr.WriteAuthenticatedBundle(bf, dr.BundleInput{
		Manifest: m, KEK: cipher.Params(), SnapshotPath: snapshotPath, SealedKeys: sealed,
	}, cipher); err != nil {
		_ = bf.Close()
		return err
	}
	return bf.Close()
}

func reportDRDrillSuccess(w io.Writer, restoredEvents int64, rto time.Duration) error {
	if restoredEvents <= 0 {
		return fmt.Errorf("DR drill FAILED: restored ledger is empty; nothing to verify")
	}
	fmt.Fprintf(w, "DR drill PASSED — restored %d ledger events; chain + per-event signatures + checkpoints + tips all verified\n", restoredEvents)
	fmt.Fprintf(w, "measured RTO (restore + boot + verify): %s\n", rto.Round(time.Millisecond))
	return nil
}

// drillSeed reports what a drill seeded, for the human summary.
type drillSeed struct {
	businessEvents int
	tenants        int
}

// seedDrillEstate boots a fresh engine with cfg, creates a tenant, appends events
// to its ledger and checkpoints, then closes cleanly — leaving a data dir (store +
// signing keys) exactly like a live estate a backup would capture.
func seedDrillEstate(ctx context.Context, cfg bootConfig, events int) (drillSeed, error) {
	eng, err := boot(ctx, cfg)
	if err != nil {
		return drillSeed{}, err
	}
	var tid model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		o, e := sys.CreateOrg(ctx, model.Org{Name: "drill", Slug: "drill", Status: model.StatusActive})
		tid = o.TenantID
		return e
	}); err != nil {
		_ = eng.Close()
		return drillSeed{}, fmt.Errorf("create org: %w", err)
	}
	if err := eng.store.Mutate(ctx, tid, func(sc store.Scope) error {
		for i := 0; i < events; i++ {
			if _, err := sc.Audit().Append(ctx, model.AuditDraft{
				Actor: "drill", ActorKind: "system", Action: "agent.create", TargetKind: "core.agent",
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		_ = eng.Close()
		return drillSeed{}, fmt.Errorf("append events: %w", err)
	}
	if err := eng.signer.CheckpointAll(ctx, eng.store); err != nil {
		_ = eng.Close()
		return drillSeed{}, fmt.Errorf("checkpoint: %w", err)
	}
	if err := eng.Close(); err != nil {
		return drillSeed{}, err
	}
	return drillSeed{businessEvents: events, tenants: 1}, nil
}

func fileSizeOr0(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}
