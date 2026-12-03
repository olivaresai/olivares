// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"

	coreadmission "github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/model"
)

// moduleActivity answers whether a module runs now, for a gate built with the module set,
// before boot has the live module profile: boot binds the profile into it once it has one
// (bindActivity). Unbound, as in a composition with no profile, every module runs.
type moduleActivity struct{ active func(module string) bool }

func (a *moduleActivity) runs(module string) bool { //nolint:unused // used by licensed gates (budgetgate.go, evals_wire_enterprise.go)
	return a == nil || a.active == nil || a.active(module)
}

// bindActivity binds the live module profile into the gates the set built before it existed.
func (set moduleSet) bindActivity(active func(module string) bool) {
	if set.activity != nil {
		set.activity.active = active
	}
}

// engineReserveUnreachable is the unreachable-ledger posture EVERY in-process gate passes
// to finops Reserve, and it is deny without exception: Reserve HOLDS money, so a ledger it
// could not write has no headroom to hand out and no hold to commit or release later. It
// is spelled at each call site rather than left to the zero value, so the rule is visible
// where the request is built.
//
// It is deliberately NOT the session launch gate's availability posture
// (resolveAvailabilityPosture, sessiongov.go). That one answers a control the launch gate
// could not READ, and an operator may set it to fail-open; reading it here would let that
// environment variable make a WRITE fail-open, where admission would report a hold that
// does not exist and concurrent launches would over-admit against one cap. What the
// launch posture still decides is what the LAUNCH does with admission's refusal, a
// separate branch in sessionLaunchGate.Authorize.
const engineReserveUnreachable = coreadmission.UnreachableDeny

// engineGateNoEstimate is the amount EVERY in-process YES/NO gate reserves, and it is zero
// because that is the truth about these seams, not a placeholder. A launch, a fire, a
// voice open, an evals judge, a model route and a durable MCP task all ask one question,
// may this proceed, and none of them learns what the effect cost: the cost arrives later,
// on the bus, attached to other requests. A caller that cannot learn the cost cannot
// commit it and has no reason to release, so it must not be handed a hold to settle.
//
// Admission answers that shape by holding nothing and issuing no hold, while it still
// evaluates every enforcing budget under the writer lock: the refusal is as firm as ever,
// and no ledger row is left behind for its expiry to retire. The one caller that does
// learn the cost is the inference proxy: it holds a real estimate
// (proxyAdmissionEstimate) and settles it in Finalize.
const engineGateNoEstimate = 0

// budgetChecker is the narrow slice of the FinOps module the gates depend on. Depending
// on the capability (not the concrete *finops.Module) keeps the adapters unit-testable.
type budgetChecker interface {
	CheckBudget(ctx context.Context, tenant model.TenantID, dims coreadmission.SpendDims) (coreadmission.BudgetCheck, error)
	CheckSpendLimit(ctx context.Context, tenant model.TenantID, actorRef string, groups []string) (coreadmission.SpendLimitCheck, error)
	Reserve(ctx context.Context, tenant model.TenantID, req coreadmission.AdmissionRequest) (coreadmission.Reservation, error)
	Commit(ctx context.Context, tenant model.TenantID, handle string, actualMicroUSD int64) error
	Release(ctx context.Context, tenant model.TenantID, handle string) error
}

// engineGateAdmission is the admission request of an in-process YES/NO gate: a fresh key
// under the seam's prefix for every call, since no two calls of these seams are one
// effect, no amount to hold, and deny when the ledger cannot be read.
func engineGateAdmission(scope, keyPrefix string, dims coreadmission.SpendDims) coreadmission.AdmissionRequest { //nolint:unused // used by cmd/olivares/budgetgate.go (//go:build enterprise)
	return coreadmission.AdmissionRequest{
		Scope:            scope,
		Dims:             dims,
		EstimateMicroUSD: engineGateNoEstimate,
		IdempotencyKey:   keyPrefix + "/" + model.NewID().String(),
		Unreachable:      engineReserveUnreachable,
	}
}
