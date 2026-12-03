// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
)

// WorkOutboxClaimPolicy is consulted inside the claim transaction for every
// candidate that is otherwise ready. false skips the candidate without
// touching its row; an error aborts the drain as "could not look" so a policy
// that cannot decide never lets a gated effect through by accident.
type WorkOutboxClaimPolicy interface {
	AllowWorkOutboxClaim(context.Context, WorkOutboxCandidate) (bool, error)
}

// WorkOutboxCandidate is the payload-free projection of one claimable outbox
// row the policy sees before the claim transaction touches it.
type WorkOutboxCandidate struct {
	TenantID      model.TenantID
	WorkspaceID   model.ID
	EventID       model.ID
	AggregateKind string
	AggregateID   model.ID
	Sequence      int64
	Type          string
	Family        WorkEventFamily
}

// WorkEventFamily classifies a durable sessions event by the plane that owns
// its effect. The outbox aggregate kind alone cannot decide it: a handoff
// offer or a decision request is written against the work_item aggregate and
// is nevertheless a K3 communication effect, so the local pump classifies by
// the event type family before it decides whether a candidate may be claimed.
type WorkEventFamily string

const (
	// WorkEventFamilyWork is the K1/K2 kernel: items, leases, ownership,
	// dependencies, acceptance, recorded decisions and protocol bindings' work
	// facts. It recovers independently of K3 readiness.
	WorkEventFamilyWork WorkEventFamily = "work"
	// WorkEventFamilyCommunication is the K3 plane: messages, deliveries,
	// handoff carriers and decision requests, whatever aggregate carries them.
	WorkEventFamilyCommunication WorkEventFamily = "communication"
	// WorkEventFamilyProtocol is the K5 binding plane (protocol replies and
	// received peer messages). It is its own capability with its own gate.
	WorkEventFamilyProtocol WorkEventFamily = "protocol"
	// WorkEventFamilyUnknown is an event type no family claims. A policy must
	// treat it deny-closed; the pump logs it so a new writer cannot publish
	// under a family nobody classified.
	WorkEventFamilyUnknown WorkEventFamily = "unknown"
)

// WorkOutboxClaimPolicyFunc adapts a function to WorkOutboxClaimPolicy.
type WorkOutboxClaimPolicyFunc func(context.Context, WorkOutboxCandidate) (bool, error)

// AllowWorkOutboxClaim implements WorkOutboxClaimPolicy.
func (f WorkOutboxClaimPolicyFunc) AllowWorkOutboxClaim(
	ctx context.Context, candidate WorkOutboxCandidate,
) (bool, error) {
	return f(ctx, candidate)
}

// WorkOutboxEffectPolicy is the optional second boundary of a claim policy.
// The claim boundary runs inside the claim transaction; the effect boundary
// runs after that transaction committed and immediately before the sink is
// invoked, so an authority withdrawn between the two (a pump stopped, a
// leadership fence lost) still holds the effect. A refusal returns the claim
// to the outbox through the ordinary settlement path without a delivery
// attempt; an error is "could not look" and is treated the same way.
type WorkOutboxEffectPolicy interface {
	AllowWorkOutboxEffect(context.Context, WorkOutboxCandidate) (bool, error)
}
