// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// awayData is the store of a server whose database goes away now and then.
type awayData struct {
	api.ModuleData
	away atomic.Bool
}

func (d *awayData) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	if d.away.Load() {
		return store.ErrStoreUnavailable
	}
	return d.ModuleData.View(ctx, tenant, fn)
}

func (d *awayData) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	if d.away.Load() {
		return store.ErrNotLeader
	}
	return d.ModuleData.Mutate(ctx, tenant, fn)
}

// A session that ends while the database is away is stopped in its row once the database answers,
// with the same server in the lead: a person can resume it then, and nobody does it for them, because
// what ended it may have been the emergency stop.
func TestASessionThatEndedWhileTheDatabaseWasAwayCanBeResumed(t *testing.T) {
	ctx := context.Background()
	a := firstHAServer(t)
	b := a.nextHAServer("server-b")
	if err := a.m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	data := &awayData{ModuleData: b.m.Data}
	b.m.Data = data
	b.m.rt.deferredSettlementInterval = 20 * time.Millisecond
	b.election.lead(2)
	b.start()
	run := b.session()
	awaitRunFollowUps(b.m)
	lr, ok := b.m.rt.getLive(b.tenant, run)
	if !ok {
		t.Fatal("the session has no process")
	}

	data.away.Store(true)
	b.election.tell(store.LeadershipLost)
	b.m.terminateForKillSwitch(ctx, lr, "stop-1")
	select {
	case <-lr.finalizedCh:
	case <-time.After(testHangBound):
		t.Fatal("the session did not end")
	}
	if b.m.deferredSettlementCount() == 0 {
		t.Fatal("the end was told before its row was left to settle")
	}
	time.Sleep(100 * time.Millisecond) // the worker tries, and cannot
	data.away.Store(false)
	b.election.lead(3)

	waitFor(t, "the row to say that the session ended", func() bool { return b.row(run).String(colState) == stateStopped })
	if reason := b.row(run).String(colReason); !strings.HasPrefix(reason, endUnrecordedDetail) {
		t.Errorf("the reason is %q, want %q", reason, endUnrecordedDetail)
	}
	b.m.rt.approvalWG.Wait()
	if n := launchCount(b.runner.fakeRunner); n != 1 {
		t.Fatalf("%d launches, want the one the person asked for", n)
	}
	if _, err := b.m.resumeRun(ctx, b.tenant, run, actorU, actorKindU, ""); err != nil {
		t.Fatalf("a person cannot resume it: %v", err)
	}
	waitFor(t, "the session to go on", func() bool { return b.runsHere(run) })
	time.Sleep(100 * time.Millisecond) // the worker has nothing of the new launch
	if !b.runsHere(run) || b.m.deferredSettlementCount() != 0 {
		t.Fatalf("after the resume the session runs here: %v, %d rows still to settle", b.runsHere(run), b.m.deferredSettlementCount())
	}
}
