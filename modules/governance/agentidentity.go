// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/connectors/identitysource"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Agent identity event types.
const (
	evtAgentRegistered     = "agent_registered"      //nolint:unused // used by enterprise overlay source-overlay/modules/governance/agentidentity_enterprise.go
	evtAgentSponsorChanged = "agent_sponsor_changed" //nolint:unused // used by enterprise overlay source-overlay/modules/governance/nhilifecycle_handlers.go
)

// ErrAgentRequiresSponsor is returned when an agent identity is registered or
// updated without a human sponsor (deny-closed — an agent without a sponsor IS
// the gap this product exists to close).
var ErrAgentRequiresSponsor = errors.New("governance: agent identity requires a human sponsor (deny-closed)")

// errAgentLifecycleUnavailable is the answer of a module that has no store to read: nothing
// is known about the agent, so its callers refuse.
var errAgentLifecycleUnavailable = errors.New("governance: agent lifecycle is unavailable")

// AgentRegistration is the input for registering an agent identity.
type AgentRegistration struct {
	IdentityRef string `json:"identity_ref"`
	Source      string `json:"source"`
	SponsorRef  string `json:"sponsor_ref"`
	Criticality string `json:"criticality,omitempty"`
}

// CheckAgentForExchange validates that the named agent is eligible for a
// token-exchange delegation (agent-OBO). It satisfies the auth.AgentLifecycleChecker
// interface (defined in core/auth) and is wired by the composition root.
//
// Returns nil iff the agent is registered in the NHI lifecycle store with kind=agent, nothing
// stops it (AgentStanding), and its sponsor_ref is sponsorRef (the exchange subject's
// externalId): what a credential is refused for when it is used is refused when it is asked for.
func (m *Module) CheckAgentForExchange(ctx context.Context, tenant model.TenantID, agentRef, sponsorRef string) error {
	registered, stopped, err := m.AgentStanding(ctx, tenant, agentRef, []string{sponsorRef})
	switch {
	case err != nil:
		return err
	case stopped != "":
		return fmt.Errorf("agent %q %s", agentRef, stopped)
	case !registered:
		return fmt.Errorf("agent %q not found or not registered as an agent identity", agentRef)
	}
	return nil
}

// AgentStanding reads what the lifecycle says of agentRef now, for a credential that was
// issued to it: registered, it is an agent identity; stopped, why it may no longer act. What
// stops the agent for everybody stops it here (AgentStopped). So does a block of its own
// lifecycle row, the loss of its sponsor, and a credential made for nobody of heldBy who is
// that sponsor. It satisfies auth.AgentLifecycleChecker.
func (m *Module) AgentStanding(ctx context.Context, tenant model.TenantID, agentRef string, heldBy []string) (registered bool, stopped string, err error) {
	own, bound, err := m.agentLifecycle(ctx, tenant, agentRef)
	if err != nil {
		return false, "", err
	}
	registered = own != nil && own.String(colNHIKind) == NHIKindAgent
	switch stopped = agentStop(own, bound); {
	case stopped != "" || !registered:
	case isBlocked(own):
		stopped = "is blocked by enforcement policy"
	case own.Bool(colNHIOrphaned):
		stopped = "is orphaned (sponsor disabled or missing)"
	case heldBy != nil:
		theirs, err := m.sponsoredBy(ctx, tenant, own.String(colNHISponsorRef), heldBy)
		if err != nil {
			return false, "", err
		}
		if !theirs {
			stopped = auth.AgentOfAnotherSponsor
		}
	}
	return registered, stopped, nil
}

// sponsoredBy says whether one of people, named by the external_id of their account, is the
// person the roster knows as sponsor.
func (m *Module) sponsoredBy(ctx context.Context, tenant model.TenantID, sponsor string, people []string) (theirs bool, err error) {
	if sponsor == "" || slices.Contains(people, sponsor) {
		return sponsor != "", nil
	}
	err = engineAuthorityView{m.data}.View(ctx, tenant, func(sc store.Scope) error {
		person, _, err := exactWorkSponsorIdentity(ctx, sc, sponsor)
		theirs = slices.ContainsFunc(accountRefs(person), func(ref string) bool { return slices.Contains(people, ref) })
		return err
	})
	return theirs, err
}

// accountRefs are the external ids that the account of a roster person may carry when the
// directory names the person otherwise (identitysource.AttrAccountRefs).
func accountRefs(person model.Identity) []string {
	refs, _ := person.Metadata["attr_"+identitysource.AttrAccountRefs].(string)
	return strings.Fields(refs)
}

