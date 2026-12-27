// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pepkit

import (
	"context"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// CircuitBreaker tells whether the runtime circuit breaker of Olivares AI Business has
// suspended a subject: an agent, or a session no agent runs (auth.SuspensionSubject names
// both). It answers closed for a subject it does not know. nil is a server without one.
type CircuitBreaker interface {
	State(ctx context.Context, tenant model.TenantID, subject string) (CircuitBreakerState, error)
}

// CircuitBreakerGateCheck is the one question every gate asks before it lets the subject go
// on: a model call, a start, a message. It only reads and it only denies. Without a
// breaker, without a subject the server can name, or when the state cannot be read, the
// call passes: the emergency stop is the hard stop, and it is asked first.
func CircuitBreakerGateCheck(ctx context.Context, breaker CircuitBreaker, tenant model.TenantID, subject string) (denied bool, reason string) {
	if breaker == nil || subject == "" {
		return false, ""
	}
	st, err := breaker.State(ctx, tenant, subject)
	if err != nil || st.State != "open" {
		return false, ""
	}
	who := "this agent"
	if strings.HasPrefix(subject, auth.SuspendedSession) {
		who = "this session"
	}
	if st.ResetsAt == "" {
		return true, "the circuit breaker suspended " + who + " (rule " + st.RuleRef + "); an administrator can reset it"
	}
	return true, "the circuit breaker suspended " + who + " until " + st.ResetsAt + " (rule " + st.RuleRef + "); an administrator can reset it sooner"
}
