// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

var _ store.DispositionBarrier = (*sqlStore)(nil)

// errRetryWithDispositionLock signals sqlStore.Mutate on SQLite to roll back
// its open transaction (releasing SQLite's single connection), acquire the
// per-tenant disposition gate without holding the database connection, and
// retry the mutation.
var errRetryWithDispositionLock = errors.New("sqlstore: retry with disposition gate")

// dispositionGate serializes preservation-authority mutations with external
// disposition barriers for one tenant on one node, on both engines. It is a FIFO lock: lock waits
// in line, context-aware, and unlock hands the gate to the first in line, so a
// hold placement that waits for one destruction goes before any barrier that
// asks after it. Nobody holds a database connection while waiting.
type dispositionGate struct {
	mu      sync.Mutex
	held    bool
	waiters []chan struct{}
}

func newDispositionGate() *dispositionGate {
	return &dispositionGate{}
}

// lock takes the gate, waiting in line while another holds it. queued, when not
// nil, runs once this caller is in line (tests learn from it that it waits).
func (g *dispositionGate) lock(ctx context.Context, queued func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g.mu.Lock()
	if !g.held {
		g.held = true
		g.mu.Unlock()
		return nil
	}
	turn := make(chan struct{})
	g.waiters = append(g.waiters, turn)
	g.mu.Unlock()
	if queued != nil {
		queued()
	}
	select {
	case <-turn:
		return nil
	case <-ctx.Done():
		g.mu.Lock()
		for i, w := range g.waiters {
			if w == turn {
				g.waiters = append(g.waiters[:i], g.waiters[i+1:]...)
				g.mu.Unlock()
				return ctx.Err()
			}
		}
		g.mu.Unlock()
		// The gate was handed over as ctx ended: pass it on.
		g.unlock()
		return ctx.Err()
	}
}

func (g *dispositionGate) tryLock() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.held {
		return false
	}
	g.held = true
	return true
}

func (g *dispositionGate) unlock() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.waiters) == 0 {
		g.held = false
		return
	}
	next := g.waiters[0]
	g.waiters = g.waiters[1:]
	close(next) // held stays true: the gate passes to next
}

func dispositionLockKey(tenant model.TenantID) string {
	return store.DispositionLockKey(tenant)
}

func (s *sqlStore) dispositionGate(tenant model.TenantID) *dispositionGate {
	s.dispositionGatesMu.Lock()
	defer s.dispositionGatesMu.Unlock()
	if s.dispositionGates == nil {
		s.dispositionGates = make(map[model.TenantID]*dispositionGate)
	}
	gate := s.dispositionGates[tenant]
	if gate == nil {
		gate = newDispositionGate()
		s.dispositionGates[tenant] = gate
	}
	return gate
}

// WithDispositionBarrier implements store.DispositionBarrier.
//
// Lock order:
//   - SQLite: dispositionGate(tenant) -> external store -> core SQLite DB.
//     The read View closes before destroy runs, so the barrier never holds the
//     core SQLite connection while touching an external store. Preservation
//     authority writes that find the gate contended roll back their core SQLite
//     transaction before waiting on the gate, keeping the lock graph acyclic.
//   - PostgreSQL: pg_advisory_xact_lock("disposition:" + tenant) on a read-only
//     READ COMMITTED transaction, without taking lineage locks. Every hold
//     query after the lock sees all holds committed before the lock was
//     granted, and preservation-authority writes block on the same advisory
//     lock across all engine nodes until destroy returns and the barrier
//     transaction rolls back.
func (s *sqlStore) WithDispositionBarrier(
	ctx context.Context,
	tenant model.TenantID,
	check func(store.Scope) error,
	destroy func(context.Context) error,
) error {
	if tenant.IsZero() {
		return store.ErrNoTenant
	}
	if check == nil || destroy == nil {
		return errors.New("sqlstore: disposition barrier requires check and destroy callbacks")
	}
	if !s.elector.active() {
		return store.ErrNotLeader
	}
	switch s.dia.Name() {
	case store.EngineSQLite:
		return s.withDispositionBarrierSQLite(ctx, tenant, check, destroy)
	case store.EnginePostgres:
		return s.withDispositionBarrierPostgres(ctx, tenant, check, destroy)
	default:
		return fmt.Errorf("sqlstore: disposition barrier: unsupported engine %q", s.dia.Name())
	}
}

