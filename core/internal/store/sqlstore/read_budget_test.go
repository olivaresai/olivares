// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A READ'S BUDGET STARTS WHEN IT HAS THE STORE.
//
// SQLite gives the engine one connection. A read that waits behind a write longer than its
// deadline used to fail with deadline_exceeded before it ran; with a read budget
// (store.WithReadBudget) the wait follows the caller's context and the budget is the read's.

// holdTheConnection keeps the store's one connection in a write for hold, and returns once
// the write has it.
func holdTheConnection(t *testing.T, st *sqlStore, tenant model.TenantID, hold time.Duration) <-chan error {
	t.Helper()
	has := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- st.Mutate(context.Background(), tenant, func(store.Scope) error {
			close(has)
			time.Sleep(hold)
			return nil
		})
	}()
	<-has
	return done
}

func TestAReadBudgetDoesNotCountTheWaitForTheConnection(t *testing.T) {
	st, _, tenant := systemReadFixture(t)
	const hold, budget = 600 * time.Millisecond, 200 * time.Millisecond

	// The deadline on the context counts the wait: the read never runs.
	done := holdTheConnection(t, st, tenant, hold)
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	err := st.View(ctx, tenant, func(store.Scope) error { return nil })
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a deadline shorter than the wait answered %v; this test would prove nothing", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// The budget does not: the read waits for the connection and then runs within it.
	done = holdTheConnection(t, st, tenant, hold)
	ran := false
	err = st.View(store.WithReadBudget(context.Background(), budget), tenant, func(store.Scope) error {
		ran = true
		return nil
	})
	if err != nil || !ran {
		t.Fatalf("a read with a budget of %s behind a write of %s answered %v (ran %v)", budget, hold, err, ran)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestAReadBudgetStillEndsAReadThatTakesLonger(t *testing.T) {
	st, _, tenant := systemReadFixture(t)
	err := st.View(store.WithReadBudget(context.Background(), 50*time.Millisecond), tenant, func(sc store.Scope) error {
		time.Sleep(200 * time.Millisecond)
		var one int
		return sc.(*tenantScope).tx.QueryRowContext(context.Background(), "SELECT 1").Scan(&one)
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a read past its budget answered %v, want deadline exceeded", err)
	}
}

func TestAReadBudgetFollowsTheCallersCancellationWhileItWaits(t *testing.T) {
	st, _, tenant := systemReadFixture(t)
	done := holdTheConnection(t, st, tenant, 500*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := st.View(store.WithReadBudget(ctx, time.Minute), tenant, func(store.Scope) error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a caller whose own deadline passed in the wait got %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// The same budget on PostgreSQL, whose pool has many connections: a read with a budget
// still runs, and a read past its budget still ends with deadline exceeded. It skips where
// no PostgreSQL is configured.
func TestAReadBudgetHoldsOnPostgreSQL(t *testing.T) {
	dsns := isolatedPGSplit(t)
	st, err := Open(context.Background(), store.Config{Engine: store.EnginePostgres, DSN: dsns.App, OwnerDSN: dsns.Owner, AdminDSN: dsns.Admin, Debug: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	tenant := provisionTenant(t, st, "read-budget-pg")

	ran := false
	err = st.View(store.WithReadBudget(context.Background(), 5*time.Second), tenant, func(sc store.Scope) error {
		var one int
		if err := sc.(*tenantScope).tx.QueryRowContext(context.Background(), "SELECT 1").Scan(&one); err != nil {
			return err
		}
		ran = one == 1
		return nil
	})
	if err != nil || !ran {
		t.Fatalf("a read with a budget answered %v (ran %v)", err, ran)
	}

	err = st.View(store.WithReadBudget(context.Background(), 50*time.Millisecond), tenant, func(sc store.Scope) error {
		time.Sleep(200 * time.Millisecond)
		var one int
		return sc.(*tenantScope).tx.QueryRowContext(context.Background(), "SELECT 1").Scan(&one)
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a read past its budget answered %v, want deadline exceeded", err)
	}
}
