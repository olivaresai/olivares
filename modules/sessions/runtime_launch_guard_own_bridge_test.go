// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// TestTheLaunchGuardDoesNotFenceARunFromItsOwnBridge pins the LINK that makes it possible for the
// winner of a reservation to lose its own CAS, and which nobody had checked until 2026-08-25.
//
// ⛔ WHAT IS ASSERTED, AND WHAT IS NOT. This does NOT reproduce the race —a test that reproduces a real race
// is intermittent by construction, and a random red in a required check teaches people to
// ignore it—. It pins the PROPERTY that makes it possible, and it is deterministic:
//
//	`guardRuntimeLaunch` does NOT protect the row from THE RUN'S OWN bridge.
//
// The bridge carries the SAME `launch_id` as the row, so the guard **passes** and its write
// **raises the version**. If the winner is at the same time inside its `transition`, which re-read before the
// bump, its CAS dies with the BARE store sentinel (`version conflict`) — not with
// `conflictErr("runtime launch reservation changed")`, which is what a guard failure would give.
// **That signature distinction is what closed the search space**: only a writer with the
// same `launch_id` produces it, and the only one is the winner itself.
//
// The bridge reaches the launch row through this sequence:
//
//	runtime.go:953           go m.bridge(lr)      starts BEFORE the CAS at :957
//	runtime_test.go:82-85    the `init` frame is QUEUED in Launch, buffer 16 — no Wait() needed
//	runtime_bridge.go        onStdout -> captureSessionID -> mutateRunBest + bindProviderSession
//	                         + renewLaunchClaim  = THREE writes per frame
//	runtime.go:1858-1860     transition retries ONCE ⇒ TWO consecutive collisions are needed
//
// ⇒ if it is ever decided that the bridge does not write during the reservation, **this test goes red
// and you have to come here and say why** — which is exactly what you want from a witness.
func TestTheLaunchGuardDoesNotFenceARunFromItsOwnBridge(t *testing.T) {
	t.Parallel()
	fr := &fakeRunner{}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
	ctx := context.Background()
	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: "user:u1", ActorKind: model.ActorUser,
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	lr, ok := m.rt.getLive(tenant, dto.RunRef)
	if !ok {
		t.Fatalf("run %s has no live handle", dto.RunRef)
	}

	version := func() int64 {
		t.Helper() // here YES: it is a real helper, with several callers
		rec, err := m.loadRun(ctx, tenant, dto.RunRef)
		if err != nil {
			t.Fatalf("loadRun: %v", err)
		}
		return rec.Int(model.ColVersion)
	}

	before := version()

	// DIRECTION 1 · the run's OWN bridge writes, and the guard does not stop it.
	m.mutateRunBest(ctx, lr, func(rec model.Record) {
		rec[colLastActivityAt] = model.NewTimestamp(m.now()).String()
	})
	afterOwn := version()
	if afterOwn <= before {
		t.Fatalf("the run's own bridge did NOT raise the version (%d -> %d). If this changed, "+
			"the race this witness documents may be closed: update the status record of "+
			"this branch instead of deleting the test",
			before, afterOwn)
	}

	// ⛔ DIRECTION 2 · NEGATIVE CONTROL. Without it, direction 1 only says "a write writes",
	// which is a truism. What is asserted is that the guard DISTINGUISHES by `launch_id`: with
	// another launch the same call must NOT touch the row.
	// ⛔ `*lr` is NOT copied: `liveRun` carries a `sync.Mutex` and `go vet` catches it —copying a
	// lock is a defect, not a style detail—. A minimal one is built with the only things
	// that `mutateRunBest` looks at: tenant, runRef and launchID.
	foreign := &liveRun{tenant: lr.tenant, runRef: lr.runRef, launchID: model.NewID()}
	m.mutateRunBest(ctx, foreign, func(rec model.Record) {
		rec[colLastActivityAt] = model.NewTimestamp(m.now()).String()
	})
	afterForeign := version()
	if afterForeign != afterOwn {
		t.Fatalf("a bridge with ANOTHER launch_id DID touch the row (%d -> %d): then "+
			"guardRuntimeLaunch is not fencing anything and the finding is more serious, not less",
			afterOwn, afterForeign)
	}
}
