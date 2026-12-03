// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/store"
)

// A store a newer release migrated is refused by this binary at open, and nothing is written
// (D3, J1.6). TestOpenStoreRefusesFutureSchemaWithoutWrites holds the refusal on a
// store that holds only the tracker; this one holds it on a complete store, the shape an older
// binary meets after an upgrade: the number of tables, the recorded schema version, the
// tracker's rows and the whole schema are read before and after, on SQLite and on PostgreSQL.
// The newer release is a fixture (its version recorded above this binary's ceiling), not a
// second binary.
func TestOpenRefusesAMigratedStoreANewerReleaseRecordedAndWritesNothing(t *testing.T) {
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			cfg := openPlanConfig(t, engine)
			dia, _ := dialect.New(engine)
			st, err := Open(ctx, cfg, registerFreshBootstrapModule)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			ownerCfg := cfg
			if cfg.OwnerDSN != "" {
				ownerCfg.DSN = cfg.OwnerDSN
			}
			db, err := openDB(ownerCfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			ahead := coreSupportedMigrationVersion + 1
			insertCoreVersion(t, ctx, db, dia, ahead, nil)

			type reading struct {
				tables, trackerRows, version int
			}
			read := func() reading {
				t.Helper()
				var r reading
				tables := "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'"
				if engine == store.EnginePostgres {
					tables = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = '" + dialect.EngineSchema + "'"
				}
				if err := db.QueryRowContext(ctx, tables).Scan(&r.tables); err != nil {
					t.Fatalf("count tables: %v", err)
				}
				if err := db.QueryRowContext(ctx, "SELECT COUNT(*), MAX(version) FROM "+coreTrackingTable).Scan(&r.trackerRows, &r.version); err != nil {
					t.Fatalf("read the recorded core schema version: %v", err)
				}
				return r
			}
			before, beforeSchema := read(), coreVersionSchemaSnapshot(t, ctx, db, dia)
			if before.version != ahead || before.tables < 2 {
				t.Fatalf("precondition: a complete store recording v%d, got %+v", ahead, before)
			}

			st, err = Open(ctx, cfg, registerFreshBootstrapModule)
			if st != nil {
				_ = st.Close()
				t.Fatal("published a store a newer release migrated")
			}
			if !errors.Is(err, ErrCoreSchemaVersionAhead) {
				t.Fatalf("open of a store a newer release migrated = %v, want ErrCoreSchemaVersionAhead", err)
			}
			if !strings.Contains(err.Error(), "newer than this binary") {
				t.Fatalf("the refusal does not say the database is newer than the binary: %v", err)
			}
			if after := read(); after != before {
				t.Fatalf("the refusal wrote: before=%+v after=%+v", before, after)
			}
			if afterSchema := coreVersionSchemaSnapshot(t, ctx, db, dia); !reflect.DeepEqual(beforeSchema, afterSchema) {
				t.Fatalf("the refusal changed the schema: before=%v after=%v", beforeSchema, afterSchema)
			}
		})
	}
}
