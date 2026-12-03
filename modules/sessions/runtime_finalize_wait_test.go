// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// TestTheFinalizeWaitIsABackstopAndNotABudget distinguishes the two explanations
// for "did not finalize" left open by the planner on 2026-08-24 after one race-enabled
// occurrence. Force the symptom first: one occurrence does not establish a rate.
//
// A run that never finalizes indicates a code hang; one that finalizes after the
// deadline indicates that the measurement budget interrupted the wait. Ask twice
// about the SAME run, with an impossible deadline and then a generous one.
// Shrinking the deadline requires no production delay hook and avoids relying on
// host load to reproduce the original failure.
//
// Keep this test serial because it measures finalization elapsed time against a
// deadline. Parallel execution would measure host contention as well as the code.
// Earlier claims that this file assigned finalizeWaitBudget or that main required
// scripts/check-test-hook-parallelism.sh were withdrawn: the file only read the
// budget, that script existed on another branch, and 15 files used both
// newRuntimeHarness and t.Parallel. Timing is the reason for serial execution.
func TestTheFinalizeWaitIsABackstopAndNotABudget(t *testing.T) {
	fr := &fakeRunner{}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
	ctx := context.Background()

	// ⛔ DIRECTION 1 RUNS A RACE AND CAN LOSE IT — AND WHEN IT LOST, THIS TEST BLAMED THE
	// CODE. An external cross-check pointed it out and I confirmed it with a mutant.
	//
	// `waitWorkRuntimeFinalized` returns `true` ONLY through the `<-lr.finalizedCh` case, so
	// `true` means exactly one thing: the channel was closed, i.e. the run HAD finalized. It never
	// means that the deadline failed. So the `t.Fatal` that was here
	// —"with a 1 ns deadline the run cannot have finalized"— was **false at the root**: the run can
	// have finalized, if finalization wins the race against the test.
	//
	// And the non-blocking read below does NOT close that hole, it only NARROWS it — I wrote that
	// it "closes it" and I withdraw that. Between its `default` and the `select` inside the helper a
	// window remains; if the scheduler preempts the goroutine right there, finalization completes and
	// BOTH cases are ready. Go then chooses uniformly (the `select` spec), so
	// the red showed up half the time.
	//
	// MEASURED, not reasoned — 20 runs per column, a mutant that widens the window by 50 ms:
	//
	//	test as is ....................  0 reds out of 20
	//	with the window widened ....... 10 reds out of 20   <- the 50 % the coin predicts
	//
	// THE FIX IS NOT TO WAIT LONGER OR TO TUNE THE GUARD: a draw in which finalization wins
	// measures nothing, so it is DISCARDED and repeated with a new run. If all are lost, the
	// right answer is the THIRD one —"could not check"—, and not a red that blames the code for a
	// race in the instrument.
	const attempts = 8
	var lr *liveRun
	lost := 0
	for i := 0; i < attempts; i++ {
		dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
			Transport: TransportStreamJSON, Isolation: IsolationNative,
			Actor: "user:u1", ActorKind: model.ActorUser,
		})
		if err != nil {
			t.Fatalf("createRun: %v", err)
		}
		cand, live := m.rt.getLive(tenant, dto.RunRef)
		if !live {
			t.Fatalf("run %s has no live handle", dto.RunRef)
		}

		// The process dies. From here on finalization is REAL work: three trips to the
		// store (runtime_bridge.go:253, :273, :279) before `finalizedCh` is closed.
		fr.lastProc().finish(0)

		// If it already finalized, there is no finalization IN FLIGHT to time: draw discarded.
		select {
		case <-cand.finalizedCh:
			lost++
			continue
		default:
		}

		// DIRECTION 1 · with an impossible deadline, the verdict is "did not finalize".
		verdict := waitWorkRuntimeFinalized(cand, time.Nanosecond)

		// ⛔ AND THE VALIDITY OF THE DRAW IS CHECKED, NOT ASSUMED. My first fix took the
		// draw as good as soon as the verdict was `false`, and THAT WAS A FALSE GREEN —the same
		// mutant that had caught the false red caught it, widening the window by 50 ms:
		//
		//	false red (before the fix) ....... 10 reds out of 20
		//	false green (half fix) ........... 20 PASS out of 20, measuring nothing
		//
		// The reason is the same coin from the other side: if `finalizedCh` is ALREADY closed and the
		// deadline has ALREADY passed, both cases of the `select` are ready and Go chooses uniformly.
		// When it picks the timer it returns `false` — and `false` on a run that had already
		// finalized does not say that the deadline cut anything off: there was nothing to cut.
		//
		// That is why the validity condition is an OBSERVED POSTCONDITION, not an assumption
		// about timing: the draw counts only if the verdict was `false` **and** the channel is still
		// open, i.e. there was finalization IN FLIGHT that the deadline could cut.
		open := true
		select {
		case <-cand.finalizedCh:
			open = false
		default:
		}
		if verdict || !open {
			lost++
			continue
		}
		lr = cand
		break
	}
	if lr == nil {
		t.Skipf("COULD NOT CHECK: in %d attempts finalization ALWAYS won the window between the "+
			"guard and the 1 ns wait, so there was no finalization in flight to "+
			"time. It is not a red —it does not blame the code— but it is not a green either: if this "+
			"keeps happening, finalization has become so fast that this test no longer "+
			"separates the two explanations and it has to be redesigned", attempts)
	}
	// DIRECTION 2 · the SAME run, with a generous deadline, DOES finalize.
	//
	// The burden of proof is here: if the verdict changes while nothing about the run changes, what
	// decided it was the DEADLINE. If it did not change, there would be a real hang and the blame
	// would lie with the code — which is the other explanation, and this is what would rule it out.
	start := time.Now()
	ok := waitWorkRuntimeFinalized(lr, 30*time.Second)
	elapsed := time.Since(start)

	// ⛔ THE LOG OF DISCARDED DRAWS GOES HERE, AFTER STOPPING THE STOPWATCH. It used to sit between the
	// validity postcondition and `start`, so its I/O fell INSIDE the measured window and
	// `elapsed` under-reported — the unsafe direction, because `elapsed >= budget` is what
	// has to be able to go red.
	if lost > 0 {
		t.Logf("FINALIZE_WAIT|discarded_attempts=%d|of=%d", lost, attempts)
	}
	if !ok {
		t.Fatal("the run does NOT finalize even with 30 s: so it is not a tight deadline, it is a " +
			"real hang in the finalize path and the blame does lie with the code")
	}

	// ⛔ AND THE SPAN IS PUBLISHED, which is the figure the diagnosis needed and did not have.
	// Timing the whole test is no use: it includes `createRun` and the setup. This is ONLY
	// finalization, and it is the only thing comparable with the 3 s of `finalizeWaitBudget`.
	t.Logf("FINALIZE_WAIT|elapsed=%s|budget=%s|margin=%s", elapsed, finalizeWaitBudget,
		finalizeWaitBudget-elapsed)
	if elapsed >= finalizeWaitBudget {
		// ⛔ THIS WAS A `t.Logf` AND THEREFORE WAS NOTHING. An external cross-check caught it and it is
		// my own filed trap: *a number that only warns*. The test could PASS in the
		// exact case it exists to detect — the finalize span crossing the default deadline
		// — because it wrote a line and carried on. A control that cannot go red
		// is not a control; it is documentation formatted as code.
		//
		// Now it fails, and it can do so because the test is SERIAL: the number measures the finalize
		// path, not the load on the box. If this is ever made parallel, this assertion
		// has to be removed in the SAME change — they would measure different things.
		t.Fatalf("the finalize span (%s) CROSSES the default deadline (%s): here "+
			"the \"did not finalize\" is not intermittent, it is certain — and the deadline is the suspect, "+
			"not the code", elapsed, finalizeWaitBudget)
	}
}

// TestTheFinalizeBudgetIsNotRaisedToSilenceARed pins the default value.
//
// It does not watch a behavior: it watches a TEMPTATION. When this deadline cuts again under load,
// the cheap reaction is to raise it — and raising it turns a noisy red into a long wait that
// ends up in the same place, without anyone looking again. If it has to change, let it be with this
// test in front of you and with the measurement that justifies it, not in passing.
func TestTheFinalizeBudgetIsNotRaisedToSilenceARed(t *testing.T) {
	if finalizeWaitBudget != 3*time.Second {
		t.Fatalf("finalizeWaitBudget = %s, and it was 3s. If you raised it to silence a "+
			"red, the red is still there and now takes longer to show up: measure the finalize path "+
			"(three trips to the store) before moving this number", finalizeWaitBudget)
	}
}
