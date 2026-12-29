// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

// sqliteTemplate prepares a fully migrated SQLite database once per schema set
// per test binary and serves isolated file copies to individual tests. Running
// all 104 SQLite module migrations and core schema steps from scratch takes
// ~17-21 s per test under -race; copying a cleanly checkpointed single-file
// template skips DDL while preserving full per-test database isolation and
// leaving every migration- and upgrade-specific test on fresh engine.Open calls.
type sqliteTemplate struct {
	register func(store.ExtensionRegistry) error
	once     sync.Once
	data     []byte
	err      error
}

var (
	sessionsSQLiteTemplate = &sqliteTemplate{
		register: func(reg store.ExtensionRegistry) error {
			return New().RegisterSchema(reg)
		},
	}
	sessionsGovernanceSQLiteTemplate = &sqliteTemplate{
		register: func(reg store.ExtensionRegistry) error {
			if err := New().RegisterSchema(reg); err != nil {
				return err
			}
			return governance.New().RegisterSchema(reg)
		},
	}
	sessionsComplianceSQLiteTemplate = &sqliteTemplate{
		register: func(reg store.ExtensionRegistry) error {
			if err := complianceschema.Register(reg); err != nil {
				return err
			}
			return New().RegisterSchema(reg)
		},
	}
)

func openSessionsTemplateStore(
	ctx context.Context,
	t testing.TB,
	cfg store.Config,
	register func(store.ExtensionRegistry) error,
) (store.Store, error) {
	t.Helper()
	return sessionsSQLiteTemplate.open(ctx, t, cfg, register)
}

func openSessionsGovernanceTemplateStore(
	ctx context.Context,
	t testing.TB,
	cfg store.Config,
	register func(store.ExtensionRegistry) error,
) (store.Store, error) {
	t.Helper()
	return sessionsGovernanceSQLiteTemplate.open(ctx, t, cfg, register)
}

func openSessionsComplianceTemplateStore(
	ctx context.Context,
	t testing.TB,
	cfg store.Config,
	register func(store.ExtensionRegistry) error,
) (store.Store, error) {
	t.Helper()
	return sessionsComplianceSQLiteTemplate.open(ctx, t, cfg, register)
}

func (tmpl *sqliteTemplate) bytes() ([]byte, error) {
	tmpl.once.Do(func() {
		tmpl.data, tmpl.err = buildSQLiteTemplate(tmpl.register)
	})
	return tmpl.data, tmpl.err
}

func (tmpl *sqliteTemplate) open(
	ctx context.Context,
	t testing.TB,
	cfg store.Config,
	register func(store.ExtensionRegistry) error,
) (store.Store, error) {
	t.Helper()
	// FreshBootstrap-only directory writer initialization and non-SQLite engines
	// always open directly without template seeding.
	if cfg.Engine != store.EngineSQLite || cfg.InitializeDirectoryWriter != nil {
		return engine.Open(ctx, cfg, register)
	}
	dsn := cfg.DSN
	switch {
	case dsn == "" || dsn == ":memory:":
		dest := filepath.Join(t.TempDir(), "sessions.db")
		if strings.ContainsAny(dest, "?#") {
			return engine.Open(ctx, cfg, register)
		}
		data, err := tmpl.bytes()
		if err != nil {
			return nil, err
		}
		if err := copySQLiteTemplateFile(dest, data, false); err != nil {
			return nil, err
		}
		// Match :memory:'s zero-fsync write throughput while retaining all
		// sqlstore pragmas (WAL, foreign_keys, recursive_triggers, secure_delete).
		cfg.DSN = dest + "?_pragma=synchronous(OFF)"
	case !strings.HasPrefix(dsn, "file:") && !strings.HasPrefix(dsn, ":") && !strings.ContainsAny(dsn, "?#"):
		// Seed a brand-new plain file target in place; never overwrite an
		// existing database file that a restart or reopen test is reopening.
		if _, statErr := os.Stat(dsn); errors.Is(statErr, os.ErrNotExist) {
			data, err := tmpl.bytes()
			if err != nil {
				return nil, err
			}
			if err := copySQLiteTemplateFile(dsn, data, true); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, err
			}
		}
	}
	return engine.Open(ctx, cfg, register)
}

