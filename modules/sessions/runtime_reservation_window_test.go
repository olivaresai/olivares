// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"sync"
	"testing"
)

// TestTheReservationWindowDefersRowWritesAndFlushesThemInOrder is the witness that INVERTS with
// option 4 — the one that proves the change DOES something, as opposed to the three non-regression
// ones that prove it breaks nothing.
//
// The window exists because between `go m.bridge(lr)` and the transition that reserves the row
// (`launched`/`resumed`) the bridge can already write, and its write competes with the CAS of that
// transition. Option 4 keeps consuming as before and defers **only** the effects that touch the row.
//
// ⛔ THE MECHANISM IS TESTED, NOT THE RACE. A test that reproduces the real race is intermittent
// by construction, and a random red in a required check teaches people to ignore the job
// entirely — the same reason the earlier witness pins the PROPERTY and not the race.
func TestTheReservationWindowDefersRowWritesAndFlushesThemInOrder(t *testing.T) {
	t.Parallel()

	lr := &liveRun{}
	var applied []string
	var mu sync.Mutex
	effect := func(name string) func() {
		return func() {
			mu.Lock()
			defer mu.Unlock()
			applied = append(applied, name)
		}
	}
	read := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), applied...)
	}

	// BEFORE opening: it is applied directly, which is the behavior as always.
	if lr.difiereSiLaReservaSigueAbierta(effect("before")) {
		t.Fatal("it deferred with the window CLOSED: outside the reservation there is nothing to defer, " +
			"and delaying writes that compete with nothing would be a cost for no reason")
	}

	lr.abreVentanaDeReserva()
	for _, n := range []string{"one", "two", "three"} {
		if !lr.difiereSiLaReservaSigueAbierta(effect(n)) {
			t.Fatalf("it did NOT defer %q with the window open: that effect competes with the CAS of the "+
				"reservation, which is exactly the race that option 4 closes", n)
		}
	}
	if got := read(); len(got) != 0 {
		t.Fatalf("%v were applied during the window: deferring means NOT touching the row until "+
			"the reservation commits", got)
	}

	lr.cierraVentanaYVuelca()
	got := read()
	want := []string{"one", "two", "three"}
	if len(got) != len(want) {
		t.Fatalf("after closing, %v were applied, want %v: an effect that is deferred and not flushed "+
			"has not been delayed, it has been LOST — and `last_activity_at` would stay frozen at the "+
			"moment of the launch", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("flush order = %v, want %v: order matters because the last stamp "+
				"wins, and flushing them backwards would leave the oldest", got, want)
		}
	}

	// And after closing, it is applied directly again.
	if lr.difiereSiLaReservaSigueAbierta(effect("after")) {
		t.Fatal("it kept deferring after closing: the window would never have closed")
	}
}

// TestTheWindowFlushesEvenWhenTheReservationFails — the case a hasty fix leaves out.
//
// The flush goes in a `defer`, so it happens ALSO when the reservation transition fails. If it only
// flushed on the happy path, a launch that loses the race would leave the effects queued forever:
// the row would keep the launch stamp and an inactivity sweep could kill a live session. Deferring
// without guaranteeing the flush is not delaying: it is losing.
func TestTheWindowFlushesEvenWhenTheReservationFails(t *testing.T) {
	t.Parallel()
	lr := &liveRun{}
	flushed := 0
	lr.abreVentanaDeReserva()
	lr.difiereSiLaReservaSigueAbierta(func() { flushed++ })
	// closed the same way the `defer` of a path that returns an error would
	lr.cierraVentanaYVuelca()
	if flushed != 1 {
		t.Fatalf("flushed=%d, want 1: the close goes in a `defer` precisely so that a failure of "+
			"the reservation does not leave effects queued", flushed)
	}
}
