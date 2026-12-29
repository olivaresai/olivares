// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package eventbus

import (
	"context"
	"errors"
	"sync"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
)

// maxReactionPublishes bounds the events that the reactions of one module have waiting to be
// accepted, so that a bus that accepts none does not hold a goroutine for each.
const maxReactionPublishes = 512

// ErrReactionsBehind is returned to a reaction whose event is dropped because
// maxReactionPublishes earlier ones still wait to be accepted.
var ErrReactionsBehind = errors.New("too many events of the module's reactions wait to be accepted")

// ReactionHost is the host of a module that publishes while it reacts to events. The bus runs
// the handler of a subscription on one goroutine, the only one that empties its queue. A
// reaction that published into that queue while it is full would wait for itself, and the
// module would react to nothing more. So what a reaction publishes is sent from a goroutine of
// its own, possibly in another order; everything else is sent by the caller.
type ReactionHost struct {
	sdk.Host
	sending sync.WaitGroup
	slots   chan struct{}   // one for each event of a reaction that waits to be accepted
	ctx     context.Context // of the goroutines; it outlives the reaction and ends with giveUp
	giveUp  context.CancelFunc
}

// inReaction is the key that marks the context of a reaction.
type inReaction struct{}

// NewReactionHost returns the ReactionHost over host.
func NewReactionHost(host sdk.Host) *ReactionHost {
	ctx, giveUp := context.WithCancel(context.Background())
	return &ReactionHost{Host: host, slots: make(chan struct{}, maxReactionPublishes), ctx: ctx, giveUp: giveUp}
}

// Subscribe subscribes handler, whose runs are the module's reactions. A module that cannot
// subscribe does not start, so an error also releases what the host holds.
func (h *ReactionHost) Subscribe(types []event.Type, handler event.Handler) (func(), error) {
	unsubscribe, err := h.Host.Subscribe(types, func(ctx context.Context, e event.Event) error {
		return handler(context.WithValue(ctx, inReaction{}, true), e)
	})
	if err != nil {
		h.giveUp()
		return nil, err
	}
	return unsubscribe, nil
}

// Publish publishes e. For a reaction it does not wait until the bus accepts e: a failure is
// logged. It never waits for room among the events of the reactions either, because what they
// wait for can be the very queue that the reaction has to go on emptying: it drops e, says so in
// the log and returns ErrReactionsBehind.
func (h *ReactionHost) Publish(ctx context.Context, e event.Event) error {
	if ctx.Value(inReaction{}) == nil {
		return h.Host.Publish(ctx, e)
	}
	select {
	case h.slots <- struct{}{}:
	default:
		h.Logger().Warn("the event of a reaction is not published", "type", e.Type, "tenant", e.Tenant, "err", ErrReactionsBehind)
		return ErrReactionsBehind
	}
	h.sending.Go(func() {
		defer func() { <-h.slots }()
		if err := h.Host.Publish(h.ctx, e); err != nil {
			h.Logger().Warn("the event of a reaction is not published", "type", e.Type, "tenant", e.Tenant, "err", err)
		}
	})
	return nil
}

// Finish waits until what the reactions published is sent, and gives up the rest when ctx ends.
// No reaction may run any more: call it after the subscription has ended.
func (h *ReactionHost) Finish(ctx context.Context) {
	defer context.AfterFunc(ctx, h.giveUp)()
	h.sending.Wait()
	h.giveUp()
}