func buildSQLiteTemplate(register func(store.ExtensionRegistry) error) ([]byte, error) {
	dir, err := os.MkdirTemp("", "olivares-sessions-sqlite-template-*")
	if err != nil {
		return nil, fmt.Errorf("create sqlite template dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	templatePath := filepath.Join(dir, "template.db")
	st, err := engine.Open(context.Background(), store.Config{
		Engine: store.EngineSQLite,
		DSN:    templatePath,
		Debug:  true,
	}, register)
	if err != nil {
		return nil, fmt.Errorf("migrate sqlite template: %w", err)
	}
	if err := st.Close(); err != nil {
		return nil, fmt.Errorf("close migrated sqlite template: %w", err)
	}

	// Truncate the WAL and switch back to DELETE journal mode so every migrated
	// page lives inside the single template file with zero WAL/SHM sidecars.
	raw, err := sql.Open("sqlite", templatePath)
	if err != nil {
		return nil, fmt.Errorf("open migrated sqlite template for checkpoint: %w", err)
	}
	raw.SetMaxOpenConns(1)
	var busy, logFrames, checkpointed int
	if err := raw.QueryRowContext(context.Background(), "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("checkpoint sqlite template wal: %w", err)
	}
	if busy != 0 {
		_ = raw.Close()
		return nil, fmt.Errorf("checkpoint sqlite template wal busy=%d (log=%d checkpointed=%d)", busy, logFrames, checkpointed)
	}
	var mode string
	if err := raw.QueryRowContext(context.Background(), "PRAGMA journal_mode = DELETE").Scan(&mode); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("switch sqlite template journal_mode to DELETE: %w", err)
	}
	if !strings.EqualFold(mode, "delete") {
		_ = raw.Close()
		return nil, fmt.Errorf("sqlite template journal_mode = %q, want delete", mode)
	}
	if err := raw.Close(); err != nil {
		return nil, fmt.Errorf("close checkpointed sqlite template: %w", err)
	}

	for _, suffix := range []string{"-wal", "-shm"} {
		if info, statErr := os.Stat(templatePath + suffix); statErr == nil && info.Size() > 0 {
			return nil, fmt.Errorf("sqlite template left non-empty sidecar %s (%d bytes)", suffix, info.Size())
		}
	}

	data, err := os.ReadFile(templatePath)
	if err != nil {
		return nil, fmt.Errorf("read sqlite template bytes: %w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("sqlite template file is empty")
	}
	return data, nil
}

// copySQLiteTemplateFile writes the full template bytes to a private temporary
// file in dest's directory and publishes it atomically so concurrent openers of
// dest can never observe a half-written file. When exclusive is true, it uses
// os.Link first to avoid clobbering an existing or concurrently published file,
// falling back to atomic os.Rename only when hard links are unsupported.
func copySQLiteTemplateFile(dest string, data []byte, exclusive bool) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create sqlite destination dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".sessions-template-*.tmp")
	if err != nil {
		return fmt.Errorf("create sqlite template temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod sqlite template temp file: %w", err)
	}
	if _, err := io.Copy(tmp, bytes.NewReader(data)); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("copy sqlite template: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close copied sqlite template: %w", err)
	}
	if exclusive {
		err := os.Link(tmpPath, dest)
		if err == nil {
			return nil
		}
		if errors.Is(err, os.ErrExist) {
			return os.ErrExist
		}
		if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
			return os.ErrExist
		}
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		return fmt.Errorf("rename copied sqlite template: %w", err)
	}
	cleanup = false
	return nil
}

type sqliteMasterRow struct {
	typ     string
	name    string
	tblName string
	sql     string
}

type sqliteSchemaSnapshot struct {
	rows        []sqliteMasterRow
	masterBytes []byte
	tables      int
	indexes     int
	triggers    int
	views       int
	userVersion int
	foreignKeys int
}

func inspectSQLiteSchema(t *testing.T, dsn, label string) sqliteSchemaSnapshot {
	t.Helper()
	ctx := context.Background()
	raw, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("%s: open sqlite: %v", label, err)
	}
	defer func() { _ = raw.Close() }()
	raw.SetMaxOpenConns(1)

	var snap sqliteSchemaSnapshot
	if err := raw.QueryRowContext(ctx, "PRAGMA user_version").Scan(&snap.userVersion); err != nil {
		t.Fatalf("%s: PRAGMA user_version: %v", label, err)
	}
	if err := raw.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&snap.foreignKeys); err != nil {
		t.Fatalf("%s: PRAGMA foreign_keys: %v", label, err)
	}

	fkRows, err := raw.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatalf("%s: PRAGMA foreign_key_check: %v", label, err)
	}
	defer func() { _ = fkRows.Close() }()
	if fkRows.Next() {
		var tbl, parent string
		var rowid sql.NullInt64
		var fkid int
		_ = fkRows.Scan(&tbl, &rowid, &parent, &fkid)
		t.Fatalf("%s: PRAGMA foreign_key_check violation: table=%s rowid=%v parent=%s fkid=%d", label, tbl, rowid, parent, fkid)
	}
	if err := fkRows.Err(); err != nil {
		t.Fatalf("%s: iterate PRAGMA foreign_key_check: %v", label, err)
	}

	rows, err := raw.QueryContext(ctx, `
SELECT type, name, tbl_name, COALESCE(sql, '')
FROM sqlite_master
WHERE type IN ('table', 'index', 'trigger', 'view')
ORDER BY type, name, tbl_name, COALESCE(sql, '')`)
	if err != nil {
		t.Fatalf("%s: query sqlite_master: %v", label, err)
	}
	defer func() { _ = rows.Close() }()

	var buf bytes.Buffer
	for rows.Next() {
		var r sqliteMasterRow
		if err := rows.Scan(&r.typ, &r.name, &r.tblName, &r.sql); err != nil {
			t.Fatalf("%s: scan sqlite_master: %v", label, err)
		}
		switch r.typ {
		case "table":
			snap.tables++
		case "index":
			snap.indexes++
		case "trigger":
			snap.triggers++
		case "view":
			snap.views++
		}
		snap.rows = append(snap.rows, r)
		fmt.Fprintf(&buf, "%s\t%s\t%s\t%s\n", r.typ, r.name, r.tblName, r.sql)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("%s: iterate sqlite_master: %v", label, err)
	}
	snap.masterBytes = buf.Bytes()
	return snap
}

