// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/store"
)

// A console restore runs on a detached goroutine, and a stop (systemd,
// an upgrade, an OOM kill) between promoting the store and promoting the keys left
// the backup's database with the live keys. These tests stop the restore at every
// step boundary, as a process that ends there would (no further step runs), then
// start as serve does. Either the restore completed, or the state before it is
// back: never the store of one estate with the keys of another.

// stopConsoleRestoreAt runs a console restore of a real bundle over a live WAL
// store and ends its goroutine at stage. It reports whether stage was reached.
func stopConsoleRestoreAt(t *testing.T, stage string) (dataDir string, live *sql.DB, reached bool) {
	t.Helper()
	bundle, _ := buildTestBundle(t)
	return stopConsoleRestoreOfBundleAt(t, bundle, stage, nil)
}

// stopConsoleRestoreOfBundleAt is stopConsoleRestoreAt with a bundle of the caller's; before, when it
// is set, runs at each boundary the restore reaches before stage.
func stopConsoleRestoreOfBundleAt(t *testing.T, bundle, stage string, before func(at string)) (dataDir string, live *sql.DB, reached bool) {
	t.Helper()
	dataDir = t.TempDir()
	managed, err := sqlstore.Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dataDir, "olivares.db")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = managed.Close() })
	live, err = sql.Open("sqlite", filepath.Join(dataDir, "olivares.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = live.Close() })
	if _, err := live.Exec("PRAGMA journal_mode=WAL; CREATE TABLE marker(value TEXT); INSERT INTO marker VALUES ('live')"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "audit-signing.key"), []byte(liveSigningKey), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := newDRService(DRConfig{DataDir: dataDir, EngineKind: "sqlite", QuiesceStore: func(ctx context.Context) error {
		return managed.(interface{ QuiesceForSQLiteRestore(context.Context) error }).QuiesceForSQLiteRestore(ctx)
	}})
	svc.restoreBoundary = func(at string) {
		if consoleRestoreAtBoundary != nil {
			consoleRestoreAtBoundary(at, dataDir)
		}
		if at == stage {
			reached = true
			runtime.Goexit() // the process ends here: no later step runs
		}
		if before != nil && !reached {
			before(at)
		}
	}
	s := &Server{st: managed, log: slog.New(slog.NewTextHandler(io.Discard, nil)), drSvc: svc, version: "1.10.1"}
	job := svc.jobs.create(drJobRestore, "test")
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runRestore(context.Background(), job.ID, bundle, "correct horse battery staple", "test")
	}()
	<-done
	return dataDir, live, reached
}

func TestConsoleRestoreStoppedAtEachStepIsCompleteOrUndoneAtTheNextStart(t *testing.T) {
	for _, tc := range []struct {
		stage string
		// completed: the restore passed its commit point.
		completed bool
		// journal: the stop left the journal.
		journal bool
	}{
		{stage: "preserved"},
		{stage: "journaled", journal: true},
		{stage: "erasure_marked", journal: true},
		{stage: "store_promoted", journal: true},
		{stage: "keys_promoted", journal: true},
		{stage: "files_restored", journal: true},
		{stage: "committed", completed: true},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			dataDir, live, reached := stopConsoleRestoreAt(t, tc.stage)
			if !reached {
				t.Fatalf("the restore never reached the %s boundary", tc.stage)
			}
			journal := filepath.Join(dataDir, ConsoleRestoreJournal)
			if _, err := os.Stat(journal); (err == nil) != tc.journal {
				t.Fatalf("journal present=%t after a stop at %s, want %t", err == nil, tc.stage, tc.journal)
			}
			if tc.stage == "store_promoted" {
				// The window names: the backup's store with the live key.
				key, _ := os.ReadFile(filepath.Join(dataDir, "audit-signing.key"))
				var markers int
				_ = live.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='marker'").Scan(&markers)
				if string(key) != liveSigningKey || markers != 0 {
					t.Fatalf("precondition: a stop at store_promoted should leave the restored store with the live key (key live=%t, live table=%d)", string(key) == liveSigningKey, markers)
				}
			}

			// The next start, before it loads keys or opens the store.
			recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil)
			if err != nil {
				t.Fatalf("start after a stop at %s: %v", tc.stage, err)
			}
			if recovered != tc.journal {
				t.Fatalf("start after a stop at %s recovered=%t, want %t", tc.stage, recovered, tc.journal)
			}
			if _, err := os.Stat(journal); err == nil {
				t.Fatalf("the journal is still there after the start")
			}
			key, err := os.ReadFile(filepath.Join(dataDir, "audit-signing.key"))
			if err != nil {
				t.Fatal(err)
			}
			var markers int
			if err := live.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='marker'").Scan(&markers); err != nil {
				t.Fatal(err)
			}
			if tc.completed {
				if string(key) == liveSigningKey || markers != 0 {
					t.Fatalf("a restore past its commit point is not the restored estate: key live=%t, live table=%d", string(key) == liveSigningKey, markers)
				}
				return
			}
			var value string
			if err := live.QueryRow("SELECT value FROM marker").Scan(&value); err != nil || value != "live" {
				t.Fatalf("the store is not the one before the restore: value=%q err=%v", value, err)
			}
			if string(key) != liveSigningKey {
				t.Fatalf("the signing key is not the one before the restore")
			}
			if _, err := os.Stat(filepath.Join(dataDir, dr.ErasureReplayMarker)); err == nil {
				t.Fatalf("the restore's erasure replay marker is left on the previous estate")
			}
		})
	}
}

// A start with no journal changes nothing, and a data dir that does not exist
// yet (a fresh install) is not an error.
func TestRecoverInterruptedConsoleRestoreWithoutJournalIsANoop(t *testing.T) {
	for _, dir := range []string{"", filepath.Join(t.TempDir(), "absent"), t.TempDir()} {
		recovered, err := RecoverInterruptedConsoleRestore(dir, nil)
		if err != nil || recovered {
			t.Fatalf("RecoverInterruptedConsoleRestore(%q) = %t, %v; want false, nil", dir, recovered, err)
		}
	}
}
