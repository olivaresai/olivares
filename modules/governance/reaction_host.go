// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"sync"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
)

// reactionHost is the module's host. The bus runs the module's reactions to findings on one
// goroutine, the only one that empties the module's queue. A reaction that published a finding
// into that queue while it is full would wait for itself, and no later finding would be reacted
// to. So what a reaction publishes is sent from a goroutine of its own; everything else is sent
// by the caller.
type reactionHost struct {
	sdk.Host
	sending sync.WaitGroup
	ctx     context.Context // of the goroutines; it outlives the reaction and ends with giveUp
	giveUp  context.CancelFunc
}

// inReaction is the key that marks the context of a reaction.
type inReaction struct{}

func newReactionHost(host sdk.Host) *reactionHost {
	ctx, giveUp := context.WithCancel(context.Background())
	return &reactionHost{Host: host, ctx: ctx, giveUp: giveUp}
}

func (h *reactionHost) Subscribe(types []event.Type, handler event.Handler) (func(), error) {
	return h.Host.Subscribe(types, func(ctx context.Context, e event.Event) error {
		return handler(context.WithValue(ctx, inReaction{}, true), e)
	})
}

func (h *reactionHost) Publish(ctx context.Context, e event.Event) error {
	if ctx.Value(inReaction{}) == nil {
		return h.Host.Publish(ctx, e)
	}
	h.sending.Go(func() {
		if err := h.Host.Publish(h.ctx, e); err != nil {
			h.Logger().Debug("governance: the finding of a reaction is not published", "err", err)
		}
	})
	return nil
}

// finish waits until what the reactions published is sent, and gives up the rest when ctx ends.
// No reaction may run any more: call it after the subscription has ended.
func (h *reactionHost) finish(ctx context.Context) {
	defer context.AfterFunc(ctx, h.giveUp)()
	h.sending.Wait()
	h.giveUp()
}
