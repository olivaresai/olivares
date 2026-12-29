// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/store"
)

func packageSnapshotFixture(t *testing.T) (string, string, store.Config) {
	t.Helper()
	dir := t.TempDir()
	request := filepath.Join(t.TempDir(), "upgrade-snapshot")
	if err := os.WriteFile(request, []byte("upgrade-snapshot.transaction1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dir, "olivares.db")}
	packageSnapshotSQL(t, cfg.DSN, "CREATE TABLE upgrade_witness (value TEXT); INSERT INTO upgrade_witness VALUES ('before')")
	return dir, request, cfg
}

func packageSnapshotSQL(t *testing.T, dsn, query string) {
	t.Helper()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}

func packageSnapshots(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "backups", "pre-upgrade", "*", "olivares.db"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestPackageUpgradeSnapshotBeforeBootMigrations(t *testing.T) {
	dir, request, cfg := packageSnapshotFixture(t)
	eng, err := boot(context.Background(), bootConfig{DataDir: dir, Engine: "sqlite", DSN: cfg.DSN,
		Version: "test", ServeMode: true, upgradeSnapshotRequest: request,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	files := packageSnapshots(t, dir)
	if len(files) != 1 {
		t.Fatalf("boot did not publish exactly one pre-migration snapshot: %v", files)
	}
	for _, f := range []string{files[0], cfg.DSN} {
		db, err := sql.Open("sqlite", f)
		if err != nil {
			t.Fatal(err)
		}
		var count int
		err = db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='orgs'").Scan(&count)
		_ = db.Close()
		if err != nil || (f == files[0] && count != 0) || (f == cfg.DSN && count != 1) {
			t.Fatalf("snapshot must precede real boot migration: %s orgs=%d err=%v", f, count, err)
		}
	}
}

// A request whose migration already ran is done: deleting its snapshot, or a disk that can no longer
// hold a copy, must not make a later start copy the migrated store again or refuse to boot. That holds
// for a store the package never started too, whose first start creates and migrates it. A new request
// (the next package transaction) still takes its own snapshot.
func TestPackageUpgradeSnapshotConsumedAfterMigration(t *testing.T) {
	for _, tc := range []struct {
		name      string
		neverRun  bool
		snapshots int
	}{{"existing store", false, 1}, {"never-started store", true, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			dir, request, cfg := packageSnapshotFixture(t)
			if tc.neverRun {
				if err := os.Remove(cfg.DSN); err != nil {
					t.Fatal(err)
				}
			}
			start := func() error {
				eng, err := boot(context.Background(), bootConfig{DataDir: dir, Engine: "sqlite", DSN: cfg.DSN,
					Version: "test", ServeMode: true, upgradeSnapshotRequest: request,
					Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
				if eng != nil {
					_ = eng.Close()
				}
				return err
			}
			if err := start(); err != nil {
				t.Fatal(err)
			}
			if n := len(packageSnapshots(t, dir)); n != tc.snapshots {
				t.Fatalf("first start published %d snapshots, want %d", n, tc.snapshots)
			}
			// The operator frees disk as the docs allow; a file named backups stands for a disk that
			// cannot hold another copy.
			backups := filepath.Join(dir, "backups")
			if err := os.RemoveAll(backups); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(backups, []byte("full"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := start(); err != nil {
				t.Fatalf("a start after the migration took a snapshot again: %v", err)
			}
			if err := os.Remove(backups); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(request, []byte("upgrade-snapshot.transaction2\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := start(); err != nil {
				t.Fatal(err)
			}
			if n := len(packageSnapshots(t, dir)); n != 1 {
				t.Fatalf("the next package transaction published %d snapshots, want 1", n)
			}
		})
	}
}

func TestPackageUpgradeSnapshotRetryAndConcurrentBoots(t *testing.T) {
	dir, request, cfg := packageSnapshotFixture(t)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if _, err := snapshotPackageUpgrade(context.Background(), request, dir, cfg); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	files := packageSnapshots(t, dir)
	if len(files) != 1 {
		t.Fatalf("competing starts published %d snapshots", len(files))
	}
	before, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(files[0])
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot permissions: %v %v", st, err)
	}
	packageSnapshotSQL(t, cfg.DSN, "UPDATE upgrade_witness SET value='after'")
	if _, err := snapshotPackageUpgrade(context.Background(), request, dir, cfg); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(files[0])
	if string(before) != string(after) || len(packageSnapshots(t, dir)) != 1 {
		t.Fatal("retry overwrote the pre-migration snapshot")
	}
	if err := os.WriteFile(request, []byte("upgrade-snapshot.transaction2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotPackageUpgrade(context.Background(), request, dir, cfg); err != nil {
		t.Fatal(err)
	}
	if len(packageSnapshots(t, dir)) != 2 {
		t.Fatal("next package transaction must retain the old snapshot and capture a new one")
	}
}

func TestPackageUpgradeSnapshotFailureBlocksMigrations(t *testing.T) {
	dir, request, cfg := packageSnapshotFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "backups"), []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	eng, err := boot(context.Background(), bootConfig{DataDir: dir, Engine: "sqlite", DSN: cfg.DSN,
		Version: "test", ServeMode: true, upgradeSnapshotRequest: request,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if eng != nil {
		_ = eng.Close()
	}
	if err == nil {
		t.Fatal("boot accepted a failed pre-migration snapshot")
	}
	db, err := sql.Open("sqlite", cfg.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='orgs'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed snapshot allowed migration: orgs=%d err=%v", count, err)
	}
}

func TestPackageUpgradeSnapshotAbsentAndInvalidRequest(t *testing.T) {
	dir, request, cfg := packageSnapshotFixture(t)
	if _, err := snapshotPackageUpgrade(context.Background(), request+"-absent", dir, cfg); err != nil {
		t.Fatal(err)
	}
	if len(packageSnapshots(t, dir)) != 0 {
		t.Fatal("fresh install took an upgrade snapshot")
	}
	if err := os.WriteFile(request, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotPackageUpgrade(context.Background(), request, dir, cfg); err == nil {
		t.Fatal("empty request silently bypassed the snapshot")
	}
}

func TestPackageUpgradeSnapshotPostgres(t *testing.T) {
	source := newPGFixture(t, "pkgsnapshot")
	t.Setenv("PATH", source.binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	source.exec(t, "CREATE TABLE package_upgrade_witness (value text); INSERT INTO package_upgrade_witness VALUES ('before')")
	dir, request, _ := packageSnapshotFixture(t)
	cfg := store.Config{Engine: store.EnginePostgres, DSN: source.dsn, AllowPrivilegedRole: true}
	if _, err := snapshotPackageUpgrade(t.Context(), request, dir, cfg); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "backups", "pre-upgrade", "*", "dump.pgcustom"))
	if err != nil || len(files) != 1 {
		t.Fatalf("Postgres snapshot: %v %v", files, err)
	}
	restored := newPGFixture(t, "pkgrestore")
	if err := runPgRestore(t.Context(), restored.bin("pg_restore"), restored.dsn, files[0]); err != nil {
		t.Fatal(err)
	}
	if restored.count(t, "SELECT count(*) FROM package_upgrade_witness WHERE value='before'") != 1 {
		t.Fatal("Postgres snapshot did not restore the pre-upgrade data")
	}
	// The package opt-in must not relax the existing DR CLI's own policy.
	if err := preflightPostgresDR(t.Context(), drFlags{engineKind: "postgres", dsn: source.dsn}, "backup"); err == nil {
		t.Fatal("package privilege option leaked into DR CLI")
	}
	// A new request with the admin pointed at another DB must leave no dump.
	cfg.AdminDSN = restored.dsn
	if err := os.WriteFile(request, []byte("upgrade-snapshot.wrongdatabase\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotPackageUpgrade(t.Context(), request, dir, cfg); err == nil || !strings.Contains(err.Error(), "reached database") {
		t.Fatalf("wrong admin database was not refused: %v", err)
	}
	files, _ = filepath.Glob(filepath.Join(dir, "backups", "pre-upgrade", "*", "dump.pgcustom"))
	if len(files) != 1 {
		t.Fatal("failed snapshot published a second dump")
	}
}

func TestPackageUpgradeSnapshotPostgresInvalidOutput(t *testing.T) {
	source := newPGFixture(t, "pkginvalidoutput")
	for _, missing := range []bool{true, false} {
		t.Run(fmt.Sprintf("missing=%t", missing), func(t *testing.T) {
			dir, request, _ := packageSnapshotFixture(t)
			if missing {
				// runPgDump creates the dump file itself before binding pg_dump's stdout (SELinux),
				// so model a dump runner that returns nil without creating the snapshot file to pin
				// snapshotPackageUpgrade's os.Stat filesystem-error wrapping.
				prev := pgDumpRunner
				t.Cleanup(func() { pgDumpRunner = prev })
				pgDumpRunner = func(context.Context, string, string, string) error { return nil }
			} else {
				// runPgDump binds the dump file to pg_dump's stdout (no --file flag): a dump tool
				// that exits 0 without writing anything to stdout leaves a 0-byte snapshot file.
				binDir := t.TempDir()
				if err := os.WriteFile(filepath.Join(binDir, "pg_dump"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			cfg := store.Config{Engine: store.EnginePostgres, DSN: source.dsn, AllowPrivilegedRole: true}
			_, err := snapshotPackageUpgrade(t.Context(), request, dir, cfg)
			if missing {
				var pathErr *os.PathError
				if !errors.Is(err, os.ErrNotExist) || !errors.As(err, &pathErr) || pathErr.Op != "stat" {
					t.Fatalf("missing snapshot must preserve the filesystem cause: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "nonempty file") {
				t.Fatalf("empty snapshot must be rejected: %v", err)
			}
			entries, readErr := os.ReadDir(filepath.Join(dir, "backups", "pre-upgrade"))
			if readErr != nil || len(entries) != 0 {
				t.Fatalf("invalid snapshot was published or staging was retained: %v %v", entries, readErr)
			}
		})
	}
}

func TestPackageUpgradeSnapshotPostgresSplitRoles(t *testing.T) {
	source := newPGSplitFixture(t, "pkgsnapshot", true)
	t.Setenv("PATH", source.binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir, request, _ := packageSnapshotFixture(t)
	source.seed(t, dir)
	cfg := store.Config{Engine: store.EnginePostgres, DSN: source.appDSN,
		OwnerDSN: source.ownerDSN, AdminDSN: source.adminDSN}
	if _, err := snapshotPackageUpgrade(t.Context(), request, dir, cfg); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "backups", "pre-upgrade", "*", "dump.pgcustom"))
	if err != nil || len(files) != 1 {
		t.Fatalf("split-role Postgres snapshot: %v %v", files, err)
	}
	restored := newPGFixture(t, "pkgsplitrestore")
	if err := runPgRestore(t.Context(), restored.bin("pg_restore"), restored.dsn, files[0]); err != nil {
		t.Fatal(err)
	}
	// Boot also creates the default organization; compare the complete estate.
	want := source.superScalar(t, "SELECT count(*) FROM orgs")
	if got := restored.count(t, "SELECT count(*) FROM orgs"); got != want || got < 4 {
		t.Fatalf("snapshot tenant count under FORCE RLS: got %d, want %d (at least 4)", got, want)
	}
	if err := os.WriteFile(request, []byte("upgrade-snapshot.missingadmin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.AdminDSN = ""
	_, err = snapshotPackageUpgrade(t.Context(), request, dir, cfg)
	if err == nil || !strings.Contains(err.Error(), "--admin-dsn") {
		t.Fatalf("ordinary app role silently used as backup fallback: %v", err)
	}
	// Only an operator can add the admin DSN, so the unit must not restart on it.
	if got := exitcode.From(err); got != exitcode.Refused {
		t.Fatalf("missing --admin-dsn exits %d, want Refused (%d)", got, exitcode.Refused)
	}
}

// A retry may see a completed snapshot after any ancestor sync failed. It must
// repair durability before boot is allowed to open (and migrate) the source.
func TestPackageUpgradeSnapshotAncestorSyncFailure(t *testing.T) {
	for _, retry := range []bool{false, true} {
		for _, ancestor := range []string{"pre-upgrade", "backups", "data"} {
			t.Run(fmt.Sprintf("retry=%t/%s", retry, ancestor), func(t *testing.T) {
				dir, request, cfg := packageSnapshotFixture(t)
				if retry {
					if _, err := snapshotPackageUpgrade(t.Context(), request, dir, cfg); err != nil {
						t.Fatal(err)
					}
				}
				paths := map[string]string{
					"pre-upgrade": filepath.Join(dir, "backups", "pre-upgrade"),
					"backups":     filepath.Join(dir, "backups"),
					"data":        dir,
				}
				injected := errors.New("injected directory sync failure")
				_, err := snapshotPackageUpgradeWithSync(t.Context(), request, dir, cfg, func(path string) error {
					if path == paths[ancestor] {
						return injected
					}
					return syncDir(path)
				})
				if !errors.Is(err, injected) {
					t.Fatalf("snapshot accepted unsynced %s: %v", ancestor, err)
				}
				files := packageSnapshots(t, dir)
				if len(files) != 1 {
					t.Fatalf("expected published snapshot before ancestor sync: %v", files)
				}
				before, err := os.ReadFile(files[0])
				if err != nil {
					t.Fatal(err)
				}
				packageSnapshotSQL(t, cfg.DSN, "UPDATE upgrade_witness SET value='after'")
				if _, err := snapshotPackageUpgrade(t.Context(), request, dir, cfg); err != nil {
					t.Fatal(err)
				}
				after, err := os.ReadFile(files[0])
				if err != nil || string(before) != string(after) {
					t.Fatalf("durability retry replaced the original snapshot: %v", err)
				}
			})
		}
	}
}

// The pre-migration snapshot has no time limit of its own: a large store on a slow disk takes
// as long as it takes, and the first start after the upgrade waits for it instead of failing.
func TestPackageUpgradeSnapshotHasNoDeadline(t *testing.T) {
	dir, request, cfg := packageSnapshotFixture(t)
	prev := packageSnapshotSQLite
	t.Cleanup(func() { packageSnapshotSQLite = prev })
	packageSnapshotSQLite = func(ctx context.Context, src, dst string) error {
		if deadline, ok := ctx.Deadline(); ok {
			return fmt.Errorf("the snapshot would be cut at %s", deadline.Format(time.RFC3339))
		}
		return prev(ctx, src, dst)
	}
	if _, err := snapshotPackageUpgrade(context.Background(), request, dir, cfg); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if got := packageSnapshots(t, dir); len(got) != 1 {
		t.Fatalf("snapshots = %v, want one", got)
	}
}

func TestPackageUpgradeSnapshotPrunesOldestKeepingNewest(t *testing.T) {
	dir, request, cfg := packageSnapshotFixture(t)
	parent := filepath.Join(dir, "backups", "pre-upgrade")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	// An operator file or foreign staging directory must never be touched by pruning.
	sentinel := filepath.Join(parent, "README.txt")
	if err := os.WriteFile(sentinel, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	keys := make([]string, 0, 5)
	baseTime := time.Now().Add(-10 * time.Hour)
	for i := 1; i <= 5; i++ {
		if err := os.WriteFile(request, []byte(fmt.Sprintf("upgrade-snapshot.tx%d\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		key, err := snapshotPackageUpgrade(context.Background(), request, dir, cfg)
		if err != nil {
			t.Fatalf("tx%d snapshot: %v", i, err)
		}
		keys = append(keys, key)
		// Assign deterministic monotonic timestamps to transactions 1..4, and set
		// transaction 5's mtime in the past (clock skew) before a retry to verify the
		// current snapshot key is always kept.
		ts := baseTime.Add(time.Duration(i) * time.Hour)
		if err := os.Chtimes(filepath.Join(parent, key), ts, ts); err != nil {
			t.Fatal(err)
		}
	}

	files := packageSnapshots(t, dir)
	if len(files) != maxPreUpgradeSnapshots {
		t.Fatalf("kept %d snapshots, want %d: %v", len(files), maxPreUpgradeSnapshots, files)
	}
	kept := map[string]bool{}
	for _, f := range files {
		kept[filepath.Base(filepath.Dir(f))] = true
	}
	for _, dropped := range keys[:2] {
		if kept[dropped] {
			t.Errorf("oldest snapshot %s was not pruned", dropped)
		}
	}
	for _, want := range keys[2:] {
		if !kept[want] {
			t.Errorf("recent snapshot %s was pruned", want)
		}
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("non-snapshot file was removed by pruning: %v", err)
	}

	// Clock-skew protection: even if the current snapshot has an older mtime than
	// more than maxPreUpgradeSnapshots-1 peers, pruning must still keep it.
	extraKey := strings.Repeat("a", 64)
	if err := os.MkdirAll(filepath.Join(parent, extraKey), 0o700); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(filepath.Join(parent, extraKey), future, future); err != nil {
		t.Fatal(err)
	}
	past := baseTime.Add(-24 * time.Hour)
	if err := os.Chtimes(filepath.Join(parent, keys[4]), past, past); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotPackageUpgrade(context.Background(), request, dir, cfg); err != nil {
		t.Fatalf("retry newest under clock skew: %v", err)
	}
	if _, err := os.Stat(filepath.Join(parent, keys[4], "olivares.db")); err != nil {
		t.Fatalf("current snapshot %s was deleted under clock skew: %v", keys[4], err)
	}
}

// A start killed during its capture leaves its staging directory, up to a full copy of the store,
// and nothing else ever removes it. The next capture does. Whatever is not certainly such a
// leftover stays, and the log names it.
func TestPackageUpgradeSnapshotRemovesAbandonedStage(t *testing.T) {
	dir, request, cfg := packageSnapshotFixture(t)
	parent := filepath.Join(dir, "backups", "pre-upgrade")
	old, later := time.Now().Add(-24*time.Hour), time.Now().Add(time.Hour)
	plant := func(name string, folder, file time.Time, files ...string) string {
		t.Helper()
		path := filepath.Join(parent, name)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(path, f), []byte("partial"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(filepath.Join(path, f), file, file); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(path, folder, folder); err != nil {
			t.Fatal(err)
		}
		return path
	}
	abandoned := []string{
		plant(".snapshot-1", old, old, "olivares.db", "olivares.db-journal"),
		plant(".snapshot-2", old, old, "dump.pgcustom"),
		plant(".snapshot-3", old, old), // killed before its first byte
	}
	live := plant(".snapshot-4", old, old, "olivares.db") // another start is capturing into it
	unlock, locked := tryLockDir(live)
	if !locked {
		t.Skip("this filesystem locks no directory")
	}
	defer unlock()
	doubted := []string{
		live,
		plant(".snapshot-5", later, old, "olivares.db"),              // made after this start
		plant(".snapshot-6", old, later, "olivares.db"),              // still being written, without a lock
		plant(".snapshot-7", old, old, "olivares.db", "report.json"), // holds what no capture writes
		plant(".snapshot-daily", old, old, "olivares.db"),            // another program's name
	}
	silent := []string{plant("operator-copy", old, old, "olivares.db"), filepath.Join(parent, ".snapshot-8")}
	if err := os.WriteFile(silent[1], []byte("a file, not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}

	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(previous)
	key, err := snapshotPackageUpgrade(context.Background(), request, dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range abandoned {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("abandoned staging directory %s is still there (%v)", path, err)
		}
	}
	for _, path := range doubted {
		if _, err := os.Lstat(filepath.Join(path, "olivares.db")); err != nil {
			t.Errorf("%s must stay: %v", path, err)
		}
		if !strings.Contains(logged.String(), "path="+path+" ") {
			t.Errorf("the log does not name %s, which stays:\n%s", path, logged.String())
		}
	}
	for _, path := range append(silent, filepath.Join(parent, key, "olivares.db")) {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("%s must stay: %v", path, err)
		}
	}
}

// The capture itself holds the lock that keeps its directory from another start's removal: here the
// other start began later, so that nothing but the lock protects it.
func TestPackageUpgradeSnapshotAtWorkIsNotRemoved(t *testing.T) {
	dir, request, cfg := packageSnapshotFixture(t)
	parent := filepath.Join(dir, "backups", "pre-upgrade")
	if unlock, locked := tryLockDir(dir); !locked {
		t.Skip("this filesystem locks no directory")
	} else {
		unlock()
	}
	capture := packageSnapshotSQLite
	defer func() { packageSnapshotSQLite = capture }()
	packageSnapshotSQLite = func(ctx context.Context, src, dst string) error {
		if err := capture(ctx, src, dst); err != nil {
			return err
		}
		removeAbandonedSnapshotStages(parent, time.Now().Add(time.Hour))
		return nil
	}
	key, err := snapshotPackageUpgrade(context.Background(), request, dir, cfg)
	if err != nil {
		t.Fatalf("another start removed a capture at work: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(parent, key, "olivares.db")); err != nil {
		t.Fatal(err)
	}
}

func TestPackageUpgradeSnapshotDiskFullRefusesBeforeMigration(t *testing.T) {
	dir, request, cfg := packageSnapshotFixture(t)
	// Seed a prior completed snapshot to verify disk-full failure does not harm it.
	if err := os.WriteFile(request, []byte("upgrade-snapshot.prior\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	priorKey, err := snapshotPackageUpgrade(context.Background(), request, dir, cfg)
	if err != nil {
		t.Fatalf("prior snapshot: %v", err)
	}

	if err := os.WriteFile(request, []byte("upgrade-snapshot.full\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := packageSnapshotSQLite
	t.Cleanup(func() { packageSnapshotSQLite = prev })
	packageSnapshotSQLite = func(_ context.Context, _ string, dst string) error {
		_ = os.WriteFile(dst, []byte("partial"), 0o600)
		return &os.PathError{Op: "write", Path: dst, Err: syscall.ENOSPC}
	}

	eng, err := boot(context.Background(), bootConfig{
		DataDir: dir, Engine: "sqlite", DSN: cfg.DSN,
		Version: "test", ServeMode: true, upgradeSnapshotRequest: request,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if eng != nil {
		_ = eng.Close()
	}
	if err == nil {
		t.Fatal("boot succeeded when pre-upgrade snapshot hit ENOSPC")
	}
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("disk-full error lost ENOSPC cause: %v", err)
	}
	for _, want := range []string{"no space left on disk", "backups/pre-upgrade", "no migrations were applied", "restart olivares"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("disk-full refusal missing %q: %v", want, err)
		}
	}

	// Verify zero migrations ran on the source database.
	db, err := sql.Open("sqlite", cfg.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='orgs'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("ENOSPC snapshot allowed migration: orgs=%d err=%v", count, err)
	}

	// Verify staging directory was cleaned up and the prior snapshot survived intact.
	parent := filepath.Join(dir, "backups", "pre-upgrade")
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != priorKey {
		t.Fatalf("expected only prior snapshot %s after ENOSPC cleanup, got %v", priorKey, entries)
	}
}

func TestPackageUpgradeSnapshotIfNeededSkipsWhenAlreadyCurrent(t *testing.T) {
	dir := t.TempDir()
	dsn := filepath.Join(dir, "olivares.db")
	request := filepath.Join(t.TempDir(), "upgrade-snapshot")
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	// First boot creates and migrates the store to this binary's exact schema.
	eng, err := boot(context.Background(), bootConfig{
		DataDir: dir, Engine: "sqlite", DSN: dsn,
		Version: "test", ServeMode: true, Logger: quiet,
	})
	if err != nil {
		t.Fatalf("initial boot: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("initial close: %v", err)
	}

	// A conditional reinstall request against the already-current store must skip
	// the snapshot cleanly (and mark the request consumed).
	if err := os.WriteFile(request, []byte("upgrade-snapshot.if-needed.reinstall1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng, err = boot(context.Background(), bootConfig{
		DataDir: dir, Engine: "sqlite", DSN: dsn,
		Version: "test", ServeMode: true, upgradeSnapshotRequest: request, Logger: quiet,
	})
	if err != nil {
		t.Fatalf("reinstall boot refused: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("reinstall close: %v", err)
	}
	if files := packageSnapshots(t, dir); len(files) != 0 {
		t.Fatalf("reinstall of same version took unnecessary snapshots: %v", files)
	}

	// An unmigrated store facing an if-needed request (for example, an upgrade or
	// edition swap after removing the prior package) must still capture a snapshot
	// before any migration runs.
	unmigratedDir, unmigratedReq, unmigratedCfg := packageSnapshotFixture(t)
	if err := os.WriteFile(unmigratedReq, []byte("upgrade-snapshot.if-needed.swap1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng, err = boot(context.Background(), bootConfig{
		DataDir: unmigratedDir, Engine: "sqlite", DSN: unmigratedCfg.DSN,
		Version: "test", ServeMode: true, upgradeSnapshotRequest: unmigratedReq, Logger: quiet,
	})
	if err != nil {
		t.Fatalf("swap boot failed: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("swap close: %v", err)
	}
	if files := packageSnapshots(t, unmigratedDir); len(files) != 1 {
		t.Fatalf("if-needed request on unmigrated store published %d snapshots, want 1", len(files))
	}
}

// A PostgreSQL host set up as the docs say for a server without a cross-tenant admin role: the roles provisioned,
// the directory inventory routine installed (olivares db init --install-directory-inventory), and the service started
// with --dsn and --owner-dsn only. A reinstall of the same version (an if-needed snapshot request) finds the store
// current, so it needs neither --admin-dsn nor pg_dump: it takes no snapshot and starts. The same store one migration
// behind is not current: the start refuses without --admin-dsn, before any migration runs.
func TestPackageUpgradeSnapshotIfNeededPostgresReinstallNeedsNoAdminDSN(t *testing.T) {
	source := newPGSplitFixture(t, "pgreinstall", true)
	dir := t.TempDir()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	// Setup: the first start migrates the database, then the inventory routine is installed.
	source.seed(t, dir)
	super := strings.TrimSpace(os.Getenv(pgProbeDSN))
	if _, err := coreengine.ProvisionPostgres(t.Context(), super, store.PgProvisionSpec{
		Database: source.db, App: store.PgRole{Name: source.appRole}, Owner: store.PgRole{Name: source.ownerRole},
		InstallDirectoryInventory: true,
	}, true); err != nil {
		t.Fatalf("install the directory inventory routine: %v", err)
	}
	serve := func(request string) error {
		t.Helper()
		eng, err := boot(t.Context(), bootConfig{
			DataDir: dir, Engine: "postgres", DSN: source.appDSN, OwnerDSN: source.ownerDSN,
			Version: "test", ServeMode: true, upgradeSnapshotRequest: request, Logger: quiet,
		})
		if err != nil {
			return err
		}
		return eng.Close()
	}
	// The service as it runs on that host, with no admin DSN and no snapshot request.
	if err := serve(""); err != nil {
		t.Fatalf("start without --admin-dsn on a host with the inventory routine: %v", err)
	}
	snapshots := func() []string {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(dir, "backups", "pre-upgrade", "*", "dump.pgcustom"))
		if err != nil {
			t.Fatal(err)
		}
		return files
	}

	// The reinstall: no --admin-dsn, and no pg_dump anywhere on PATH.
	t.Setenv("PATH", t.TempDir())
	request := filepath.Join(t.TempDir(), "upgrade-snapshot")
	if err := os.WriteFile(request, []byte("upgrade-snapshot.if-needed.pgreinstall1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := serve(request); err != nil {
		t.Fatalf("same-version reinstall without --admin-dsn and pg_dump was refused: %v", err)
	}
	if files := snapshots(); len(files) != 0 {
		t.Fatalf("same-version reinstall took a snapshot: %v", files)
	}

	// The converse: the same store one migration behind this binary.
	owner, err := sql.Open("pgx", source.ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close() }()
	var latest int
	if err := owner.QueryRowContext(t.Context(), "SELECT max(version) FROM schema_migrations_core").Scan(&latest); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.ExecContext(t.Context(), "DELETE FROM schema_migrations_core WHERE version = $1", latest); err != nil {
		t.Fatalf("set the store one migration behind: %v", err)
	}
	// NeedsMigration answers that a migration is needed, so the start asks for the snapshot, which needs --admin-dsn.
	behind := filepath.Join(t.TempDir(), "upgrade-snapshot")
	if err := os.WriteFile(behind, []byte("upgrade-snapshot.if-needed.pgbehind1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = serve(behind)
	if err == nil || !strings.Contains(err.Error(), "--admin-dsn") {
		t.Fatalf("a start one migration behind without --admin-dsn: err = %v, want the refusal naming --admin-dsn", err)
	}
	if files := snapshots(); len(files) != 0 {
		t.Fatalf("the refused start left a snapshot: %v", files)
	}
	var still int
	if err := owner.QueryRowContext(t.Context(), "SELECT count(*) FROM schema_migrations_core WHERE version = $1", latest).Scan(&still); err != nil {
		t.Fatal(err)
	}
	if still != 0 {
		t.Fatalf("the refused start ran migration %d before its snapshot", latest)
	}
}
