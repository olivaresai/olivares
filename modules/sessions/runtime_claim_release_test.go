// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

// «lease lost» after a refused start: the start's queued effects (the conversation its tool
// nominated) are applied after finalize gave the claim back, and the capture renewed that
// claim. A finalized run renews nothing, so nothing is logged about a lease the engine itself
// released.
func TestAFinalizedRunDoesNotRenewTheClaimItGaveBack(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		m, _, tenant, _ := newRuntimeHarness(t)
		var buf lockedBuffer
		m.log = slog.New(slog.NewTextHandler(&buf, nil))
		lr := &liveRun{
			tenant: tenant, runRef: "r-released", finalized: true, finalizedCh: make(chan struct{}),
			claim: Lease{SID: "sid-released", Holder: "user:u1", Fence: 1},
		}
		m.renewLaunchClaim(context.Background(), lr)
		if out := buf.String(); strings.Contains(out, "could not renew the launch claim") {
			t.Fatalf("a finalized run renewed the claim it gave back: %s", out)
		}
	})
}

// lockedBuffer is a log destination the engine's goroutines may write to at once.
type lockedBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
