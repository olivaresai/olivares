// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// Defaults of the background sweep runner.
const (
	defaultBackgroundSweepInterval   = 30 * time.Second
	defaultBackgroundSweepTimeout    = 15 * time.Second
	defaultBackgroundSweepMaxTenants = 100
)

var (
	// ErrInvalidSweepRunnerConfig indicates an invalid background sweep configuration.
	ErrInvalidSweepRunnerConfig = errors.New("governance: invalid background sweep runner configuration")
	// ErrSweepRunnerAlreadyRunning is returned when Start is called on a running runner.
	ErrSweepRunnerAlreadyRunning = errors.New("governance: background sweep runner already running")
)

var closedSweepDone = func() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

// BackgroundSweepConfig configures an opt-in, bounded background approval sweep
// runner. The caller must explicitly supply Tenants; the governance module
// never enumerates tenants on its own.
type BackgroundSweepConfig struct {
	// Interval is the cadence between sweep ticks. Defaults to 30s when zero.
	Interval time.Duration
	// PerTenantTimeout bounds each per-tenant sweep call. Defaults to 15s when zero.
	PerTenantTimeout time.Duration
	// MaxTenantsPerTick caps the number of distinct business tenants swept per
	// tick. Defaults to 100 when zero.
	MaxTenantsPerTick int
	// MaxTicks optionally stops the runner automatically after this many completed
	// ticks. Zero runs until Stop is called or the parent context is canceled.
	MaxTicks int
	// RunImmediately executes one bounded tick before waiting for the first
	// Interval tick.
	RunImmediately bool
	// Tenants returns the explicit tenant IDs to sweep on each tick. Required.
	Tenants func(ctx context.Context) ([]model.TenantID, error)
	// SweepTenant optionally overrides the per-tenant sweep. When nil, the runner calls
	// Module.SweepTenant.
	SweepTenant func(ctx context.Context, tenant model.TenantID) (ApprovalSweepReport, error)
	// OnTickError is optionally invoked when listing tenants or sweeping a tenant
	// fails or recovers from a panic. Called outside runner locks.
	OnTickError func(tenant model.TenantID, err error)
	// OnTickComplete is optionally invoked after each tick finishes. Called outside
	// runner locks after runner stats are updated.
	OnTickComplete func(summary BackgroundSweepTickSummary)
	// Logger optionally receives warning logs on errors and recovered panics.
	Logger *slog.Logger
}

// BackgroundSweepTickSummary reports the bounded outcome of one sweep tick.
type BackgroundSweepTickSummary struct {
	Tick             int64
	TenantsListed    int
	TenantsSwept     int
	TenantsTruncated bool
	Scanned          int
	Escalated        int
	Expired          int
	Errors           int
	Panics           int
	Duration         time.Duration
}

// BackgroundSweepStats aggregates lifetime counters across all ticks of a
// BackgroundSweepRunner.
type BackgroundSweepStats struct {
	Ticks        int64
	TenantsSwept int64
	Scanned      int64
	Escalated    int64
	Expired      int64
	Errors       int64
	Panics       int64
}

// BackgroundSweepRunner is an opt-in, bounded background helper that executes
// per-tenant approval sweeps with graceful context cancellation and panic
// recovery. It is safe for concurrent use.
type BackgroundSweepRunner struct {
	mod *Module
	cfg BackgroundSweepConfig

	sweepMu    sync.Mutex
	mu         sync.Mutex
	running    bool
	cancel     context.CancelFunc
	done       chan struct{}
	nextOffset int
	stats      BackgroundSweepStats
}

