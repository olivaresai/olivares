// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The unsaved step-up default (release gate J2: «Marta changes Ivan's role in
// the portal (step-up asked)»).
//
// While the operator never saved an administrative step-up policy, the
// deployment's policy is StepUpNone (AdminStepUp, CurrentStepUp), and every
// step-up gate answers from it as it always did: terminal, SFTP, session
// pairing, approvals, provider keys, secrets and the rest. Only the
// administrative actions the gate names ask more, through AdminChangeStepUp:
//
//   - a role change, also through a group (its role, the people in it) or a
//     grant that administers, a member's removal, an invitation's creation,
//     regeneration or revocation, a change of the step-up policy itself, and
//     adding or deleting a passkey (passkeyChangeSatisfied);
//   - an API token that administers, by its role (AdministrativeToken) or by a
//     grant made to its owner (Authorizer.GrantsAdminister), issued, rotated or
//     exchanged for: it acts from then on with no person to ask;
//   - of an administrator (an owner or admin of an organization, or a
//     superadmin), and only one who holds a passkey usable at the address the
//     request came to: a passkey that completed a ceremony, registration or
//     step-up, at this relying party (model.WebAuthnCredential.RPID). That is
//     the proof the explicit passkey policy asks before it can be saved
//     (ErrStepUpPasskeyUnproven), so the default never asks a person for a
//     passkey they cannot use here: a passkey registered under an earlier
//     console name, or one kept from before the engine recorded its address,
//     does not count, and that person can still register one here or delete
//     the bad one at sign-in strength.
//
// A saved policy, whatever it is, replaces the default for every gate and every
// person, as before.

// adminChangeAsks is what the unsaved default asks of p at the relying party
// rpID: StepUpPasskey for an administrator holding a passkey proven there,
// StepUpNone otherwise.
func (a *Authenticator) adminChangeAsks(ctx context.Context, p Principal, rpID string) (string, error) {
	if !isAdministrator(p) || rpID == "" {
		return StepUpNone, nil
	}
	usable, err := a.usablePasskey(ctx, p.UserID, rpID)
	if err != nil {
		return "", err
	}
	if usable {
		return StepUpPasskey, nil
	}
	return StepUpNone, nil
}

// AdminChangeStepUp is the policy an administrative action of release gate J2
// asks of p at the relying party rpID ("" when this address cannot be one): the
// saved policy, or, while none is saved, the unsaved default as it applies to p
// (byDefault true). Resolve it before opening any store transaction: both reads
// are their own views, served from caches.
func (a *Authenticator) AdminChangeStepUp(ctx context.Context, p Principal, rpID string) (policy string, byDefault bool, err error) {
	saved, err := a.savedStepUp(ctx)
	if err != nil {
		return "", false, err
	}
	if saved != "" {
		return saved, false, nil
	}
	policy, err = a.adminChangeAsks(ctx, p, rpID)
	return policy, true, err
}

// AdminChangeStepUpContext returns ctx carrying the policy AdminChangeStepUp
// answers, so StepUpSatisfied and StepUpRefusal evaluate the action against it.
// An unreadable answer is the strict one (StepUpPolicyFrom).
func (a *Authenticator) AdminChangeStepUpContext(ctx context.Context, p Principal, rpID string) context.Context {
	policy, _, err := a.AdminChangeStepUp(ctx, p, rpID)
	ctx = WithStepUpSource(ctx, func(context.Context) (string, error) { return policy, err })
	StepUpPolicyFrom(ctx)
	return ctx
}

// AdminChangeRefusal is the refusal of p at the administrative step-up of release gate
// J2 (AdminChangeStepUp), nil when p meets it.
func (a *Authenticator) AdminChangeRefusal(ctx context.Context, p Principal, rpID string) error {
	ctx = a.AdminChangeStepUpContext(ctx, p, rpID)
	if StepUpSatisfied(ctx, p) {
		return nil
	}
	return StepUpRefusal(ctx, p)
}

// passkeyChangeRefused is passkeyChangeSatisfied as an error: nil when actor passes,
// else ErrStepUpRequired, or ErrStepUpPolicyUnavailable when the policy could not be read.
func (a *Authenticator) passkeyChangeRefused(ctx context.Context, actor Principal, rpID string) error {
	ctx = a.AdminChangeStepUpContext(ctx, actor, rpID)
	if StepUpSatisfied(ctx, actor) {
		return nil
	}
	return stepUpOrUnavailable(ctx, actor, ErrStepUpRequired)
}

