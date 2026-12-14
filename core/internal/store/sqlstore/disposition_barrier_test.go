// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/store/storetest"
)

func openDispositionBarrierTestStore(t *testing.T, engine store.Engine) (*sqlStore, model.TenantID, model.TenantID) {
	t.Helper()
	cfg := store.Config{Engine: engine, DSN: ":memory:", Debug: true}
	if engine == store.EnginePostgres {
		dsns := isolatedPGSplit(t)
		cfg.DSN, cfg.OwnerDSN, cfg.AdminDSN = dsns.App, dsns.Owner, dsns.Admin
	}
	st, err := Open(context.Background(), cfg, registerRecordingReleaseHoldFixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	t1 := provisionTenant(t, st, "disp-barrier-a")
	t2 := provisionTenant(t, st, "disp-barrier-b")
	return st.(*sqlStore), t1, t2
}

// parkedOnDisposition answers a channel that closes when the first write of tenant
// waits for its disposition lock, as the store's wait hook reports it: no timer.
func parkedOnDisposition(t *testing.T, tenant model.TenantID) <-chan struct{} {
	t.Helper()
	parked := make(chan struct{})
	var once atomic.Bool
	t.Cleanup(storetest.SetDispositionWaitTestHook(func(waiting model.TenantID) {
		if waiting == tenant && once.CompareAndSwap(false, true) {
			close(parked)
		}
	}))
	return parked
}

func countActiveFixtureHolds(ctx context.Context, sc store.Scope) (int, error) {
	holds, err := sc.Ext("compliance.legal_hold")
	if err != nil {
		return 0, err
	}
	rows, _, err := holds.List(ctx, model.Query{Limit: 100})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, h := range rows {
		if h.String("status") == "active" {
			n++
		}
	}
	return n, nil
}

// TestDispositionBarrierSerializesHoldPlacement proves that on both SQLite and
// PostgreSQL, a PreservationAuthority create (legal hold placement) cannot
// commit while a disposition barrier for the same tenant is in its destroy
// phase, that other tenants and core reads are NOT blocked during the wait,
// and that the next barrier observes the committed hold immediately.
func TestDispositionBarrierSerializesHoldPlacement(t *testing.T) {
	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			st, tenantA, tenantB := openDispositionBarrierTestStore(t, engine)
			ctx := context.Background()

			inDestroy := make(chan struct{})
			releaseDestroy := make(chan struct{})
			barrierDone := make(chan error, 1)

			go func() {
				barrierDone <- st.WithDispositionBarrier(ctx, tenantA,
					func(sc store.Scope) error {
						n, err := countActiveFixtureHolds(ctx, sc)
						if err != nil {
							return err
						}
						if n != 0 {
							return errors.New("unexpected hold present before placement")
						}
						return nil
					},
					func(context.Context) error {
						close(inDestroy)
						<-releaseDestroy
						return nil
					},
				)
			}()

			<-inDestroy

			// While tenantA's barrier is paused inside destroy:
			// 1. Core reads (View) MUST NOT block (critical for SQLite deadlock freedom).
			if err := st.View(ctx, tenantA, func(sc store.Scope) error {
				_, err := sc.Org(ctx)
				return err
			}); err != nil {
				close(releaseDestroy)
				t.Fatalf("View while barrier paused in destroy: %v", err)
			}

			// 2. Another tenant's hold placement MUST NOT block.
			if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
				holds, err := sc.Ext("compliance.legal_hold")
				if err != nil {
					return err
				}
				_, err = holds.Create(ctx, model.Record{
					"status":       "active",
					"scope_kind":   "tenant",
					"data_class":   "",
					"subject_kind": "",
					"subject_ref":  "",
				})
				return err
			}); err != nil {
				close(releaseDestroy)
				t.Fatalf("other tenant hold placement blocked or failed: %v", err)
			}

			// 3. Same tenant's hold placement MUST block until destroy finishes. The
			// store's wait hook says when it is waiting for the lock: no timer.
			parked := parkedOnDisposition(t, tenantA)
			var holdAttempts atomic.Int32
			holdDone := make(chan error, 1)
			go func() {
				holdDone <- st.Mutate(ctx, tenantA, func(sc store.Scope) error {
					holdAttempts.Add(1)
					holds, err := sc.Ext("compliance.legal_hold")
					if err != nil {
						return err
					}
					_, err = holds.Create(ctx, model.Record{
						"status":       "active",
						"scope_kind":   "tenant",
						"data_class":   "",
						"subject_kind": "",
						"subject_ref":  "",
					})
					return err
				})
			}()

			select {
			case err := <-holdDone:
				close(releaseDestroy)
				t.Fatalf("hold placement returned before barrier destroy finished: err=%v", err)
			case <-parked:
			}

			// Even while hold placement is waiting on the disposition lock,
			// core reads on SQLite must still succeed without deadlocking.
			if err := st.View(ctx, tenantA, func(sc store.Scope) error {
				_, err := sc.Org(ctx)
				return err
			}); err != nil {
				close(releaseDestroy)
				t.Fatalf("View while hold placement waits on barrier: %v", err)
			}

			close(releaseDestroy)

			if err := <-barrierDone; err != nil {
				t.Fatalf("barrier failed: %v", err)
			}
			if err := <-holdDone; err != nil {
				t.Fatalf("hold placement failed after barrier finished: %v", err)
			}

			// Next barrier MUST immediately observe the committed hold.
			var seen int
			destroyCalled := false
			errHoldActive := errors.New("hold active")
			err := st.WithDispositionBarrier(ctx, tenantA,
				func(sc store.Scope) error {
					n, err := countActiveFixtureHolds(ctx, sc)
					if err != nil {
						return err
					}
					seen = n
					if n > 0 {
						return errHoldActive
					}
					return nil
				},
				func(context.Context) error {
					destroyCalled = true
					return nil
				},
			)
			if !errors.Is(err, errHoldActive) || seen != 1 || destroyCalled {
				t.Fatalf("post-hold barrier: err=%v seen=%d destroyCalled=%t, want errHoldActive/1/false",
					err, seen, destroyCalled)
			}
		})
	}
}

