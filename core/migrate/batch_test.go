// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
)

type txCountingExecer struct {
	db       *sql.DB
	beginTx  int
	topExecs int
}

func (c *txCountingExecer) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return c.db.QueryContext(ctx, query, args...)
}

func (c *txCountingExecer) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return c.db.QueryRowContext(ctx, query, args...)
}

func (c *txCountingExecer) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	c.topExecs++
	return c.db.ExecContext(ctx, query, args...)
}

func (c *txCountingExecer) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	c.beginTx++
	return c.db.BeginTx(ctx, opts)
}

func TestApplyBatchBoundedTransactionsAndWarmNoOp(t *testing.T) {
	ctx := context.Background()
	db, dia := openMem(t)
	counter := &txCountingExecer{db: db}
	const tracking = "schema_migrations_batch"

	migs := make([]Migration, 0, 50)
	for i := 1; i <= 50; i++ {
		migs = append(migs, Migration{
			Version: i,
			Name:    fmt.Sprintf("step_%d", i),
			Stmts:   []string{fmt.Sprintf("CREATE TABLE batch_tbl_%d (id INTEGER PRIMARY KEY)", i)},
		})
	}
	if err := ApplyBatch(ctx, counter, dia, tracking, migs); err != nil {
		t.Fatalf("cold ApplyBatch: %v", err)
	}
	if counter.beginTx != 1 {
		t.Fatalf("cold ApplyBatch beginTx = %d, want 1", counter.beginTx)
	}
	if counter.topExecs != 0 {
		t.Fatalf("cold ApplyBatch autocommit execs = %d, want 0", counter.topExecs)
	}
	if got := countRows(t, db, tracking); got != 50 {
		t.Fatalf("tracking rows = %d, want 50", got)
	}

	counter.beginTx = 0
	counter.topExecs = 0
	if err := ApplyBatch(ctx, counter, dia, tracking, migs); err != nil {
		t.Fatalf("warm ApplyBatch: %v", err)
	}
	if counter.beginTx != 0 || counter.topExecs != 0 {
		t.Fatalf("warm ApplyBatch started %d tx / %d execs, want 0/0", counter.beginTx, counter.topExecs)
	}
}

func TestApplyBatchMixedNonTransactionalSplitsCleanly(t *testing.T) {
	ctx := context.Background()
	db, dia := openMem(t)
	counter := &txCountingExecer{db: db}
	const tracking = "schema_migrations_mixed"

	migs := []Migration{
		{Version: 1, Name: "a", Stmts: []string{"CREATE TABLE mix_1 (x INTEGER)"}},
		{Version: 2, Name: "b", Stmts: []string{"CREATE TABLE mix_2 (x INTEGER)"}},
		{Version: 3, Name: "nontx", NonTransactional: true, Stmts: []string{"CREATE TABLE mix_3 (x INTEGER)"}},
		{Version: 4, Name: "c", Stmts: []string{"CREATE TABLE mix_4 (x INTEGER)"}},
		{Version: 5, Name: "d", Stmts: []string{"CREATE TABLE mix_5 (x INTEGER)"}},
	}
	if err := ApplyBatch(ctx, counter, dia, tracking, migs); err != nil {
		t.Fatalf("mixed ApplyBatch: %v", err)
	}
	// 1 ensureTracking + 1 chunk (v1..v2) + 1 non-tx record (v3) + 1 chunk (v4..v5) = 4 txns
	// (fewer than 1+5 = 6 per-migration txns, and non-tx runs outside tx).
	if counter.beginTx > 4 {
		t.Fatalf("mixed ApplyBatch beginTx = %d, want <= 4", counter.beginTx)
	}
	if got := countRows(t, db, tracking); got != 5 {
		t.Fatalf("tracking rows = %d, want 5", got)
	}
}

func TestApplyPlansBatchBoundedTransactionsAndRollbackPreservesEmptyTrackers(t *testing.T) {
	ctx := context.Background()
	db, dia := openMem(t)
	counter := &txCountingExecer{db: db}

	plans := make([]BatchPlan, 0, 40)
	for i := 1; i <= 40; i++ {
		n := i
		plans = append(plans, BatchPlan{
			TrackingTable: fmt.Sprintf("schema_migrations_tbl_item_%d", n),
			Migrations: []Migration{{
				Version: 1,
				Name:    "descriptor_schema",
				Stmts:   []string{fmt.Sprintf("CREATE TABLE item_%d (id INTEGER PRIMARY KEY)", n)},
			}},
		})
	}
	if err := ApplyPlansBatch(ctx, counter, dia, plans); err != nil {
		t.Fatalf("cold ApplyPlansBatch: %v", err)
	}
	if counter.beginTx != 2 {
		t.Fatalf("cold ApplyPlansBatch beginTx = %d, want 2 (trackers + tables)", counter.beginTx)
	}
	counter.beginTx = 0
	if err := ApplyPlansBatch(ctx, counter, dia, plans); err != nil {
		t.Fatalf("warm ApplyPlansBatch: %v", err)
	}
	if counter.beginTx != 0 {
		t.Fatalf("warm ApplyPlansBatch beginTx = %d, want 0", counter.beginTx)
	}

	// Verify failure rollback leaves tracker present with 0 rows.
	failPlan := []BatchPlan{{
		TrackingTable: "schema_migrations_tbl_broken",
		Migrations: []Migration{{
			Version: 1,
			Name:    "broken",
			Stmts: []string{
				"CREATE TABLE partial_should_rollback (id INTEGER)",
				"CREATE TABLE partial_should_rollback (id INTEGER)",
			},
		}},
		WrapErr: func(err error) error { return fmt.Errorf("wrapped: %w", err) },
	}}
	if err := ApplyPlansBatch(ctx, db, dia, failPlan); err == nil {
		t.Fatal("expected ApplyPlansBatch error")
	}
	if got := countRows(t, db, "schema_migrations_tbl_broken"); got != 0 {
		t.Fatalf("failed tracker rows = %d, want 0", got)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='partial_should_rollback'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("partial table survived rollback")
	}
}

func TestApplyPlansBatchCommitsPredecessorBeforeHookTransition(t *testing.T) {
	ctx := context.Background()
	db, dia := openMem(t)
	plans := []BatchPlan{{
		TrackingTable: "schema_migrations_mod_hooked",
		Migrations: []Migration{
			{Version: 1, Name: "init", Stmts: []string{"CREATE TABLE hook_tbl (id INTEGER PRIMARY KEY)"}},
			{
				Version: 2,
				Name:    "transition",
				Stmts:   []string{"CREATE TABLE hook_tbl_v2 (id INTEGER PRIMARY KEY)"},
				After:   func(context.Context, *sql.Tx) error { return fmt.Errorf("tampered postcondition") },
			},
		},
	}}
	if err := ApplyPlansBatch(ctx, db, dia, plans); err == nil {
		t.Fatal("expected postcondition failure")
	}
	if got := countRows(t, db, "schema_migrations_mod_hooked"); got != 1 {
		t.Fatalf("tracking rows = %d, want 1 (step 1 committed before step 2 failed)", got)
	}
	var kept int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='hook_tbl'").Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != 1 {
		t.Fatal("step 1 table rolled back")
	}
	var rolledBack int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='hook_tbl_v2'").Scan(&rolledBack); err != nil {
		t.Fatal(err)
	}
	if rolledBack != 0 {
		t.Fatal("step 2 table survived rollback")
	}
}

var _ dialect.Execer = (*txCountingExecer)(nil)
