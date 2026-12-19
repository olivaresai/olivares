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

func coverageQuietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestDeliveryClassMethodsTable(t *testing.T) {
	cases := []struct {
		name       string
		class      DeliveryClass
		wantStr    string
		wantBlocks bool
		wantValid  bool
	}{
		{name: "enforcement", class: ClassEnforcement, wantStr: "enforcement", wantBlocks: true, wantValid: true},
		{name: "state", class: ClassState, wantStr: "state", wantBlocks: true, wantValid: true},
		{name: "telemetry", class: ClassTelemetry, wantStr: "telemetry", wantBlocks: false, wantValid: true},
		{name: "notify", class: ClassNotify, wantStr: "notify", wantBlocks: false, wantValid: true},
		{name: "negative unknown", class: DeliveryClass(-1), wantStr: "unknown", wantBlocks: false, wantValid: false},
		{name: "high unknown", class: DeliveryClass(99), wantStr: "unknown", wantBlocks: false, wantValid: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.class.String(); got != tc.wantStr {
				t.Errorf("String() = %q, want %q", got, tc.wantStr)
			}
			if got := tc.class.blocks(); got != tc.wantBlocks {
				t.Errorf("blocks() = %v, want %v", got, tc.wantBlocks)
			}
			if got := tc.class.valid(); got != tc.wantValid {
				t.Errorf("valid() = %v, want %v", got, tc.wantValid)
			}
		})
	}
}

func TestSubscribeClassValidationAndDefaultBuffer(t *testing.T) {
	bus := NewInProc(Options{Logger: coverageQuietLogger(), Buffer: -5})
	defer bus.Close()

	cs, ok := bus.(ClassSubscriber)
	if !ok {
		t.Fatal("inProcBus does not implement ClassSubscriber")
	}
	sp, ok := bus.(StatsProvider)
	if !ok {
		t.Fatal("inProcBus does not implement StatsProvider")
	}

	if _, err := cs.SubscribeClass(ClassEnforcement, "nil-handler", nil, nil); err == nil {
		t.Error("SubscribeClass accepted nil handler")
	}
	if _, err := cs.SubscribeClass(DeliveryClass(-1), "bad-neg", nil, func(context.Context, event.Event) error { return nil }); err == nil {
		t.Error("SubscribeClass accepted negative delivery class")
	}
	if _, err := cs.SubscribeClass(DeliveryClass(42), "bad-high", nil, func(context.Context, event.Event) error { return nil }); err == nil {
		t.Error("SubscribeClass accepted out-of-range delivery class")
	}

	types := []event.Type{event.TypeEdgeObserved}
	sub, err := cs.SubscribeClass(ClassState, "state-proj", types, func(context.Context, event.Event) error { return nil })
	if err != nil {
		t.Fatalf("SubscribeClass(ClassState): %v", err)
	}
	// Mutating caller's types slice must not affect recorded SubscriberStats.Types.
	types[0] = event.Type("mutated.type")

	st := sp.BusStats()
	if len(st.Subscribers) != 1 {
		t.Fatalf("Subscribers len = %d, want 1", len(st.Subscribers))
	}
	if st.Subscribers[0].Capacity != DefaultBuffer {
		t.Errorf("Capacity = %d, want DefaultBuffer (%d)", st.Subscribers[0].Capacity, DefaultBuffer)
	}
	if st.Subscribers[0].Class != ClassState {
		t.Errorf("Class = %v, want ClassState", st.Subscribers[0].Class)
	}
	if len(st.Subscribers[0].Types) != 1 || st.Subscribers[0].Types[0] != event.TypeEdgeObserved {
		t.Errorf("Types = %v, want [%s]", st.Subscribers[0].Types, event.TypeEdgeObserved)
	}

	// Unsubscribe and Close must both be idempotent.
	sub.Unsubscribe()
	sub.Unsubscribe()
	if err := bus.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := bus.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := cs.SubscribeClass(ClassEnforcement, "after-close", nil, func(context.Context, event.Event) error { return nil }); !errors.Is(err, ErrBusClosed) {
		t.Errorf("SubscribeClass after Close err = %v, want ErrBusClosed", err)
	}
}