// AdministrativeToken reports whether an API token with this authority administers: it
// reaches every organization, or its role changes other people's (administrator or owner).
// Such a token is accepted later without a step-up, so the person who obtains one meets the
// administrative step-up at that moment, whichever route gives it. A token with a lower
// role may still administer by what its owner was granted (Authorizer.GrantsAdminister).
func AdministrativeToken(role string, superadmin bool) bool {
	return superadmin || RoleRank(role) >= RoleRank(RoleAdmin)
}

// GrantsAdminister reports whether a grant or a policy lets owner administer in tenant with
// an API token of this role: whatever its role, a token keeps the grants made to its owner,
// though not the ones made to their groups. The scoped engine is asked about the token as it
// would be, on no object in particular. An engine that cannot answer counts as a grant.
func (az *Authorizer) GrantsAdminister(ctx context.Context, owner model.ID, tenant model.TenantID, role string) bool {
	if az == nil || az.scoped == nil {
		return false
	}
	token := newPrincipal(KindToken, owner, "", false, "", map[model.TenantID]string{tenant: role}, nil)
	for _, perm := range knownPermissions() {
		if !administers(perm) {
			continue
		}
		granted, err := az.scopedSafe(ctx, Request{Principal: token, Permission: perm, Tenant: tenant, Resource: ResourceFor(perm)})
		if err != nil || granted.Effect == EffectGrant {
			return true
		}
	}
	return false
}

// administers reports whether perm administers: the admin verb of any resource, or a change
// to the organization's people, their roles or its API tokens.
func administers(perm Permission) bool {
	switch perm {
	case "user:write", "membership:write", "token:write":
		return true
	}
	return perm.Verb() == VerbAdmin
}

// AdministrativePermissions returns the permissions that administer (administers) and the other
// changes that an editor's role does not hold: what a policy gives beyond an editor.
func AdministrativePermissions() []Permission {
	out := []Permission{PermSystemAdmin}
	for _, p := range knownPermissions() {
		if administers(p) || p.Verb() == VerbWrite && !RoleGrants(RoleEditor, p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// isAdministrator reports whether p is a person who administers an organization
// or the deployment: a superadmin, or an owner or admin in any organization.
func isAdministrator(p Principal) bool {
	if p.Kind != KindUser || p.UserID.IsZero() {
		return false
	}
	if p.Superadmin {
		return true
	}
	for _, t := range p.Tenants() {
		if role, _ := p.RoleIn(t); role == RoleOwner || role == RoleAdmin {
			return true
		}
	}
	return false
}

// passkeyCache answers "does this account hold a passkey proven at this relying
// party" without a store read on every request, the way stepUpCache answers the
// policy. An entry lives stepUpCacheTTL; this engine's own passkey writes
// (registration, a step-up that records the address, deletion, host recovery)
// drop the account's entries at once, and another node or a host command run
// outside the engine is seen within the TTL.
type passkeyCache struct {
	mu      sync.Mutex
	entries map[model.ID]map[string]passkeyCacheEntry
}

type passkeyCacheEntry struct {
	usable bool
	at     time.Time
}

// usablePasskey reports whether user holds a passkey proven at rpID.
func (a *Authenticator) usablePasskey(ctx context.Context, user model.ID, rpID string) (bool, error) {
	c := &a.passkeys
	c.mu.Lock()
	if e, ok := c.entries[user][rpID]; ok && time.Since(e.at) < stepUpCacheTTL {
		c.mu.Unlock()
		return e.usable, nil
	}
	c.mu.Unlock()
	usable := false
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		rows, err := drainList(ctx, as.WebAuthnCredentials().List, byEq("user_id", user.String(), 0))
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.RPID == rpID {
				usable = true
				break
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[model.ID]map[string]passkeyCacheEntry)
	}
	if c.entries[user] == nil {
		c.entries[user] = make(map[string]passkeyCacheEntry)
	}
	c.entries[user][rpID] = passkeyCacheEntry{usable: usable, at: time.Now()}
	c.mu.Unlock()
	return usable, nil
}

// forgetPasskeys drops what the cache holds for user, after a write that may
// change which passkeys it holds or where they work.
func (a *Authenticator) forgetPasskeys(user model.ID) {
	a.passkeys.mu.Lock()
	delete(a.passkeys.entries, user)
	a.passkeys.mu.Unlock()
}