// AgentEligibleForWork reports whether identityRef is an active first-class
// agent identity whose human sponsor is still live. It is the narrow read seam
// used by composition roots that need lifecycle eligibility without importing
// governance records or their private column vocabulary.
//
// A negative answer is authoritative (missing lifecycle row, non-agent row,
// orphaned/blocked/offboarded agent, or an absent/non-human/disabled sponsor
// or unknown sponsor account state).
// An error means the lifecycle or roster could not be read, so callers can fail
// closed without misreporting an outage as an ineligible participant.
func (m *Module) AgentEligibleForWork(ctx context.Context, tenant model.TenantID, identityRef string) (eligible bool, err error) {
	if m == nil || m.data == nil {
		return false, errAgentLifecycleUnavailable
	}
	identityRef = strings.TrimSpace(identityRef)
	if identityRef == "" {
		return false, nil
	}
	err = m.data.View(ctx, tenant, func(sc store.Scope) error {
		var inner error
		eligible, inner = agentEligibleForWorkInScope(ctx, sc, identityRef)
		return inner
	})
	return eligible, err
}

// AgentWorkAuthorityFactsInScope observes the exact lifecycle and sponsor rows behind
// a positive work-eligibility decision. The composition root adds core identity
// and agent facts, hashes the opaque set, and later asks the store to pin their
// versions on the WorkItem transaction. No governance row vocabulary crosses
// into sessions.
func (m *Module) AgentWorkAuthorityFactsInScope(
	ctx context.Context,
	sc store.Scope,
	identityRef string,
) (bool, []store.AuthorizationFactRef, error) {
	if m == nil || sc == nil {
		return false, nil, errors.New("governance: agent lifecycle scope is unavailable")
	}
	return agentWorkAuthorityFactsInScope(ctx, sc, strings.TrimSpace(identityRef))
}

func agentEligibleForWorkInScope(
	ctx context.Context,
	sc store.Scope,
	identityRef string,
) (bool, error) {
	eligible, _, err := agentWorkAuthorityFactsInScope(ctx, sc, identityRef)
	return eligible, err
}

func agentWorkAuthorityFactsInScope(
	ctx context.Context,
	sc store.Scope,
	identityRef string,
) (bool, []store.AuthorizationFactRef, error) {
	if identityRef == "" {
		return false, nil, nil
	}
	repo, err := sc.Ext(nhiLifecycleKind)
	if err != nil {
		return false, nil, err
	}
	rec, found, err := findOne(ctx, repo, eq(colNHIIdentityRef, identityRef))
	if err != nil || !found {
		return false, nil, err
	}
	if rec.String(colNHIIdentityRef) != identityRef || rec.String(colNHIKind) != NHIKindAgent {
		return false, nil, nil
	}
	sponsorRef := strings.TrimSpace(rec.String(colNHISponsorRef))
	if sponsorRef == "" {
		return false, nil, nil
	}
	sponsor, found, err := exactWorkSponsorIdentity(ctx, sc, sponsorRef)
	if err != nil || !found {
		return false, nil, err
	}
	if rec.String(colNHIKind) != NHIKindAgent || rec.Bool(colNHIOrphaned) || isBlocked(rec) || isRetired(rec) {
		return false, nil, nil
	}
	if sponsor.ExternalID != sponsorRef {
		return false, nil, nil
	}
	principalType, _ := sponsor.Metadata["principal_type"].(string)
	disabled, reported := sponsor.Metadata["disabled"].(bool)
	if principalType != "human" || !reported || disabled {
		return false, nil, nil
	}
	return true, []store.AuthorizationFactRef{
		{Kind: "core.identity", ID: sponsor.ID, Version: sponsor.Version},
		{Kind: nhiLifecycleKind, ID: model.ID(rec.String(model.ColID)), Version: rec.Int(model.ColVersion)},
	}, nil
}

// exactWorkSponsorIdentity is deliberately narrower than
// identityByExternalID. The latter tolerates duplicates because its callers are
// idempotent roster UPSERTs. A sponsor is an authorization subject, so choosing
// either of two rows would assign accountability arbitrarily.
func exactWorkSponsorIdentity(
	ctx context.Context,
	sc store.Scope,
	ref string,
) (model.Identity, bool, error) {
	list, _, err := sc.Identities().List(ctx, model.Query{
		Filters: []model.Filter{eq("external_id", ref)}, Limit: 2,
	})
	if err != nil {
		return model.Identity{}, false, err
	}
	if len(list) != 1 {
		return model.Identity{}, false, nil
	}
	return list[0], true, nil
}
