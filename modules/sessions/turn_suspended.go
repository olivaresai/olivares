// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/model"
)

// TurnSuspended answers why the circuit breaker holds a running session, or empty when it
// does not: the agent that runs the session answers for it, and the session for itself when
// no agent does.
type TurnSuspended func(ctx context.Context, tenant model.TenantID, agentRef, sessionRef string) (reason string)

// refuseSuspended refuses an instruction to a session the circuit breaker suspended. It
// holds and writes nothing, so it goes after the rights and before the money of a turn.
func (m *Module) refuseSuspended(ctx context.Context, tenant model.TenantID, rec model.Record) error {
	if m.rt.Suspended == nil {
		return nil
	}
	reason := m.rt.Suspended(ctx, tenant, rec.String(colRunAgentRef), rec.String(colRunClaimSID))
	if reason == "" {
		return nil
	}
	return &turnRefusedErr{&runErr{http.StatusForbidden, "message not sent: " + reason}, reason}
}

// refuseSuspendedResume refuses to resume a session while the circuit breaker holds the agent
// that last ran it or, when an agent resumes it, the session itself. The launch gate asks only
// about who resumes: with that answer alone a person takes over the session of a suspended
// agent, and an agent the suspended session of a person. resumer is the agent that resumes, and
// empty for a person, about whose session the gate asks. It goes before the reservation, which
// writes the resumer as the run's agent.
func (m *Module) refuseSuspendedResume(ctx context.Context, tenant model.TenantID, rec model.Record, resumer string) error {
	if m.rt.Suspended == nil {
		return nil
	}
	reason := m.rt.Suspended(ctx, tenant, rec.String(colRunAgentRef), "")
	if reason == "" && resumer != "" {
		reason = m.rt.Suspended(ctx, tenant, "", rec.String(colRunClaimSID))
	}
	if reason == "" {
		return nil
	}
	return forbiddenErr("launch denied: " + reason)
}
