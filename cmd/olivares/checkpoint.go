// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/metrics"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// checkpointer periodically writes a signed Ed25519 checkpoint over every
// tenant's audit chain (docs/SECURITY-HARDENING.md). This matters because the per-tenant chain
// head is mutable: an attacker with raw database write could delete the tail AND
// rewrite the head consistently and pass chain verification. A signed checkpoint
// is the cryptographic anchor that survives such an attacker — but only if it
// actually exists. Without a live cadence the anchor is inert (a human would have
// to run `olivares audit checkpoint`), so the engine schedules it by default.
type checkpointer struct {
	signer    *audit.Signer
	store     store.Store
	interval  time.Duration
	log       *slog.Logger
	stopCh    chan struct{}
	doneCh    chan struct{}
	triggerCh chan struct{}
	mu        sync.Mutex
	// cancelTick ends a periodic checkpoint still running when stop is called, so stop's own
	// bound holds the whole of it (nil when the scheduler is disabled).
	cancelTick context.CancelFunc

	// lastSuccess is the wall-clock unixnano of the last successful
	// CheckpointAll on THIS node — the source of the checkpoint_age SLI
	// (docs/17 §5, deferred by PR #32). Zero until the first success.
	lastSuccess atomic.Int64
	// mFailures counts failed checkpoint runs (the previously slog-only signal:
	// a failing off-box KMS signer is alertable via increase(), docs/17 §5).
	mFailures *metrics.Counter
	// skips says once that checkpoints wait for a tenant inventory, not every tick.
	skips enumerationSkips
}

// startCheckpointer launches the periodic checkpoint loop. interval<=0 disables
// it (with a loud warning) — appropriate only when an external scheduler drives
// `audit checkpoint`. The returned checkpointer must be stopped before the store
// closes, which also writes a final shutdown anchor.
//
// reg (nil-safe) receives the ledger-health SLIs (docs/17 §5):
//   - olivares_audit_checkpoint_age_seconds — scrape-time gauge, emitted ONLY
//     while this node is the leader AND has checkpointed at least once. A
//     standby (or a demoted ex-leader) emits nothing: its in-memory last-success
//     is not the cluster's anchor freshness, and a growing stale age after
//     failover would page falsely. Absence on the leader before the first tick
//     (up to one interval after promotion) is expected; the alert rule allows it.
//   - olivares_audit_checkpoint_failures_total — counter on the previously
//     slog-only failure path.
func startCheckpointer(signer *audit.Signer, st store.Store, interval time.Duration, log *slog.Logger, reg *metrics.Registry) *checkpointer {
	c := &checkpointer{
		signer: signer, store: st, interval: interval, log: log,
		stopCh: make(chan struct{}), doneCh: make(chan struct{}), triggerCh: make(chan struct{}, 1),
	}
	if reg != nil {
		c.mFailures = reg.Counter("olivares_audit_checkpoint_failures_total",
			"Failed periodic audit-checkpoint runs (signer or store error). A rising count means the tamper-evidence anchor is NOT being refreshed; see docs/17 and the ledger-verify-failure runbook.")
		reg.RegisterFunc("olivares_audit_checkpoint_age_seconds", c.writeAge)
	}
	if interval <= 0 {
		log.Warn("audit checkpoint scheduler DISABLED (--checkpoint-interval=0): the tamper-evidence anchor exists only if you run `olivares audit checkpoint` out of band (docs/08 §5)")
		close(c.doneCh)
		return c
	}
	log.Info("audit checkpoint scheduler started", "interval", interval.String())
	tickCtx, cancel := context.WithCancel(context.Background())
	c.cancelTick = cancel
	go c.loop(tickCtx)
	return c
}

// writeAge emits the checkpoint-age gauge at scrape time (RegisterFunc
// contract: a complete family, or nothing). IsLeader is the raw observability
// predicate (core/store/leader.go documents it for exactly this use).
func (c *checkpointer) writeAge(w io.Writer) {
	last := c.lastSuccess.Load()
	if last == 0 || !c.store.Leader().IsLeader() {
		return
	}
	age := time.Since(time.Unix(0, last)).Seconds()
	fmt.Fprintf(w, "# HELP olivares_audit_checkpoint_age_seconds Seconds since this node's last successful signed audit checkpoint over every tenant chain. Emitted only by the active leader after its first checkpoint.\n# TYPE olivares_audit_checkpoint_age_seconds gauge\nolivares_audit_checkpoint_age_seconds %.3f\n", age)
}

func (c *checkpointer) loop(ctx context.Context) {
	defer close(c.doneCh)
	t := time.NewTicker(c.interval)
	defer t.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-t.C:
			_ = c.once(ctx) // once logs its own failure; the next tick retries
		case <-c.triggerCh:
			_ = c.once(ctx)
		}
	}
}

