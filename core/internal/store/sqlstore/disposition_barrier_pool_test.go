// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func placeFixtureHold(ctx context.Context, sc store.Scope) error {
	holds, err := sc.Ext("compliance.legal_hold")
	if err != nil {
		return err
	}
	_, err = holds.Create(ctx, model.Record{
		"status": "active", "scope_kind": "tenant", "data_class": "", "subject_kind": "", "subject_ref": "",
	})
	return err
}

// A destruction under a tenant's barrier that asks for the same tenant's disposition lock (here
// a hold placed from inside it) is refused at once on both engines, instead of waiting for the
// barrier it runs under; another tenant's lock is still granted.
func TestDispositionBarrierRefusesItsOwnLockInsideTheDestruction(t *testing.T) {
	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			st, tenantA, tenantB := openDispositionBarrierTestStore(t, engine)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			var inner, other error
			err := st.WithDispositionBarrier(ctx, tenantA, func(store.Scope) error { return nil }, func(ctx context.Context) error {
				inner = st.Mutate(ctx, tenantA, func(sc store.Scope) error { return placeFixtureHold(ctx, sc) })
				other = st.Mutate(ctx, tenantB, func(sc store.Scope) error { return placeFixtureHold(ctx, sc) })
				return nil
			})
			if err != nil {
				t.Fatalf("barrier: %v", err)
			}
			if !errors.Is(inner, errDispositionLockUnderBarrier) {
				t.Fatalf("a hold placed inside its own tenant's barrier = %v, want errDispositionLockUnderBarrier", inner)
			}
			if ctx.Err() != nil {
				t.Fatal("the refusal waited for the deadline")
			}
			if other != nil {
				t.Fatalf("another tenant's hold placed inside the barrier: %v", other)
			}
			var n int
			if err := st.View(ctx, tenantA, func(sc store.Scope) error {
				var err error
				n, err = countActiveFixtureHolds(ctx, sc)
				return err
			}); err != nil || n != 0 {
				t.Fatalf("holds of the barrier's tenant after the refusal = %d, %v; want none", n, err)
			}
		})
	}
}

// Many more barriers than the application pool has connections, each destruction reading and
// writing as the products' destructions do (a View, then a Mutate), with hold placements
// between them, of one tenant and of many: every one ends, at pool size, twice and ten times.
func TestDispositionBarriersPastThePoolSizeAllEnd(t *testing.T) {
	const pool = 4
	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			cfg := store.Config{Engine: engine, DSN: ":memory:", Debug: true}
			if engine == store.EnginePostgres {
				dsns := isolatedPGSplit(t)
				cfg.DSN, cfg.OwnerDSN, cfg.AdminDSN = dsns.App, dsns.Owner, dsns.Admin
				cfg.MaxConns = pool
			}
			opened, err := Open(context.Background(), cfg, registerRecordingReleaseHoldFixture)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = opened.Close() })
			st := opened.(*sqlStore)
			tenants := make([]model.TenantID, 0, 2*pool)
			for i := range 2 * pool {
				tenants = append(tenants, provisionTenant(t, st, fmt.Sprintf("disp-pool-%d", i)))
			}
			for _, times := range []int{1, 2, 10} {
				for _, spread := range []string{"one-tenant", "many-tenants"} {
					t.Run(fmt.Sprintf("%dx-%s", times, spread), func(t *testing.T) {
						n := times * pool
						ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
						defer cancel()
						start := make(chan struct{})
						errs := make(chan error, 2*n)
						var wg sync.WaitGroup
						for i := range n {
							tenant := tenants[0]
							if spread == "many-tenants" {
								tenant = tenants[i%len(tenants)]
							}
							wg.Add(2)
							go func() {
								defer wg.Done()
								<-start
								errs <- st.WithDispositionBarrier(ctx, tenant, func(store.Scope) error { return nil }, func(ctx context.Context) error {
									if err := st.View(ctx, tenant, func(sc store.Scope) error { _, err := countActiveFixtureHolds(ctx, sc); return err }); err != nil {
										return err
									}
									return st.Mutate(ctx, tenant, func(sc store.Scope) error { _, err := sc.Org(ctx); return err })
								})
							}()
							go func() {
								defer wg.Done()
								<-start
								errs <- st.Mutate(ctx, tenant, func(sc store.Scope) error { return placeFixtureHold(ctx, sc) })
							}()
						}
						close(start)
						wg.Wait()
						close(errs)
						for err := range errs {
							if err != nil {
								t.Fatalf("%d barriers and %d hold placements on a pool of %d: %v", n, n, pool, err)
							}
						}
					})
				}
			}
		})
	}
}
