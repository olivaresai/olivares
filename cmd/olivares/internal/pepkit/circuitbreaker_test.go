// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pepkit

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// statedBreaker answers one state for everybody.
type statedBreaker struct {
	state CircuitBreakerState
	err   error
}

func (b statedBreaker) State(context.Context, model.TenantID, string) (CircuitBreakerState, error) {
	return b.state, b.err
}

// Only an open breaker of a subject the server can name refuses, and its reason says who is
// suspended, until when and by which rule. Everything else lets the call go on.
func TestCircuitBreakerGateCheckRefusesOnlyASuspendedSubject(t *testing.T) {
	open := CircuitBreakerState{State: "open", RuleRef: "rule-7", ResetsAt: "2026-12-23T10:00:00Z"}
	untimed := CircuitBreakerState{State: "open", RuleRef: "rule-7"}
	for name, tc := range map[string]struct {
		breaker CircuitBreaker
		subject string
		reason  string
	}{
		"a suspended agent":   {statedBreaker{state: open}, "billing-bot", "the circuit breaker suspended this agent until 2026-12-23T10:00:00Z (rule rule-7); an administrator can reset it sooner"},
		"a suspended session": {statedBreaker{state: open}, "session:osn_1", "the circuit breaker suspended this session until 2026-12-23T10:00:00Z (rule rule-7); an administrator can reset it sooner"},
		"with no end":         {statedBreaker{state: untimed}, "billing-bot", "the circuit breaker suspended this agent (rule rule-7); an administrator can reset it"},
		"a closed breaker":    {statedBreaker{state: CircuitBreakerState{State: "closed"}}, "billing-bot", ""},
		"a trial after it":    {statedBreaker{state: CircuitBreakerState{State: "half_open", RuleRef: "rule-7"}}, "billing-bot", ""},
		"nobody to name":      {statedBreaker{state: open}, "", ""},
		"an unreadable state": {statedBreaker{state: open, err: errors.New("the store is down")}, "billing-bot", ""},
		"no breaker":          {nil, "billing-bot", ""},
	} {
		t.Run(name, func(t *testing.T) {
			denied, reason := CircuitBreakerGateCheck(t.Context(), tc.breaker, model.TenantID("acme"), tc.subject)
			if denied != (tc.reason != "") || reason != tc.reason {
				t.Fatalf("denied = %v %q, want %q", denied, reason, tc.reason)
			}
		})
	}
}
