// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"testing"

	coreadmission "github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// fakeAdmissionReserve maps a CheckBudget stub onto Reserve, so the gate tests that program
// a BudgetCheck keep exercising the admission interface. It answers as the module does: a
// check that could not be made is a deny-closed refusal with a nil error, and only the
// explicit allow posture admits, with no hold and the cause beside it.
//
// It lives in a _test.go file on purpose: a fake has no place in the shipped binary.
func fakeAdmissionReserve(chk coreadmission.BudgetCheck, checkErr error, req coreadmission.AdmissionRequest) (coreadmission.Reservation, error) {
	if checkErr != nil {
		if req.Unreachable == coreadmission.UnreachableAllow {
			return coreadmission.Reservation{Allowed: true, EstimateMicroUSD: req.EstimateMicroUSD}, checkErr
		}
		return coreadmission.Reservation{
			Allowed: false, Action: "block", Reason: coreadmission.ReasonStoreUnreachable,
			EstimateMicroUSD: req.EstimateMicroUSD,
		}, nil
	}
	return coreadmission.Reservation{
		Allowed: chk.Allowed, Action: chk.Action, BudgetID: chk.BudgetID,
		BudgetName: chk.BudgetName, Reason: chk.Reason,
		EstimateMicroUSD: req.EstimateMicroUSD,
	}, nil
}

// createBudgetPolicy writes a budget as a core Policy{kind:budget} (the shape the FinOps
// budget API persists) and returns its id.
func createBudgetPolicy(t *testing.T, st store.Store, tenant model.TenantID, name string, spec map[string]any) model.ID {
	t.Helper()
	var id model.ID
	if err := st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		p, err := sc.Policies().Create(context.Background(), model.Policy{
			Name: name, Kind: "budget", Enabled: true, Spec: spec,
		})
		id = p.ID
		return err
	}); err != nil {
		t.Fatalf("create budget policy %q: %v", name, err)
	}
	return id
}

// publishCost emits one cost sample on the bus (the production ingestion channel).
func publishCost(t *testing.T, bus eventbus.Bus, tenant model.TenantID, c sdkmodel.CostSample) {
	t.Helper()
	if err := bus.Publish(context.Background(), event.FromObservation(tenant.String(), "src:budget-test", c)); err != nil {
		t.Fatalf("publish cost: %v", err)
	}
}
