// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A credential that acts as an agent is good while the agent may act.
//
// The lifecycle admits an agent when its token is issued. An agent that is blocked,
// offboarded, left without its sponsor or given another one afterwards must stop with the
// credentials it already holds, so every path that rebuilds a principal from a stored token
// asks the lifecycle again: about the agent the token acts as, and about the agent of each
// token it was exchanged from, because a child token ends with its parent (RevokeToken).
//
// What only runs under an agent's name, a session that a person started as the agent, stops
// with the agent when somebody decided so. A block that the lifecycle set by itself stops its
// tool calls where the tenant asked for that (the hook policy), and ends nothing here.
//
// The question is asked once the auth view has closed. The lifecycle is another
// transaction and the embedded store has one connection: asked inside the view, it
// would wait for itself.

// maxExchangeDepth bounds the chain of exchanges behind one token, and so the reads that
// authenticating it costs. ExchangeToken issues no token past it.
const maxExchangeDepth = 32

// credentialAgent is an agent a credential acts as, or was obtained through.
type credentialAgent struct {
	tenant model.TenantID
	ref    string
	// registered says the credential was issued to the agent, which the lifecycle must know.
	// The reference a running session carries may be a name of its own.
	registered bool
	// sponsored says the agent's sponsor holds the credential: as its owner, or as the
	// person it acts for. Both are named by external_id. The person who launches a session
	// may be another, so a launch credential is not sponsored.
	sponsored      bool
	owner, actsFor string
}

// answers says whether what the lifecycle says of a is also the answer about b.
func (a credentialAgent) answers(b credentialAgent) bool {
	return a == b || (!b.sponsored && a.tenant == b.tenant && a.ref == b.ref && (a.registered || !b.registered))
}

// heldBy is who may be the sponsor of the agent, or nil when the credential says nothing of it.
func (a credentialAgent) heldBy() []string {
	if !a.sponsored {
		return nil
	}
	return []string{a.owner, a.actsFor}
}

// agentsBehindToken names the agents t acts as or was obtained through. It reads the
// tokens t was exchanged from and asks nothing of the lifecycle (agentsMayAct does).
func agentsBehindToken(ctx context.Context, as store.AuthScope, t model.APIToken) ([]credentialAgent, error) {
	var agents []credentialAgent
	for depth := 0; ; depth++ {
		if t.AgentRef != "" {
			agent := credentialAgent{
				tenant: t.BoundTenantID, ref: t.AgentRef,
				registered: t.Purpose == "" || t.Purpose == AgentLaunchCredentialPurpose,
				sponsored:  t.Purpose == "",
			}
			if agent.sponsored {
				var err error
				if agent.owner, err = externalIDOf(ctx, as, t.UserID); err != nil {
					return nil, err
				}
				if agent.actsFor, err = externalIDOf(ctx, as, t.ActAsUserID); err != nil {
					return nil, err
				}
			}
			agents = append(agents, agent)
		}
		if t.ParentTokenID.IsZero() {
			return agents, nil
		}
		if depth == maxExchangeDepth {
			return nil, ErrUnauthenticated
		}
		parent, err := as.Tokens().Get(ctx, t.ParentTokenID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrUnauthenticated
		}
		if err != nil {
			return nil, err
		}
		t = parent
	}
}

// stoppedAgentError refuses a credential because the agent behind it may no longer act. It
// names the agent, and why, for the record of what ended and for the agent's own tool; a caller
// of the API learns only that it is refused.
type stoppedAgentError struct{ ref, why string }

func (e *stoppedAgentError) Error() string { return "auth: agent " + e.ref + " " + e.why }
func (e *stoppedAgentError) Unwrap() error { return ErrUnauthenticated }

// StoppedAgent names the agent that err refused a credential for, and why the agent may no
// longer act, in words that follow its name. Both are "" for any other refusal.
func StoppedAgent(err error) (ref, why string) {
	var stopped *stoppedAgentError
	if errors.As(err, &stopped) {
		return stopped.ref, stopped.why
	}
	return "", ""
}

