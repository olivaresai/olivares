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

// barrierStanding starts a barrier of tenant and returns once its destruction runs. The
// destruction stands still until end is called; end returns what the barrier answered.
func barrierStanding(t *testing.T, st *sqlStore, tenant model.TenantID) (end func() error) {
	t.Helper()
	in, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- st.WithDispositionBarrier(t.Context(), tenant, func(store.Scope) error { return nil },
			func(context.Context) error { close(in); <-release; return nil })
	}()
	select {
	case <-in:
	case err := <-done:
		t.Fatalf("the barrier ended before its destruction ran: %v", err)
	}
	return func() error { close(release); return <-done }
}

// Destructions of one tenant do not wait for each other: while one stands still, another
// barrier, a transaction that asks the holds and the deletion of preservation material all end.
func TestDestructionsOfOneTenantDoNotWaitForEachOther(t *testing.T) {
	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			st, tenant, _ := openDispositionBarrierTestStore(t, engine)
			var id model.ID
			if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
				recordings, err := sc.Ext("recording.session")
				if err != nil {
					return err
				}
				rec, err := recordings.Create(t.Context(), model.Record{
					"status": "sealed", "tip_hash": "", "subject": "", "subject_user": "", "retention_class": "free",
					"seal_seq": int64(0), "written": int64(0), "reserved": int64(0),
				})
				id = model.ID(rec.String(model.ColID))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			end := barrierStanding(t, st, tenant)
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			if err := st.WithDispositionBarrier(ctx, tenant, func(store.Scope) error { return nil }, func(ctx context.Context) error {
				// The second one also deletes material: the barrier it runs under is lock enough.
				return st.Mutate(ctx, tenant, func(sc store.Scope) error {
					if err := sc.(store.TransactionLocker).LockTransaction(ctx, store.DispositionLockKey(tenant)); err != nil {
						return err
					}
					recordings, err := sc.Ext("recording.session")
					if err != nil {
						return err
					}
					return recordings.Delete(ctx, id)
				})
			}); err != nil {
				t.Errorf("a second destruction beside the first: %v", err)
			}
			if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
				return sc.(store.TransactionLocker).LockTransaction(ctx, store.DispositionLockKey(tenant))
			}); err != nil {
				t.Errorf("a transaction that asks the holds beside a destruction: %v", err)
			}
			if err := end(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A change of what destructions ask (here a hold, and the change key a retention period is
// written under) waits for the destruction running, and goes before every one that asks after
// it: that one reads the change.
func TestAChangeGoesBetweenTheDestructionsBeforeAndAfterIt(t *testing.T) {
	changes := map[string]func(context.Context, store.Scope) error{
		"a hold placed": placeFixtureHold,
		"the change key": func(ctx context.Context, sc store.Scope) error {
			if err := sc.(store.TransactionLocker).LockTransaction(ctx, store.DispositionChangeLockKey(sc.Tenant())); err != nil {
				return err
			}
			return placeFixtureHold(ctx, sc)
		},
	}
	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		for name, change := range changes {
			t.Run(string(engine)+"/"+name, func(t *testing.T) {
				st, tenant, _ := openDispositionBarrierTestStore(t, engine)
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				end := barrierStanding(t, st, tenant)
				parked := parkedOnDisposition(t, tenant)
				changed := make(chan error, 1)
				go func() {
					changed <- st.Mutate(ctx, tenant, func(sc store.Scope) error { return change(ctx, sc) })
				}()
				select {
				case <-parked:
				case err := <-changed:
					t.Fatalf("the change did not wait for the destruction running: %v", err)
				}
				seen := make(chan int, 1)
				after := make(chan error, 1)
				go func() {
					after <- st.WithDispositionBarrier(ctx, tenant, func(sc store.Scope) error {
						n, err := countActiveFixtureHolds(ctx, sc)
						seen <- n
						return err
					}, func(context.Context) error { return nil })
				}()
				if err := errors.Join(end(), <-changed, <-after); err != nil {
					t.Fatal(err)
				}
				if n := <-seen; n != 1 {
					t.Fatalf("a destruction asked after the change read %d holds, want 1", n)
				}
			})
		}
	}
}

// One transaction that asks the holds and then changes them holds the lock as the stronger of
// the two; the callback run again for it commits once.
func TestATransactionThatAsksTheHoldsAndThenChangesThem(t *testing.T) {
	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			st, tenant, _ := openDispositionBarrierTestStore(t, engine)
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
				if err := sc.(store.TransactionLocker).LockTransaction(ctx, store.DispositionLockKey(tenant)); err != nil {
					return err
				}
				return placeFixtureHold(ctx, sc)
			}); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := st.WithDispositionBarrier(ctx, tenant, func(sc store.Scope) (err error) {
				n, err = countActiveFixtureHolds(ctx, sc)
				return err
			}, func(context.Context) error { return nil }); err != nil || n != 1 {
				t.Fatalf("holds = %d, %v; want 1 and the lock free", n, err)
			}
		})
	}
}

// A change that gives up while it waits lets those behind it go on.
func TestAChangeThatLeavesTheLineLetsTheNextActsIn(t *testing.T) {
	g := new(dispositionGate)
	if err := g.lock(t.Context(), dispositionAct, nil); err != nil {
		t.Fatal(err)
	}
	inLine := func(ctx context.Context, mode dispositionMode) <-chan error {
		queued, done := make(chan struct{}), make(chan error, 1)
		go func() { done <- g.lock(ctx, mode, func() { close(queued) }) }()
		<-queued
		return done
	}
	leaving, leave := context.WithCancel(t.Context())
	change := inLine(leaving, dispositionChange)
	behind := []<-chan error{inLine(t.Context(), dispositionAct), inLine(t.Context(), dispositionAct)}
	if g.tryLock(dispositionAct) {
		t.Fatal("an act passed a change that waits")
	}
	leave()
	if err := <-change; !errors.Is(err, context.Canceled) {
		t.Fatalf("the change that left = %v", err)
	}
	for _, act := range behind {
		if err := <-act; err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		g.unlock(dispositionAct)
	}
	if !g.tryLock(dispositionChange) {
		t.Fatal("the gate is not free after every holder left")
	}
}
