// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	coreengine "github.com/olivaresai/olivares/core/engine"
)

// A boot that only an operator can fix exits Refused, which the service units name in
// RestartPreventExitStatus=. A failure a later start may not repeat keeps another code,
// so systemd still restarts it.
func TestServeBootRefusedExitCode(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	const newerCore = `INSERT INTO schema_migrations_core (version, name, applied_at, phase)
VALUES ('9999', 'from_a_newer_release', '2026-11-01T00:00:00Z', 'expand')` // above this binary's newest core migration
	for name, c := range map[string]struct {
		insert string
		newer  bool
	}{
		"store migrated by a newer release": {newerCore, true},
		"store carrying a version this build lacks": {`INSERT INTO schema_migrations_core (version, name, applied_at, phase)
VALUES ('12', 'from_a_newer_release', '2026-11-01T00:00:00Z', 'expand')`, false}, // below it, but not in the compiled plan
		"store a newer release migrated in a module only": {`INSERT INTO schema_migrations_mod_sessions (version, name, applied_at, phase)
VALUES (9999, '9999_from_a_newer_release.sql', '2026-11-01T00:00:00Z', 'expand')`, true},
	} {
		t.Run(name, func(t *testing.T) { schemaRefusedBoot(t, quiet, c.insert, c.newer, "") })
		// A supported DSN may carry write-capable pragmas; the refusal still writes nothing.
		t.Run(name+" through a DSN that asks for WAL", func(t *testing.T) {
			schemaRefusedBoot(t, quiet, c.insert, c.newer, "?_pragma=journal_mode(WAL)&_pragma=user_version(77)")
		})
	}

	t.Run("snapshot I/O failure stays restartable", func(t *testing.T) {
		dir, request, dbCfg := packageSnapshotFixture(t)
		if err := os.WriteFile(filepath.Join(dir, "backups"), []byte("blocked"), 0o600); err != nil {
			t.Fatal(err)
		}
		eng, err := boot(context.Background(), bootConfig{DataDir: dir, Engine: "sqlite", DSN: dbCfg.DSN,
			Version: "test", ServeMode: true, upgradeSnapshotRequest: request, Logger: quiet})
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatal("boot accepted a failed pre-migration snapshot")
		}
		if got := exitcode.From(err); got == exitcode.Refused {
			t.Fatalf("a snapshot I/O failure exits Refused, so systemd would never retry it: %v", err)
		}
	})
}

// schemaRefusedBoot boots a fresh store, records a migration in its history as a newer
// release would, leaves it in rollback journal mode, and requires the next boot to exit
// Refused without changing one byte of the store or creating a WAL, SHM or journal file. A store a newer release migrated also names the two ways back.
func schemaRefusedBoot(t *testing.T, quiet *slog.Logger, insert string, newer bool, dsnQuery string) {
	t.Helper()
	dir := t.TempDir()
	dsn := filepath.Join(dir, "olivares.db")
	cfg := bootConfig{DataDir: dir, Engine: "sqlite", DSN: dsn, Version: "test", ServeMode: true, Logger: quiet}
	eng, err := boot(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	// Close returned nil, so nothing of that engine may still hold the store. A newer release
	// may leave its store in rollback (DELETE) journal mode, which this binary's pool would
	// switch to WAL: the refusal must come before that write too. Leaving WAL needs the store to
	// itself, so a busy store here is a Close that reported clean with a writer alive.
	if err := execOnClosedStore(dsn, insert, "PRAGMA journal_mode=DELETE"); err != nil {
		stacks := make([]byte, 1<<20)
		t.Fatalf("the store is not free right after a Close that returned nil: %v\nwho is still running:\n%s", err, stacks[:runtime.Stack(stacks, true)])
	}
	before, err := os.ReadFile(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if before[18] != 1 || before[19] != 1 {
		t.Fatalf("fixture journal header = %d/%d, want rollback mode 1/1", before[18], before[19])
	}
	if dsnQuery != "" {
		cfg.DSN = dsn + dsnQuery // not file: here, boot reads that prefix as a secret reference
	}
	eng, err = boot(context.Background(), cfg)
	if eng != nil {
		_ = eng.Close()
	}
	if err == nil {
		t.Fatalf("boot accepted a store that records %s", insert)
	}
	if got := exitcode.From(err); got != exitcode.Refused {
		t.Fatalf("boot exits %d, want Refused (%d): %v", got, exitcode.Refused, err)
	}
	if newer {
		for _, want := range []string{"newer version of Olivares AI", "install that version", "restore the backup taken before the upgrade"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("refusal %q does not say %q", err, want)
			}
		}
	}
	after, err := os.ReadFile(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("the refused boot changed the store file (journal header %d/%d)", after[18], after[19])
	}
	for _, sidecar := range []string{dsn + "-wal", dsn + "-shm", dsn + "-journal"} {
		if _, err := os.Stat(sidecar); !os.IsNotExist(err) {
			t.Errorf("the refused boot left %s (stat: %v)", filepath.Base(sidecar), err)
		}
	}
}

// The packaged unit and the installer template must stop restarting on Refused, end
// a crash loop of any other code, let SIGTERM reach only the engine so it stops its
// sessions itself (with the engine-stopped reason the next start resumes), and keep the
// engine running when the kernel ends one of the service's programs for lack of memory.
func TestSystemdUnitsModelTheEngine(t *testing.T) {
	want := map[string]string{
		"Unit/StartLimitIntervalSec":       "120",
		"Unit/StartLimitBurst":             "5",
		"Service/KillMode":                 "mixed",
		"Service/OOMPolicy":                "continue",
		"Service/RestartPreventExitStatus": strconv.Itoa(exitcode.Refused),
	}
	for _, unit := range []string{"packaging/service/systemd.service", "packaging/systemd/olivares.service"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", unit))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		section := ""
		for sc := bufio.NewScanner(bytes.NewReader(raw)); sc.Scan(); {
			line := sc.Text()
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				section = strings.Trim(line, "[]")
			} else if key, value, ok := strings.Cut(line, "="); ok && !strings.HasPrefix(line, "#") {
				got[section+"/"+key] = value
			}
		}
		for key, value := range want {
			if got[key] != value {
				t.Errorf("%s: %s=%q, want %q", unit, key, got[key], value)
			}
		}
	}
}

