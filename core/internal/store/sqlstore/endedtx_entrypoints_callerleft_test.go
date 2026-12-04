// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The window of endedtx_callerleft_test.go in the store's other entry points: System, the
// audit reader's ViewAudit and its ListOrgs. When a request's context ends, database/sql
// rolls the transaction back in its own goroutine, and a statement that had found the
// context live then answers sql.ErrTxDone, which names no cancellation. Each entry point
// must say that the transaction ended because its caller left (the error also carries
// context.Canceled, so a boundary can answer 408), and must leave a transaction that ended
// under a caller who is still there as the bare fault it is. The transaction is ended on
// purpose, inside the entry point, so nothing waits on a clock.

func TestSystemStatementOnATransactionItsCallerEndedNamesTheCancellation(t *testing.T) {
	for _, engine := range endedTxEngines() {
		t.Run(engine.name, func(t *testing.T) {
			st := engine.open(t)
			provisionTenant(t, st, "ended-system-"+uniqueSuffix())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := st.System(ctx, func(sc store.SystemScope) error {
				tx := sc.(*systemScope).tx
				if err := tx.Rollback(); err != nil {
					t.Fatalf("end the system transaction: %v", err)
				}
				var one int
				err := tx.QueryRowContext(ctx, "SELECT 1").Scan(&one)
				cancel()
				return err
			})
			if !errors.Is(err, sql.ErrTxDone) {
				t.Fatalf("err = %v, want the statement refused by the ended transaction", err)
			}
			if !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v: the transaction ended because its caller left, and the error does not say so", err)
			}
		})
	}
}

func TestSystemOnAnEndedTransactionUnderALiveCallerStaysAFault(t *testing.T) {
	for _, engine := range endedTxEngines() {
		t.Run(engine.name, func(t *testing.T) {
			st := engine.open(t)
			provisionTenant(t, st, "ended-system-live-"+uniqueSuffix())
			ctx := context.Background()
			err := st.System(ctx, func(sc store.SystemScope) error {
				tx := sc.(*systemScope).tx
				if err := tx.Rollback(); err != nil {
					t.Fatalf("end the system transaction: %v", err)
				}
				var one int
				return tx.QueryRowContext(ctx, "SELECT 1").Scan(&one)
			})
			if !errors.Is(err, sql.ErrTxDone) {
				t.Fatalf("err = %v, want sql.ErrTxDone", err)
			}
			if errors.Is(err, context.Canceled) {
				t.Errorf("err = %v: nobody left, and the fault reads as a cancellation", err)
			}
			if err := st.System(ctx, func(store.SystemScope) error { return nil }); err != nil {
				t.Fatalf("a later system transaction on the same store = %v, want served", err)
			}
		})
	}
}

func TestViewAuditStatementOnATransactionItsCallerEndedNamesTheCancellation(t *testing.T) {
	for _, engine := range auditReaderEngines() {
		t.Run(engine.name, func(t *testing.T) {
			reader, tenant := engine.open(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := reader.ViewAudit(ctx, tenant, func(al store.AuditLog) error {
				tx := al.(*auditLog).tx
				if err := tx.Rollback(); err != nil {
					t.Fatalf("end the audit view's transaction: %v", err)
				}
				var one int
				err := tx.QueryRowContext(ctx, "SELECT 1").Scan(&one)
				cancel()
				return err
			})
			if !errors.Is(err, sql.ErrTxDone) {
				t.Fatalf("err = %v, want the statement refused by the ended transaction", err)
			}
			if !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v: the transaction ended because its caller left, and the error does not say so", err)
			}
		})
	}
}

func TestViewAuditOnAnEndedTransactionUnderALiveCallerStaysAFault(t *testing.T) {
	for _, engine := range auditReaderEngines() {
		t.Run(engine.name, func(t *testing.T) {
			reader, tenant := engine.open(t)
			ctx := context.Background()
			err := reader.ViewAudit(ctx, tenant, func(al store.AuditLog) error {
				tx := al.(*auditLog).tx
				if err := tx.Rollback(); err != nil {
					t.Fatalf("end the audit view's transaction: %v", err)
				}
				var one int
				return tx.QueryRowContext(ctx, "SELECT 1").Scan(&one)
			})
			if !errors.Is(err, sql.ErrTxDone) {
				t.Fatalf("err = %v, want sql.ErrTxDone", err)
			}
			if errors.Is(err, context.Canceled) {
				t.Errorf("err = %v: nobody left, and the fault reads as a cancellation", err)
			}
		})
	}
}

