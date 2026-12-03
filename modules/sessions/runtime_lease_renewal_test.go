// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// busyData answers the next `busy` writes as a store that is busy (a write lock held
// elsewhere on a loaded host) and writes nothing; every other write goes through.
type busyData struct {
	api.ModuleData
	busy   atomic.Int64
	failed atomic.Int64
}

var errStoreBusy = errors.New("database is locked")

func (d *busyData) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	for n := d.busy.Load(); n > 0; n = d.busy.Load() {
		if d.busy.CompareAndSwap(n, n-1) {
			d.failed.Add(1)
			return errStoreBusy
		}
	}
	return d.ModuleData.Mutate(ctx, tenant, fn)
}

// silentBusyRun is a running session whose lease the heartbeat renews every few
// milliseconds, over a store that can be made busy.
func silentBusyRun(t *testing.T) (*Module, model.TenantID, *testClock, *busyData, *liveRun, *fakeProc) {
	t.Helper()
	ctx := context.Background()
	runner := &fakeRunner{}
	m, _, tenant, clk := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithRuntimeCredentialHeartbeatInterval(5*time.Millisecond))
	data := &busyData{ModuleData: m.Data}
	m.Data = data
	created, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "test:busy", ActorKind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.stopRun(ctx, tenant, created.RunRef, "test", "user") })
	lr, ok := m.rt.getLive(tenant, created.RunRef)
	if !ok {
		t.Fatal("the session is not registered")
	}
	runner.mu.Lock()
	proc := runner.procs[0]
	runner.mu.Unlock()
	return m, tenant, clk, data, lr, proc
}

// TestASessionKeepsRunningWhileTheStoreIsBusyAndItsLeaseHolds: a store that answers
// busy to the lease's renewal or authority check, as a loaded host's does, does not end a
// working session while its lease holds. The heartbeat tries again and renews the lease once
// the store answers; the session keeps its claim generation.
func TestASessionKeepsRunningWhileTheStoreIsBusyAndItsLeaseHolds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, clk, data, lr, proc := silentBusyRun(t)
	claim, ok, err := m.ActiveClaim(ctx, tenant, lr.claim.SID)
	if err != nil || !ok {
		t.Fatal("the launch claim is missing")
	}
	data.busy.Store(5)
	waitFor(t, "the busy writes answered", func() bool { return data.failed.Load() >= 5 })
	clk.set(clk.get().Add(4 * time.Minute))
	waitFor(t, "the lease renewed once the store answers", func() bool {
		current, live, err := m.ActiveClaim(ctx, tenant, lr.claim.SID)
		return err == nil && live && current.ExpiresAt.After(claim.ExpiresAt) && current.Fence == claim.Fence
	})
	select {
	case <-proc.stopped:
		lr.mu.Lock()
		reason := lr.stopReason
		lr.mu.Unlock()
		t.Fatalf("a busy store ended a session whose lease held (%q)", reason)
	default:
	}
}

// TestASessionWhoseLeaseLapsesWhileTheStoreIsBusyEndsWithItsCause: a session never
// runs past its lease without a renewal. When the store stays busy until the lease lapses, the
// session ends, and its reason says the lease lapsed before the store answered.
func TestASessionWhoseLeaseLapsesWhileTheStoreIsBusyEndsWithItsCause(t *testing.T) {
	t.Parallel()
	_, _, clk, data, lr, proc := silentBusyRun(t)
	data.busy.Store(1 << 40)
	waitFor(t, "a busy write answered", func() bool { return data.failed.Load() >= 1 })
	clk.set(clk.get().Add(defaultLeaseTTL + time.Minute))
	select {
	case <-proc.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("a session ran past its lease without a renewal")
	}
	data.busy.Store(0) // the store answers again, so the session's end is recorded
	lr.mu.Lock()
	reason := lr.stopReason
	lr.mu.Unlock()
	if !strings.Contains(reason, "lease lapsed before the server's store answered") {
		t.Errorf("the session ended as %q, want the lapsed lease as its cause", reason)
	}
}
