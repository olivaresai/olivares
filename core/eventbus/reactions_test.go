// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package eventbus

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
)

// slowHost accepts an event only when the test makes room for one, unless the publisher gives up
// first, and keeps the handler it is given.
type slowHost struct {
	sdk.Host
	room     chan struct{}
	accepted atomic.Int32
	handler  event.Handler
	refuses  error // of Subscribe
	logged   bytes.Buffer
	logger   *slog.Logger
}

func newSlowHost() *slowHost {
	h := &slowHost{room: make(chan struct{})}
	h.logger = slog.New(slog.NewTextHandler(&h.logged, nil))
	return h
}

func (h *slowHost) Logger() *slog.Logger { return h.logger }

func (h *slowHost) Publish(ctx context.Context, _ event.Event) error {
	select {
	case <-h.room:
		h.accepted.Add(1)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *slowHost) Subscribe(_ []event.Type, handler event.Handler) (func(), error) {
	h.handler = handler
	return func() {}, h.refuses
}

// react runs reaction as the bus runs a module's handler.
func (h *slowHost) react(t *testing.T, ctx context.Context, reactions *ReactionHost, reaction func(context.Context)) {
	t.Helper()
	if _, err := reactions.Subscribe(nil, func(ctx context.Context, _ event.Event) error { reaction(ctx); return nil }); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = h.handler(ctx, event.Event{}) }()
	select {
	case <-done:
	case <-time.After(testHangBound):
		t.Fatal("a reaction waits for what it publishes")
	}
}

func finishes(t *testing.T, ctx context.Context, reactions *ReactionHost) {
	t.Helper()
	done := make(chan struct{})
	go func() { reactions.Finish(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(testHangBound):
		t.Fatal("an event that nobody accepts keeps the module from stopping")
	}
}

func TestReactionHostGivesUpWhenTheStopEnds(t *testing.T) {
	host := newSlowHost()
	reactions := NewReactionHost(host)
	ended, end := context.WithCancel(context.Background())
	end()
	if err := reactions.Publish(ended, event.Event{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("a publish outside a reaction must be the caller's own, got %v", err)
	}
	host.react(t, ended, reactions, func(ctx context.Context) {
		if err := reactions.Publish(ctx, event.Event{}); err != nil {
			t.Errorf("a reaction must not wait for its publish, got %v", err)
		}
	})
	if reactions.ctx.Err() != nil {
		t.Fatal("the publish of a reaction must outlive the reaction")
	}
	finishes(t, ended, reactions)
	if n := host.accepted.Load(); n != 0 {
		t.Fatalf("%d events accepted, want none", n)
	}
	if !strings.Contains(host.logged.String(), "level=WARN") {
		t.Errorf("the log does not say that an event was given up: %q", host.logged.String())
	}
}

// While as many events wait as the host holds, a reaction goes on without the next one and is
// told. Those that wait are sent, and there is room again.
func TestReactionHostDropsWhatItHasNoRoomFor(t *testing.T) {
	host := newSlowHost()
	reactions := NewReactionHost(host)
	host.react(t, t.Context(), reactions, func(ctx context.Context) {
		for i := range maxReactionPublishes {
			if err := reactions.Publish(ctx, event.Event{}); err != nil {
				t.Errorf("event %d of a reaction = %v, want it taken", i, err)
				return
			}
		}
		if err := reactions.Publish(ctx, event.Event{}); !errors.Is(err, ErrReactionsBehind) {
			t.Errorf("the event after %d that wait = %v, want ErrReactionsBehind", maxReactionPublishes, err)
		}
	})
	if n := strings.Count(host.logged.String(), "level=WARN"); n != 1 {
		t.Errorf("%d warnings for one dropped event, want 1: %q", n, host.logged.String())
	}
	close(host.room)
	reactions.sending.Wait()
	host.react(t, t.Context(), reactions, func(ctx context.Context) {
		if err := reactions.Publish(ctx, event.Event{}); err != nil {
			t.Errorf("an event of a reaction once there is room = %v, want it taken", err)
		}
	})
	finishes(t, t.Context(), reactions)
	if n := host.accepted.Load(); n != maxReactionPublishes+1 {
		t.Errorf("%d events accepted, want %d", n, maxReactionPublishes+1)
	}
}

func TestReactionHostHoldsNothingWhenTheSubscriptionFails(t *testing.T) {
	host := newSlowHost()
	host.refuses = ErrBusClosed
	reactions := NewReactionHost(host)
	if unsubscribe, err := reactions.Subscribe(nil, func(context.Context, event.Event) error { return nil }); unsubscribe != nil || !errors.Is(err, ErrBusClosed) {
		t.Fatalf("Subscribe = %t, %v; want the host's error alone", unsubscribe != nil, err)
	}
	if reactions.ctx.Err() == nil {
		t.Error("the context of the reactions is still held")
	}
}