func TestClassNotifyDropsSeparatelyFromTelemetry(t *testing.T) {
	bus := NewInProc(Options{Logger: coverageQuietLogger(), Buffer: 1})
	defer bus.Close()

	cs := bus.(ClassSubscriber)
	sp := bus.(StatsProvider)

	block := make(chan struct{})
	started := make(chan struct{}, 1)
	sub, err := cs.SubscribeClass(ClassNotify, "webhook", nil, func(context.Context, event.Event) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-block
		return nil
	})
	if err != nil {
		t.Fatalf("SubscribeClass(ClassNotify): %v", err)
	}

	ev := event.Event{Type: event.TypeEdgeObserved}
	// Event 1 enters handler and blocks.
	if err := bus.Publish(context.Background(), ev); err != nil {
		t.Fatalf("Publish 1: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for notify handler to start")
	}
	// Event 2 fills the buffer (size 1); Event 3 drops on ClassNotify.
	if err := bus.Publish(context.Background(), ev); err != nil {
		t.Fatalf("Publish 2: %v", err)
	}
	if err := bus.Publish(context.Background(), ev); err != nil {
		t.Fatalf("Publish 3: %v", err)
	}

	st := sp.BusStats()
	if st.DroppedNotify < 1 {
		t.Errorf("DroppedNotify = %d, want >= 1", st.DroppedNotify)
	}
	if st.DroppedTelemetry != 0 {
		t.Errorf("DroppedTelemetry = %d, want 0", st.DroppedTelemetry)
	}
	close(block)
	sub.Unsubscribe()
}

func TestPublishMidFlightUnsubscribeAndClose(t *testing.T) {
	t.Run("unsubscribe mid-publish increments Dropped and returns nil", func(t *testing.T) {
		bus := NewInProc(Options{Logger: coverageQuietLogger(), Buffer: 1})
		defer bus.Close()

		sp := bus.(StatsProvider)
		block := make(chan struct{})
		started := make(chan struct{}, 1)
		sub, err := bus.Subscribe(nil, func(context.Context, event.Event) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-block
			return nil
		})
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}

		ev := event.Event{Type: event.TypeEdgeObserved}
		_ = bus.Publish(context.Background(), ev) // enters handler
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for handler start")
		}
		_ = bus.Publish(context.Background(), ev) // fills buffer of 1

		pubErr := make(chan error, 1)
		go func() {
			pubErr <- bus.Publish(context.Background(), ev) // blocks on full queue
		}()

		// Wait until Publish records PublishBlocked before unsubscribing.
		deadline := time.Now().Add(2 * time.Second)
		for sp.BusStats().PublishBlocked == 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		close(block)
		sub.Unsubscribe()

		select {
		case err := <-pubErr:
			if err != nil {
				t.Fatalf("Publish err = %v, want nil after mid-flight unsubscribe", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for Publish to return")
		}
		if st := sp.BusStats(); st.Dropped < 1 && st.PublishBlocked < 1 {
			t.Errorf("expected PublishBlocked>=1, got %+v", st)
		}
	})

	t.Run("close mid-publish returns ErrBusClosed", func(t *testing.T) {
		bus := NewInProc(Options{Logger: coverageQuietLogger(), Buffer: 1})
		sp := bus.(StatsProvider)

		started := make(chan struct{}, 1)
		_, err := bus.Subscribe(nil, func(ctx context.Context, _ event.Event) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return nil
		})
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}

		ev := event.Event{Type: event.TypeEdgeObserved}
		_ = bus.Publish(context.Background(), ev)
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for handler start")
		}
		_ = bus.Publish(context.Background(), ev)

		pubErr := make(chan error, 1)
		go func() {
			pubErr <- bus.Publish(context.Background(), ev)
		}()

		deadline := time.Now().Add(2 * time.Second)
		for sp.BusStats().PublishBlocked == 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if err := bus.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}

		select {
		case err := <-pubErr:
			if !errors.Is(err, ErrBusClosed) {
				t.Fatalf("Publish err = %v, want ErrBusClosed", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for Publish after Close")
		}
	})
}