func (s *sqlStore) withDispositionBarrierSQLite(
	ctx context.Context,
	tenant model.TenantID,
	check func(store.Scope) error,
	destroy func(context.Context) error,
) error {
	_, release, err := s.enterDisposition(ctx, tenant, nil)
	if err != nil {
		return err
	}
	defer release()
	if err := s.View(ctx, tenant, check); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return destroy(underDispositionBarrier(ctx, tenant))
}

func (s *sqlStore) withDispositionBarrierPostgres(
	ctx context.Context,
	tenant model.TenantID,
	check func(store.Scope) error,
	destroy func(context.Context) error,
) (err error) {
	defer func() { err = withEndedTxContext(ctx, err) }()
	// The barrier waits in the tenant's line on this node holding no connection, and then
	// takes the lock on a connection of a pool of its own (dispositionPool): the destruction's
	// reads and writes have the whole application pool, however many barriers run.
	_, release, err := s.enterDisposition(ctx, tenant, nil)
	if err != nil {
		return err
	}
	defer release()
	pool, err := s.dispositionPool()
	if err != nil {
		return fmt.Errorf("sqlstore: disposition barrier pool: %w", wrapUnavailableErr(err))
	}
	// Keep tx's lifetime decoupled from ctx once destroy starts: if ctx cancels
	// while an external-store commit is already in flight, database/sql must
	// not roll back tx (releasing pg_advisory_xact_lock) before destroy returns.
	txCtx, cancelTx := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelTx()
	stopCancel := context.AfterFunc(ctx, cancelTx)
	defer stopCancel()

	tx, err := pool.BeginTx(txCtx, &sql.TxOptions{
		Isolation: sql.LevelReadCommitted,
		ReadOnly:  true,
	})
	if err != nil {
		return viewBeginErr(ctx, err)
	}
	defer tx.Rollback() //nolint:errcheck // barrier transaction only holds the advisory lock and reads
	if err := s.dia.BindTenant(txCtx, tx, tenant); err != nil {
		return viewBeginErr(ctx, err)
	}
	if _, err := tx.ExecContext(txCtx,
		`SELECT pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended($1, 0))`,
		dispositionLockKey(tenant),
	); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("sqlstore: disposition barrier lock: %w", wrapUnavailableErr(err))
	}
	// Prevent an aggressive server-level idle_in_transaction_session_timeout
	// from dropping the advisory lock while a single external destruction is in
	// flight. SET LOCAL applies only to this transaction.
	if _, err := tx.ExecContext(txCtx, `SET LOCAL idle_in_transaction_session_timeout = 0`); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("sqlstore: disposition barrier timeout: %w", wrapUnavailableErr(err))
	}
	scope := &tenantScope{s: s, tx: tx, tenant: tenant, readOnly: true}
	checkErr := check(scope)
	scope.finish()
	if fault := scope.custodyFault(); fault != nil {
		return wrapUnavailableErr(errors.Join(checkErr, fault))
	}
	if checkErr != nil {
		return wrapUnavailableErr(checkErr)
	}
	if scope.bindingPoison != nil {
		return wrapUnavailableErr(fmt.Errorf("tenant binding restoration failed: %w", scope.bindingPoison))
	}
	if !stopCancel() {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		return context.Canceled
	}
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	return destroy(underDispositionBarrier(ctx, tenant))
}

