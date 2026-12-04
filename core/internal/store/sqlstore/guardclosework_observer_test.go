// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"testing"
	"time"
)

// THE SEAM MUST NOT BE INSTALLED IN PRODUCTION, and that is checkable rather than promised.
//
// guardCloseWorkSpentObserver is nil by default, so the close never even builds the defer.
// A future edit that wires it at package init — for a metric, for a log — would put a
// callback of unknown cost on every guard close, and this is what would say so.
func TestTheWorkSpentObserverIsNotWiredByDefault(t *testing.T) {
	if guardCloseWorkSpentObserver != nil {
		t.Fatal("guardCloseWorkSpentObserver is set at package level: production closes now " +
			"carry an observer, which is exactly what this seam was allowed in on the promise " +
			"of not doing")
	}
}

// AND OBSERVING MUST NOT CONSUME WHAT IT OBSERVES.
//
// The clock is frozen on purpose: with a real one, `remaining()` shrinks between reads and a
// change that DID consume budget would be indistinguishable from time passing. Frozen, any
// movement at all is the observation's own doing.
func TestObservingTheWorkBudgetDoesNotConsumeIt(t *testing.T) {
	frozen := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	g := &guardCloseBudgets{now: func() time.Time { return frozen }}
	// Via `workBudget()` and not by hand: the state that is observed has to be the one production
	// produces, not one that resembles it.
	g.workBudget()

	before := g.work.remaining()
	first := g.workSpent()
	for i := 0; i < 50; i++ {
		if got := g.workSpent(); got != first {
			t.Fatalf("read %d reported %s where the first read said %s: observing moved the budget",
				i, got, first)
		}
	}
	if after := g.work.remaining(); after != before {
		t.Fatalf("the budget went from %s left to %s left across 51 observations: reading consumed it",
			before, after)
	}
}

// AND EVERY BUDGET THE CLOSE CREATES MUST STAY IN THE ACCOUNTING.
//
// ⛔ THIS CONTROL EXISTS BECAUSE ITS FIRST VERSION LOOKED THE OTHER WAY, and the cost was the
// whole detector. That accounting had a `workRetired` field that was added up in a
// `retireWorkBudget()` — and nobody outside this file called that helper. So
// the control verified a mutation that remembered to bank, when the mutation that is
// really written is just dropping the pointer:
//
//	budgets.work = nil   // per-attempt budget, in the loop
//
// Measured against Postgres on 2026-08-24, with that version:
//
//	realistic mutant   work_spent=715ms   elapsed=2.415s   ->  PASS   (SURVIVED)
//	old ceiling (wall clock)         2.415 s > 1.8 s  ->  DEAD
//
// The fix would have switched off the only control that caught the defect, and a control that stops
// discriminating does not announce that it stopped discriminating. That is why the accounting is no longer a counter
// that has to be remembered to update but the LIST of what `workBudget()` creates, and why
// this control drops the pointer **exactly as the mutation would** instead of invoking a
// helper that the mutation has no reason to know.
func TestEveryWorkBudgetCreatedStaysInTheAccounting(t *testing.T) {
	frozen := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	clock := frozen
	g := &guardCloseBudgets{now: func() time.Time { return clock }}

	// First budget: half is spent and it is DROPPED, which is the real mutation.
	g.workBudget()
	clock = clock.Add(guardCloseWorkBudget / 2)
	g.work = nil

	// Second: `workBudget()` creates another and another half is spent.
	g.workBudget()
	clock = clock.Add(guardCloseWorkBudget / 2)

	if g.workCreated != 2 {
		t.Fatalf("the accounting counts %d budget(s) after creating two: the registration does not happen where it is created", g.workCreated)
	}
	want := guardCloseWorkBudget
	if got := g.workSpent(); got != want {
		t.Fatalf("two half budgets on either side of a replacement count %s, %s was expected: "+
			"a close that rebuilds its budget would report only the last one and the ceiling would never bite",
			got, want)
	}
}

// AND A CLOSE THAT NEVER REACHED THE WORK PHASE MUST REPORT ZERO, not a made-up number.
func TestAWorkPhaseNeverReachedSpendsNothing(t *testing.T) {
	g := &guardCloseBudgets{}
	if got := g.workSpent(); got != 0 {
		t.Fatalf("a close that did not reach the work phase reports %s of spend", got)
	}
}
