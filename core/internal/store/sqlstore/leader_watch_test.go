// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// watched records what a watcher of e is told, with what the elector answered in that call.
type watched struct {
	told   []store.Leadership
	active []bool
}

func watch(e *pgElector) (*watched, func()) {
	w := &watched{}
	return w, e.WatchLeadership(func(now store.Leadership) {
		w.told = append(w.told, now)
		w.active = append(w.active, e.Active())
	})
}

func (w *watched) want(t *testing.T, when string, told ...store.Leadership) {
	t.Helper()
	if !slices.Equal(w.told, told) {
		t.Fatalf("%s: told %v, want %v", when, w.told, told)
	}
	for i, now := range w.told {
		if w.active[i] != (now == store.LeadershipHere) {
			t.Fatalf("%s: Active was %v when the watcher was told %v", when, w.active[i], now)
		}
	}
}

// A node that loses its lock session is told so once; that another node leads, only once that node
// has established its leadership; and that it leads itself, each time it does.
func TestElectorTellsItsWatchersWhoLeads(t *testing.T) {
	ctx := t.Context()
	shared := &sharedLock{}
	be := &fakeBackend{shared: shared}
	e := newTestElector(be)
	w, stop := watch(e)
	other, stopOther := watch(e)
	if err := e.Run(ctx); err != nil {
		t.Fatal(err)
	}
	w.want(t, "after the election", store.LeadershipHere)

	be.healthyErr, be.lockErr = errors.New("connection reset"), errors.New("no route to the database")
	e.tick(ctx)
	e.tick(ctx)
	w.want(t, "while the database is out of reach", store.LeadershipHere, store.LeadershipLost)

	// The database is back, but still holds the lock for this node's own dead session.
	be.healthyErr, be.lockErr = nil, nil
	rival := &fakeBackend{shared: shared}
	shared.heldBy = rival
	e.tick(ctx)
	w.want(t, "while its own dead session holds the lock", store.LeadershipHere, store.LeadershipLost)

	// The holder is another node after all, and it now leads.
	if _, err := rival.bumpEpoch(ctx); err != nil {
		t.Fatal(err)
	}
	e.tick(ctx)
	e.tick(ctx)
	w.want(t, "once another node leads", store.LeadershipHere, store.LeadershipLost, store.LeadershipElsewhere)

	stopOther()
	shared.heldBy = nil
	e.tick(ctx)
	w.want(t, "once it leads again", store.LeadershipHere, store.LeadershipLost, store.LeadershipElsewhere, store.LeadershipHere)
	other.want(t, "a watcher that stopped", store.LeadershipHere, store.LeadershipLost, store.LeadershipElsewhere)

	stop()
	if err := e.Resign(ctx); err != nil {
		t.Fatal(err)
	}
}

// A node that leads again is told whether another one led in between, however short that was: what
// it kept running while it could not tell depends on the answer. A node that cannot read the answer
// does not lead yet.
func TestElectorTellsWhetherAnotherNodeLedMeanwhile(t *testing.T) {
	lose := func(t *testing.T) (*sharedLock, *fakeBackend, *pgElector, *watched) {
		t.Helper()
		shared := &sharedLock{epoch: 4}
		be := &fakeBackend{shared: shared}
		e := newTestElector(be)
		w, _ := watch(e)
		if err := e.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Resign(context.Background()) })
		be.healthyErr = errors.New("connection reset")
		e.tick(t.Context())
		w.want(t, "after the loss", store.LeadershipHere, store.LeadershipLost)
		be.healthyErr = nil
		return shared, be, e, w
	}

	t.Run("nobody else", func(t *testing.T) {
		_, _, e, w := lose(t)
		e.tick(t.Context())
		w.want(t, "once it leads again", store.LeadershipHere, store.LeadershipLost, store.LeadershipHere)
	})

	t.Run("another node, already gone", func(t *testing.T) {
		shared, _, e, w := lose(t)
		if _, err := (&fakeBackend{shared: shared}).bumpEpoch(t.Context()); err != nil {
			t.Fatal(err)
		}
		e.tick(t.Context())
		w.want(t, "once it leads again",
			store.LeadershipHere, store.LeadershipLost, store.LeadershipElsewhere, store.LeadershipHere)
	})

	// The database fails over to a copy that lacks the last acquisition or the last two: the other
	// node's then gets the number of this node's, or a lower one.
	for _, lacks := range []uint64{1, 2} {
		t.Run(fmt.Sprintf("another node, on a copy that lacks %d", lacks), func(t *testing.T) {
			shared, _, e, w := lose(t)
			shared.epoch, shared.holder = shared.epoch-lacks, &fakeBackend{}
			if ep, err := (&fakeBackend{shared: shared}).bumpEpoch(t.Context()); err != nil || ep > e.Epoch() {
				t.Fatalf("the other node leads in epoch %d (%v), this one led in %d", ep, err, e.Epoch())
			}
			e.tick(t.Context())
			w.want(t, "once it leads again",
				store.LeadershipHere, store.LeadershipLost, store.LeadershipElsewhere, store.LeadershipHere)
		})
	}

	t.Run("its own acquisition, whose answer was lost", func(t *testing.T) {
		_, be, e, w := lose(t)
		if _, err := be.bumpEpoch(t.Context()); err != nil {
			t.Fatal(err)
		}
		e.tick(t.Context())
		w.want(t, "once it leads again", store.LeadershipHere, store.LeadershipLost, store.LeadershipHere)
	})

	t.Run("an answer it cannot read", func(t *testing.T) {
		shared, be, e, w := lose(t)
		be.readErr = errors.New("connection reset")
		e.tick(t.Context())
		w.want(t, "while it cannot tell", store.LeadershipHere, store.LeadershipLost)
		if e.IsLeader() || shared.heldBy != nil {
			t.Fatal("a node that cannot tell whether another one led leads, or keeps the lock")
		}
		be.readErr = nil
		e.tick(t.Context())
		w.want(t, "once it can", store.LeadershipHere, store.LeadershipLost, store.LeadershipHere)
	})
}

// A standby that never led has nothing to give up: it is told nothing until it leads.
func TestElectorTellsAStandbyOnlyThatItLeads(t *testing.T) {
	ctx := t.Context()
	shared := &sharedLock{heldBy: &fakeBackend{}, epoch: 4}
	e := newTestElector(&fakeBackend{shared: shared})
	w, _ := watch(e)
	if err := e.Run(ctx); err != nil {
		t.Fatal(err)
	}
	e.tick(ctx)
	w.want(t, "while another node leads")
	shared.heldBy = nil
	e.tick(ctx)
	w.want(t, "once it leads", store.LeadershipHere)
	if err := e.Resign(context.WithoutCancel(ctx)); err != nil {
		t.Fatal(err)
	}
	w.want(t, "after it resigned", store.LeadershipHere)
}