// TestDispositionBarrierSerializesHoldRelease verifies that updating a
// PreservationAuthority row (legal hold release) also waits on the tenant
// disposition lock while a barrier is in destroy.
func TestDispositionBarrierSerializesHoldRelease(t *testing.T) {
	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			st, tenant, _ := openDispositionBarrierTestStore(t, engine)
			ctx := context.Background()

			var holdRec model.Record
			if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
				holds, err := sc.Ext("compliance.legal_hold")
				if err != nil {
					return err
				}
				rec, err := holds.Create(ctx, model.Record{
					"status":       "active",
					"scope_kind":   "data_class",
					"data_class":   "other-class",
					"subject_kind": "",
					"subject_ref":  "",
				})
				holdRec = rec
				return err
			}); err != nil {
				t.Fatalf("seed hold: %v", err)
			}

			inDestroy := make(chan struct{})
			releaseDestroy := make(chan struct{})
			barrierDone := make(chan error, 1)
			go func() {
				barrierDone <- st.WithDispositionBarrier(ctx, tenant,
					func(sc store.Scope) error { return nil },
					func(context.Context) error {
						close(inDestroy)
						<-releaseDestroy
						return nil
					},
				)
			}()
			<-inDestroy

			parked := parkedOnDisposition(t, tenant)
			updateDone := make(chan error, 1)
			go func() {
				updateDone <- st.Mutate(ctx, tenant, func(sc store.Scope) error {
					holds, err := sc.Ext("compliance.legal_hold")
					if err != nil {
						return err
					}
					rec, err := holds.Get(ctx, model.ID(holdRec.String(model.ColID)))
					if err != nil {
						return err
					}
					rec["status"] = "released"
					_, err = holds.Update(ctx, rec)
					return err
				})
			}()

			select {
			case err := <-updateDone:
				close(releaseDestroy)
				t.Fatalf("hold update returned before barrier destroy finished: err=%v", err)
			case <-parked:
			}

			close(releaseDestroy)
			if err := <-barrierDone; err != nil {
				t.Fatalf("barrier failed: %v", err)
			}
			if err := <-updateDone; err != nil {
				t.Fatalf("hold update failed after barrier finished: %v", err)
			}
		})
	}
}

// TestDispositionBarrierContextCancellation verifies both pre-barrier
// cancellation (neither check nor destroy runs) and mid-destroy cancellation
// (the disposition lock remains held until destroy returns).
func TestDispositionBarrierContextCancellation(t *testing.T) {
	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			st, tenant, _ := openDispositionBarrierTestStore(t, engine)

			canceledCtx, cancel := context.WithCancel(context.Background())
			cancel()
			ran := false
			err := st.WithDispositionBarrier(canceledCtx, tenant,
				func(store.Scope) error { ran = true; return nil },
				func(context.Context) error { ran = true; return nil },
			)
			if !errors.Is(err, context.Canceled) || ran {
				t.Fatalf("pre-canceled barrier: err=%v ran=%t, want context.Canceled/false", err, ran)
			}

			// Mid-destroy cancellation MUST NOT release the disposition lock
			// until destroy has returned.
			destroyCtx, cancelDestroy := context.WithCancel(context.Background())
			inDestroy := make(chan struct{})
			releaseDestroy := make(chan struct{})
			barrierDone := make(chan error, 1)
			go func() {
				barrierDone <- st.WithDispositionBarrier(destroyCtx, tenant,
					func(store.Scope) error { return nil },
					func(context.Context) error {
						close(inDestroy)
						<-releaseDestroy
						return nil
					},
				)
			}()
			<-inDestroy
			cancelDestroy()

			parked := parkedOnDisposition(t, tenant)
			holdDone := make(chan error, 1)
			go func() {
				holdDone <- st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
					holds, err := sc.Ext("compliance.legal_hold")
					if err != nil {
						return err
					}
					_, err = holds.Create(context.Background(), model.Record{
						"status":       "active",
						"scope_kind":   "tenant",
						"data_class":   "",
						"subject_kind": "",
						"subject_ref":  "",
					})
					return err
				})
			}()

			select {
			case err := <-holdDone:
				close(releaseDestroy)
				t.Fatalf("canceling barrier ctx mid-destroy released disposition lock early: hold err=%v", err)
			case <-parked:
			}

			close(releaseDestroy)
			if err := <-barrierDone; err != nil {
				t.Fatalf("barrier returned %v", err)
			}
			if err := <-holdDone; err != nil {
				t.Fatalf("hold failed after destroy returned: %v", err)
			}
		})
	}
}

