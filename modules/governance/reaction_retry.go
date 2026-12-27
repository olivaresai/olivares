// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// defaultReactionWaits are the pauses between the attempts to store a reaction to a finding:
// four attempts in about five seconds. The module's reactions to every other finding and the
// shutdown wait meanwhile, so they stay short.
var defaultReactionWaits = []time.Duration{100 * time.Millisecond, time.Second, 4 * time.Second}

// storeReaction runs write, the transaction of a reaction to a finding, until it is stored or
// the attempts run out, and returns the last error. The bus does not retry a handler
// (event.Handler), so a reaction that must not be lost is stored through this.
func (m *Module) storeReaction(ctx context.Context, write func() error) error {
	for attempt := 0; ; attempt++ {
		err := write()
		if err == nil || attempt == len(m.reactionWaits) || tenantRefused(err) || !pause(ctx, m.reactionWaits[attempt]) {
			return err
		}
	}
}

// tenantRefused reports an answer another attempt does not change: this node is a standby (the
// leader reacts to the finding), or it does not serve the tenant.
func tenantRefused(err error) bool {
	return errors.Is(err, store.ErrNotLeader) || errors.Is(err, store.ErrTenantSuspended) ||
		errors.Is(err, store.ErrTenantNotInService) || errors.Is(err, store.ErrResidencyViolation) || isNotFound(err)
}

// pause waits d and reports whether ctx is still live.
func pause(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}
