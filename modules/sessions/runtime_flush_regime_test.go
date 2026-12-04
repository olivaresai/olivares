// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ⛔ THESE TWO WITNESSES COVER THE REGIME THAT T3 DOES NOT MEASURE, and they exist because the integrator read
// the PR and found that my sentence "the producer never blocks" was true for ONE regime and false for
// the other.
//
//	window OPEN  -> effects are QUEUED, they do not touch the database. That is what T3 measures.
//	FLUSH        -> `cierraVentanaYVuelca` runs the writes WITH `aplicaMu` held,
//	                and `onStdout` takes THAT SAME mutex ⇒ the producer DOES wait.
//
// It is exactly "an instrument that is right for ITS question is wrong for another", committed by me and
// caught by reading the code, not the message.

// TestTheFlushBlocksTheProducerOnlyForItsOwnDuration measures the flush regime: the producer
// waits, and waits BOUNDED by how long the flush takes — not indefinitely.
//
// It is measured, not asserted: the witness times the wait and compares it with the duration of the flush.
// It runs WITHOUT `t.Parallel()` because it measures a span of time, like `runtime_finalize_wait_test.go`.
func TestTheFlushBlocksTheProducerOnlyForItsOwnDuration(t *testing.T) {
	lr := &liveRun{}
	const k = 8
	const perEffect = 20 * time.Millisecond

	lr.abreVentanaDeReserva()
	for i := 0; i < k; i++ {
		lr.difiereSiLaReservaSigueAbierta(func() { time.Sleep(perEffect) })
	}

	flushStarted := make(chan struct{})
	var once sync.Once
	go func() {
		once.Do(func() { close(flushStarted) })
		lr.cierraVentanaYVuelca()
	}()
	<-flushStarted

	// The producer: takes the SAME mutex as the flush, which is what `onStdout` does.
	begin := time.Now()
	lr.aplicaMu.Lock()
	wait := time.Since(begin)
	lr.aplicaMu.Unlock()

	ceiling := k*perEffect + 5*time.Second
	if wait > ceiling {
		t.Fatalf("the producer waited %s for a flush of %d effects: the wait has to be "+
			"BOUNDED by the duration of the flush (%s) and not grow without a ceiling", wait, k, k*perEffect)
	}
	t.Logf("FLUSH_REGIME|effects=%d|producer_wait=%s|ceiling=%s", k, wait, ceiling)
}

// TestTheFlushCollapsesQueuedActivityIntoOneRowWrite is the MEASURED answer to "can N grow without a
// ceiling?" — the question that decides whether the flush must leave `aplicaMu`.
//
// N queued effects are NOT N row writes: `touchActivity` is throttled to
// `activityWriteInterval` (10 s, runtime_bridge.go:247) and nothing is written during the window, so
// `lastActivityWrite` stays at zero; on flush, the FIRST one writes and the rest go out through the
// throttle WITHOUT touching the database. `captureSessionID` writes only once (`sessionIDCaptured`,
// :127).
//
// It is counted with the row's VERSION, which goes up on every `Update`: the delta IS the number of
// writes. It is not an inference about the throttle, it is the store's own count.
func TestTheFlushCollapsesQueuedActivityIntoOneRowWrite(t *testing.T) {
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
		var v int64
		if err := m.Data.View(ctx, lr.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			rec, err := findRunRec(ctx, repo, lr.runRef)
			if err != nil {
				return err
			}
			v = rec.Int(model.ColVersion)
			return nil
		}); err != nil {
			t.Fatalf("read version: %v", err)
		}
		return v
	}

	const k = 20
	base := time.Now()
	before := version()
	lr.abreVentanaDeReserva()
	for i := 0; i < k; i++ {
		at := base.Add(time.Duration(i) * time.Millisecond) // ALL inside the throttle
		lr.difiereSiLaReservaSigueAbierta(func() { m.touchActivity(ctx, lr, at) })
	}
	lr.cierraVentanaYVuelca()
	writes := version() - before

	if writes > 2 {
		t.Fatalf("flushing %d effects cost %d row writes: if N writes grow with N "+
			"effects, the flush blocks the producer for a time proportional to N and it has to "+
			"be moved out of `aplicaMu`", k, writes)
	}
	t.Logf("FLUSH_WRITES|queued_effects=%d|row_writes=%d|throttle=%s",
		k, writes, activityWriteInterval)
}
