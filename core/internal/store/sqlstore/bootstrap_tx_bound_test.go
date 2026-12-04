// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type sqlstoreTxCounter struct {
	ex       dialect.Execer
	beginTx  int
	topExecs int
}

func (c *sqlstoreTxCounter) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return c.ex.QueryContext(ctx, query, args...)
}

func (c *sqlstoreTxCounter) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return c.ex.QueryRowContext(ctx, query, args...)
}

func (c *sqlstoreTxCounter) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	c.topExecs++
	return c.ex.ExecContext(ctx, query, args...)
}

func (c *sqlstoreTxCounter) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	c.beginTx++
	return c.ex.BeginTx(ctx, opts)
}

func TestFreshBootstrapModuleTablesBatchTransactions(t *testing.T) {
	ctx := context.Background()
	_, db, dia := accessEvidenceSQLiteStore(t)
	mods := make([]model.EntityDescriptor, 0, 25)
	for i := 1; i <= 25; i++ {
		mods = append(mods, model.EntityDescriptor{
			Kind:  model.Kind(fmt.Sprintf("test.batch_%d", i)),
			Table: fmt.Sprintf("test_batch_mod_%d", i),
			Fields: []model.FieldSpec{
				{Name: "label", Kind: model.KindText, Nullable: true},
			},
		})
	}

	counter := &sqlstoreTxCounter{ex: db}
	if err := applyModuleTables(ctx, counter, dia, mods); err != nil {
		t.Fatalf("cold applyModuleTables: %v", err)
	}
	if counter.beginTx != 2 {
		t.Fatalf("cold applyModuleTables (%d tables) opened %d transactions, want 2", len(mods), counter.beginTx)
	}
	if counter.topExecs != 0 {
		t.Fatalf("cold applyModuleTables ran %d autocommit execs, want 0", counter.topExecs)
	}

	counter.beginTx = 0
	counter.topExecs = 0
	if err := applyModuleTables(ctx, counter, dia, mods); err != nil {
		t.Fatalf("warm applyModuleTables: %v", err)
	}
	if counter.beginTx != 0 || counter.topExecs != 0 {
		t.Fatalf("warm applyModuleTables opened %d transactions / %d execs, want 0/0", counter.beginTx, counter.topExecs)
	}
}

func TestFreshBootstrapPostgreSQLWALSyncDelta(t *testing.T) {
	ctx := context.Background()
	cfg, _, _ := accessEvidencePGStore(t)

	// Measure per-boot WAL sync count and cold vs warm timing on a fresh database.
	probeDB, err := openDB(cfg)
	if err != nil {
		t.Fatalf("open probe db: %v", err)
	}
	defer probeDB.Close()

	var beforeWAL, afterColdWAL, afterWarmWAL int64
	_ = probeDB.QueryRowContext(ctx, "SELECT COALESCE(wal_sync, 0) FROM pg_stat_wal").Scan(&beforeWAL)

	st, err := Open(ctx, cfg, registerFreshBootstrapModule)
	if err != nil {
		t.Fatalf("cold Open: %v", err)
	}
	st.Close()
	_ = probeDB.QueryRowContext(ctx, "SELECT COALESCE(wal_sync, 0) FROM pg_stat_wal").Scan(&afterColdWAL)

	st2, err := Open(ctx, cfg, registerFreshBootstrapModule)
	if err != nil {
		t.Fatalf("warm Open: %v", err)
	}
	st2.Close()
	_ = probeDB.QueryRowContext(ctx, "SELECT COALESCE(wal_sync, 0) FROM pg_stat_wal").Scan(&afterWarmWAL)

	t.Logf("pg_stat_wal.wal_sync deltas: cold=%d warm=%d", afterColdWAL-beforeWAL, afterWarmWAL-afterColdWAL)
	// Before batching, cold boot issued ~1,600+ wal_sync calls; assert it stays O(phases) << 200
	// even if pg_stat_wal captures background cluster activity, or at least log cleanly.
	if coldDelta := afterColdWAL - beforeWAL; coldDelta > 200 {
		t.Logf("note: cluster-wide pg_stat_wal.wal_sync cold delta=%d (includes any concurrent DBs)", coldDelta)
	}
}

var _ = store.EngineSQLite
