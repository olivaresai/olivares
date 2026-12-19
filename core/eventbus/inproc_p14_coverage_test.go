// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package eventbus

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/event"
)

func p14DiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestInProcSubscribeValidationAndStatsP14(t *testing.T) {
	t.Parallel()

	bus := NewInProc(Options{Logger: p14DiscardLogger(), Buffer: -5})
	defer func() { _ = bus.Close() }()

	if _, err := bus.Subscribe(nil, nil); err == nil {
		t.Fatalf("Subscribe(nil handler) = nil, want error")
	}

	ns, ok := bus.(NamedSubscriber)
	if !ok {
		t.Fatalf("NewInProc does not implement NamedSubscriber")
	}
	sp, ok := bus.(StatsProvider)
	if !ok {
		t.Fatalf("NewInProc does not implement StatsProvider")
	}

	filter := []event.Type{event.Type("p14.alpha")}
	sub, err := ns.SubscribeNamed("mod-alpha", filter, func(context.Context, event.Event) error {
		return nil
	})
	if err != nil {
		t.Fatalf("SubscribeNamed() unexpected error: %v", err)
	}
	// Mutating caller's slice must not affect the stored subscription filter.
	filter[0] = event.Type("p14.mutated")

	stats := sp.BusStats()
	if len(stats.Subscribers) != 1 {
		t.Fatalf("len(BusStats().Subscribers) = %d, want 1", len(stats.Subscribers))
	}
	gotSub := stats.Subscribers[0]
	if gotSub.Name != "mod-alpha" || gotSub.Class != ClassEnforcement || gotSub.Capacity != DefaultBuffer {
		t.Fatalf("SubscriberStats = %+v, want name=mod-alpha class=ClassEnforcement capacity=%d", gotSub, DefaultBuffer)
	}
	if len(gotSub.Types) != 1 || gotSub.Types[0] != event.Type("p14.alpha") {
		t.Fatalf("SubscriberStats.Types = %v, want [p14.alpha]", gotSub.Types)
	}

	// Unsubscribe must be idempotent and remove the subscriber from stats.
	sub.Unsubscribe()
	sub.Unsubscribe()
	if got := len(sp.BusStats().Subscribers); got != 0 {
		t.Fatalf("len(Subscribers) after Unsubscribe = %d, want 0", got)
	}
}

func TestInProcHandlerErrorsDemotionAndPanicRecoveryP14(t *testing.T) {
	t.Parallel()

	errExpected := errors.New("expected standby error")
	errUnexpected := errors.New("unexpected failure")
	demotedCalled := 0

	bus := NewInProc(Options{
		Logger: p14DiscardLogger(),
		Buffer: 8,
		DemoteError: func(err error) bool {
			if errors.Is(err, errExpected) {
				demotedCalled++
				return true
			}
			return false
		},
	})
	defer func() { _ = bus.Close() }()

	done := make(chan string, 3)
	_, err := bus.Subscribe(nil, func(_ context.Context, e event.Event) error {
		switch e.Type {
		case event.Type("p14.demoted"):
			done <- "demoted"
			return errExpected
		case event.Type("p14.warn"):
			done <- "warn"
			return errUnexpected
		case event.Type("p14.panic"):
			done <- "panic"
			panic("p14 simulated handler panic")
		default:
			return nil
		}
	})
	if err != nil {
		t.Fatalf("Subscribe() unexpected error: %v", err)
	}

	for _, typ := range []event.Type{"p14.demoted", "p14.warn", "p14.panic"} {
		if err := bus.Publish(context.Background(), event.Event{Type: typ}); err != nil {
			t.Fatalf("Publish(%s) unexpected error: %v", typ, err)
		}
	}

	for i := 0; i < 3; i++ {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for handler invocation %d", i+1)
		}
	}

	// Close waits for subscriber goroutines to finish their in-flight invoke and update Handled.
	if err := bus.Close(); err != nil {
		t.Fatalf("Close() unexpected error: %v", err)
	}
	// Close must be idempotent.
	if err := bus.Close(); err != nil {
		t.Fatalf("second Close() unexpected error: %v", err)
	}

	stats := bus.(StatsProvider).BusStats()
	if stats.Enqueued != 3 || stats.Handled != 3 {
		t.Fatalf("Enqueued=%d Handled=%d, want 3/3", stats.Enqueued, stats.Handled)
	}
	if stats.HandlerErrors != 3 {
		t.Fatalf("HandlerErrors = %d, want 3", stats.HandlerErrors)
	}
	if demotedCalled != 1 {
		t.Fatalf("DemoteError matched %d times, want 1", demotedCalled)
	}
}

func TestInProcBackpressureContextCancelAndClosedBusP14(t *testing.T) {
	t.Parallel()

	bus := NewInProc(Options{Logger: p14DiscardLogger(), Buffer: 1})
	defer func() { _ = bus.Close() }()

	block := make(chan struct{})
	started := make(chan struct{}, 1)
	cs := bus.(ClassSubscriber)
	_, err := cs.SubscribeClass(ClassState, "state-slow", []event.Type{"p14.state"}, func(_ context.Context, _ event.Event) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-block
		return nil
	})
	if err != nil {
		t.Fatalf("SubscribeClass() unexpected error: %v", err)
	}

	// Event 1 enters handler; event 2 fills the buffer of size 1.
	if err := bus.Publish(context.Background(), event.Event{Type: "p14.state"}); err != nil {
		t.Fatalf("first Publish() unexpected error: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for subscriber to enter handler")
	}
	if err := bus.Publish(context.Background(), event.Event{Type: "p14.state"}); err != nil {
		t.Fatalf("second Publish() unexpected error: %v", err)
	}

	// Event 3 hits full buffer and aborts when publisher context is already canceled.
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := bus.Publish(cancelCtx, event.Event{Type: "p14.state"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("third Publish() error = %v, want context.Canceled", err)
	}

	stats := bus.(StatsProvider).BusStats()
	if stats.PublishBlocked == 0 {
		t.Fatalf("PublishBlocked = 0, want > 0")
	}

	close(block)
	if err := bus.Close(); err != nil {
		t.Fatalf("Close() unexpected error: %v", err)
	}

	if err := bus.Publish(context.Background(), event.Event{Type: "p14.state"}); !errors.Is(err, ErrBusClosed) {
		t.Fatalf("Publish after Close error = %v, want ErrBusClosed", err)
	}
	if _, err := bus.Subscribe(nil, func(context.Context, event.Event) error { return nil }); !errors.Is(err, ErrBusClosed) {
		t.Fatalf("Subscribe after Close error = %v, want ErrBusClosed", err)
	}
}

func TestDurableStatsZeroValueP14(t *testing.T) {
	t.Parallel()

	var ds DurableStats
	if ds.Connected || ds.Leading || ds.StreamPending != 0 || ds.Published != 0 || ds.NoDedupID != 0 {
		t.Fatalf("unexpected non-zero DurableStats zero value: %+v", ds)
	}
}
