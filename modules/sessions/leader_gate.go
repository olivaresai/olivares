// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// leaderGate says whether sessions, terminals and the short runs of a tool that only read its home
// may start on this server now. A server that leads in turn with others (takeover.go) keeps it
// closed except in its turn. The zero value is open: a server on its own never closes it.
type leaderGate struct {
	mu  sync.Mutex
	why error // the answer to a start while the gate is closed; nil is open
	// soon says that the gate opens by itself within seconds, so a start waits for it.
	soon    bool
	wait    time.Duration // how long; 0 is leaderGateWait
	changed chan struct{} // closed at the next change; nil while nobody waits for one
	// entered are the starts that passed the gate and whose process nobody else can find yet: it is
	// neither in the registry of live runs nor among the open terminals. A tool that only reads its
	// home is in neither at all.
	entered map[*gatedStart]struct{}
}

type gatedStart struct {
	run    string // liveKey, "" for what is no session
	cancel context.CancelFunc
}

// leaderGateWait is how long a start waits for a gate that opens by itself, well inside the API's
// 60 s write timeout.
const leaderGateWait = 10 * time.Second

// leaderGateStage names the gate in a launch refusal.
const leaderGateStage = "session launch"

// set opens the gate (nil) or closes it with the answer why.
func (g *leaderGate) set(why error, soon bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.why, g.soon = why, soon
	if g.changed != nil {
		close(g.changed)
		g.changed = nil
	}
}

// refusal is the answer to a start now: nil while the gate is open.
func (g *leaderGate) refusal() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.why
}

// pass is enter for a start that has written nothing yet, so that a refused one leaves nothing.
func (g *leaderGate) pass(ctx context.Context) error {
	_, left, err := g.enter(ctx, "")
	left()
	return err
}

// enter is a start's way in, just before it makes a process: it answers nil once the gate is open.
// The start goes on under the context it returns, which ends when another server takes over. Until
// left, or launched for its run, says that the process is where giveUp finds it, or that there is
// none, giveUp waits for it.
func (g *leaderGate) enter(ctx context.Context, run string) (_ context.Context, left func(), _ error) {
	none := func() {}
	g.mu.Lock()
	defer g.mu.Unlock()
	for deadline := time.Now().Add(cmp.Or(g.wait, leaderGateWait)); g.why != nil; {
		why, wait := g.why, time.Until(deadline)
		if !g.soon || wait <= 0 || ctx.Err() != nil {
			return ctx, none, why
		}
		if g.changed == nil {
			g.changed = make(chan struct{})
		}
		changed := g.changed
		g.mu.Unlock()
		timer := time.NewTimer(wait)
		select {
		case <-changed:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
		g.mu.Lock()
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &gatedStart{run: run, cancel: cancel}
	if g.entered == nil {
		g.entered = map[*gatedStart]struct{}{}
	}
	g.entered[s] = struct{}{}
	return ctx, func() {
		g.mu.Lock()
		delete(g.entered, s)
		g.mu.Unlock()
		cancel()
	}, nil
}

// launched says that run is in the registry of live runs now.
func (g *leaderGate) launched(run string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for s := range g.entered {
		if s.run == run {
			delete(g.entered, s)
		}
	}
}

// cancelStarts ends the context of every start that has entered.
func (g *leaderGate) cancelStarts() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for s := range g.entered {
		s.cancel()
	}
}

// starting is how many starts have entered and may still make a process nobody else can find.
func (g *leaderGate) starting() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.entered)
}

// takingOverErr refuses a start on the server that leads until it has taken over: it works again
// within seconds, and the answer says so (RetryAfter).
type takingOverErr struct{ *runErr }

func (e *takingOverErr) Unwrap() error { return e.runErr }

func takingOver(sentence string) error {
	return &takingOverErr{&runErr{http.StatusServiceUnavailable, sentence}}
}

// gateRefusal is the gate's own answer in err, for whoever would otherwise say in its place that a
// tool or a conversation failed: another server leads, or this one has not taken over yet. It is nil
// for any other error.
func gateRefusal(err error) error {
	var taking *takingOverErr
	switch {
	case errors.Is(err, store.ErrNotLeader):
		return store.ErrNotLeader
	case errors.As(err, &taking):
		return taking
	}
	return nil
}