// trigger schedules an immediate out-of-band checkpoint sweep on the background loop
// without blocking the caller. Serve calls it on startup so a restored or restarted
// server anchors existing chains immediately instead of waiting a full interval.
// Disabled checkpointers (interval<=0) ignore it.
func (c *checkpointer) trigger() {
	if c == nil || c.interval <= 0 {
		return
	}
	select {
	case c.triggerCh <- struct{}{}:
	default:
	}
}

// anchorSetup writes an initial signed checkpoint synchronously right after first-boot
// setup creates the first organization, so a fresh install is attested immediately
// (`olivares audit verify` reports "ok" rather than "unattested" for the first hour).
// Disabled checkpointers (interval<=0) and standbys are no-ops.
func (c *checkpointer) anchorSetup(ctx context.Context, tenant model.TenantID) {
	if c == nil || c.interval <= 0 || !c.store.Leader().Active() {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, finalCheckpointBound)
	defer cancel()
	err := c.once(cctx)
	if !errors.Is(err, store.ErrEnumerationNotAuthoritative) {
		return
	}
	// Single-tenant app-only Postgres without an admin pool cannot enumerate every
	// org, so CheckpointAll rightly refused to advance lastSuccess; still anchor the
	// newly created tenant and system chain directly without claiming whole-estate
	// coverage.
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range []model.TenantID{tenant, model.SystemTenantID} {
		if t.IsZero() {
			continue
		}
		if _, _, cerr := c.signer.Checkpoint(cctx, c.store, t); cerr != nil && cctx.Err() == nil {
			c.log.Warn("audit checkpoint after setup failed", "tenant", t.String(), "err", cerr)
		}
	}
}

// once writes a checkpoint for every tenant. Failures are logged, not fatal: a
// transient store error must not take the engine down, and the next tick retries.
//
// HA: only the ACTIVE writer checkpoints. A standby skips — checkpointing
// is a write (it appends a signed checkpoint event), so doing it on a standby
// would fork the signed chain (and trip the store write-gate every tick). The
// per-node checkpointer starts at boot and gates here each tick, so a promoted
// standby begins checkpointing automatically the moment it becomes leader, and a
// leader stepping down stops.
func (c *checkpointer) once(ctx context.Context) error {
	if !c.store.Leader().Active() {
		c.log.Debug("audit checkpoint skipped: this node is a standby, not the active writer")
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := c.signer.CheckpointAll(cctx, c.store); err != nil {
		if ctx.Err() != nil {
			// Canceled by stop (or cut by stop's bound): not a failure of the anchor. stop says
			// what happened, once.
			return err
		}
		if c.mFailures != nil {
			c.mFailures.Inc()
		}
		if errors.Is(err, store.ErrEnumerationNotAuthoritative) {
			c.skips.skip(c.log, "audit checkpoint", err)
		} else {
			c.log.Warn("audit checkpoint failed", "err", err)
		}
		return err
	}
	c.skips.listed(c.log, "audit checkpoint")
	c.lastSuccess.Store(time.Now().UnixNano())
	c.log.Debug("audit checkpoint written for all tenants")
	return nil
}

// finalCheckpointBound bounds stop: the periodic checkpoint it may interrupt and the final one it
// writes. Cut short, nothing is lost: each tenant's checkpoint is its own transaction (Custody),
// so a cut commits the tenants done and leaves no partial row; the tip stays signed by the last
// periodic checkpoint and the next start anchors it again. It is part of serve's stop, which a
// container runtime's or systemd's stop grace must hold (compose_stop_grace_test.go).
const finalCheckpointBound = 10 * time.Second

// stop halts the ticker and writes a FINAL checkpoint so the chain tip is signed
// at graceful shutdown. It is called (via defer) BEFORE the store closes, with a
// fresh context because the serve context is already canceled by then.
//
// ctx bounds all of it (serve passes finalCheckpointBound): a periodic checkpoint still running is
// canceled, and the final one ends with ctx. When ctx ends first the shutdown goes on, with a
// warning: the next start anchors the tip.
func (c *checkpointer) stop(ctx context.Context) {
	if c.interval <= 0 {
		return
	}
	c.cancelTick()
	close(c.stopCh)
	select {
	case <-c.doneCh:
	case <-ctx.Done():
		// The canceled periodic checkpoint did not return within the bound: no final one.
		c.log.Warn("final audit checkpoint not written in time; the next start anchors the tip", "err", ctx.Err())
		return
	}
	if err := c.once(ctx); err != nil && ctx.Err() != nil {
		c.log.Warn("final audit checkpoint not written in time; the next start anchors the tip", "err", err)
	}
}
