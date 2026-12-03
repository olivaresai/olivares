// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// racedFinalizeFixture creates a real run and hands back a liveRun handle whose
// finalizedCh is still OPEN — the state a compensation meets while the bridge is still
// working.
func racedFinalizeFixture(t *testing.T, m *Module, tenant model.TenantID) (string, *liveRun) {
	t.Helper()
	created, err := createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: "agent:raced", ActorKind: model.ActorAgent, AgentRef: "agent:raced",
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := m.loadRun(context.Background(), tenant, created.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	return created.RunRef, &liveRun{
		tenant: tenant, runRef: created.RunRef, runID: model.ID(rec.String(model.ColID)),
		proc: &fakeProc{out: make(chan OutputFrame), stopped: make(chan struct{})},
		ring: newOutputRing(2, 1024), cancel: func() {}, finalizedCh: make(chan struct{}),
	}
}

// TestARacedFinalizeAnswersTheSETTLEDRowAndNotTheOneMidTeardown: THE 409 OF A RACE CARRIES THE ROW,
// AND THAT ROW IS THE SETTLED ONE — NOT THE ONE MID-TEARDOWN.
//
// (This witness required `err == nil` until K2 decision 1. It was INVERTED, not deleted:
// see the comment on the assertion.)
//
// teardownLiveWithContext stops the process and revokes the credentials, but the state
// move is the BRIDGE's, on its own goroutine. Reading straight after the teardown
// therefore answered with a row that had not settled yet. Measured on 2026-08-24 against
// main aec001424 with that test's t.Parallel() restored:
//
//	winner = {RunRef:01a03363-… State:pending Reason:exit PID:<nil>} / <nil>
//
// `pending` with reason `exit` and no PID is a row in mid-flight, not the run's state.
//
// The ordering here is carried by the channel, not by a sleep: the transition commits
// BEFORE close(finalizedCh), and racedFinalizeDTO reads AFTER it, so "settled" is a
// happens-before and not a hope.
func TestARacedFinalizeAnswersTheSETTLEDRowAndNotTheOneMidTeardown(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	runRef, lr := racedFinalizeFixture(t, m, tenant)
	ctx := context.Background()

	go func() {
		// What the bridge does: move the row, THEN announce it finalized.
		if _, err := m.transition(ctx, tenant, runRef, transitionInput{
			event: "stopped", toState: stateStopped, detail: "exit",
			actor: "bridge", actorKind: "system",
		}); err != nil {
			t.Errorf("the stand-in bridge could not move the row: %v", err)
		}
		close(lr.finalizedCh)
	}()

	// ⛔ THIS ASSERTION WAS INVERTED WITH K2 DECISION 1, and it is inverted instead of being
	// deleted. It used to require `err == nil`, and THAT nil was the lie: it made a lost race
	// leave through the success door (201 Created) with a `stopped` row inside, forcing every
	// client to look at the body to discover that nothing was created.
	//
	// Now the race answers 409 WITH THE ROW: the code says "this is not the creation you
	// asked for" and the body says "and this is what is there". A witness that flips sign with its
	// reason written down is still a control; one that disappears is a silent loss.
	_, err := m.racedFinalizeDTO(ctx, tenant, runRef, lr, true, conflictErr("raced"), nil)
	var raced *racedRunErr
	if !errors.As(err, &raced) {
		t.Fatalf("a raced finalization answered %v: it has to be a 409 that CARRIES the "+
			"row. Returning nil sends a 201 Created for a run that was not created, and the "+
			"client that does not look at the body takes it as good.", err)
	}
	if raced.dto.State != stateStopped {
		t.Fatalf("the 409 carried State=%q, the row BEFORE the bridge settled it.\n"+
			"  Reading right after the teardown hands over a half-settled row —`pending` "+
			"for a run that is being torn down— and the body of the 409 stops being the "+
			"real state.", raced.dto.State)
	}
	if raced.dto.RunRef == "" {
		t.Fatal("the 409 arrived without `run_ref`: a bare 409 throws away the datum the caller " +
			"needs and forces a second trip, which is exactly what the decision avoids")
	}
}

// A CHILD THAT WOULD NOT STOP IS NOT A ROW TO REPORT, IT IS A 502.
//
// The launch-failure path already answers that way; this one used to throw the bool
// away (`teardownLive` was `_, err := teardownLiveWithContext(...)`) and report a row as
// if the estate were tidy.
func TestARacedFinalizeWhoseProcessWouldNotStopIsA502AndNotARow(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	runRef, lr := racedFinalizeFixture(t, m, tenant)
	close(lr.finalizedCh) // the wait must not be what decides this case

	dto, err := m.racedFinalizeDTO(context.Background(), tenant, runRef, lr, false, conflictErr("raced"), nil)
	if err == nil {
		t.Fatalf("an unstoppable child was reported as a tidy row: %+v", dto)
	}
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusBadGateway {
		t.Fatalf("an unstoppable child answered %v, want a 502 like the launch path does", err)
	}
	if dto.RunRef != "" {
		t.Fatalf("a row traveled with the refusal: %+v", dto)
	}
}

// AND IT MUST NOT HANG ON A BRIDGE THAT NEVER ARRIVES.
//
// Same decision stopRun already took for the same channel: past the bound, answer the
// current state honestly rather than holding the caller open.
func TestARacedFinalizeThatNeverSeesTheBridgeStillAnswers(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t,
		WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()),
		WithStopWaitDelay(20*time.Millisecond))
	runRef, lr := racedFinalizeFixture(t, m, tenant) // finalizedCh stays OPEN forever

	done := make(chan struct{})
	go func() {
		defer close(done)
		// The SUBJECT of this witness is the BOUND, not the code: that an endless wait does not
		// leave the caller hanging. With decision 1 the answer becomes a 409 that
		// carries the row, so what is required is that it RETURNS —and that it returns that 409—,
		// not that it returns nil. The purpose of the test survives; the contract changes.
		_, err := m.racedFinalizeDTO(context.Background(), tenant, runRef, lr, true, conflictErr("raced"), nil)
		var raced *racedRunErr
		if !errors.As(err, &raced) {
			t.Errorf("after the bound it answered %v: expected the 409 with the row, which is the "+
				"honest answer about the current state when the bridge never arrives", err)
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the compensation never returned: the wait for the bridge has no bound, " +
			"so a finalize that never arrives holds the caller open forever")
	}
}
