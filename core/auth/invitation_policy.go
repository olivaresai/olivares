// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// DefaultInviteTTLDays is how long an onboarding invitation stayed valid before it was a setting,
// and still is until one is saved.
const DefaultInviteTTLDays = 7

// MaxInviteTTLDays bounds the window: a link that stays valid longer than a month is a standing key.
const MaxInviteTTLDays = 30

// ErrInvitationPolicyInvalid means the invitation window is not 1 to 30 days. Mapped to 400.
var ErrInvitationPolicyInvalid = errors.New("auth: the invitation window must be between 1 and 30 days")

// InvitationPolicy is the deployment's invitations policy, part of the deployment settings document
// under "invitations": how long an invitation may sit unaccepted. It applies to invitations minted or
// resent after it is saved; one already sent keeps the expiry it was given.
type InvitationPolicy struct {
	TTLDays int `json:"ttl_days"`
}

// Validate refuses a window that is not 1 to MaxInviteTTLDays days.
func (p InvitationPolicy) Validate() error {
	if p.TTLDays < 1 || p.TTLDays > MaxInviteTTLDays {
		return ErrInvitationPolicyInvalid
	}
	return nil
}

// TTL is the window as a duration.
func (p InvitationPolicy) TTL() time.Duration { return time.Duration(p.TTLDays) * 24 * time.Hour }

// invitationPolicyIn reads the saved policy inside an auth transaction. No row, no policy and a stored
// window that is not valid all read as the default: a bad document never lengthens an invitation.
func invitationPolicyIn(ctx context.Context, as store.AuthScope) (InvitationPolicy, error) {
	_, _, doc, err := exposureDocument(ctx, as)
	if err != nil {
		return InvitationPolicy{}, err
	}
	policy := InvitationPolicy{TTLDays: DefaultInviteTTLDays}
	if raw, ok := doc["invitations"]; ok {
		var saved InvitationPolicy
		if json.Unmarshal(raw, &saved) == nil && saved.Validate() == nil {
			policy = saved
		}
	}
	return policy, nil
}

// InvitationPolicy reads the policy. Reading changes nothing.
func (a *Authenticator) InvitationPolicy(ctx context.Context) (InvitationPolicy, error) {
	var policy InvitationPolicy
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		var err error
		policy, err = invitationPolicyIn(ctx, as)
		return err
	})
	return policy, err
}

// SetInvitationPolicy saves the policy and audits it. The CALLER MUST have gated system
// administration and the configured step-up; a person with a session is the only writer.
func (a *Authenticator) SetInvitationPolicy(ctx context.Context, actor Principal, p InvitationPolicy) (InvitationPolicy, error) {
	if actor.Kind != KindUser || actor.CredID.IsZero() || actor.UserID.IsZero() {
		return InvitationPolicy{}, ErrUnauthenticated
	}
	if err := p.Validate(); err != nil {
		return InvitationPolicy{}, err
	}
	err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := LockDeploymentSettings(ctx, as); err != nil {
			return err
		}
		_, rows, doc, err := exposureDocument(ctx, as)
		if err != nil {
			return err
		}
		if doc["invitations"], err = json.Marshal(p); err != nil {
			return err
		}
		if err := writeDeploymentDocument(ctx, as, rows, doc); err != nil {
			return err
		}
		_, err = as.Audit().Append(ctx, model.AuditDraft{Actor: actor.Actor(), ActorKind: actor.ActorKind(), Action: "invitations.policy", TargetKind: "core.deployment_settings", Meta: map[string]any{"ttl_days": p.TTLDays}})
		return err
	})
	if err != nil {
		return InvitationPolicy{}, err
	}
	return p, nil
}
