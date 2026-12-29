// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package eventbus

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/event"
)

func publishFinding(t *testing.T, b *inProcBus) {
	t.Helper()
	if err := b.Publish(context.Background(), event.Event{Type: event.TypeFindingReported}); err != nil {
		t.Fatal(err)
	}
}

func drainWithin(b *inProcBus, d time.Duration) int64 {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return b.Drain(ctx)
}

// Drain waits for what is queued and for what the handlers publish while it waits.
func TestDrainWaitsForTheQueuesAndForWhatHandlersPublish(t *testing.T) {
	b := trackedBus(t, 64)
	var first, second atomic.Int64
	if _, err := b.SubscribeNamed("second", []event.Type{event.TypeEdgeObserved}, func(context.Context, event.Event) error {
		time.Sleep(time.Millisecond)
		second.Add(1)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SubscribeNamed("first", []event.Type{event.TypeFindingReported}, func(ctx context.Context, _ event.Event) error {
		time.Sleep(time.Millisecond)
		first.Add(1)
		return b.Publish(ctx, event.Event{Type: event.TypeEdgeObserved})
	}); err != nil {
		t.Fatal(err)
	}
	for range 50 {
		publishFinding(t, b)
	}
	if left := drainWithin(b, 20*time.Second); left != 0 {
		t.Fatalf("Drain left %d events", left)
	}
	if first.Load() != 50 || second.Load() != 50 {
		t.Fatalf("handled %d and %d events, want 50 and 50", first.Load(), second.Load())
	}
}

// A handler that does not end holds Drain until its time is up, and Drain says how many are left. A
// lane that may drop events does not hold it.
func TestDrainSaysHowManyAreLeft(t *testing.T) {
	b := trackedBus(t, 64)
	release := make(chan struct{})
	defer close(release)
	wait := func(context.Context, event.Event) error { <-release; return nil }
	subscribeIn(t, b, ClassTelemetry, wait)
	publishFinding(t, b)
	if left := drainWithin(b, 10*time.Second); left != 0 {
		t.Fatalf("Drain waited for a telemetry subscriber: %d left", left)
	}
	subscribeIn(t, b, ClassState, wait)
	for range 5 {
		publishFinding(t, b)
	}
	if left := drainWithin(b, 50*time.Millisecond); left != 5 {
		t.Fatalf("Drain left %d events, want 5", left)
	}
}

// What a subscriber dropped, because it left or panicked, or a publisher gave up on, is not waited
// for by a later Drain.
func TestDrainDoesNotWaitForWhatIsDropped(t *testing.T) {
	b := trackedBus(t, 2)
	entered, release := make(chan struct{}, 8), make(chan struct{})
	sub := subscribeIn(t, b, ClassEnforcement, func(context.Context, event.Event) error {
		entered <- struct{}{}
		<-release
		return nil
	})
	publishFinding(t, b)
	<-entered
	publishFinding(t, b)
	publishFinding(t, b) // the queue is full
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := b.Publish(ctx, event.Event{Type: event.TypeFindingReported}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Publish into a full queue = %v, want its context's end", err)
	}
	gone := make(chan struct{})
	go func() { defer close(gone); sub.Unsubscribe() }()
	time.Sleep(20 * time.Millisecond)
	close(release)
	<-gone
	subscribeIn(t, b, ClassEnforcement, func(context.Context, event.Event) error { panic("boom") })
	publishFinding(t, b)
	if left := drainWithin(b, 10*time.Second); left != 0 {
		t.Fatalf("Drain left %d events that nobody has", left)
	}
}