// NewBackgroundSweepRunner validates cfg and constructs an idle
// BackgroundSweepRunner. Call Start to launch the background loop, or RunOnce
// to run a single bounded tick synchronously.
func NewBackgroundSweepRunner(m *Module, cfg BackgroundSweepConfig) (*BackgroundSweepRunner, error) {
	if cfg.Tenants == nil {
		return nil, fmt.Errorf("%w: Tenants provider is required", ErrInvalidSweepRunnerConfig)
	}
	if cfg.SweepTenant == nil && m == nil {
		return nil, fmt.Errorf("%w: governance module or SweepTenant callback is required", ErrInvalidSweepRunnerConfig)
	}
	if cfg.Interval < 0 {
		return nil, fmt.Errorf("%w: Interval must not be negative", ErrInvalidSweepRunnerConfig)
	}
	if cfg.PerTenantTimeout < 0 {
		return nil, fmt.Errorf("%w: PerTenantTimeout must not be negative", ErrInvalidSweepRunnerConfig)
	}
	if cfg.MaxTenantsPerTick < 0 {
		return nil, fmt.Errorf("%w: MaxTenantsPerTick must not be negative", ErrInvalidSweepRunnerConfig)
	}
	if cfg.MaxTicks < 0 {
		return nil, fmt.Errorf("%w: MaxTicks must not be negative", ErrInvalidSweepRunnerConfig)
	}
	if cfg.Interval == 0 {
		cfg.Interval = defaultBackgroundSweepInterval
	}
	if cfg.PerTenantTimeout == 0 {
		cfg.PerTenantTimeout = defaultBackgroundSweepTimeout
	}
	if cfg.MaxTenantsPerTick == 0 {
		cfg.MaxTenantsPerTick = defaultBackgroundSweepMaxTenants
	}
	if cfg.Logger == nil && m != nil {
		cfg.Logger = m.log
	}
	return &BackgroundSweepRunner{
		mod: m,
		cfg: cfg,
	}, nil
}

// Start launches the single bounded background sweep goroutine tied to ctx.
// Canceling ctx or calling Stop halts the runner gracefully after any in-flight
// tenant sweep completes or observes cancellation.
func (r *BackgroundSweepRunner) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return ErrSweepRunnerAlreadyRunning
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	r.running = true
	r.cancel = cancel
	r.done = done
	r.mu.Unlock()

	go r.loop(runCtx, cancel, done)
	return nil
}

