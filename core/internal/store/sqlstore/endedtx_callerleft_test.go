// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A transaction whose caller left, met by a statement that had already found its
// context live.
//
// When a request's context ends, database/sql rolls the request's transaction back in
// its own goroutine. A statement that checked the context just before it ended then
// finds the transaction gone and answers sql.ErrTxDone, which names no cancellation:
// the boundary could not tell a caller who left from a fault, answered 500 and logged
// an ERROR. A loaded runner met it at the restore of the directory writer's tenant
// presentation in a sign-in. These tests put the transaction in that state on purpose:
// the auth audit seam rolls it back, as database/sql's goroutine does, while its
// context still reads live; the restore that follows meets the ended transaction; and
// only then does the caller leave. Nothing waits on a clock.

func TestRestoreOnATransactionItsCallerEndedNamesTheCancellation(t *testing.T) {
	for _, engine := range endedTxEngines() {
		t.Run(engine.name, func(t *testing.T) {
			st := engine.open(t)
			provisionTenant(t, st, "ended-tx-"+uniqueSuffix())
			reached, err := authAuditOnEndedTx(t, st, true)
			if !reached {
				t.Fatal("the auth audit append never reached the restore of its tenant presentation")
			}
			if !errors.Is(err, sql.ErrTxDone) ||
				!strings.Contains(err.Error(), "restore directory writer tenant presentation") {
				t.Fatalf("err = %v, want the restore of the tenant presentation refused by the ended transaction", err)
			}
			if !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v: the transaction ended because its caller left, and the error does not say so", err)
			}
			if errors.Is(err, store.ErrCommitOutcomeUnknown) {
				t.Errorf("err = %v: a COMMIT that was never sent is not an unknown outcome", err)
			}
			requireLaterAuthAuditServed(t, st)
		})
	}
}

// The other half of the rule: a transaction that ended under a caller who is still
// there is a fault, and it keeps the error that says so, with no cancellation in it.
func TestRestoreOnAnEndedTransactionUnderALiveCallerStaysAFault(t *testing.T) {
	for _, engine := range endedTxEngines() {
		t.Run(engine.name, func(t *testing.T) {
			st := engine.open(t)
			provisionTenant(t, st, "ended-tx-live-"+uniqueSuffix())
			reached, err := authAuditOnEndedTx(t, st, false)
			if !reached {
				t.Fatal("the auth audit append never reached the restore of its tenant presentation")
			}
			if !errors.Is(err, sql.ErrTxDone) {
				t.Fatalf("err = %v, want sql.ErrTxDone", err)
			}
			if errors.Is(err, context.Canceled) {
				t.Errorf("err = %v: nobody left, and the fault reads as a cancellation", err)
			}
			requireLaterAuthAuditServed(t, st)
		})
	}
}

// The read-only envelope has the same window: a statement of a view whose caller left
// meets the transaction database/sql already rolled back.
func TestViewStatementOnATransactionItsCallerEndedNamesTheCancellation(t *testing.T) {
	for _, engine := range endedTxEngines() {
		t.Run(engine.name, func(t *testing.T) {
			st := engine.open(t)
			tenant := provisionTenant(t, st, "ended-view-"+uniqueSuffix())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := st.View(ctx, tenant, func(sc store.Scope) error {
				tx := sc.(*tenantScope).tx
				if err := tx.Rollback(); err != nil {
					t.Fatalf("end the view's transaction: %v", err)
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

type endedTxEngine struct {
	name string
	open func(*testing.T) store.Store
}

func endedTxEngines() []endedTxEngine {
	return []endedTxEngine{
		{name: "sqlite", open: func(t *testing.T) store.Store { return openSQLiteTest(t, nil) }},
		{name: "postgres", open: func(t *testing.T) store.Store {
			st, err := Open(context.Background(), store.Config{
				Engine: store.EnginePostgres, DSN: isolatedPG(t).App,
			}, nil)
			if err != nil {
				t.Fatalf("open postgres: %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })
			return st
		}},
	}
}

// authAuditOnEndedTx runs one auth audit append whose transaction the seam ends at the
// last point before the restore of its tenant presentation. When callerLeaves, the
// caller leaves after the append answered, before the transaction's envelope does.
// reached reports that the seam ran for this append.
func authAuditOnEndedTx(t *testing.T, st store.Store, callerLeaves bool) (reached bool, err error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	restore := SetAuthAuditBeforeRestoreHookForTest(func(hctx context.Context, tx *sql.Tx) {
		if hctx != ctx || reached {
			return
		}
		reached = true
		if err := tx.Rollback(); err != nil {
			t.Errorf("end the transaction before the restore: %v", err)
		}
	})
	defer restore()
	err = st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Audit().Append(ctx, model.AuditDraft{
			Actor: "user:ended-tx", ActorKind: model.ActorUser, Action: "auth.login",
		})
		if callerLeaves {
			cancel()
		}
		return err
	})
	return reached, err
}

// requireLaterAuthAuditServed holds that the ended transaction left nothing behind: the
// next auth transaction takes the directory writer, restores its tenant presentation
// and commits on the same store.
func requireLaterAuthAuditServed(t *testing.T, st store.Store) {
	t.Helper()
	ctx := context.Background()
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		locker, ok := as.Audit().(store.AuditAppendLocker)
		if !ok {
			t.Fatal("the auth audit log does not lock appends")
		}
		return locker.LockAppends(ctx)
	}); err != nil {
		t.Fatalf("a later auth transaction on the same store = %v, want served", err)
	}
}
