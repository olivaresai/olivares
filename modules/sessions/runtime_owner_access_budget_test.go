// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The owner sweep's read has its five seconds once it holds the store: its context carries
// that read budget, and its deadline leaves room for the wait behind the engine's writes.
// A context of five seconds from before the wait (the old sweep) ran out in that wait while
// many sessions started together, and logged «owner access check failed
// cause=deadline_exceeded» about a read that never ran.
func TestTheOwnerSweepGivesItsReadABudgetOfItsOwn(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		fr := &fakeRunner{}
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
		if _, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:u1", ActorKind: "user"}); err != nil {
			t.Fatal(err)
		}
		checked := false
		m.SessionAccessCheck = func(ctx context.Context, _ model.TenantID, _ string) (auth.SessionScope, string, error) {
			checked = true
			budget, ok := store.ReadBudget(ctx)
			if !ok || budget != ownerAccessReadBudget {
				t.Errorf("the owner read carries budget %v (set %v), want %v of its own", budget, ok, ownerAccessReadBudget)
			}
			deadline, ok := ctx.Deadline()
			if !ok {
				t.Error("the owner check has no bound at all")
			} else if left := time.Until(deadline); left <= ownerAccessReadBudget {
				t.Errorf("the owner check has %s in all, no more than its read's budget: the wait for the store spends the read's time", left.Round(time.Second))
			}
			return auth.SessionScope{}, "", nil
		}
		m.sweepSessionAccess(t.Context())
		if !checked {
			t.Fatal("the sweep did not check the live session's owner")
		}
	})
}
