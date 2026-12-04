// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package authtest

import (
	"context"
	"sync/atomic"
)

// Leaving is a request context whose caller goes away at a chosen point: the read of
// Done or Err after its limit-th one cancels it, the way a browser that leaves a page
// ends a request wherever the engine had got to. Serving one request under each limit
// from zero to the count of a whole request's reads cancels it at every point where the
// engine looks at its context, with no timing involved.
//
// It wraps a context the standard library made, and Value reaches that one, so a context
// derived from a Leaving (a deadline, a transaction's) ends in the same step as it does,
// exactly as under net/http.
type Leaving struct {
	context.Context
	cancel context.CancelFunc
	reads  atomic.Int64
	limit  int64
}

// NewLeaving returns a context under parent whose caller leaves after limit reads.
// Staying is NewLeaving with a limit no request reaches.
func NewLeaving(parent context.Context, limit int64) *Leaving {
	ctx, cancel := context.WithCancel(parent)
	return &Leaving{Context: ctx, cancel: cancel, limit: limit}
}

// Staying is a caller that waits for the answer; Reads then counts a whole request.
func Staying(parent context.Context) *Leaving { return NewLeaving(parent, 1<<62) }

func (c *Leaving) read() {
	if c.reads.Add(1) > c.limit {
		c.cancel()
	}
}

// Done counts a read and may be the one at which the caller leaves.
func (c *Leaving) Done() <-chan struct{} { c.read(); return c.Context.Done() }

// Err counts a read and may be the one at which the caller leaves.
func (c *Leaving) Err() error { c.read(); return c.Context.Err() }

// Reads is how many times the context was read so far.
func (c *Leaving) Reads() int64 { return c.reads.Load() }

// Left reports whether the caller has gone.
func (c *Leaving) Left() bool { return c.Context.Err() != nil }

// Close releases the context once its request was served.
func (c *Leaving) Close() { c.cancel() }
