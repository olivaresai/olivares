// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

func TestBackgroundSweepRunnerConfigValidation(t *testing.T) {
	noopTenants := func(context.Context) ([]model.TenantID, error) { return nil, nil }
	noopSweep := func(context.Context, model.TenantID) (governance.ApprovalSweepReport, error) {
		return governance.ApprovalSweepReport{}, nil
	}

	cases := []struct {
		name string
		mod  *governance.Module
		cfg  governance.BackgroundSweepConfig
	}{
		{
			name: "missing Tenants provider",
			cfg:  governance.BackgroundSweepConfig{SweepTenant: noopSweep},
		},
		{
			name: "missing both module and SweepTenant",
			cfg:  governance.BackgroundSweepConfig{Tenants: noopTenants},
		},
		{
			name: "negative interval",
			cfg:  governance.BackgroundSweepConfig{Tenants: noopTenants, SweepTenant: noopSweep, Interval: -time.Second},
		},
		{
			name: "negative per-tenant timeout",
			cfg:  governance.BackgroundSweepConfig{Tenants: noopTenants, SweepTenant: noopSweep, PerTenantTimeout: -time.Second},
		},
		{
			name: "negative max tenants per tick",
			cfg:  governance.BackgroundSweepConfig{Tenants: noopTenants, SweepTenant: noopSweep, MaxTenantsPerTick: -1},
		},
		{
			name: "negative max ticks",
			cfg:  governance.BackgroundSweepConfig{Tenants: noopTenants, SweepTenant: noopSweep, MaxTicks: -1},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := governance.NewBackgroundSweepRunner(tc.mod, tc.cfg)
			if !errors.Is(err, governance.ErrInvalidSweepRunnerConfig) {
				t.Fatalf("err = %v, want ErrInvalidSweepRunnerConfig", err)
			}
		})
	}
}