// ListOrgs has no callback to end the transaction in, so the audit reader has a seam at the
// point after its transaction began (inert while no hook is installed). The hook ends the
// transaction; the statement that follows finds the context live and the transaction ended;
// the caller leaves at the next read of the context's Err, as database/sql's goroutine would
// have let it.
func TestListOrgsOnATransactionItsCallerEndedNamesTheCancellation(t *testing.T) {
	reader, _ := sqliteAuditReader(t)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &leavesAfterReaderTxEnd{Context: base, cancel: cancel}
	restore := SetAuditReaderAfterBeginHookForTest(func(hctx context.Context, tx *sql.Tx) {
		if hctx != ctx || ctx.ended.Load() {
			return
		}
		if err := tx.Rollback(); err != nil {
			t.Errorf("end the transaction after it began: %v", err)
		}
		ctx.ended.Store(true)
	})
	t.Cleanup(restore)
	_, err := reader.ListOrgs(ctx)
	if !ctx.ended.Load() {
		t.Fatal("ListOrgs never reached the seam after its transaction began")
	}
	if !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("err = %v, want the statement refused by the ended transaction", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v: the transaction ended because its caller left, and the error does not say so", err)
	}
}

func TestListOrgsOnAnEndedTransactionUnderALiveCallerStaysAFault(t *testing.T) {
	reader, _ := sqliteAuditReader(t)
	ctx := context.Background()
	var ended atomic.Bool
	restore := SetAuditReaderAfterBeginHookForTest(func(hctx context.Context, tx *sql.Tx) {
		if ended.Swap(true) {
			return
		}
		if err := tx.Rollback(); err != nil {
			t.Errorf("end the transaction after it began: %v", err)
		}
	})
	t.Cleanup(restore)
	_, err := reader.ListOrgs(ctx)
	if !ended.Load() {
		t.Fatal("ListOrgs never reached the seam after its transaction began")
	}
	if !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("err = %v, want sql.ErrTxDone", err)
	}
	if errors.Is(err, context.Canceled) {
		t.Errorf("err = %v: nobody left, and the fault reads as a cancellation", err)
	}
	restore()
	if _, err := reader.ListOrgs(ctx); err != nil {
		t.Fatalf("a later ListOrgs on the same reader = %v, want served", err)
	}
}

// leavesAfterReaderTxEnd is a caller who leaves at the first read of Err after the reader's
// transaction was ended, and never at a read of Done: database/sql checks Done before a
// statement, so the statement finds the context live and the transaction ended.
type leavesAfterReaderTxEnd struct {
	context.Context
	cancel context.CancelFunc
	ended  atomic.Bool
}

func (c *leavesAfterReaderTxEnd) Err() error {
	if c.ended.Load() {
		c.cancel()
	}
	return c.Context.Err()
}

type auditReaderEngine struct {
	name string
	open func(*testing.T) (store.AuditReader, model.TenantID)
}

func auditReaderEngines() []auditReaderEngine {
	return []auditReaderEngine{
		{name: "sqlite", open: func(t *testing.T) (store.AuditReader, model.TenantID) { return sqliteAuditReader(t) }},
		{name: "postgres", open: func(t *testing.T) (store.AuditReader, model.TenantID) {
			dsns := isolatedPG(t)
			st, err := Open(context.Background(), store.Config{Engine: store.EnginePostgres, DSN: dsns.App}, nil)
			if err != nil {
				t.Fatalf("open postgres: %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })
			tenant := provisionTenant(t, st, "ended-audit-"+uniqueSuffix())
			reader, err := OpenAuditReader(context.Background(), store.Config{Engine: store.EnginePostgres, DSN: dsns.App})
			if err != nil {
				t.Fatalf("open the audit reader: %v", err)
			}
			t.Cleanup(func() { _ = reader.Close() })
			return reader, tenant
		}},
	}
}

// sqliteAuditReader is the audit reader of a SQLite file the store holds open, and its tenant.
func sqliteAuditReader(t *testing.T) (*auditReader, model.TenantID) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ended-audit.db")
	st, err := Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: path, Debug: true}, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	tenant := provisionTenant(t, st, "ended-audit-"+uniqueSuffix())
	reader, err := openOfflineReader(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: path})
	if err != nil {
		t.Fatalf("open the audit reader: %v", err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	return reader, tenant
}
