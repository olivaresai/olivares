// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package eventbus

import (
	"context"
	"sync/atomic"

	"github.com/olivaresai/olivares/sdk/event"
)

// TrackedPublisher is a bus that says when its subscribers are done with an event. A backend that
// keeps events elsewhere until they are handled confirms them there on that word: Publish alone
// returns when an event is in the queues, and what waits in a queue is dropped at an Unsubscribe
// or a Close.
type TrackedPublisher interface {
	// PublishTracked is Publish, and calls done exactly once: with true when the handler of every
	// enforcement and state subscriber has returned, and with false when one of them did not act
	// on the event: it left first, the bus closed, or its handler was canceled or gave an error
	// that Options.DemoteError expects of this node. Then the event is still to be handled, here or
	// on another node, also by the subscribers that had handled it.
	//
	// A telemetry or notify subscriber is not waited for: those lanes may drop an event. A handler
	// that fails for its own reasons has had the event, as with Publish.
	//
	// done is called also when PublishTracked returns an error. It runs on the goroutine of the
	// last handler, or on the caller's, and must not block.
	PublishTracked(ctx context.Context, e event.Event, done func(handled bool)) error
}

var _ TrackedPublisher = (*inProcBus)(nil)

// delivery is an event in a subscriber's queue, with the tracker that waits for it, if any.
type delivery struct {
	e event.Event
	t *tracker
}

// tracker counts who still has a tracked event. A nil tracker follows nothing.
type tracker struct {
	holds  atomic.Int64
	missed atomic.Bool
	done   func(handled bool)
}

func (t *tracker) hold() {
	if t != nil {
		t.holds.Add(1)
	}
}

// release ends one hold; acted says whether its holder acted on the event.
func (t *tracker) release(acted bool) {
	if t == nil {
		return
	}
	if !acted {
		t.missed.Store(true)
	}
	if t.holds.Add(-1) == 0 {
		t.done(!t.missed.Load())
	}
}

// PublishTracked implements TrackedPublisher.
func (b *inProcBus) PublishTracked(ctx context.Context, e event.Event, done func(handled bool)) error {
	t := &tracker{done: done}
	t.hold() // the publisher's own, so that a fast handler cannot end the count before the last send
	err := b.publish(ctx, e, t)
	t.release(err == nil)
	return err
}

// dropIfGone empties the queue of a subscriber that left while an event was put in it: its
// goroutine may have looked for the last time before. One that leaves later finds the event itself.
func (s *subscription) dropIfGone() {
	select {
	case <-s.quit:
		s.dropQueued()
	default:
	}
}

// dropQueued drops what the subscriber's queue holds and tells the trackers of it.
func (s *subscription) dropQueued() {
	for {
		select {
		case d := <-s.ch:
			s.notWaiting()
			d.t.release(false)
		default:
			return
		}
	}
}
