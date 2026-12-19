// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

const (
	approvalSweepIntervalEnv     = "OLIVARES_APPROVAL_SWEEP_INTERVAL"
	approvalSweepJobName         = "approval-escalation-sweep"
	defaultApprovalSweepInterval = 30 * time.Second
)

// approvalSweepPump drives the periodic tenant-scoped approval expiry and
// escalation sweep on the runtime's existing periodic scheduler. Only the
// active HA leader sweeps; standby nodes skip each tick.
type approvalSweepPump struct {
	st       store.Store
	runner   *governance.BackgroundSweepRunner
	interval time.Duration
	log      *slog.Logger
}

// newApprovalSweepPump builds the periodic approval sweep pump from the
// environment. Returns nil when gov is nil or the operator explicitly disables
// the loop with OLIVARES_APPROVAL_SWEEP_INTERVAL=0.
func newApprovalSweepPump(getenv func(string) string, st store.Store, gov *governance.Module, log *slog.Logger) *approvalSweepPump {
	if gov == nil || st == nil {
		return nil
	}
	interval, ok := approvalSweepInterval(getenv(approvalSweepIntervalEnv), log)
	if !ok {
		return nil
	}
	routing := gov.ApprovalEscalationRouting()
	routing.IncludeAuxiliarySweeps = true
	routing.EnforceTargetEligibility = true
	runner, err := governance.NewBackgroundSweepRunner(gov, governance.BackgroundSweepConfig{
		Interval:       interval,
		Tenants:        func(ctx context.Context) ([]model.TenantID, error) { return servedWorkTenants(ctx, st) },
		RoutingOptions: routing,
		Logger:         log,
		OnTickError: func(tenant model.TenantID, err error) {
			if log == nil {
				return
			}
			if tenant.IsZero() {
				log.Warn("approval-escalation-sweep: cannot enumerate tenants; skipping tick", "err", err)
				return
			}
			log.Warn("approval-escalation-sweep: tenant sweep failed; continuing", "tenant", tenant.String(), "err", err)
		},
	})
	if err != nil {
		if log != nil {
			log.Warn("approval-escalation-sweep: could not initialize sweep runner", "err", err)
		}
		return nil
	}
	return &approvalSweepPump{
		st:       st,
		runner:   runner,
		interval: interval,
		log:      log,
	}
}

// approvalSweepInterval parses OLIVARES_APPROVAL_SWEEP_INTERVAL. ok=false only
// on an explicit zero duration; unparseable or negative values keep the default
// with a warning rather than silently disabling approval expiry/escalation.
func approvalSweepInterval(raw string, log *slog.Logger) (time.Duration, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultApprovalSweepInterval, true
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		if log != nil {
			log.Warn("approval-escalation-sweep: "+approvalSweepIntervalEnv+" is not a valid non-negative duration; using the default", "value", raw, "default", defaultApprovalSweepInterval.String())
		}
		return defaultApprovalSweepInterval, true
	}
	if d == 0 {
		if log != nil {
			log.Warn("approval-escalation-sweep: pump DISABLED (" + approvalSweepIntervalEnv + "=0): pending approvals will expire and escalate only when POST /v1/m/governance/approvals/sweep is called")
		}
		return 0, false
	}
	return d, true
}

func (p *approvalSweepPump) register(rt *runtime.Runtime) error {
	return rt.SchedulePeriodic(approvalSweepJobName, p.interval, false, p.runOnce)
}

func (p *approvalSweepPump) runOnce(ctx context.Context) error {
	if !p.st.Leader().Active() {
		if p.log != nil {
			p.log.Debug("approval-escalation-sweep skipped: this node is a standby, not the active writer")
		}
		return nil
	}
	p.runner.RunOnce(ctx)
	return nil
}
