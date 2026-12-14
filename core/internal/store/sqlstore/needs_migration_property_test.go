// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// NeedsMigration is a second, hand-written model of what the schema preparation does, and a false "current" skips
// the snapshot an upgrade takes before it migrates. These tests keep the two from drifting: on a store this binary
// has just prepared, they take away, one at a time, every tracked migration row the store holds (whatever table it
// lives in, found in the catalog, not in NeedsMigration's own list), every rollout control, and every table and index
// of a module's entities. For each, either NeedsMigration says a migration is needed, or opening the store, which
// runs the whole preparation, must change nothing a migration would change and must succeed. A tracker, control or
// module object the preparation acts on that NeedsMigration does not read makes these tests fail.

var needsMigrationPropertyFiles = fstest.MapFS{
	"sqlite/0001_idx.sql":   &fstest.MapFile{Data: []byte("CREATE INDEX IF NOT EXISTS nmp_items_note_idx ON nmp_items(tenant_id, note);")},
	"postgres/0001_idx.sql": &fstest.MapFile{Data: []byte("CREATE INDEX IF NOT EXISTS nmp_items_note_idx ON nmp_items(tenant_id, note);")},
}

func needsMigrationPropertyRegister(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  "nmp.item",
		Table: "nmp_items",
		Fields: []model.FieldSpec{
			{Name: "label", Kind: model.KindText, Nullable: true, Indexed: true},
			{Name: "note", Kind: model.KindText, Nullable: true},
			{Name: "code", Kind: model.KindText, Nullable: true},
		},
		Indexes: []model.IndexSpec{{Name: "nmp_items_code_label_idx", Columns: []string{"code", "label"}}},
	}); err != nil {
		return err
	}
	if err := reg.Register(model.EntityDescriptor{
		Kind:   "nmp.tag",
		Table:  "nmp_tags",
		Fields: []model.FieldSpec{{Name: "name", Kind: model.KindText, Nullable: true}},
	}); err != nil {
		return err
	}
	return reg.Migrations("nmp", needsMigrationPropertyFiles)
}

func TestNeedsMigrationAgreesWithThePreparationSQLite(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "olivares.db")
	cfg := store.Config{Engine: store.EngineSQLite, DSN: dsn}
	assertNeedsMigrationAgreesWithPreparation(t, cfg, cfg, func() (*sql.DB, error) { return sql.Open("sqlite", dsn) })
}

func TestNeedsMigrationAgreesWithThePreparationPostgres(t *testing.T) {
	requirePostgresSuperuserDSN(t, "the NeedsMigration property on PostgreSQL")
	pg := isolatedPGSplit(t)
	cfg := store.Config{Engine: store.EnginePostgres, DSN: pg.App, OwnerDSN: pg.Owner, MaxConns: 4}
	// The trackers and the module objects belong to the owner role, which is the role that changes them here.
	ownerCfg := store.Config{Engine: store.EnginePostgres, DSN: pg.Owner}
	assertNeedsMigrationAgreesWithPreparation(t, cfg, ownerCfg, func() (*sql.DB, error) { return sql.Open("pgx", pg.Owner) })
}

// npMutation takes one thing away from a current store and gives it back.
type npMutation struct {
	name    string
	apply   func(context.Context, *sql.DB) error
	restore func(context.Context, *sql.DB) error
}