// execOnClosedStore runs the statements on the store file through a connection of its own, with
// no busy timeout: on a store an engine has closed, nothing else holds a lock to wait for.
func execOnClosedStore(dsn string, statements ...string) error {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			return fmt.Errorf("%.40s: %w", statement, err)
		}
	}
	return nil
}

// TestServeBootGuardRefusalExitCode verifies that permanent store-guard boot
// refusals exit exitcode.Refused (15) so systemd does not restart-loop them.
func TestServeBootGuardRefusalExitCode(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("ErrGuardControlPlaneBootstrapInconsistent exits Refused", func(t *testing.T) {
		dir := t.TempDir()
		dsn := filepath.Join(dir, "olivares.db")
		// A partial guard control plane triggers ErrGuardControlPlaneBootstrapInconsistent.
		if err := execOnClosedStore(dsn, `CREATE TABLE olivares_guard_gate_events (id INTEGER PRIMARY KEY)`); err != nil {
			t.Fatal(err)
		}
		eng, err := boot(context.Background(), bootConfig{
			DataDir: dir, Engine: "sqlite", DSN: dsn, Version: "test", ServeMode: true, Logger: quiet,
		})
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatal("boot accepted a store with a partial guard control plane")
		}
		if !strings.Contains(err.Error(), "bootstrap state is inconsistent") {
			t.Fatalf("boot error = %v, want ErrGuardControlPlaneBootstrapInconsistent", err)
		}
		if got := exitcode.From(err); got != exitcode.Refused {
			t.Fatalf("ErrGuardControlPlaneBootstrapInconsistent boot exits %d, want Refused (%d): %v", got, exitcode.Refused, err)
		}
	})

	t.Run("ErrGuardBootstrapReceiptsInvalid exits Refused", func(t *testing.T) {
		dir := t.TempDir()
		dsn := filepath.Join(dir, "olivares.db")
		cfg := bootConfig{DataDir: dir, Engine: "sqlite", DSN: dsn, Version: "test", ServeMode: true, Logger: quiet}
		eng, err := boot(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := eng.Close(); err != nil {
			t.Fatal(err)
		}
		// Drop the append-only triggers on olivares_guard_receipts, delete all
		// bootstrap receipts, and restore the exact triggers so control-plane shape
		// passes and bootstrap receipt verification refuses.
		if err := deleteBootstrapReceiptsPreservingTriggers(dsn); err != nil {
			t.Fatal(err)
		}
		eng, err = boot(context.Background(), cfg)
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatal("boot accepted a store with missing bootstrap receipts")
		}
		if !errors.Is(err, coreengine.ErrGuardBootstrapReceiptsInvalid) {
			t.Fatalf("boot error = %v, want ErrGuardBootstrapReceiptsInvalid", err)
		}
		if got := exitcode.From(err); got != exitcode.Refused {
			t.Fatalf("ErrGuardBootstrapReceiptsInvalid boot exits %d, want Refused (%d): %v", got, exitcode.Refused, err)
		}
	})

	t.Run("ErrGuardManifestNoEdge exits Refused", func(t *testing.T) {
		dir := t.TempDir()
		dsn := filepath.Join(dir, "olivares.db")
		cfg := bootConfig{DataDir: dir, Engine: "sqlite", DSN: dsn, Version: "test", ServeMode: true, Logger: quiet}
		eng, err := boot(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := eng.Close(); err != nil {
			t.Fatal(err)
		}
		if err := execOnClosedStore(dsn, `DROP INDEX olivares_guard_receipts_target_idx`); err != nil {
			t.Fatal(err)
		}
		eng, err = boot(context.Background(), cfg)
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatal("boot accepted a store with a missing guard control-plane index")
		}
		if !errors.Is(err, coreengine.ErrGuardManifestNoEdge) {
			t.Fatalf("boot error = %v, want ErrGuardManifestNoEdge", err)
		}
		if got := exitcode.From(err); got != exitcode.Refused {
			t.Fatalf("ErrGuardManifestNoEdge boot exits %d, want Refused (%d): %v", got, exitcode.Refused, err)
		}
	})

	t.Run("ErrGuardControlPlaneShapeDivergent exits Refused", func(t *testing.T) {
		dir := t.TempDir()
		dsn := filepath.Join(dir, "olivares.db")
		cfg := bootConfig{DataDir: dir, Engine: "sqlite", DSN: dsn, Version: "test", ServeMode: true, Logger: quiet}
		eng, err := boot(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := eng.Close(); err != nil {
			t.Fatal(err)
		}
		if err := execOnClosedStore(dsn, `DROP TRIGGER olivares_guard_receipts_no_delete`); err != nil {
			t.Fatal(err)
		}
		eng, err = boot(context.Background(), cfg)
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatal("boot accepted a store with a dropped guard control-plane trigger")
		}
		if got := exitcode.From(err); got != exitcode.Refused {
			t.Fatalf("ErrGuardControlPlaneShapeDivergent boot exits %d, want Refused (%d): %v", got, exitcode.Refused, err)
		}
	})

	t.Run("classifyStoreOpenError keeps transient errors restartable", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
			want int
		}{
			{"ErrGuardManifestNoEdge", coreengine.ErrGuardManifestNoEdge, exitcode.Refused},
			{"ErrGuardBootstrapReceiptsInvalid", coreengine.ErrGuardBootstrapReceiptsInvalid, exitcode.Refused},
			{"ErrGuardManifestNoEdge joined with sql.ErrConnDone", errors.Join(coreengine.ErrGuardManifestNoEdge, sql.ErrConnDone), exitcode.Err},
			{"ErrGuardManifestNoEdge joined with context.Canceled", errors.Join(coreengine.ErrGuardManifestNoEdge, context.Canceled), exitcode.Err},
			{"transient db error", errors.New("database is locked"), exitcode.Err},
		} {
			got := exitcode.From(classifyStoreOpenError(tc.err))
			if got != tc.want {
				t.Errorf("classifyStoreOpenError(%s) exit = %d, want %d", tc.name, got, tc.want)
			}
		}
	})
}

func deleteBootstrapReceiptsPreservingTriggers(dsn string) error {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query(`SELECT name, sql FROM sqlite_master WHERE type = 'trigger' AND tbl_name = 'olivares_guard_receipts' ORDER BY name`)
	if err != nil {
		return err
	}
	type trg struct{ name, ddl string }
	var trgs []trg
	for rows.Next() {
		var item trg
		if err := rows.Scan(&item.name, &item.ddl); err != nil {
			_ = rows.Close()
			return err
		}
		trgs = append(trgs, item)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(trgs) == 0 {
		return errors.New("expected append-only triggers on olivares_guard_receipts")
	}
	for _, item := range trgs {
		if _, err := db.Exec(`DROP TRIGGER ` + item.name); err != nil {
			return err
		}
	}
	res, err := db.Exec(`DELETE FROM olivares_guard_receipts WHERE receipt_kind = 'bootstrap'`)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("deleted 0 bootstrap receipt rows, want >= 1")
	}
	for _, item := range trgs {
		if _, err := db.Exec(item.ddl); err != nil {
			return err
		}
	}
	return nil
}
