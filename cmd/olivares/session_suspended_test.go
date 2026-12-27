// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"sync"
	"testing"

	coreadmission "github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/sdk/event"
)

// suspendingBreaker is a circuit breaker that holds the subjects a test names.
type suspendingBreaker struct {
	err error

	mu    sync.Mutex
	holds map[string]bool
	asked []string
}

func (b *suspendingBreaker) hold(subject string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.holds[subject] = true
}

func (b *suspendingBreaker) State(_ context.Context, _ model.TenantID, subject string) (circuitBreakerState, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, subject)
	if b.holds[subject] {
		return circuitBreakerState{State: "open", RuleRef: "rule-7"}, b.err
	}
	return circuitBreakerState{State: "closed"}, b.err
}

func (b *suspendingBreaker) OnFinding(context.Context, event.Event) error { return nil }

const (
	agentSuspended   = "the circuit breaker suspended this agent (rule rule-7); an administrator can reset it"
	sessionSuspended = "the circuit breaker suspended this session (rule rule-7); an administrator can reset it"
)

func newSuspendingBreaker(err error) *suspendingBreaker {
	return &suspendingBreaker{holds: map[string]bool{"billing-bot": true, "session:osn_held": true}, err: err}
}

// An agent the circuit breaker suspended starts nothing and a session it suspended does not
// resume, and neither holds money first. Everybody else goes on, and so does everybody while the
// breaker's state cannot be read.
func TestSessionLaunchGate_RefusesWhomTheCircuitBreakerSuspended(t *testing.T) {
	for name, tc := range map[string]struct {
		agent, session string
		err            error
		reason         string
	}{
		"a suspended agent":                {agent: "billing-bot", session: "osn_new", reason: agentSuspended},
		"another agent":                    {agent: "payroll-bot", session: "osn_new"},
		"a suspended session that resumes": {session: "osn_held", reason: sessionSuspended},
		"a new session of the same person": {session: "osn_new"},
		"a state that cannot be read":      {agent: "billing-bot", session: "osn_new", err: errors.New("the store is down")},
	} {
		t.Run(name, func(t *testing.T) {
			budget := &spyProberBudget{fakeBudget: fakeBudget{chk: coreadmission.BudgetCheck{Allowed: true}}, hasTargets: true}
			g := &sessionLaunchGate{fin: budget, suspended: suspendedBy(newSuspendingBreaker(tc.err)), log: discardLog()}
			dec, err := g.Authorize(t.Context(), "t1", sessions.LaunchIntent{
				Transport: sessions.TransportStreamJSON, PermissionMode: "default", AgentRef: tc.agent, ClaimSID: tc.session,
			})
			if err != nil || dec.Allowed != (tc.reason == "") || !dec.Allowed && dec.Reason != tc.reason {
				t.Fatalf("decision = %+v, %v; want the refusal %q", dec, err, tc.reason)
			}
			if held := len(budget.reserveReqs) > 0; held != dec.Allowed {
				t.Fatalf("held money = %v for a launch allowed = %v", held, dec.Allowed)
			}
		})
	}
}

// A scheduled start without its approved period is refused for that: the rights come before the
// question of who is suspended.
func TestSessionLaunchGate_AsksTheCircuitBreakerAfterTheRights(t *testing.T) {
	breaker := newSuspendingBreaker(nil)
	g := &sessionLaunchGate{suspended: suspendedBy(breaker), log: discardLog()}
	dec, err := g.Authorize(t.Context(), "t1", sessions.LaunchIntent{
		Transport: sessions.TransportStreamJSON, PermissionMode: "default", AgentRef: "billing-bot", ClaimSID: "osn_new", Schedule: &sessions.ScheduledLaunch{},
	})
	if err != nil || dec.Allowed || dec.Reason == agentSuspended || len(breaker.asked) != 0 {
		t.Fatalf("decision = %+v, %v, breaker asked about %v; want the missing approval alone", dec, err, breaker.asked)
	}
}

// The wiring hands the engine's breaker to the running sessions, and a server without one suspends
// nobody.
func TestSessionGovernanceAsksTheEnginesCircuitBreaker(t *testing.T) {
	for _, tc := range []struct {
		breaker              circuitBreakerEngine
		agent, session, want string
	}{
		{newSuspendingBreaker(nil), "billing-bot", "osn_1", agentSuspended},
		{newSuspendingBreaker(nil), "", "osn_held", sessionSuspended},
		{newSuspendingBreaker(nil), "", "osn_1", ""},
		{nil, "billing-bot", "osn_held", ""},
	} {
		set := announceFixture()
		set.circuitBreaker = tc.breaker
		wireSessionGovernance(set, nil, nil, nil, func(string) string { return "" }, discardLog())
		if got := set.sessions.Suspended(t.Context(), "t1", tc.agent, tc.session); got != tc.want {
			t.Errorf("breaker %T: Suspended(%q, %q) = %q, want %q", tc.breaker, tc.agent, tc.session, got, tc.want)
		}
	}
}