// accessLostBy names whose access err ended: the agent a session ran as, or was launched
// by, with why that agent may no longer act, and otherwise user.
func accessLostBy(err error, user string) string {
	if ref, why := StoppedAgent(err); why != "" {
		return "agent " + ref + ", which " + why
	}
	return user
}

// agentsMayAct refuses a credential when an agent behind it may no longer act. A lifecycle
// that could not be read says nothing about the credential: the request is refused as an
// outage, never as a bad credential, and nothing that is running ends on it.
func (a *Authenticator) agentsMayAct(ctx context.Context, agents []credentialAgent) error {
	for i, agent := range agents {
		if agent.ref == "" || slices.ContainsFunc(agents[:i], func(e credentialAgent) bool { return e.answers(agent) }) {
			continue
		}
		if a.agentChecker == nil {
			if agent.registered {
				return fmt.Errorf("%w: no agent lifecycle is wired", store.ErrStoreUnavailable)
			}
			continue
		}
		why, err := a.agentStoppedFor(ctx, agent)
		if err != nil {
			return fmt.Errorf("%w: read the standing of the credential's agent: %w", store.ErrStoreUnavailable, err)
		}
		if why != "" {
			return &stoppedAgentError{ref: agent.ref, why: why}
		}
	}
	return nil
}

// agentStoppedFor asks the lifecycle why agent may no longer act for its credential.
func (a *Authenticator) agentStoppedFor(ctx context.Context, agent credentialAgent) (string, error) {
	if !agent.registered {
		return a.agentChecker.AgentStopped(ctx, agent.tenant, agent.ref)
	}
	registered, why, err := a.agentChecker.AgentStanding(ctx, agent.tenant, agent.ref, agent.heldBy())
	if err == nil && !registered && why == "" {
		why = "is not registered"
	}
	return why, err
}

// registeredAgentOf is the registered agent p acts as in tenant, or "" for a principal that
// acts as none. What p issues is bound to it: a token of the agent that named no agent would
// outlive the agent.
func (a *Authenticator) registeredAgentOf(ctx context.Context, p Principal, tenant model.TenantID) (string, error) {
	if p.AgentIdentity == "" || a.agentChecker == nil {
		return "", nil
	}
	registered, stopped, err := a.agentChecker.AgentStanding(ctx, tenant, p.AgentIdentity, nil)
	switch {
	case err != nil:
		return "", fmt.Errorf("%w: read the standing of the caller's agent: %w", store.ErrStoreUnavailable, err)
	case stopped != "":
		return "", ErrUnauthenticated
	case !registered:
		return "", nil
	}
	return p.AgentIdentity, nil
}

// checkAgentSponsor says why user may not hold a credential that acts as agentRef, in words
// that follow the agent's name, and "" for the agent's human sponsor while the agent may act.
// The sponsor is matched by the external_id of the account: the SCIM externalId, or the id a
// sign-in with the identity provider stored. An error means that nobody could look.
func (a *Authenticator) checkAgentSponsor(ctx context.Context, tenant model.TenantID, agentRef string, user model.ID) (why string, err error) {
	if a.agentChecker == nil {
		return "", fmt.Errorf("%w: no agent lifecycle is wired", store.ErrStoreUnavailable)
	}
	account, err := a.resolveUserExternalID(ctx, user, tenant)
	if err != nil {
		return "", fmt.Errorf("%w: read the account that asks to act as an agent: %w", store.ErrStoreUnavailable, err)
	}
	why, err = a.agentStoppedFor(ctx, credentialAgent{tenant: tenant, ref: agentRef, registered: true, sponsored: true, owner: account})
	switch {
	case err != nil:
		return "", fmt.Errorf("%w: read the standing of the agent to act as: %w", store.ErrStoreUnavailable, err)
	case why == AgentOfAnotherSponsor && account == "":
		why += ": a sponsor is matched by the external id of the account, and this account has none"
	case why == AgentOfAnotherSponsor:
		why += ": a sponsor is matched by the external id of the account, and this account has another"
	}
	return why, nil
}
