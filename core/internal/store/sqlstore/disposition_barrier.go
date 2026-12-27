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

// errRetryWithDispositionLock signals sqlStore.Mutate to roll back its open transaction
// (on SQLite, the single connection), wait for the tenant's disposition lock holding no
// database connection, and run the mutation again.
var errRetryWithDispositionLock = errors.New("sqlstore: retry with disposition gate")

// dispositionMode is how a transaction or a barrier holds its tenant's disposition lock. The
// lock is what keeps the legal holds and the retention periods still while a destruction that
// asked them runs, and nothing else: destructions share it, and only a change of what they
// ask excludes them.
type dispositionMode int

const (
	dispositionNone   dispositionMode = iota
	dispositionAct                    // shared: a destruction
	dispositionChange                 // exclusive: a hold placed or released, a retention period changed
)

// dispositionGate is one tenant's disposition lock on one node, on both engines: any number of
// acts, or one change. It is a FIFO lock: lock waits in line, context-aware, so a hold
// placement that waits for the destructions running goes before any that asks after it.
// Nobody holds a database connection while waiting.
type dispositionGate struct {
	mu       sync.Mutex
	acts     int
	changing bool
	waiters  []dispositionWaiter
}

type dispositionWaiter struct {
	mode dispositionMode
	turn chan struct{}
}

// take takes the gate in mode unless a holder excludes it. The caller holds mu.
func (g *dispositionGate) take(mode dispositionMode) bool {
	switch {
	case g.changing, mode == dispositionChange && g.acts > 0:
		return false
	case mode == dispositionChange:
		g.changing = true
	default:
		g.acts++
	}
	return true
}

// admit hands the gate to the first in line, and to those after it that fit beside it. The
// caller holds mu.
func (g *dispositionGate) admit() {
	for len(g.waiters) > 0 && g.take(g.waiters[0].mode) {
		close(g.waiters[0].turn)
		g.waiters = g.waiters[1:]
	}
}

func (g *dispositionGate) tryLock(mode dispositionMode) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.waiters) == 0 && g.take(mode)
}

// lock takes the gate in mode, waiting in line while another excludes it. queued, when not
// nil, runs once this caller is in line (tests learn from it that it waits).
func (g *dispositionGate) lock(ctx context.Context, mode dispositionMode, queued func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g.mu.Lock()
	if len(g.waiters) == 0 && g.take(mode) {
		g.mu.Unlock()
		return nil
	}
	turn := make(chan struct{})
	g.waiters = append(g.waiters, dispositionWaiter{mode, turn})
	g.mu.Unlock()
	if queued != nil {
		queued()
	}
	select {
	case <-turn:
		return nil
	case <-ctx.Done():
	}
	g.mu.Lock()
	i := slices.IndexFunc(g.waiters, func(w dispositionWaiter) bool { return w.turn == turn })
	if i >= 0 {
		// Those behind may fit now that this one no longer stands between.
		g.waiters = slices.Delete(g.waiters, i, i+1)
		g.admit()
	}
	g.mu.Unlock()
	if i < 0 {
		// The gate was handed over as ctx ended: pass it on.
		g.unlock(mode)
	}
	return ctx.Err()
}

func (g *dispositionGate) unlock(mode dispositionMode) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if mode == dispositionChange {
		g.changing = false
	} else {
		g.acts--
	}
	g.admit()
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
		gate = new(dispositionGate)
		s.dispositionGates[tenant] = gate
	}
	return gate
}

// WithDispositionBarrier implements store.DispositionBarrier.
//
// It takes the tenant's disposition lock as an act: barriers of one tenant run side by side,
// and only a change of a hold or of a retention period waits for them.
//
// Lock order:
//   - SQLite: dispositionGate(tenant) -> external store -> core SQLite DB.
//     The read View closes before destroy runs, so the barrier never holds the
//     core SQLite connection while touching an external store. Preservation
//     authority writes that find the gate contended roll back their core SQLite
//     transaction before waiting on the gate, keeping the lock graph acyclic.
//   - PostgreSQL: dispositionGate(tenant), then
//     pg_advisory_xact_lock_shared("disposition:" + tenant) on a read-only
//     READ COMMITTED transaction, without taking lineage locks. Every hold
//     query after the lock sees all holds committed before the lock was
//     granted, and preservation-authority writes take the same advisory lock
//     exclusively, on all engine nodes, so they wait until destroy returns and
//     the barrier transaction rolls back.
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
	release, err := s.enterDisposition(ctx, tenant, dispositionAct, nil)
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
	release, err := s.enterDisposition(ctx, tenant, dispositionAct, nil)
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
		pgDispositionLock("pg_advisory_xact_lock", dispositionAct),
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

// pgDispositionLock is the statement that takes the disposition lock $1 in mode with fn,
// pg_advisory_xact_lock or pg_try_advisory_xact_lock.
func pgDispositionLock(fn string, mode dispositionMode) string {
	if mode == dispositionAct {
		fn += "_shared"
	}
	return "SELECT pg_catalog." + fn + "(pg_catalog.hashtextextended($1, 0))"
}

// dispositionBarrierConns is how many disposition barriers hold their lock at once on one
// node of PostgreSQL: the size of their own pool (dispositionPool), outside the application
// pool's bound. A barrier past it waits for one of those connections, holding none of the
// application pool's.
const dispositionBarrierConns = 16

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
	pool.SetMaxIdleConns(dispositionBarrierConns / 4)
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
// that asked to change what that barrier keeps still (a hold placed or released, a retention
// period), or for a second barrier of the same tenant: it would wait for the barrier it runs
// under, forever.
var errDispositionLockUnderBarrier = errors.New("sqlstore: a destruction under the disposition barrier asked for the disposition lock it is under; it is refused instead of waiting for itself")

// errDispositionRetryAgain is a write that waited for its tenant's disposition lock and still
// found it held.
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
// database connection, and returns the function that hands it on. A destruction that runs
// under the same tenant's barrier is refused at once (errDispositionLockUnderBarrier).
func (s *sqlStore) enterDisposition(ctx context.Context, tenant model.TenantID, mode dispositionMode, queued func()) (release func(), err error) {
	if runsUnderDispositionBarrier(ctx, tenant) {
		return nil, errDispositionLockUnderBarrier
	}
	gate := s.dispositionGate(tenant)
	if err := gate.lock(ctx, mode, queued); err != nil {
		return nil, err
	}
	return func() { gate.unlock(mode) }, nil
}
