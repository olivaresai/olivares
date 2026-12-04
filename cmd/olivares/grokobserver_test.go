// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/grok/session"
	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk/event"
)

// The OBSERVER is the wire, and until today nothing tested it — neither Grok's nor Codex's. The
// module `connectors/grok/session/observations.go` has seven tests and all of them look at the FUNCTIONS:
// none looks at whether the observer CALLS them. They are different things, and the difference is that of my own
// note: something wired can be green and publish nothing.
//
// What this test pins is that all THREE gates reach the bus. `modules/sessions` folds the edge of
// origin «session» and the lifecycle and refusal findings; if the observer emitted only
// one, the decider would keep deciding correctly and the session would exist halfway in the live view — which
// for a governance plane is almost the same as not governing.
func TestGrokObserverPublishesAllThreeGates(t *testing.T) {
	bus := eventbus.NewInProc(eventbus.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Cleanup(func() { _ = bus.Close() })

	var mu sync.Mutex
	var seen []event.Event
	if _, err := bus.Subscribe(nil, func(_ context.Context, e event.Event) error {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, e)
		return nil
	}); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	eng := &engine{bus: bus}
	obs := grokObserver(eng, model.TenantID("t-grok"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	at := time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)

	// ⛔ SEVERAL CASES ARE NEEDED, and this is the fix for a hole this very test had: with
	// a single denied PreToolUse, removing the LIFECYCLE emission broke nothing — because
	// `LifecycleFinding` only fires on SessionStart/SessionEnd and my case NEVER opened it. The
	// expected number is derived by the module's own test (so it does not age), and that same
	// derivation made it blind to the gate its input did not touch. A surviving mutant.
	cases := []struct {
		name string
		req  session.Request
		dec  session.Decision
	}{
		{"session start", session.Request{
			Event: session.EventSessionStart, ExternalSessionID: "grok-uuid",
			PermissionMode: "bypassPermissions", At: at,
		}, session.Decision{Verdict: session.VerdictAllow, SessionSID: "sid-1"}},
		{"denied and enforced call", session.Request{
			Event: session.EventPreToolUse, ExternalSessionID: "grok-uuid", Tool: "Bash",
			ResourceRef: "Bash", PermissionMode: "bypassPermissions", At: at,
		}, session.Decision{Verdict: session.VerdictDeny, Enforced: true, SessionSID: "sid-1", Reason: "rule"}},
	}

	// How many gates EACH case MUST open, asked of the module and not of my memory.
	opened := map[string]int{}
	total := 0
	for _, c := range cases {
		if _, ok := session.EdgeFor(c.req, c.dec); ok {
			opened["edge"]++
			total++
		}
		if _, ok := session.LifecycleFinding(c.req, c.dec); ok {
			opened["lifecycle"]++
			total++
		}
		if _, ok := session.DenyFinding(c.req, c.dec); ok {
			opened["refusal"]++
			total++
		}
	}

	// ⭐ THE TEST'S OWN POSITIVE CONTROL: if a gate is not exercised EVEN ONCE, this test cannot
	// see the observer stop emitting it. Without this guard the hole silently comes back
	// the next time someone changes a case.
	for _, gate := range []string{"edge", "lifecycle", "refusal"} {
		if opened[gate] == 0 {
			t.Fatalf("no case opens the gate %q: this test could not see the observer "+
				"stop publishing it — add a case that triggers it", gate)
		}
	}

	for _, c := range cases {
		obs(c.req, c.dec)
	}

	waitForEvents(t, &mu, &seen, total)
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != total {
		t.Fatalf("the module opens %d gate(s) (edge=%d lifecycle=%d refusal=%d) and %d reached the bus: "+
			"the observer publishes too little", total, opened["edge"], opened["lifecycle"],
			opened["refusal"], len(seen))
	}
	for _, e := range seen {
		if e.Tenant != "t-grok" {
			t.Fatalf("an observation came out with tenant %q: the live view would fold it somewhere else", e.Tenant)
		}
	}
}

// And a dead bus CANNOT change the verdict: by the time the observer runs, the decision is already
// made and anchored. Losing the row is a visible gap; delaying the agent would be worse.
func TestGrokObserverSurvivesADeadBus(t *testing.T) {
	bus := eventbus.NewInProc(eventbus.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	_ = bus.Close()
	eng := &engine{bus: bus}
	obs := grokObserver(eng, model.TenantID("t-grok"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := session.Request{
		Event: session.EventPreToolUse, ExternalSessionID: "grok-uuid", Tool: "Bash",
		ResourceRef: "Bash", At: time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC),
	}
	obs(req, session.Decision{Verdict: session.VerdictDeny, Enforced: true, SessionSID: "sid-1"})
	// does not blow up, and there is nothing to assert except that we come back alive
}

// And without an engine either: `grok-hook` can run on a node with no plane, and there observing is impossible
// — but that CANNOT bring down the decision.
func TestGrokObserverWithoutEngine(t *testing.T) {
	obs := grokObserver(nil, model.TenantID("t-grok"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	obs(session.Request{Event: session.EventPreToolUse, ExternalSessionID: "x", At: time.Now()},
		session.Decision{Verdict: session.VerdictAllow, SessionSID: "sid"})
}

func waitForEvents(t *testing.T, mu *sync.Mutex, seen *[]event.Event, n int) {
	t.Helper()
	// Bus delivery is asynchronous: without waiting this would measure the machine's speed.
	for i := 0; i < 200; i++ {
		mu.Lock()
		have := len(*seen)
		mu.Unlock()
		if have >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}