func TestSQLiteTemplateCopyIsolatesTestsAndPreservesSchema(t *testing.T) {
	ctx := context.Background()

	// 1. Byte-exact schema and PRAGMA parity between a template-copied DB and a fresh engine.Open DB.
	freshPath := filepath.Join(t.TempDir(), "fresh.db")
	stFresh, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: freshPath, Debug: true}, New().RegisterSchema)
	if err != nil {
		t.Fatalf("open fresh store: %v", err)
	}
	if err := stFresh.Close(); err != nil {
		t.Fatalf("close fresh store: %v", err)
	}

	copiedPath := filepath.Join(t.TempDir(), "copied.db")
	stCopied, err := openSessionsTemplateStore(ctx, t, store.Config{Engine: store.EngineSQLite, DSN: copiedPath, Debug: true}, New().RegisterSchema)
	if err != nil {
		t.Fatalf("open template-copied store: %v", err)
	}
	if err := stCopied.Close(); err != nil {
		t.Fatalf("close template-copied store: %v", err)
	}

	freshSnap := inspectSQLiteSchema(t, freshPath+"?_pragma=foreign_keys(1)", "fresh")
	copiedSnap := inspectSQLiteSchema(t, copiedPath+"?_pragma=synchronous(OFF)&_pragma=foreign_keys(1)", "template-copied")
	if freshSnap.tables == 0 || freshSnap.indexes == 0 || freshSnap.triggers == 0 {
		t.Fatalf("fresh sqlite_master unexpectedly sparse: tables=%d indexes=%d triggers=%d views=%d",
			freshSnap.tables, freshSnap.indexes, freshSnap.triggers, freshSnap.views)
	}
	if copiedSnap.userVersion != freshSnap.userVersion {
		t.Fatalf("PRAGMA user_version mismatch: copied=%d, fresh=%d", copiedSnap.userVersion, freshSnap.userVersion)
	}
	if freshSnap.foreignKeys != 1 || copiedSnap.foreignKeys != 1 {
		t.Fatalf("PRAGMA foreign_keys mismatch: copied=%d, fresh=%d (want both 1)", copiedSnap.foreignKeys, freshSnap.foreignKeys)
	}
	if !bytes.Equal(copiedSnap.masterBytes, freshSnap.masterBytes) {
		limit := min(len(copiedSnap.rows), len(freshSnap.rows))
		for i := range limit {
			if copiedSnap.rows[i] != freshSnap.rows[i] {
				t.Fatalf("sqlite_master mismatch at row %d (copied %d rows vs fresh %d rows):\ncopied: %+v\nfresh:  %+v",
					i, len(copiedSnap.rows), len(freshSnap.rows), copiedSnap.rows[i], freshSnap.rows[i])
			}
		}
		t.Fatalf("sqlite_master row count mismatch: copied=%d, fresh=%d", len(copiedSnap.rows), len(freshSnap.rows))
	}

	// 2. Two in-memory-requested stores get isolated per-test copies with full schema.
	mA, mB := New(), New()
	stA, err := openSessionsTemplateStore(ctx, t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}, mA.RegisterSchema)
	if err != nil {
		t.Fatalf("open store A: %v", err)
	}
	t.Cleanup(func() { _ = stA.Close() })
	stB, err := openSessionsTemplateStore(ctx, t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}, mB.RegisterSchema)
	if err != nil {
		t.Fatalf("open store B: %v", err)
	}
	t.Cleanup(func() { _ = stB.Close() })

	if err := stA.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		_, err := sys.CreateOrg(ctx, model.Org{Name: "isolated-a", Slug: "isolated-a", Status: model.StatusActive})
		return err
	}); err != nil {
		t.Fatalf("seed org in store A: %v", err)
	}
	var orgsInB []model.Org
	if err := stB.System(ctx, func(sys store.SystemScope) error {
		var err error
		orgsInB, err = sys.ListOrgs(ctx)
		return err
	}); err != nil {
		t.Fatalf("list orgs in store B: %v", err)
	}
	for _, org := range orgsInB {
		if org.Slug == "isolated-a" {
			t.Fatalf("store B observed org written to store A: %+v", org)
		}
	}

	// 3. Concurrent template opens are race-safe under -race.
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m := New()
			st, err := openSessionsTemplateStore(ctx, t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}, m.RegisterSchema)
			if err != nil {
				errs <- err
				return
			}
			_ = st.Close()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent template open failed: %v", err)
	}

	// 4. Concurrent exclusive copies to the same path publish atomically without
	// exposing a half-written copy or leaving temporary files behind.
	tmplBytes, err := sessionsSQLiteTemplate.bytes()
	if err != nil {
		t.Fatalf("read template bytes: %v", err)
	}
	sharedDir := t.TempDir()
	sharedPath := filepath.Join(sharedDir, "concurrent-seed.db")
	start := make(chan struct{})
	stopReader := make(chan struct{})
	readerErr := make(chan error, 1)
	go func() {
		for {
			raw, rerr := os.ReadFile(sharedPath)
			switch {
			case rerr == nil:
				if !bytes.Equal(raw, tmplBytes) {
					readerErr <- fmt.Errorf("observed partial template file: got %d bytes, want %d", len(raw), len(tmplBytes))
					return
				}
			case !errors.Is(rerr, os.ErrNotExist):
				readerErr <- fmt.Errorf("read concurrent template path: %w", rerr)
				return
			}
			select {
			case <-stopReader:
				readerErr <- nil
				return
			default:
				runtime.Gosched()
			}
		}
	}()
	const concurrentWriters = 8
	writeResults := make(chan error, concurrentWriters)
	var writeWG sync.WaitGroup
	for range concurrentWriters {
		writeWG.Add(1)
		go func() {
			defer writeWG.Done()
			<-start
			writeResults <- copySQLiteTemplateFile(sharedPath, tmplBytes, true)
		}()
	}
	close(start)
	writeWG.Wait()
	close(stopReader)
	if rerr := <-readerErr; rerr != nil {
		t.Fatal(rerr)
	}
	close(writeResults)
	wins := 0
	for werr := range writeResults {
		switch {
		case werr == nil:
			wins++
		case errors.Is(werr, os.ErrExist):
		default:
			t.Fatalf("unexpected concurrent template copy error: %v", werr)
		}
	}
	if wins != 1 {
		t.Fatalf("concurrent exclusive copies succeeded %d times, want 1", wins)
	}
	leftovers, err := filepath.Glob(filepath.Join(sharedDir, ".sessions-template-*.tmp"))
	if err != nil {
		t.Fatalf("glob temp files: %v", err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("leftover template temp files after concurrent publish: %v", leftovers)
	}
	gotBytes, err := os.ReadFile(sharedPath)
	if err != nil {
		t.Fatalf("read published concurrent template: %v", err)
	}
	if !bytes.Equal(gotBytes, tmplBytes) {
		t.Fatalf("published concurrent template bytes differ: got %d bytes, want %d", len(gotBytes), len(tmplBytes))
	}

	// 5. Explicit file targets are seeded when absent and never overwritten on reopen.
	explicitPath := filepath.Join(t.TempDir(), "reopen.db")
	m1 := New()
	st1, err := openSessionsTemplateStore(ctx, t, store.Config{Engine: store.EngineSQLite, DSN: explicitPath, Debug: true}, m1.RegisterSchema)
	if err != nil {
		t.Fatalf("open explicit file store: %v", err)
	}
	if err := st1.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		_, err := sys.CreateOrg(ctx, model.Org{Name: "persisted", Slug: "persisted", Status: model.StatusActive})
		return err
	}); err != nil {
		_ = st1.Close()
		t.Fatalf("seed org in explicit store: %v", err)
	}
	if err := st1.Close(); err != nil {
		t.Fatalf("close explicit store: %v", err)
	}

	m2 := New()
	st2, err := openSessionsTemplateStore(ctx, t, store.Config{Engine: store.EngineSQLite, DSN: explicitPath, Debug: true}, m2.RegisterSchema)
	if err != nil {
		t.Fatalf("reopen explicit file store: %v", err)
	}
	defer func() { _ = st2.Close() }()
	foundPersisted := false
	if err := st2.System(ctx, func(sys store.SystemScope) error {
		orgs, err := sys.ListOrgs(ctx)
		if err != nil {
			return err
		}
		for _, org := range orgs {
			if org.Slug == "persisted" {
				foundPersisted = true
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("list orgs after reopen: %v", err)
	}
	if !foundPersisted {
		t.Fatal("reopening explicit file store lost persisted org")
	}
}