// lockDispositionFirst waits on tx for tenant's disposition lock on PostgreSQL. The caller
// holds the tenant's gate on this node (enterDisposition), so only a destruction on another
// node can still hold the lock.
func (s *sqlStore) lockDispositionFirst(ctx context.Context, tx *sql.Tx, tenant model.TenantID) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended($1, 0))`, dispositionLockKey(tenant))
	return err
}

// dispositionBarrierConns is how many disposition barriers hold their lock at once on one
// node of PostgreSQL: the size of their own pool (dispositionPool), outside the application
// pool's bound. A barrier past it waits for one of those connections, holding none of the
// application pool's.
const dispositionBarrierConns = 4

// dispositionPool is the PostgreSQL pool the disposition barriers take their lock on, opened
// on first use with the store's DSN and closed with the store.
func (s *sqlStore) dispositionPool() (*sql.DB, error) {
	s.dispositionPoolMu.Lock()
	defer s.dispositionPoolMu.Unlock()
	if s.dispositionPoolDB != nil {
		return s.dispositionPoolDB, nil
	}
	if s.dispositionDSN == "" {
		return nil, errors.New("no PostgreSQL DSN for the disposition barrier's pool")
	}
	pool, err := openPGPinnedToEngineSchema(s.dispositionDSN, dispositionBarrierConns)
	if err != nil {
		return nil, err
	}
	pool.SetMaxIdleConns(dispositionBarrierConns)
	s.dispositionPoolDB = pool
	return pool, nil
}

// dispositionWaitSlot bounds the writes that wait on PostgreSQL for a disposition lock a
// destruction on another node holds: each waits holding one connection of the application
// pool, and at most half that pool waits at once, so the other half always serves ordinary
// requests. A write past the bound waits for a slot holding no connection.
func (s *sqlStore) dispositionWaitSlot(ctx context.Context) (free func(), err error) {
	s.dispositionWaitsMu.Lock()
	if s.dispositionWaits == nil {
		n := s.requestMaxConns / 2
		if s.requestMaxConns <= 0 {
			n = 64 // an unbounded application pool
		}
		s.dispositionWaits = make(chan struct{}, max(n, 1))
	}
	slots := s.dispositionWaits
	s.dispositionWaitsMu.Unlock()
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// errDispositionLockUnderBarrier is a destruction run under a tenant's disposition barrier
// that asked for the same tenant's disposition lock (a delete of preservation material, a
// hold placed or released, LockHolds): it would wait for the barrier it runs under, forever.
var errDispositionLockUnderBarrier = errors.New("sqlstore: a destruction under the disposition barrier asked for the disposition lock it is under; it is refused instead of waiting for itself")

// errDispositionRetryAgain is a write that held its tenant's disposition gate and waited for the
// lock, and still found it held.
var errDispositionRetryAgain = errors.New("sqlstore: the disposition lock was found held by a write that already waited for it")

type dispositionBarrierKey struct{}

// underDispositionBarrier marks ctx as the destruction of tenant's disposition barrier.
func underDispositionBarrier(ctx context.Context, tenant model.TenantID) context.Context {
	held, _ := ctx.Value(dispositionBarrierKey{}).([]model.TenantID)
	return context.WithValue(ctx, dispositionBarrierKey{}, append(append([]model.TenantID(nil), held...), tenant))
}

func runsUnderDispositionBarrier(ctx context.Context, tenant model.TenantID) bool {
	held, _ := ctx.Value(dispositionBarrierKey{}).([]model.TenantID)
	return slices.Contains(held, tenant)
}

// enterDisposition waits in tenant's line on this node for its disposition gate, holding no
// database connection, and returns the gate and the function that hands it on. A destruction
// that runs under the same tenant's barrier is refused at once (errDispositionLockUnderBarrier).
func (s *sqlStore) enterDisposition(ctx context.Context, tenant model.TenantID, queued func()) (*dispositionGate, func(), error) {
	if runsUnderDispositionBarrier(ctx, tenant) {
		return nil, nil, errDispositionLockUnderBarrier
	}
	gate := s.dispositionGate(tenant)
	if err := gate.lock(ctx, queued); err != nil {
		return nil, nil, err
	}
	return gate, gate.unlock, nil
}
