// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestNeedsMigrationSQLite(t *testing.T) {
	ctx := context.Background()

	t.Run("missing file needs migration without creating file", func(t *testing.T) {
		dsn := filepath.Join(t.TempDir(), "absent.db")
		needs, err := NeedsMigration(ctx, store.Config{Engine: store.EngineSQLite, DSN: dsn}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !needs {
			t.Fatal("missing store reported NeedsMigration=false")
		}
		if _, statErr := os.Stat(dsn); !os.IsNotExist(statErr) {
			t.Fatalf("NeedsMigration created missing database file: statErr=%v", statErr)
		}
	})

	t.Run("current store needs no migration and is strictly read-only", func(t *testing.T) {
		dir := t.TempDir()
		dsn := filepath.Join(dir, "olivares.db")
		cfg := store.Config{Engine: store.EngineSQLite, DSN: dsn}
		migFS := fstest.MapFS{
			"sqlite/0001_idx.sql": &fstest.MapFile{
				Data: []byte("CREATE INDEX IF NOT EXISTS nm_items_label_idx ON nm_items(tenant_id, label);"),
			},
		}
		register := func(reg store.ExtensionRegistry) error {
			if err := reg.Register(model.EntityDescriptor{
				Kind:  "nm.item",
				Table: "nm_items",
				Fields: []model.FieldSpec{
					{Name: "label", Kind: model.KindText, Nullable: true},
				},
			}); err != nil {
				return err
			}
			return reg.Migrations("nm", migFS)
		}
		st, err := Open(ctx, cfg, register)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}

		// Switch to rollback journal mode so we can prove NeedsMigration does not flip it back to WAL
		// or mutate a single byte of the file.
		raw, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec("PRAGMA journal_mode=DELETE"); err != nil {
			_ = raw.Close()
			t.Fatal(err)
		}
		if err := raw.Close(); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(dsn)
		if err != nil {
			t.Fatal(err)
		}

		needs, err := NeedsMigration(ctx, cfg, register)
		if err != nil {
			t.Fatalf("NeedsMigration(current): %v", err)
		}
		if needs {
			t.Fatal("already-current store reported NeedsMigration=true")
		}
		after, err := os.ReadFile(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if string(before) != string(after) {
			t.Fatal("NeedsMigration modified the SQLite database file")
		}
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, err := os.Stat(dsn + suffix); !os.IsNotExist(err) {
				t.Fatalf("NeedsMigration created sidecar %s", dsn+suffix)
			}
		}

		// Adding a new nullable column on a module descriptor requires migration.
		widerCol := func(reg store.ExtensionRegistry) error {
			if err := reg.Register(model.EntityDescriptor{
				Kind:  "nm.item",
				Table: "nm_items",
				Fields: []model.FieldSpec{
					{Name: "label", Kind: model.KindText, Nullable: true},
					{Name: "extra_col", Kind: model.KindText, Nullable: true},
				},
			}); err != nil {
				return err
			}
			return reg.Migrations("nm", migFS)
		}
		if needs, err := NeedsMigration(ctx, cfg, widerCol); err != nil || !needs {
			t.Fatalf("missing module column: needs=%v err=%v, want true nil", needs, err)
		}

		// Adding a new module file migration requires migration.
		moreMigs := fstest.MapFS{
			"sqlite/0001_idx.sql": migFS["sqlite/0001_idx.sql"],
			"sqlite/0002_idx.sql": &fstest.MapFile{
				Data: []byte("CREATE INDEX IF NOT EXISTS nm_items_created_idx ON nm_items(tenant_id, id);"),
			},
		}
		widerMig := func(reg store.ExtensionRegistry) error {
			if err := reg.Register(model.EntityDescriptor{
				Kind:  "nm.item",
				Table: "nm_items",
				Fields: []model.FieldSpec{
					{Name: "label", Kind: model.KindText, Nullable: true},
				},
			}); err != nil {
				return err
			}
			return reg.Migrations("nm", moreMigs)
		}
		if needs, err := NeedsMigration(ctx, cfg, widerMig); err != nil || !needs {
			t.Fatalf("pending module file migration: needs=%v err=%v, want true nil", needs, err)
		}

		// Opening a Community-written store with the commercial append-only tables requires migration.
		commercialReg := func(reg store.ExtensionRegistry) error {
			if err := register(reg); err != nil {
				return err
			}
			for _, d := range []model.EntityDescriptor{
				{Kind: "ldap.revision", Table: commercialGuardFixtureTables[0], AppendOnly: true},
				{Kind: "session_cockpit.console_audit_index", Table: commercialGuardFixtureTables[1], AppendOnly: true},
				{Kind: "session_cockpit.runtime_session_original", Table: commercialGuardFixtureTables[2], AppendOnly: true},
			} {
				if err := reg.Register(d); err != nil {
					return err
				}
			}
			return nil
		}
		if needs, err := NeedsMigration(ctx, cfg, commercialReg); err != nil || !needs {
			t.Fatalf("Community -> Business edition swap: needs=%v err=%v, want true nil", needs, err)
		}

		// Removing a tracked core version triggers NeedsMigration=true.
		raw2, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw2.Exec("DELETE FROM schema_migrations_core WHERE version = ?", coreSupportedMigrationVersion); err != nil {
			_ = raw2.Close()
			t.Fatal(err)
		}
		_ = raw2.Close()
		if needs, err := NeedsMigration(ctx, cfg, register); err != nil || !needs {
			t.Fatalf("missing latest core migration: needs=%v err=%v, want true nil", needs, err)
		}
	})
}