func assertNeedsMigrationAgreesWithPreparation(t *testing.T, cfg, ownerCfg store.Config, openOwner func() (*sql.DB, error)) {
	t.Helper()
	ctx := context.Background()
	dia, ok := dialect.New(cfg.Engine)
	if !ok {
		t.Fatalf("no dialect for %s", cfg.Engine)
	}
	register := needsMigrationPropertyRegister

	prepare := func() error {
		st, err := Open(ctx, cfg, register)
		if err != nil {
			return err
		}
		return st.Close()
	}
	if err := prepare(); err != nil {
		t.Fatalf("first open: %v", err)
	}
	owner, err := openOwner()
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close() //nolint:errcheck // test pool

	fingerprint := func() []string {
		t.Helper()
		fp, err := npFingerprint(ctx, owner, dia, ownerCfg)
		if err != nil {
			t.Fatalf("fingerprint: %v", err)
		}
		return fp
	}
	needs := func() bool {
		t.Helper()
		n, err := NeedsMigration(ctx, cfg, register)
		if err != nil && !n {
			t.Fatalf("NeedsMigration returned an error with false: %v", err)
		}
		return n
	}

	// The base of the property: the store the preparation just made is current, and preparing it again changes nothing.
	if needs() {
		t.Fatal("NeedsMigration says a store this binary has just prepared needs a migration")
	}
	base := fingerprint()
	if err := prepare(); err != nil {
		t.Fatalf("second open: %v", err)
	}
	if got := fingerprint(); !slices.Equal(got, base) {
		t.Fatalf("preparing a current store changed it:\n%s", npDiff(base, got))
	}

	mutations, err := npMutations(ctx, owner, dia, ownerCfg)
	if err != nil {
		t.Fatal(err)
	}
	var tracked int
	for _, m := range mutations {
		if strings.HasPrefix(m.name, "tracked ") {
			tracked++
		}
	}
	// A store of this binary holds the core trackers, the module trackers and the guard trackers: if the catalog
	// listed only a handful, the enumeration, not the store, would be wrong and the property would prove nothing
	// (SQLite listed 47 when this was written).
	if tracked < 40 {
		t.Fatalf("the catalog lists %d tracked migration rows, want at least 40", tracked)
	}
	t.Logf("%d tracked migration rows, each deleted and put back", tracked)

	for _, m := range mutations {
		if err := m.apply(ctx, owner); err != nil {
			t.Fatalf("%s: take away: %v", m.name, err)
		}
		if !needs() {
			// NeedsMigration says current: the preparation must agree, by changing nothing and succeeding.
			before := fingerprint()
			if err := prepare(); err != nil {
				t.Fatalf("%s: NeedsMigration says the store is current, but the preparation refuses it: %v", m.name, err)
			}
			if after := fingerprint(); !slices.Equal(after, before) {
				t.Fatalf("%s: NeedsMigration says the store is current, but the preparation changed it, so the "+
					"snapshot before that change would be skipped:\n%s", m.name, npDiff(before, after))
			}
		}
		if err := m.restore(ctx, owner); err != nil {
			t.Fatalf("%s: give back: %v", m.name, err)
		}
		if needs() {
			t.Fatalf("%s: the store given back is not current", m.name)
		}
	}
}

// npMutations lists every tracked migration row (from the catalog), every rollout control, and every module table
// and index of the fixture's entities.
func npMutations(ctx context.Context, owner *sql.DB, dia dialect.Dialect, ownerCfg store.Config) ([]npMutation, error) {
	recs, err := MigrationStatus(ctx, ownerCfg)
	if err != nil {
		return nil, err
	}
	var out []npMutation
	for _, r := range recs {
		if r.Reverted {
			continue
		}
		table, version := r.Table, r.Version
		out = append(out, npRowMutation(fmt.Sprintf("tracked %s version %d", table, version), dia, table, "version = ?", version))
	}

	rows, err := owner.QueryContext(ctx, "SELECT control_key FROM "+dialect.ControlRolloutStateTable+" ORDER BY control_key")
	if err != nil {
		return nil, err
	}
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			_ = rows.Close()
			return nil, err
		}
		keys = append(keys, k)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, k := range keys {
		out = append(out, npRowMutation("rollout control "+k, dia, dialect.ControlRolloutStateTable, "control_key = ?", k))
	}

	for _, table := range []string{"nmp_items", "nmp_tags"} {
		hidden := table + "_nmp_hidden"
		out = append(out, npMutation{
			name:    "module table " + table,
			apply:   npExec("ALTER TABLE " + table + " RENAME TO " + hidden),
			restore: npExec("ALTER TABLE " + hidden + " RENAME TO " + table),
		})
		defs, err := npIndexDefinitions(ctx, owner, dia, table)
		if err != nil {
			return nil, err
		}
		for _, d := range defs {
			out = append(out, npMutation{
				name:    "module index " + d[0] + " on " + table,
				apply:   npExec("DROP INDEX " + d[0]),
				restore: npExec(d[1]),
			})
		}
	}
	return out, nil
}

func npExec(stmt string) func(context.Context, *sql.DB) error {
	return func(ctx context.Context, db *sql.DB) error {
		_, err := db.ExecContext(ctx, stmt)
		return err
	}
}

