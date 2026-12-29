// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package eventbus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/event"
)

var errElsewhere = errors.New("another node does this")

func trackedBus(t *testing.T, buffer int) *inProcBus {
	t.Helper()
	b := NewInProc(Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Buffer: buffer,
		DemoteError: func(err error) bool { return errors.Is(err, errElsewhere) },
	}).(*inProcBus)
	t.Cleanup(func() { _ = b.Close() })
	return b
}

func publishTracked(t *testing.T, b *inProcBus) <-chan bool {
	t.Helper()
	done := make(chan bool, 2)
	if err := b.PublishTracked(context.Background(), event.Event{Type: event.TypeFindingReported}, func(handled bool) { done <- handled }); err != nil {
		t.Fatal(err)
	}
	return done
}

func wantDone(t *testing.T, done <-chan bool, want bool) {
	t.Helper()
	select {
	case got := <-done:
		if got != want {
			t.Fatalf("handled = %v, want %v", got, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("nobody said that the event is over")
	}
	select {
	case <-done:
		t.Fatal("said twice")
	default:
	}
}

func subscribeIn(t *testing.T, b *inProcBus, class DeliveryClass, h event.Handler) Subscription {
	t.Helper()
	sub, err := b.SubscribeClass(class, "test", nil, h)
	if err != nil {
		t.Fatal(err)
	}
	return sub
}

// A tracked event is over when its last enforcement or state handler has returned. A telemetry
// subscriber that never returns does not hold it.
func TestATrackedEventIsOverWhenItsHandlersHaveReturned(t *testing.T) {
	b := trackedBus(t, 4)
	wantDone(t, publishTracked(t, b), true) // nobody subscribes to it

	release, stuck := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	subscribeIn(t, b, ClassTelemetry, func(context.Context, event.Event) error { <-stuck; return nil })
	subscribeIn(t, b, ClassEnforcement, func(context.Context, event.Event) error { return nil })
	subscribeIn(t, b, ClassState, func(context.Context, event.Event) error { <-release; return nil })
	done := publishTracked(t, b)
	select {
	case <-done:
		t.Fatal("over while a handler runs")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	wantDone(t, done, true)
}

func TestWhatCountsAsHandled(t *testing.T) {
	for name, c := range map[string]struct {
		handler event.Handler
		want    bool
	}{
		"its own error":               {func(context.Context, event.Event) error { return errors.New("bad event") }, true},
		"a panic":                     {func(context.Context, event.Event) error { panic("bad event") }, true},
		"an error that says not here": {func(context.Context, event.Event) error { return errElsewhere }, false},
		"cut off by a stop":           {func(context.Context, event.Event) error { return fmt.Errorf("store: %w", context.Canceled) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := trackedBus(t, 4)
			subscribeIn(t, b, ClassEnforcement, c.handler)
			subscribeIn(t, b, ClassEnforcement, func(context.Context, event.Event) error { return nil })
			wantDone(t, publishTracked(t, b), c.want)
		})
	}
}

// What a subscriber leaves in its queue, at an Unsubscribe or at the bus's Close, was not handled.
func TestAnEventDroppedFromAQueueWasNotHandled(t *testing.T) {
	for name, leave := range map[string]func(*inProcBus, Subscription){
		"unsubscribe": func(_ *inProcBus, s Subscription) { s.Unsubscribe() },
		"close":       func(b *inProcBus, _ Subscription) { _ = b.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			b := trackedBus(t, 4)
			started, release := make(chan struct{}, 4), make(chan struct{})
			sub := subscribeIn(t, b, ClassEnforcement, func(context.Context, event.Event) error { started <- struct{}{}; <-release; return nil })
			running := publishTracked(t, b)
			<-started
			queued := publishTracked(t, b)
			left := make(chan struct{})
			go func() { leave(b, sub); close(left) }()
			<-sub.(*subscription).quit
			close(release)
			<-left
			wantDone(t, running, true)
			wantDone(t, queued, false)
		})
	}
	b := trackedBus(t, 4)
	_ = b.Close()
	var said []bool
	if err := b.PublishTracked(context.Background(), event.Event{}, func(handled bool) { said = append(said, handled) }); !errors.Is(err, ErrBusClosed) || len(said) != 1 || said[0] {
		t.Fatalf("on a closed bus: %v, said %v", err, said)
	}
}

// Whenever a subscriber leaves, each event is over exactly once.
func TestATrackedEventIsOverOnceWhileSubscribersLeave(t *testing.T) {
	b := trackedBus(t, 1)
	const events = 2000
	var over atomic.Int64
	var publishers sync.WaitGroup
	stop := make(chan struct{})
	churned := make(chan struct{})
	go func() {
		defer close(churned)
		for {
			select {
			case <-stop:
				return
			default:
			}
			sub, err := b.Subscribe(nil, func(context.Context, event.Event) error { return nil })
			if err != nil {
				t.Error(err)
				return
			}
			time.Sleep(50 * time.Microsecond)
			sub.Unsubscribe()
		}
	}()
	for range 4 {
		publishers.Go(func() {
			for range events / 4 {
				_ = b.PublishTracked(context.Background(), event.Event{}, func(bool) { over.Add(1) })
			}
		})
	}
	publishers.Wait()
	close(stop)
	<-churned
	if n := over.Load(); n != events {
		t.Fatalf("%d of %d events are over", n, events)
	}
}