// Stop cancels the background sweep runner and waits for its loop to exit or
// until ctx expires. Stop is safe to call multiple times or on an idle runner.
func (r *BackgroundSweepRunner) Stop(ctx context.Context) error {
	r.mu.Lock()
	cancel := r.cancel
	done := r.done
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done == nil {
		return nil
	}
	if ctx == nil {
		<-done
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Done returns a channel that is closed when the active run exits, or an
// already-closed channel if the runner has never been started.
func (r *BackgroundSweepRunner) Done() <-chan struct{} {
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done == nil {
		return closedSweepDone
	}
	return done
}

// Running reports whether the background sweep loop is currently active.
func (r *BackgroundSweepRunner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

// Stats returns a snapshot of the runner's accumulated counters.
func (r *BackgroundSweepRunner) Stats() BackgroundSweepStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// RunOnce executes a single bounded sweep tick synchronously with per-tenant
// timeouts and panic recovery.
func (r *BackgroundSweepRunner) RunOnce(ctx context.Context) BackgroundSweepTickSummary {
	if ctx == nil {
		ctx = context.Background()
	}
	return r.runTick(ctx)
}

func (r *BackgroundSweepRunner) loop(ctx context.Context, cancel context.CancelFunc, done chan struct{}) {
	defer func() {
		cancel()
		r.mu.Lock()
		r.running = false
		r.cancel = nil
		r.mu.Unlock()
		close(done)
	}()

	completed := 0
	if r.cfg.RunImmediately {
		if ctx.Err() != nil {
			return
		}
		r.runTick(ctx)
		completed++
		if r.cfg.MaxTicks > 0 && completed >= r.cfg.MaxTicks {
			return
		}
	}

	ticker := time.NewTicker(r.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			r.runTick(ctx)
			completed++
			if r.cfg.MaxTicks > 0 && completed >= r.cfg.MaxTicks {
				return
			}
		}
	}
}

func (r *BackgroundSweepRunner) runTick(ctx context.Context) BackgroundSweepTickSummary {
	r.sweepMu.Lock()
	defer r.sweepMu.Unlock()

	started := time.Now()
	var summary BackgroundSweepTickSummary

	tenants, panicked, err := r.safeListTenants(ctx)
	if panicked {
		summary.Panics++
	}
	if err != nil {
		summary.Errors++
		r.recordTickStats(&summary, started)
		r.notifyError("", err)
		r.notifyComplete(summary)
		return summary
	}

	filtered := make([]model.TenantID, 0, len(tenants))
	seen := make(map[model.TenantID]struct{}, len(tenants))
	for _, t := range tenants {
		if t.IsZero() || t.IsSystem() {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		filtered = append(filtered, t)
	}
	summary.TenantsListed = len(filtered)
	if len(filtered) > r.cfg.MaxTenantsPerTick {
		limit := r.cfg.MaxTenantsPerTick
		r.mu.Lock()
		start := r.nextOffset % len(filtered)
		r.nextOffset = (start + limit) % len(filtered)
		r.mu.Unlock()
		window := make([]model.TenantID, 0, limit)
		for i := 0; i < limit; i++ {
			window = append(window, filtered[(start+i)%len(filtered)])
		}
		filtered = window
		summary.TenantsTruncated = true
	} else {
		r.mu.Lock()
		r.nextOffset = 0
		r.mu.Unlock()
	}

	for _, tenant := range filtered {
		if ctx.Err() != nil {
			break
		}
		rep, sweptPanic, sweepErr := r.safeSweepTenant(ctx, tenant)
		if sweptPanic {
			summary.Panics++
		}
		if sweepErr != nil {
			summary.Errors++
			r.notifyError(tenant, sweepErr)
			continue
		}
		summary.TenantsSwept++
		summary.Scanned += rep.Scanned
		summary.Escalated += rep.Escalated
		summary.Expired += rep.Expired
	}

	r.recordTickStats(&summary, started)
	r.notifyComplete(summary)
	return summary
}

func (r *BackgroundSweepRunner) safeListTenants(ctx context.Context) (tenants []model.TenantID, panicked bool, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			panicked = true
			err = fmt.Errorf("governance: background sweep tenant listing panic recovered: %v", rec)
			if r.cfg.Logger != nil {
				r.cfg.Logger.Warn("governance: background sweep tenant listing panic recovered", "panic", rec)
			}
		}
	}()
	tCtx, cancel := context.WithTimeout(ctx, r.cfg.PerTenantTimeout)
	defer cancel()
	tenants, err = r.cfg.Tenants(tCtx)
	return tenants, false, err
}

func (r *BackgroundSweepRunner) safeSweepTenant(ctx context.Context, tenant model.TenantID) (report ApprovalSweepReport, panicked bool, err error) {
	tCtx, cancel := context.WithTimeout(ctx, r.cfg.PerTenantTimeout)
	defer cancel()
	defer func() {
		if rec := recover(); rec != nil {
			panicked = true
			err = fmt.Errorf("governance: background sweep panic recovered for tenant %s: %v", tenant, rec)
			if r.cfg.Logger != nil {
				r.cfg.Logger.Warn("governance: background sweep panic recovered", "tenant", tenant.String(), "panic", rec)
			}
		}
	}()

	switch {
	case r.cfg.SweepTenant != nil:
		report, err = r.cfg.SweepTenant(tCtx, tenant)
	default:
		report, err = r.mod.SweepTenant(tCtx, tenant)
	}
	return report, false, err
}

func (r *BackgroundSweepRunner) recordTickStats(summary *BackgroundSweepTickSummary, started time.Time) {
	summary.Duration = time.Since(started)
	r.mu.Lock()
	r.stats.Ticks++
	summary.Tick = r.stats.Ticks
	r.stats.TenantsSwept += int64(summary.TenantsSwept)
	r.stats.Scanned += int64(summary.Scanned)
	r.stats.Escalated += int64(summary.Escalated)
	r.stats.Expired += int64(summary.Expired)
	r.stats.Errors += int64(summary.Errors)
	r.stats.Panics += int64(summary.Panics)
	r.mu.Unlock()
}

func (r *BackgroundSweepRunner) notifyError(tenant model.TenantID, err error) {
	if r.cfg.OnTickError != nil {
		r.cfg.OnTickError(tenant, err)
	}
}

func (r *BackgroundSweepRunner) notifyComplete(summary BackgroundSweepTickSummary) {
	if r.cfg.OnTickComplete != nil {
		r.cfg.OnTickComplete(summary)
	}
}