type standbyElector struct {
	alwaysLeader
}

func (*standbyElector) active() bool { return false }

func TestDispositionBarrierStandbyRefused(t *testing.T) {
	st, tenant, _ := openDispositionBarrierTestStore(t, store.EngineSQLite)
	orig := st.elector
	st.elector = &standbyElector{}
	t.Cleanup(func() { st.elector = orig })

	ran := false
	err := st.WithDispositionBarrier(context.Background(), tenant,
		func(store.Scope) error { ran = true; return nil },
		func(context.Context) error { ran = true; return nil },
	)
	if !errors.Is(err, store.ErrNotLeader) || ran {
		t.Fatalf("standby barrier: err=%v ran=%t, want ErrNotLeader/false", err, ran)
	}
}

// TestDispositionBarrierPostgresCrossNodeSerialization proves that on
// PostgreSQL, the disposition barrier takes the server-side transaction
// advisory lock, so an independent engine process/connection (such as a second
// HA node during a failover window) cannot acquire disposition:<tenant> until
// the barrier's destroy callback completes.
func TestDispositionBarrierPostgresCrossNodeSerialization(t *testing.T) {
	dsns := isolatedPGSplit(t)
	ctx := context.Background()
	st, err := Open(ctx, store.Config{
		Engine:   store.EnginePostgres,
		DSN:      dsns.App,
		OwnerDSN: dsns.Owner,
		AdminDSN: dsns.Admin,
		Debug:    true,
	}, registerRecordingReleaseHoldFixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	tenant := provisionTenant(t, st, "disp-barrier-ha")

	peer, err := sql.Open("pgx", dsns.App)
	if err != nil {
		t.Fatalf("open peer pg connection: %v", err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	peerConn, err := peer.Conn(ctx)
	if err != nil {
		t.Fatalf("pin peer pg connection: %v", err)
	}
	t.Cleanup(func() { _ = peerConn.Close() })

	inDestroy := make(chan struct{})
	releaseDestroy := make(chan struct{})
	barrierDone := make(chan error, 1)
	go func() {
		barrierDone <- st.(store.DispositionBarrier).WithDispositionBarrier(ctx, tenant,
			func(store.Scope) error { return nil },
			func(context.Context) error {
				close(inDestroy)
				<-releaseDestroy
				return nil
			},
		)
	}()
	<-inDestroy

	// Independent PG connection checks whether disposition:<tenant> is locked.
	var acquired bool
	if err := peerConn.QueryRowContext(ctx,
		`SELECT pg_catalog.pg_try_advisory_lock(pg_catalog.hashtextextended($1, 0))`,
		dispositionLockKey(tenant),
	).Scan(&acquired); err != nil {
		close(releaseDestroy)
		t.Fatalf("peer pg_try_advisory_lock: %v", err)
	}
	if acquired {
		_, _ = peerConn.ExecContext(ctx,
			`SELECT pg_catalog.pg_advisory_unlock(pg_catalog.hashtextextended($1, 0))`,
			dispositionLockKey(tenant),
		)
		close(releaseDestroy)
		t.Fatal("independent PostgreSQL connection acquired disposition lock while barrier was in destroy")
	}

	close(releaseDestroy)
	if err := <-barrierDone; err != nil {
		t.Fatalf("barrier failed: %v", err)
	}

	// After barrier finishes, peer can acquire and release the advisory lock cleanly.
	if err := peerConn.QueryRowContext(ctx,
		`SELECT pg_catalog.pg_try_advisory_lock(pg_catalog.hashtextextended($1, 0))`,
		dispositionLockKey(tenant),
	).Scan(&acquired); err != nil {
		t.Fatalf("peer post-barrier pg_try_advisory_lock: %v", err)
	}
	if !acquired {
		t.Fatal("disposition lock remained held on PostgreSQL after barrier returned")
	}
	_, _ = peerConn.ExecContext(ctx,
		`SELECT pg_catalog.pg_advisory_unlock(pg_catalog.hashtextextended($1, 0))`,
		dispositionLockKey(tenant),
	)
}
