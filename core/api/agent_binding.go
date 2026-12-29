// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// agentBindingPermission is what binding an agent to an identity asks beyond agent:write: the
// permission of the governance module's bind and unbind routes. A block on an identity holds
// for the agents bound to it, so who edits an agent must not decide which identity that is.
const agentBindingPermission = auth.Permission("governance:identity:admin")

// applyBinding writes the two fields that say which identity speaks for an agent. An update
// that leaves out identity_id (or sends null) keeps the binding; an empty one removes it. An
// update of an agent that has an identity, or gets one, and leaves out external_id keeps that
// too: enforcement finds the agent, and through it the identity, by its external id. An agent
// in a group keeps it too, for the same reason (handleUpdateAgent). Any other agent loses an
// external_id that is left out, as it always has.
func (in AgentInput) applyBinding(a *model.Agent) {
	was := a.IdentityID
	if in.IdentityID != nil {
		a.IdentityID = model.ID(*in.IdentityID)
	}
	switch {
	case in.ExternalID != nil:
		a.ExternalID = *in.ExternalID
	case was.IsZero() && a.IdentityID.IsZero():
		a.ExternalID = ""
	}
}

// rebinds reports whether in changes which identity speaks for a (agentBindingRecord). Of a
// new agent, the zero one, it says whether in binds it.
func (in AgentInput) rebinds(a model.Agent) bool {
	after := a
	in.applyBinding(&after)
	return agentBindingRecord(a, after) != nil
}

// agentIsGrouped reports whether agent is in an agent group.
func agentIsGrouped(ctx context.Context, sc store.Scope, agent model.ID) (bool, error) {
	rows, _, err := sc.AgentGroupMembers().List(ctx, model.Query{
		Filters: []model.Filter{{Column: "agent_id", Op: model.OpEq, Value: agent.String()}}, Limit: 1,
	})
	return len(rows) > 0, err
}

// mayBindAgent asks the engine the question the governance bind and unbind routes ask, and
// gives their answer to who is confined to a department: identities are the organization's, so
// such a person binds no agent, one of their own department included, whatever their role.
func (s *Server) mayBindAgent(ctx context.Context, p auth.Principal, tenant model.TenantID) bool {
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		return false
	}
	return s.Admits(ctx, auth.Request{Principal: p, Tenant: tenant,
		Permission: agentBindingPermission, Resource: auth.ResourceFor(agentBindingPermission)})
}

// agentBindingRecord is what the audit entry of a write names when the write changed which
// identity speaks for the agent: the identity it is bound to or, while it is bound, the
// external id it is found by. It is nil when neither changed. The external id itself stays out
// of the record: it is the source system's name for the agent.
func agentBindingRecord(before, after model.Agent) map[string]any {
	renamed := !before.IdentityID.IsZero() && before.ExternalID != after.ExternalID
	if before.IdentityID == after.IdentityID && !renamed {
		return nil
	}
	meta := map[string]any{"identity_from": idOrEmpty(before.IdentityID), "identity_to": idOrEmpty(after.IdentityID)}
	if renamed {
		meta["external_id_changed"] = true
	}
	return meta
}

// agentBindingRefusal refuses a change of an agent's identity to a caller who may edit the
// agent but not bind it. Status and code are 403 forbidden.
type agentBindingRefusal struct{}

func (agentBindingRefusal) Error() string {
	return `An administrator binds an agent to an identity: setting, changing or removing an agent's identity, or changing the external ID of an agent that has one, needs the "governance:identity:admin" permission for the whole organization, not for one department (built-in roles: admin and above). You can still edit the rest of the agent.`
}

func (e agentBindingRefusal) ClientMessage() string { return e.Error() }

func (agentBindingRefusal) Unwrap() error { return errForbidden }

var errAgentBinding error = agentBindingRefusal{}

// agentReboundMeanwhile refuses a write that would change the identity of an agent whose
// binding changed after the caller's right to do so was asked. Status and code are 409 conflict.
type agentReboundMeanwhile struct{}

func (agentReboundMeanwhile) Error() string {
	return "The identity or the external ID of the agent changed while this change was made: read it again and repeat the change."
}

func (e agentReboundMeanwhile) ClientMessage() string { return e.Error() }

func (agentReboundMeanwhile) Unwrap() error { return store.ErrConflict }