func TestBackgroundSweepRunnerGracefulStopAndBounds(t *testing.T) {
	t1 := model.NewTenantID()
	t2 := model.NewTenantID()
	t3 := model.NewTenantID()

	var (
		mu          sync.Mutex
		sweptOrder  []model.TenantID
		tickCount   atomic.Int64
		firstTickCh = make(chan struct{})
	)
	var closeOnce sync.Once

	runner, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		Interval:          10 * time.Millisecond,
		PerTenantTimeout:  time.Second,
		MaxTenantsPerTick: 2,
		RunImmediately:    true,
		Tenants: func(context.Context) ([]model.TenantID, error) {
			// Includes zero, system, duplicate, and > MaxTenantsPerTick tenants.
			return []model.TenantID{"", model.SystemTenantID, t1, t1, t2, t3}, nil
		},
		SweepTenant: func(ctx context.Context, tenant model.TenantID) (governance.ApprovalSweepReport, error) {
			mu.Lock()
			sweptOrder = append(sweptOrder, tenant)
			mu.Unlock()
			return governance.ApprovalSweepReport{Scanned: 1, Escalated: 1}, nil
		},
		OnTickComplete: func(summary governance.BackgroundSweepTickSummary) {
			tickCount.Add(1)
			if !summary.TenantsTruncated || summary.TenantsListed != 3 || summary.TenantsSwept != 2 {
				t.Errorf("unexpected bounded tick summary: %+v", summary)
			}
			closeOnce.Do(func() { close(firstTickCh) })
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner: %v", err)
	}

	// Stopping an idle runner is a safe no-op.
	if err := runner.Stop(context.Background()); err != nil {
		t.Fatalf("idle Stop: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := runner.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := runner.Start(ctx); !errors.Is(err, governance.ErrSweepRunnerAlreadyRunning) {
		t.Fatalf("duplicate Start = %v, want ErrSweepRunnerAlreadyRunning", err)
	}

	select {
	case <-firstTickCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial background sweep tick")
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer stopCancel()
	if err := runner.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if runner.Running() {
		t.Fatal("runner must report Running() == false after Stop")
	}
	// Second Stop is idempotent.
	if err := runner.Stop(stopCtx); err != nil {
		t.Fatalf("second Stop: %v", err)
	}

	stats := runner.Stats()
	if tickCount.Load() < 1 || stats.Ticks < 1 || stats.TenantsSwept < 2 || stats.Escalated < 2 || stats.Errors != 0 || stats.Panics != 0 {
		t.Fatalf("unexpected stats after Stop (tickCount=%d): %+v", tickCount.Load(), stats)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(sweptOrder) < 2 || sweptOrder[0] != t1 || sweptOrder[1] != t2 {
		t.Fatalf("first tick swept = %v, want prefix [%s %s]", sweptOrder, t1, t2)
	}
	for _, seen := range sweptOrder {
		if seen.IsZero() || seen.IsSystem() {
			t.Fatalf("bounded runner must never sweep zero/system tenant %q", seen)
		}
	}
}

func TestBackgroundSweepRunnerContextCancellationAndMaxTicks(t *testing.T) {
	t1 := model.NewTenantID()

	// Part 1: MaxTicks automatically terminates the loop cleanly.
	runner, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		Interval:       5 * time.Millisecond,
		MaxTicks:       2,
		RunImmediately: true,
		Tenants:        func(context.Context) ([]model.TenantID, error) { return []model.TenantID{t1}, nil },
		SweepTenant: func(context.Context, model.TenantID) (governance.ApprovalSweepReport, error) {
			return governance.ApprovalSweepReport{Scanned: 1}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner: %v", err)
	}
	if err := runner.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-runner.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for MaxTicks auto-stop")
	}
	if got := runner.Stats().Ticks; got != 2 {
		t.Fatalf("Ticks = %d, want 2", got)
	}

	// Part 2: Canceling parent context stops an in-flight sweep gracefully.
	inSweep := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	var closeInSweep sync.Once
	runner2, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		Interval:         time.Hour,
		PerTenantTimeout: 5 * time.Second,
		RunImmediately:   true,
		Tenants:          func(context.Context) ([]model.TenantID, error) { return []model.TenantID{t1}, nil },
		SweepTenant: func(sweepCtx context.Context, _ model.TenantID) (governance.ApprovalSweepReport, error) {
			closeInSweep.Do(func() { close(inSweep) })
			<-sweepCtx.Done()
			return governance.ApprovalSweepReport{}, sweepCtx.Err()
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner 2: %v", err)
	}
	if err := runner2.Start(ctx); err != nil {
		t.Fatalf("Start 2: %v", err)
	}
	select {
	case <-inSweep:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight sweep to start")
	}
	cancel()
	select {
	case <-runner2.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not exit promptly after parent context cancellation")
	}
}

func TestBackgroundSweepRunnerPanicRecoveryAndExistingSweep(t *testing.T) {
	// Part 1: Panic in one tenant sweep is recovered and subsequent tenants still run.
	tBad := model.NewTenantID()
	tGood := model.NewTenantID()
	var errMu sync.Mutex
	var recordedErrs []error

	runner, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Tenants: func(context.Context) ([]model.TenantID, error) {
			return []model.TenantID{tBad, tGood}, nil
		},
		SweepTenant: func(_ context.Context, tenant model.TenantID) (governance.ApprovalSweepReport, error) {
			if tenant == tBad {
				panic("simulated tenant sweep failure")
			}
			return governance.ApprovalSweepReport{Scanned: 2, Escalated: 1}, nil
		},
		OnTickError: func(_ model.TenantID, err error) {
			errMu.Lock()
			recordedErrs = append(recordedErrs, err)
			errMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner: %v", err)
	}

	summary := runner.RunOnce(context.Background())
	if summary.Panics != 1 || summary.Errors != 1 || summary.TenantsSwept != 1 || summary.Escalated != 1 {
		t.Fatalf("unexpected panic-recovery summary: %+v", summary)
	}
	errMu.Lock()
	if len(recordedErrs) != 1 || !strings.Contains(recordedErrs[0].Error(), "panic recovered") {
		errMu.Unlock()
		t.Fatalf("unexpected recorded errors: %+v", recordedErrs)
	}
	errMu.Unlock()

	// Part 2: Panic in Tenants provider is recovered cleanly.
	panicLister, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Tenants: func(context.Context) ([]model.TenantID, error) {
			panic("simulated tenant catalog failure")
		},
		SweepTenant: func(context.Context, model.TenantID) (governance.ApprovalSweepReport, error) {
			return governance.ApprovalSweepReport{}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner panicLister: %v", err)
	}
	listSummary := panicLister.RunOnce(context.Background())
	if listSummary.Panics != 1 || listSummary.Errors != 1 || listSummary.TenantsSwept != 0 {
		t.Fatalf("unexpected panic-lister summary: %+v", listSummary)
	}

	// Part 3: the default runner path sweeps through the module.
	h := newHarnessWith(t, harnessOpts{storeSharesClock: true})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme-bg-sweep")
	_, editor := h.roleUser(admin, tenant, "ed@x.io", "editor")

	r := h.createApproval(editor, tenant, map[string]any{
		"action":              "deploy",
		"escalate_in_seconds": 30,
		"expires_in_seconds":  120,
	})
	if r.code != http.StatusCreated {
		t.Fatalf("create approval = %d %s", r.code, r.raw)
	}

	h.clk.advance(35 * time.Second)
	modRunner, err := governance.NewBackgroundSweepRunner(h.gov, governance.BackgroundSweepConfig{
		Interval:       5 * time.Millisecond,
		MaxTicks:       2,
		RunImmediately: true,
		Tenants: func(context.Context) ([]model.TenantID, error) {
			return []model.TenantID{tenant}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner (module): %v", err)
	}
	if err := modRunner.Start(context.Background()); err != nil {
		t.Fatalf("Start (module): %v", err)
	}
	select {
	case <-modRunner.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for module background sweep runner")
	}
	modStats := modRunner.Stats()
	if modStats.Ticks != 2 || modStats.Errors != 0 || modStats.Panics != 0 || modStats.Escalated != 1 {
		t.Fatalf("module runner stats = %+v, want Ticks=2 Errors=0 Panics=0 Escalated=1", modStats)
	}
}

func TestDefaultSweepExpiresWithoutEscalating(t *testing.T) {
	// Part 1: the runner without a SweepTenant of its own expires an already-expired
	// approval without escalating it.
	h := newHarnessWith(t, harnessOpts{storeSharesClock: true})
	admin := h.adminLogin()
	tenantRunner := h.createOrg(admin, "acme-default-runner-exp")
	_, editorRunner := h.roleUser(admin, tenantRunner, "ed1@x.io", "editor")

	r := h.createApproval(editorRunner, tenantRunner, map[string]any{
		"action":              "deploy",
		"escalate_in_seconds": 30,
		"expires_in_seconds":  60,
	})
	if r.code != http.StatusCreated {
		t.Fatalf("create approval (runner) = %d %s", r.code, r.raw)
	}

	// Part 2: the HTTP sweep also expires without escalating.
	tenantHTTP := h.createOrg(admin, "acme-default-http-exp")
	_, editorHTTP := h.roleUser(admin, tenantHTTP, "ed2@x.io", "editor")

	r2 := h.createApproval(editorHTTP, tenantHTTP, map[string]any{
		"action":              "deploy",
		"escalate_in_seconds": 30,
		"expires_in_seconds":  60,
	})
	if r2.code != http.StatusCreated {
		t.Fatalf("create approval (http) = %d %s", r2.code, r2.raw)
	}

	// Advance past BOTH escalate_at (30s) and expires_at (60s).
	h.clk.advance(65 * time.Second)

	runner, err := governance.NewBackgroundSweepRunner(h.gov, governance.BackgroundSweepConfig{
		Tenants: func(context.Context) ([]model.TenantID, error) {
			return []model.TenantID{tenantRunner}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner: %v", err)
	}
	summary := runner.RunOnce(context.Background())
	if summary.Errors != 0 || summary.Expired != 1 || summary.Escalated != 0 {
		t.Fatalf("default runner summary = %+v, want Errors=0 Expired=1 Escalated=0", summary)
	}

	rr := h.do("POST", govPath+"/approvals/sweep", admin, nil, tenantHdr(tenantHTTP))
	if rr.code != http.StatusOK {
		t.Fatalf("HTTP sweep = %d %s", rr.code, rr.raw)
	}
	if rr.body["expired"].(float64) != 1 || rr.body["escalated"].(float64) != 0 {
		t.Fatalf("HTTP sweep body = %s, want expired=1 escalated=0", rr.raw)
	}

	for _, f := range h.host.findings() {
		if f.Kind == "governance_approval_escalated" {
			t.Fatalf("expired approval must never emit escalation finding, got %+v", f)
		}
	}
}

func TestBackgroundSweepRunnerRotatesMoreThan100TenantsAcrossTicks(t *testing.T) {
	const totalTenants = 135
	allTenants := make([]model.TenantID, totalTenants)
	for i := range allTenants {
		allTenants[i] = model.NewTenantID()
	}

	var (
		mu       sync.Mutex
		perTick  [][]model.TenantID
		curBatch []model.TenantID
	)
	runner, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		// Leave MaxTenantsPerTick unset to exercise the default 100-tenant cap.
		Tenants: func(context.Context) ([]model.TenantID, error) {
			return allTenants, nil
		},
		SweepTenant: func(_ context.Context, tenant model.TenantID) (governance.ApprovalSweepReport, error) {
			mu.Lock()
			curBatch = append(curBatch, tenant)
			mu.Unlock()
			return governance.ApprovalSweepReport{Scanned: 1}, nil
		},
		OnTickComplete: func(governance.BackgroundSweepTickSummary) {
			mu.Lock()
			batchCopy := make([]model.TenantID, len(curBatch))
			copy(batchCopy, curBatch)
			perTick = append(perTick, batchCopy)
			curBatch = nil
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner: %v", err)
	}

	s1 := runner.RunOnce(context.Background())
	if s1.TenantsListed != totalTenants || s1.TenantsSwept != 100 || !s1.TenantsTruncated {
		t.Fatalf("tick 1 summary = %+v, want Listed=%d Swept=100 Truncated=true", s1, totalTenants)
	}
	s2 := runner.RunOnce(context.Background())
	if s2.TenantsListed != totalTenants || s2.TenantsSwept != 100 || !s2.TenantsTruncated {
		t.Fatalf("tick 2 summary = %+v, want Listed=%d Swept=100 Truncated=true", s2, totalTenants)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(perTick) != 2 {
		t.Fatalf("recorded ticks = %d, want 2", len(perTick))
	}
	// Tick 2 must start at tenant index 100 and wrap around to index 0.
	if perTick[1][0] != allTenants[100] || perTick[1][34] != allTenants[134] || perTick[1][35] != allTenants[0] {
		t.Fatalf("tick 2 did not rotate and wrap around cleanly: first=%s idx34=%s idx35=%s",
			perTick[1][0], perTick[1][34], perTick[1][35])
	}
	seen := make(map[model.TenantID]int, totalTenants)
	for _, batch := range perTick {
		for _, id := range batch {
			seen[id]++
		}
	}
	if len(seen) != totalTenants {
		t.Fatalf("distinct tenants swept across 2 ticks = %d, want %d (no starvation past tenant 100)", len(seen), totalTenants)
	}
}