// npRowMutation deletes the rows of table matching where and inserts them back exactly as they were.
func npRowMutation(name string, dia dialect.Dialect, table, where string, args ...any) npMutation {
	var cols []string
	var saved [][]any
	return npMutation{
		name: name,
		apply: func(ctx context.Context, db *sql.DB) error {
			rows, err := db.QueryContext(ctx, dia.Rebind("SELECT * FROM "+table+" WHERE "+where), args...)
			if err != nil {
				return err
			}
			cols, err = rows.Columns()
			if err != nil {
				_ = rows.Close()
				return err
			}
			saved = nil
			for rows.Next() {
				vals := make([]any, len(cols))
				ptrs := make([]any, len(cols))
				for i := range vals {
					ptrs[i] = &vals[i]
				}
				if err := rows.Scan(ptrs...); err != nil {
					_ = rows.Close()
					return err
				}
				saved = append(saved, vals)
			}
			if err := rows.Close(); err != nil {
				return err
			}
			if len(saved) == 0 {
				return fmt.Errorf("no row of %s where %s", table, where)
			}
			_, err = db.ExecContext(ctx, dia.Rebind("DELETE FROM "+table+" WHERE "+where), args...)
			return err
		},
		restore: func(ctx context.Context, db *sql.DB) error {
			marks := strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", ")
			ins := dia.Rebind("INSERT INTO " + table + " (" + strings.Join(cols, ", ") + ") VALUES (" + marks + ")")
			for _, vals := range saved {
				if _, err := db.ExecContext(ctx, ins, vals...); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

// npIndexDefinitions returns each explicitly created index of table with the statement that creates it again;
// the indexes behind a primary key or a constraint have no such statement and are left out.
func npIndexDefinitions(ctx context.Context, db *sql.DB, dia dialect.Dialect, table string) ([][2]string, error) {
	var q string
	switch dia.Name() {
	case store.EngineSQLite:
		q = "SELECT name, sql FROM sqlite_master WHERE type = 'index' AND tbl_name = ? AND sql IS NOT NULL ORDER BY name"
	case store.EnginePostgres:
		q = "SELECT i.indexname, i.indexdef FROM pg_indexes i WHERE i.schemaname = pg_catalog.current_schema() AND i.tablename = $1 " +
			"AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = (quote_ident(i.schemaname) || '.' || quote_ident(i.indexname))::regclass) " +
			"ORDER BY i.indexname"
	default:
		return nil, fmt.Errorf("unsupported engine %q", dia.Name())
	}
	rows, err := db.QueryContext(ctx, q, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only query
	var out [][2]string
	for rows.Next() {
		var d [2]string
		if err := rows.Scan(&d[0], &d[1]); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// npFingerprint is what a migration changes: the tracked migration rows, the rollout controls, and the relations
// (tables, indexes, views, sequences) of the store's schema.
func npFingerprint(ctx context.Context, db *sql.DB, dia dialect.Dialect, ownerCfg store.Config) ([]string, error) {
	recs, err := MigrationStatus(ctx, ownerCfg)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range recs {
		out = append(out, fmt.Sprintf("tracked %s %d reverted=%t", r.Table, r.Version, r.Reverted))
	}
	var q string
	switch dia.Name() {
	case store.EngineSQLite:
		q = "SELECT 'control ' || control_key FROM " + dialect.ControlRolloutStateTable +
			" UNION ALL SELECT type || ' ' || name FROM sqlite_master WHERE name NOT LIKE 'sqlite_%'"
	case store.EnginePostgres:
		q = "SELECT 'control ' || control_key FROM " + dialect.ControlRolloutStateTable +
			" UNION ALL SELECT c.relkind::text || ' ' || c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace" +
			" WHERE n.nspname = pg_catalog.current_schema() AND c.relkind IN ('r', 'p', 'i', 'v', 'm', 'S')"
	default:
		return nil, fmt.Errorf("unsupported engine %q", dia.Name())
	}
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only query
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Sort(out)
	return out, nil
}

func npDiff(before, after []string) string {
	var b strings.Builder
	for _, s := range before {
		if !slices.Contains(after, s) {
			fmt.Fprintf(&b, "  - %s\n", s)
		}
	}
	for _, s := range after {
		if !slices.Contains(before, s) {
			fmt.Fprintf(&b, "  + %s\n", s)
		}
	}
	return b.String()
}
