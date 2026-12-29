// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package eventbus

import (
	"context"
	"time"
)

// Drainer is a bus that can wait for its subscribers. A subscriber that leaves drops what its
// queue still holds, so whoever stops the subscribers drains the bus first.
type Drainer interface {
	// Drain waits until every enforcement and state subscriber has handled the events it was
	// given, or until ctx ends, and returns how many are left, counted once for each subscriber
	// that still has one. The bus goes on delivering meanwhile. The telemetry and notify lanes
	// may drop an event, so nothing waits for them.
	Drain(ctx context.Context) int64
}

var _ Drainer = (*inProcBus)(nil)

// drainPoll is how often Drain looks.
const drainPoll = 5 * time.Millisecond

// Drain implements Drainer. It wants to see nothing left twice in a row: what a reaction publishes
// goes out from a goroutine of its own (ReactionHost), a moment after its handler has returned.
func (b *inProcBus) Drain(ctx context.Context) int64 {
	tick := time.NewTicker(drainPoll)
	defer tick.Stop()
	for empty := 0; ; {
		left := b.waiting.Load()
		if left == 0 {
			empty++
		} else {
			empty = 0
		}
		if empty == 2 || ctx.Err() != nil {
			return left
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
		}
	}
}

// notWaiting takes one delivery of this subscriber off the count that Drain waits for.
func (s *subscription) notWaiting() {
	if s.class.blocks() {
		s.bus.waiting.Add(-1)
	}
}
