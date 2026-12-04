// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A store from before v34 (the secret_entries of 0.9) gains the four last-use columns
// once, in one migration, with every secret as it was: its sealed value byte for byte,
// its version and its updated_at, and no invented use. A second start changes nothing.
// RecordSecretUse then writes the use without making it an edit.
func TestLastUseColumnsFromAStoreBeforeV34(t *testing.T) {
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			s, cfg, users, _ := f2aFreshTarget(t, engine)
			var kept model.SecretEntry
			if err := s.AuthMutate(ctx, func(as store.AuthScope) error {
				var err error
				kept, err = as.Secrets().Create(ctx, model.SecretEntry{
					Scope: model.SystemTenantID, Name: "connection/billing",
					ValueSealed: "v1:sealed-fixture-bytes", Hint: "sha256:0123", Description: "from 0.9",
				})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			driver, dsn := "sqlite", cfg.DSN
			if engine == store.EnginePostgres {
				driver, dsn = "pgx", cfg.OwnerDSN
			}
			db, err := sql.Open(driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, stmt := range []string{
				"ALTER TABLE secret_entries DROP COLUMN last_used_at",
				"ALTER TABLE secret_entries DROP COLUMN last_used_kind",
				"ALTER TABLE secret_entries DROP COLUMN last_used_person",
				"ALTER TABLE secret_entries DROP COLUMN last_used_session",
				"DELETE FROM schema_migrations_core WHERE version>=34",
			} {
				if _, err := db.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			readBack := func(st store.Store) model.SecretEntry {
				t.Helper()
				var got model.SecretEntry
				if err := st.AuthView(ctx, func(as store.AuthScope) error {
					var err error
					got, err = as.Secrets().Get(ctx, kept.ID)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return got
			}
			recorded := func() int {
				t.Helper()
				var n int
				if err := db.QueryRow("SELECT COUNT(*) FROM schema_migrations_core WHERE version=34 AND name='secret_entry_last_use'").Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			for start := 1; start <= 2; start++ {
				reopened, err := Open(ctx, cfg, nil)
				if err != nil {
					t.Fatalf("start %d of a store without v34: %v", start, err)
				}
				columns, err := reopened.(*sqlStore).dia.TableColumns(ctx, reopened.(*sqlStore).db, "secret_entries")
				if err != nil || !columns["last_used_at"] || !columns["last_used_kind"] || !columns["last_used_person"] || !columns["last_used_session"] {
					t.Fatalf("start %d: v34 did not add the last-use columns: %v %v", start, columns, err)
				}
				if n := recorded(); n != 1 {
					t.Fatalf("start %d: v34 recorded %d times, want once", start, n)
				}
				got := readBack(reopened)
				if got.ValueSealed != kept.ValueSealed || got.Hint != kept.Hint || got.Version != kept.Version ||
					!got.UpdatedAt.Time().Equal(kept.UpdatedAt.Time()) || got.LastUse != (model.SecretLastUse{}) {
					t.Fatalf("start %d: the migration changed the secret or invented a use: %+v", start, got)
				}
				if err := reopened.Close(); err != nil {
					t.Fatal(err)
				}
			}
			reopened, err := Open(ctx, cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reopened.Close() })
			at := model.NewTimestamp(time.Date(2026, 11, 14, 1, 0, 0, 0, time.UTC))
			use := model.SecretLastUse{At: &at, Kind: "session", Person: users[0].ID, Session: "run-0001"}
			if err := reopened.AuthView(ctx, func(as store.AuthScope) error {
				return as.RecordSecretUse(ctx, kept.ID, use)
			}); !errors.Is(err, store.ErrReadOnly) {
				t.Errorf("a use written in a read transaction = %v, want ErrReadOnly", err)
			}
			if err := reopened.AuthMutate(ctx, func(as store.AuthScope) error {
				return as.RecordSecretUse(ctx, kept.ID, use)
			}); err != nil {
				t.Fatal(err)
			}
			got := readBack(reopened)
			if got.LastUse.At == nil || !got.LastUse.At.Time().Equal(at.Time()) || got.LastUse.Kind != "session" ||
				got.LastUse.Person != users[0].ID || got.LastUse.Session != "run-0001" {
				t.Fatalf("last use = %+v, want %+v", got.LastUse, use)
			}
			if got.Version != kept.Version || !got.UpdatedAt.Time().Equal(kept.UpdatedAt.Time()) {
				t.Fatalf("a recorded use made the secret an edit: version %d->%d", kept.Version, got.Version)
			}
			if err := reopened.AuthMutate(ctx, func(as store.AuthScope) error {
				return as.RecordSecretUse(ctx, model.NewID(), use)
			}); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("a use of no secret = %v, want ErrNotFound", err)
			}
		})
	}
}

// secretUseTallyObjects lists, in a fixed order, every catalog object that makes up the
// secret use tally on the engine: its columns, its indexes and its tenant isolation guard
// (SQLite: the scope triggers; PostgreSQL: forced row-level security and its policy). Two
// databases whose lists are equal hold the same relation, guard included.
func secretUseTallyObjects(t *testing.T, db *sql.DB, engine store.Engine) []string {
	t.Helper()
	query := `SELECT type || ' ' || name || ' ' || COALESCE(sql, '') FROM sqlite_master
		WHERE tbl_name = 'secret_use_tallies' ORDER BY type, name`
	if engine == store.EnginePostgres {
		query = `SELECT o FROM (
			SELECT 'column ' || column_name || ' ' || data_type || ' ' || is_nullable AS o FROM information_schema.columns
				WHERE table_schema = current_schema() AND table_name = 'secret_use_tallies'
			UNION ALL SELECT 'index ' || indexname || ' ' || indexdef FROM pg_indexes
				WHERE schemaname = current_schema() AND tablename = 'secret_use_tallies'
			UNION ALL SELECT 'policy ' || policyname || ' ' || cmd || ' ' || COALESCE(qual, '') || ' ' || COALESCE(with_check, '')
				FROM pg_policies WHERE schemaname = current_schema() AND tablename = 'secret_use_tallies'
			UNION ALL SELECT 'rls ' || relrowsecurity::text || ' force ' || relforcerowsecurity::text FROM pg_class
				WHERE oid = to_regclass('secret_use_tallies')
		) objects ORDER BY o`
	}
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			t.Fatal(err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// An existing store whose schema holds no secret use tally, the schema this product wrote
// before the tally existed, starts, twice: one migration creates the relation and its
// tenant isolation guard together, exactly as a fresh store holds them, and records itself
// once. The guard is live: a transaction bound to another tenant reads none of the tallies
// (PostgreSQL) or cannot change them (SQLite), and a person's tallies read for one
// organization never include another organization's secret. A store that already holds
// the relation keeps it and its counts.
func TestAnExistingStoreWithoutTheSecretUseTallyGainsItWithItsGuard(t *testing.T) {
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			rawOpen := func(cfg store.Config, owner bool) *sql.DB {
				t.Helper()
				driver, dsn := "sqlite", cfg.DSN
				if engine == store.EnginePostgres {
					driver = "pgx"
					if owner {
						dsn = cfg.OwnerDSN
					}
				}
				db, err := sql.Open(driver, dsn)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				return db
			}
			recorded := func(db *sql.DB) int {
				t.Helper()
				var n int
				if err := db.QueryRow("SELECT COUNT(*) FROM schema_migrations_core WHERE version=35 AND name='secret_use_tally'").Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}

			fresh, freshCfg, _, _ := f2aFreshTarget(t, engine)
			if err := fresh.Close(); err != nil {
				t.Fatal(err)
			}
			freshDB := rawOpen(freshCfg, true)
			want := secretUseTallyObjects(t, freshDB, engine)
			if len(want) == 0 {
				t.Fatal("a fresh store holds no secret use tally")
			}

			s, cfg, users, tenants := f2aFreshTarget(t, engine)
			var secretA, secretB model.SecretEntry
			if err := s.AuthMutate(ctx, func(as store.AuthScope) error {
				var err error
				if secretA, err = as.Secrets().Create(ctx, model.SecretEntry{
					Scope: tenants[0], Name: "connection/billing", ValueSealed: "v1:sealed-a", Hint: "sha256:aaaa",
				}); err != nil {
					return err
				}
				secretB, err = as.Secrets().Create(ctx, model.SecretEntry{
					Scope: tenants[1], Name: "connection/billing", ValueSealed: "v1:sealed-b", Hint: "sha256:bbbb",
				})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			owner := rawOpen(cfg, true)
			for _, stmt := range []string{
				"DROP TABLE secret_use_tallies",
				"DELETE FROM schema_migrations_core WHERE version>=35",
			} {
				if _, err := owner.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			if got := secretUseTallyObjects(t, owner, engine); len(got) != 0 {
				t.Fatalf("the existing store still holds tally objects: %q", got)
			}
			for start := 1; start <= 2; start++ {
				reopened, err := Open(ctx, cfg, nil)
				if err != nil {
					t.Fatalf("start %d of an existing store without the tally: %v (tally objects now: %q)",
						start, err, secretUseTallyObjects(t, owner, engine))
				}
				guarded, err := reopened.(*sqlStore).dia.GuardedTables(ctx, reopened.(*sqlStore).db)
				if err != nil || !guarded["secret_use_tallies"] {
					t.Fatalf("start %d: the tally is not guarded: %v", start, err)
				}
				if err := reopened.Close(); err != nil {
					t.Fatal(err)
				}
				if got := secretUseTallyObjects(t, owner, engine); !slices.Equal(got, want) {
					t.Fatalf("start %d: the tally differs from a fresh store's:\n got %q\nwant %q", start, got, want)
				}
				if n := recorded(owner); n != 1 {
					t.Fatalf("start %d: v35 recorded %d times, want once", start, n)
				}
			}

			reopened, err := Open(ctx, cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			at := model.NewTimestamp(time.Date(2026, 11, 18, 7, 0, 0, 0, time.UTC))
			for _, use := range []struct {
				secret model.ID
				person model.ID
			}{{secretA.ID, users[0].ID}, {secretA.ID, users[0].ID}, {secretB.ID, users[1].ID}} {
				if err := reopened.AuthMutate(ctx, func(as store.AuthScope) error {
					return as.RecordSecretUse(ctx, use.secret, model.SecretLastUse{At: &at, Kind: "session", Person: use.person, Session: "run-0001"})
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := reopened.AuthView(ctx, func(as store.AuthScope) error {
				own, err := as.PersonSecretUseTallies(ctx, users[0].ID, tenants[0])
				if err != nil {
					return err
				}
				if len(own) != 1 || own[0].Secret != secretA.ID || own[0].Uses != 2 {
					t.Errorf("organization A's tallies of its person = %+v, want one tally of two uses", own)
				}
				for _, cross := range []struct {
					person model.ID
					scope  model.TenantID
				}{{users[0].ID, tenants[1]}, {users[1].ID, tenants[0]}} {
					other, err := as.PersonSecretUseTallies(ctx, cross.person, cross.scope)
					if err != nil {
						return err
					}
					if len(other) != 0 {
						t.Errorf("tallies read for organization %s include another organization's: %+v", cross.scope, other)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := reopened.Close(); err != nil {
				t.Fatal(err)
			}

			app := rawOpen(cfg, false)
			tx, err := app.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if engine == store.EnginePostgres {
				var seen int
				for _, bound := range []struct {
					tenant model.TenantID
					want   bool
				}{{tenants[0], false}, {tenants[1], false}, {model.SystemTenantID, true}} {
					if _, err := tx.ExecContext(ctx, "SELECT pg_catalog.set_config('app.tenant_id', $1, true)", bound.tenant.String()); err != nil {
						t.Fatal(err)
					}
					if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM secret_use_tallies").Scan(&seen); err != nil {
						t.Fatal(err)
					}
					if (seen > 0) != bound.want {
						t.Errorf("a transaction bound to %s reads %d tallies", bound.tenant, seen)
					}
				}
			} else {
				for _, stmt := range []string{
					"DELETE FROM " + dialect.ScopeTenantTable,
					"INSERT INTO " + dialect.ScopeTenantTable + "(tenant_id) VALUES('" + tenants[1].String() + "')",
				} {
					if _, err := tx.ExecContext(ctx, stmt); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := tx.ExecContext(ctx, "UPDATE secret_use_tallies SET uses = uses + 1"); err == nil ||
					!strings.Contains(err.Error(), "tenant scope violation") {
					t.Errorf("another tenant changed the tallies: %v", err)
				}
			}
			_ = tx.Rollback()

			// A store that already holds the relation, with its counts, and has not recorded
			// v35 keeps both.
			if _, err := owner.ExecContext(ctx, "DELETE FROM schema_migrations_core WHERE version>=35"); err != nil {
				t.Fatal(err)
			}
			kept, err := Open(ctx, cfg, nil)
			if err != nil {
				t.Fatalf("start of a store that holds the tally without v35: %v", err)
			}
			if err := kept.AuthView(ctx, func(as store.AuthScope) error {
				tallies, err := as.SecretUseTallies(ctx, secretA.ID)
				if err != nil {
					return err
				}
				if len(tallies) != 1 || tallies[0].Uses != 2 {
					t.Errorf("tallies after v35 over an existing relation = %+v, want the two uses kept", tallies)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := kept.Close(); err != nil {
				t.Fatal(err)
			}
			if n := recorded(owner); n != 1 {
				t.Fatalf("v35 recorded %d times over an existing relation, want once", n)
			}
			if n := recorded(freshDB); n != 1 {
				t.Fatalf("a fresh store recorded v35 %d times, want once", n)
			}
		})
	}
}
