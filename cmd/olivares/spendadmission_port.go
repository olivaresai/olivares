// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"

	coreadmission "github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk/event"
)

// finopsModule is the FinOps module (Olivares AI Business, EDITIONS U5) as the composition
// reads it: a module of the set, the budget admission the gates ask, and the budget limits a
// session's facts show. The licensed build constructs it (wire_finops_enterprise.go). A
// Community build has none: the export withholds the module, its namespace answers through
// the registry placeholder, and every reader takes a nil one as no budget gate.
type finopsModule interface {
	api.Module
	budgetChecker
	SessionBudgets(ctx context.Context, tenant model.TenantID, subjects []coreadmission.SessionBudgetSubject) (map[string]coreadmission.SessionBudget, error)
}

// spendLimitAdmin is the spend-limit administration seam implemented by the FinOps
// module in licensed builds (wire_finops_enterprise.go) and a no-storage/not-in-edition
// Community stub (wire_finops_noenterprise.go).
type spendLimitAdmin interface {
	SpendLimitUpsert(context.Context, model.TenantID, coreadmission.SpendLimitSpec, string) (coreadmission.SpendLimit, bool, error)
	SpendLimitGet(context.Context, model.TenantID, model.ID) (coreadmission.SpendLimit, error)
	SpendLimitDelete(context.Context, model.TenantID, model.ID, string) error
	SpendLimitList(context.Context, model.TenantID, int, model.ID, model.ID) (coreadmission.SpendLimitListResult, error)
	SpendLimitEffective(context.Context, model.TenantID, coreadmission.SpendLimitEffectiveOptions) (coreadmission.SpendLimitEffectiveResult, error)
	SpendLimitAudit(context.Context, model.TenantID, int) (coreadmission.SpendLimitAuditResult, error)
}

// finopsWiring is what newFinopsWiring builds: the module and its upstream-cap backstop,
// both nil in a Community build.
type finopsWiring struct {
	module   finopsModule
	backstop *finopsBackstop
}

// modules is the module the set composes, none where the build has no FinOps.
func (w finopsWiring) modules() []api.Module {
	if w.module == nil {
		return nil
	}
	return []api.Module{w.module}
}

// checker is the budget admission the gates ask: an untyped nil where the build has no
// FinOps, so a gate never calls a nil module.
func (w finopsWiring) checker() budgetChecker {
	if w.module == nil {
		return nil
	}
	return w.module
}

// personSpendLedger is the FinOps ledger's intake of the spend the limits per person are held
// against, for the engine's bus while the module's own subscription does not deliver
// (finops.Module.CostSamplesWhileOff).
type personSpendLedger interface {
	CostSamplesWhileOff() event.Handler
}

// subscribePersonSpendLedger subscribes the FinOps ledger to the cost samples on bus while
// FinOps does not deliver them itself, so a person's limit counts their spend on a node where
// FinOps does not run (EDITIONS U3, Olivares AI Engineer). A sample is taken only while the
// edition holds those limits (personLimitsEdition). A build without FinOps subscribes nothing.
func subscribePersonSpendLedger(bus eventbus.Bus, fin finopsModule) error {
	ledger, ok := fin.(personSpendLedger)
	if !ok || bus == nil {
		return nil
	}
	ingest := ledger.CostSamplesWhileOff()
	_, err := subscribeClassed(bus, eventbus.ClassEnforcement, "finops-person-limits", []event.Type{event.TypeCostSampled},
		func(ctx context.Context, e event.Event) error {
			if personLimitsEdition() != nil {
				return nil
			}
			return ingest(ctx, e)
		})
	if err != nil {
		return fmt.Errorf("subscribe the spend ledger of the limits per person: %w", err)
	}
	return nil
}
