// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A tenant's authority over accounts ends at its own boundary. A tenant never
// joins an existing account on its own, never writes an account's global status,
// never cuts the account anywhere but in itself, and never creates or renames an
// address into a domain another organization's identity provider claims. This
// file holds those guards and the scoped offboard every tenant disable uses.

// Containment errors. The API maps each to its answer.
var (
	// ErrConsentRequired means the account exists and is not a member of the
	// tenant: joining it needs its holder's consent. Answered 202 consent_required,
	// the same answer whatever the account's state.
	ErrConsentRequired = errors.New("auth: the account exists; joining it requires its holder's consent")
	// ErrForeignDomain means the address's domain is claimed by another
	// organization's identity provider. Answered 409 domain_claimed_elsewhere
	// (403 on SCIM).
	ErrForeignDomain = errors.New("auth: the address's domain is claimed by another organization's identity provider")
	// ErrNotTenantGoverned means the account is not governed by this tenant alone,
	// so the tenant may not write its global attributes. Answered 403.
	ErrNotTenantGoverned = errors.New("auth: the account is not governed by this organization alone")
	// ErrRecoveryRequired means the account predates custody records and needs the
	// deployment's recovery before it can join a further organization.
	ErrRecoveryRequired = errors.New("auth: the account needs the deployment's recovery before it can join")
	// ErrRetirementPending means the account's removal from this tenant has not
	// completed, so it cannot be re-admitted yet. Answered 409 retirement_pending.
	ErrRetirementPending = errors.New("auth: the account's removal from this organization has not completed")
	// ErrInviteDeliveryUnavailable means no invitation mailer is configured, so an
	// invitation cannot reach its invitee. Answered 409 invite_delivery_unavailable.
	ErrInviteDeliveryUnavailable = errors.New("auth: no invitation mailer is configured")
)

// refuseForeignDomain refuses email when its domain is claimed by the identity
// provider of a business tenant other than t (or than trusted, when t
// explicitly trusts that tenant). Claims of the deployment's own provider do
// not count. It runs before any lookup, so it reveals configuration, never an
// account.
func refuseForeignDomain(ctx context.Context, as store.AuthScope, t model.TenantID, email string, trusted model.TenantID) error {
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return nil
	}
	domain := model.NormalizeFederationDomain(email[at+1:])
	if domain == "" {
		return nil
	}
	claims, err := drainList(ctx, as.FederationDomainClaims().List, byEq("domain", domain, 0))
	if err != nil {
		return err
	}
	for _, c := range claims {
		owner := c.TargetTenantID
		if owner.IsZero() || owner.IsSystem() || owner == t || (!trusted.IsZero() && owner == trusted) {
			continue
		}
		return ErrForeignDomain
	}
	return nil
}

// tenantGoverned reports whether t alone governs the account: it is not a
// superadmin, every membership it holds is in t, and its holder has not taken
// custody of it. Only then may t write the account's global attributes.
func tenantGoverned(ctx context.Context, as store.AuthScope, u model.User, t model.TenantID) (bool, error) {
	if u.IsSuperadmin || u.CredentialCustody == model.CustodyHolder {
		return false, nil
	}
	ms, err := drainList(ctx, as.Memberships().List, byEq("user_id", u.ID.String(), 0))
	if err != nil {
		return false, err
	}
	for _, m := range ms {
		if m.TargetTenantID != t {
			return false, nil
		}
	}
	return true, nil
}

// scopedOffboard removes the account from one tenant: its membership, its rows in
// the tenant's groups, the targets of the tenant's MCP servers that name it, the
// tokens bound to the tenant (by owner or by act-as, with their exchanged
// children), the sessions scoped to it, and it writes or keeps the exclusion
// that is also the retirement record. It is the only thing a tenant's disable,
// deprovision or compromise report does to the account's global status and
// other organizations: the account's global status, its other organizations and
// its authenticators are never touched. Account-scope sessions and unbound
// credentials stay untouched while another active organization remains, and are
// revoked when removal leaves a non-superadmin with no active organization.
//
// It runs in the caller's auth transaction, under the account's authority lock.
// An account that is no longer a member and whose record is retiring, blocked or
// retired is in the same retirement: nothing is written, the authority version
// does not move, and the pump is woken for the existing record. The one exception
// is who the record says removed the person (its CreatedBy): a removal by anyone
// else takes over a directory's withdrawal, so that removal keeps the person out
// (external_readmit.go), and an erasure takes over any other removal
// (account_erasure.go). Otherwise the
// record starts a new retirement generation, due at once by the authenticator's
// clock, and the account's authority version moves exactly once for the record
// (session revocations move it too).
//
// The wake is only a signal to look for due records, and it is sent before the
// caller commits: a pump that looks too early finds nothing yet, and the record's
// schedule brings it back.
func (a *Authenticator) scopedOffboard(ctx context.Context, as store.AuthScope, actor Principal, user model.ID, t model.TenantID, cause string) (model.TenantExclusion, error) {
	if t.IsZero() || t.IsSystem() {
		return model.TenantExclusion{}, ErrInvalidToken
	}
	if err := prepareUserAuthorityWrite(ctx, as, user); err != nil {
		return model.TenantExclusion{}, err
	}
	membership, member, err := membershipOf(ctx, as, user, t)
	if err != nil {
		return model.TenantExclusion{}, err
	}
	rec, found, err := retirementRecord(ctx, as, user, t)
	if err != nil {
		return model.TenantExclusion{}, err
	}
	if !member && found && rec.RetirementState != model.RetirementLifted {
		// The one write here: a removal by anyone else (an erasure, an administrator) of a
		// person a directory withdrew takes the record over, so the directory listing them
		// again does not re-admit them (readmitFromDirectory); and an erasure takes over
		// whatever removal it finds, so another organization's erasure knows this one is done
		// with the person (heldElsewhere). Same generation, same state.
		by := actor.Actor()
		if directoryWithdrawal(rec.CreatedBy) && !directoryWithdrawal(by) || erasureRemoval(by) && !erasureRemoval(rec.CreatedBy) {
			rec.CreatedBy = by
			if rec, err = as.TenantExclusions().Update(ctx, rec); err != nil {
				return model.TenantExclusion{}, err
			}
		}
		a.wakeRetirement()
		return rec, nil
	}
	if member {
		if err := as.Memberships().Delete(ctx, membership.ID); err != nil {
			return model.TenantExclusion{}, err
		}
	}
	if err := removeTenantGroupRows(ctx, as, user, t); err != nil {
		return model.TenantExclusion{}, err
	}
	if err := removeTenantMCPTargets(ctx, as, actor, user, t); err != nil {
		return model.TenantExclusion{}, err
	}
	// The membership is gone, so a suspension of it is too: a person added again
	// later starts as a new member, never still suspended.
	if err := liftSuspension(ctx, as, user, t); err != nil {
		return model.TenantExclusion{}, err
	}
	if err := revokeTenantTokens(ctx, as, actor, user, t); err != nil {
		return model.TenantExclusion{}, err
	}
	revokedSessions, err := revokeScopedSessionsIDs(ctx, as, user, t)
	if err != nil {
		return model.TenantExclusion{}, err
	}
	if err := revokeTenantDelegationHandles(ctx, as, user, t, a.clock.Now()); err != nil {
		return model.TenantExclusion{}, err
	}
	u, err := as.Users().Get(ctx, user)
	if err != nil {
		return model.TenantExclusion{}, err
	}
	if cause != inviteRevokeCause {
		if err := deleteTenantInvites(ctx, as, u.Email, t, false); err != nil {
			return model.TenantExclusion{}, err
		}
	}
	if _, err := as.Users().Update(ctx, u); err != nil {
		return model.TenantExclusion{}, err
	}
	now := a.clock.Now()
	if found {
		rec.RetirementGeneration++
		rec.RetirementState = model.RetirementRetiring
		rec.CreatedBy = actor.Actor()
		rec.BlockingRefs, rec.ModuleResults = "", ""
		rec.Attempts = 0
		rec.NextAttemptAt = &now
		if rec, err = as.TenantExclusions().Update(ctx, rec); err != nil {
			return model.TenantExclusion{}, err
		}
	} else {
		if rec, err = as.TenantExclusions().Create(ctx, model.TenantExclusion{
			UserID: user, TargetTenantID: t, Kind: model.ExclusionOffboard, CreatedBy: actor.Actor(),
			RetirementGeneration: 1, RetirementState: model.RetirementRetiring, NextAttemptAt: &now,
		}); err != nil {
			return model.TenantExclusion{}, err
		}
	}
	// When a removal leaves a non-superadmin with no remaining active organization,
	// revoke all remaining sessions (account-scope sessions and pending pairings),
	// API tokens, and delegation handles immediately so nothing stays usable.
	noRemainingOrgs := false
	if !u.IsSuperadmin {
		remaining, err := signInOrganizations(ctx, as, user, "", "")
		if err != nil {
			return model.TenantExclusion{}, err
		}
		if len(remaining) == 0 {
			noRemainingOrgs = true
			extraSessions, err := revokeAccountSessionsIDs(ctx, as, user)
			if err != nil {
				return model.TenantExclusion{}, err
			}
			revokedSessions = append(revokedSessions, extraSessions...)
			if err := revokeUnboundUserTokens(ctx, as, actor, user); err != nil {
				return model.TenantExclusion{}, err
			}
			if err := revokeUnboundDelegationHandles(ctx, as, user, now); err != nil {
				return model.TenantExclusion{}, err
			}
		}
	}
	meta := map[string]any{"tenant": t.String(), "cause": cause, "generation": rec.RetirementGeneration}
	if administersServer(u) {
		meta[stillSuperadminKey] = true
	}
	if err := metaAudit(ctx, as, actor, "membership.offboard", "core.user", user, meta); err != nil {
		return model.TenantExclusion{}, err
	}
	if noRemainingOrgs {
		a.totpStores().revokeAccount(user)
	} else {
		a.totpStores().revokeScope(user, t)
	}
	a.totpStores().dropSessions(revokedSessions)
	a.proofs().dropSessions(revokedSessions)
	a.ceremonies().dropSessions(revokedSessions)
	a.wakeRetirement()
	return rec, nil
}

// OffboardFromTenant is the scoped offboard for a caller that already runs in an
// auth transaction on the tenant's behalf, such as a directory's withdrawal: it
// removes the account from t exactly as a tenant's disable does, and never
// touches the global account. A tenant's erasure request also anonymizes an account
// no other organization holds (EraseFromTenant).
func (a *Authenticator) OffboardFromTenant(ctx context.Context, as store.AuthScope, actor Principal, user model.ID, t model.TenantID, cause string) (model.TenantExclusion, error) {
	return a.scopedOffboard(ctx, as, actor, user, t, cause)
}

// leaverAction is the tenant-ledger action of a leaver, however the member left:
// the name the Identity leaver card reads (GET /v1/audit?action=scim.user.deprovision)
// and the admin identity contract publishes. It predates the console's
// removal and is kept so a published reader finds every leaver under one name; the
// cause in the event says how the member left.
const leaverAction = "scim.user.deprovision"

// The causes an offboard records (membership.offboard and leaverAction): a SCIM
// DELETE, a SCIM PATCH active:false, a SCIM SET deactivate, an administrator's
// removal of a member (DELETE /v1/members/{id}), and the revocation of a pending
// invitation, which takes back the membership the invitation granted
// (DELETE /v1/invites/{id}; membership.offboard only, the invitee never joined).
const (
	scimDeprovisionCause   = "scim.deprovision"
	scimDeactivateCause    = "scim.deactivate"
	scimSetDeactivateCause = "scim.set.deactivate"
	memberRemoveCause      = "member.remove"
	inviteRevokeCause      = "invite.revoke"
)

// stillSuperadminKey is in the metadata of a removal, true, when the person it took out of the
// organization still administers the server. A removal ends what is bound to the organization and
// leaves the account alone, so a superadmin token of theirs that is bound to none still opens the
// organization. Disabling the superadmin account (SetSuperadminActive) ends that.
const stillSuperadminKey = "still_superadmin"

func administersServer(u model.User) bool {
	return u.IsSuperadmin && u.Status == model.StatusActive
}

// StillAdministersServer reports whether the account, which has just left an organization, is an
// active superadmin: whoever removed it must be told that the removal did not end that.
func (a *Authenticator) StillAdministersServer(ctx context.Context, user model.ID) (still bool, err error) {
	err = a.st.AuthView(ctx, func(as store.AuthScope) error {
		u, err := as.Users().Get(ctx, user)
		still = err == nil && administersServer(u)
		return err
	})
	return still, err
}

// recordLeaverWith is recordLeaver with what the organization replaces once the person has
// left, asked before the removal (toReplaceBefore), kept under "to_replace"; nil keeps none.
func (a *Authenticator) recordLeaverWith(ctx context.Context, actor Principal, tenant model.TenantID, user model.ID, cause string, toReplace map[string]any) {
	meta := map[string]any{"cause": cause}
	if toReplace != nil {
		meta["to_replace"] = toReplace
	}
	if still, err := a.StillAdministersServer(context.WithoutCancel(ctx), user); err != nil {
		a.log.Warn("auth: could not read whether a person who left still administers the server; membership.offboard says it",
			"tenant", tenant.String(), "user", user.String(), "err", err)
	} else if still {
		meta[stillSuperadminKey] = true
	}
	err := a.appendTenantEvent(context.WithoutCancel(ctx), actor, tenant, leaverAction, user, meta)
	if err != nil {
		a.log.Error("auth: leaver not recorded on the tenant ledger; membership.offboard is on the system chain",
			"tenant", tenant.String(), "user", user.String(), "cause", cause, "err", err)
	}
}

// appendTenantEvent appends one act on an account to the tenant's own chain.
func (a *Authenticator) appendTenantEvent(ctx context.Context, actor Principal, tenant model.TenantID, action string, user model.ID, meta map[string]any) error {
	// Fail closed on an unattributable principal, as metaAudit does.
	subject, err := actor.AttributableActor()
	if err != nil {
		return err
	}
	return a.appendTenantEventAs(ctx, subject, actor.ActorKind(), tenant, action, user, meta)
}

// appendTenantEventAs is appendTenantEvent for an actor already resolved to its subject.
func (a *Authenticator) appendTenantEventAs(ctx context.Context, subject string, kind string, tenant model.TenantID, action string, user model.ID, meta map[string]any) error {
	return a.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		_, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: subject, ActorKind: kind,
			Action: action, TargetKind: "core.user", TargetID: user,
			Meta: meta,
		})
		return err
	})
}

// removeTenantGroupRows deletes the account's rows in t's groups. A stale row
// grants nothing without a membership, but it would re-elevate the account the
// moment a membership reappeared. Groups of other tenants are untouched.
func removeTenantGroupRows(ctx context.Context, as store.AuthScope, user model.ID, t model.TenantID) error {
	rows, err := drainList(ctx, as.GroupMembers().List, byEq("user_id", user.String(), 0))
	if err != nil {
		return err
	}
	for _, r := range rows {
		grp, err := as.Groups().Get(ctx, r.GroupID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return err
		}
		if grp.TargetTenantID != t {
			continue
		}
		if err := as.GroupMembers().Delete(ctx, r.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}

// revokeTenantTokens revokes, drained, every token bound to t whose owner or
// act-as subject is the account, with its exchanged children. A token named in
// except stays.
func revokeTenantTokens(ctx context.Context, as store.AuthScope, actor Principal, user model.ID, t model.TenantID, except ...model.ID) error {
	for _, col := range []string{"user_id", "act_as_user_id"} {
		toks, err := drainList(ctx, as.Tokens().List, byEq(col, user.String(), 0))
		if err != nil {
			return err
		}
		for _, tok := range toks {
			if tok.BoundTenantID == t && !tok.Revoked && !slices.Contains(except, tok.ID) {
				if err := revokeTokenTree(ctx, as, actor, tok.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// revokeScopedSessions revokes the account's live sessions scoped to t.
func revokeScopedSessions(ctx context.Context, as store.AuthScope, user model.ID, t model.TenantID) error {
	_, err := revokeScopedSessionsIDs(ctx, as, user, t)
	return err
}

func revokeScopedSessionsIDs(ctx context.Context, as store.AuthScope, user model.ID, t model.TenantID) ([]model.ID, error) {
	sessions, err := drainList(ctx, as.Sessions().List, byEq("user_id", user.String(), 0))
	if err != nil {
		return nil, err
	}
	var revoked []model.ID
	for _, s := range sessions {
		if s.Revoked || s.TenantScope != t {
			continue
		}
		s.Revoked = true
		if _, err := as.Sessions().Update(ctx, s); err != nil {
			return revoked, err
		}
		revoked = append(revoked, s.ID)
	}
	return revoked, nil
}

// revokeUnboundUserTokens revokes every remaining unbound (account-scope),
// non-superadmin API token owned by or acting for user, along with its
// exchanged children. Tokens explicitly bound to another tenant are never
// modified by this tenant's offboard; tokenStandingAdmitted still refuses them
// independently when no active organization remains.
func revokeUnboundUserTokens(ctx context.Context, as store.AuthScope, actor Principal, user model.ID) error {
	for _, col := range []string{"user_id", "act_as_user_id"} {
		toks, err := drainList(ctx, as.Tokens().List, byEq(col, user.String(), 0))
		if err != nil {
			return err
		}
		for _, tok := range toks {
			if tok.IsSuperadmin || tok.Revoked || !tok.BoundTenantID.IsZero() {
				continue
			}
			if err := revokeTokenTree(ctx, as, actor, tok.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// revokeTenantDelegationHandles revokes live delegation handles of user in t.
func revokeTenantDelegationHandles(ctx context.Context, as store.AuthScope, user model.ID, t model.TenantID, now model.Timestamp) error {
	for _, col := range []string{"subject_user_id", "act_as_user_id"} {
		handles, err := drainList(ctx, as.DelegationHandles().List, byEq(col, user.String(), 0))
		if err != nil {
			return err
		}
		for _, h := range handles {
			if h.TargetTenantID != t || h.RevokedAt != nil {
				continue
			}
			if _, err := as.RevokeDelegationHandle(ctx, h.ID, now); err != nil {
				return err
			}
		}
	}
	return nil
}

// revokeUnboundDelegationHandles revokes any remaining unbound live delegation
// handles of user without touching handles bound to another tenant.
func revokeUnboundDelegationHandles(ctx context.Context, as store.AuthScope, user model.ID, now model.Timestamp) error {
	for _, col := range []string{"subject_user_id", "act_as_user_id"} {
		handles, err := drainList(ctx, as.DelegationHandles().List, byEq(col, user.String(), 0))
		if err != nil {
			return err
		}
		for _, h := range handles {
			if h.RevokedAt != nil || !h.TargetTenantID.IsZero() {
				continue
			}
			if _, err := as.RevokeDelegationHandle(ctx, h.ID, now); err != nil {
				return err
			}
		}
	}
	return nil
}

// deleteTenantInvites removes the onboarding invitations for email in t: the unaccepted ones,
// and with accepted also those already redeemed, which only keep the address.
func deleteTenantInvites(ctx context.Context, as store.AuthScope, email string, t model.TenantID, accepted bool) error {
	invites, err := tenantInvites(ctx, as, email, t)
	if err != nil {
		return err
	}
	for _, inv := range invites {
		if inv.AcceptedAt != nil && !accepted {
			continue
		}
		if err := as.Invites().Delete(ctx, inv.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}

// tenantInvites lists the onboarding invitations for email in t, accepted or not. An
// invitation names an address and no account. One that a person left under an address they
// had before is not listed for them, and it opens nobody's account: invitedAccount finds
// none for it once somebody else has that address.
func tenantInvites(ctx context.Context, as store.AuthScope, email string, t model.TenantID) ([]model.UserInvite, error) {
	norm := normalizeEmail(email)
	if norm == "" {
		return nil, nil
	}
	invites, err := drainList(ctx, as.Invites().List, byEq("target_tenant_id", t.String(), 0))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(invites, func(inv model.UserInvite) bool { return normalizeEmail(inv.Email) != norm }), nil
}

// excludeAccountSessions writes a session exclusion from t for every live
// account-scope session of the account, and revokes its sessions scoped to t:
// the tenant cuts every session that carries it, and no other tenant's.
func excludeAccountSessions(ctx context.Context, as store.AuthScope, actor Principal, user model.ID, t model.TenantID) error {
	if err := revokeScopedSessions(ctx, as, user, t); err != nil {
		return err
	}
	sessions, err := drainList(ctx, as.Sessions().List, byEq("user_id", user.String(), 0))
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.Revoked || !s.TenantScope.IsZero() {
			continue
		}
		if err := excludeSession(ctx, as, actor, user, s.ID, t); err != nil {
			return err
		}
	}
	return nil
}

// excludeSession excludes one account-scope session from t, once.
func excludeSession(ctx context.Context, as store.AuthScope, actor Principal, user, session model.ID, t model.TenantID) error {
	rows, err := drainList(ctx, as.TenantExclusions().List, byEq("user_id", user.String(), 0))
	if err != nil {
		return err
	}
	for _, x := range rows {
		if x.Kind == model.ExclusionSession && x.SessionID == session && x.TargetTenantID == t {
			return nil
		}
	}
	_, err = as.TenantExclusions().Create(ctx, model.TenantExclusion{
		UserID: user, TargetTenantID: t, SessionID: session, Kind: model.ExclusionSession, CreatedBy: actor.Actor(),
	})
	return err
}

// readmitCustodian re-admits into t an account t itself created (custody
// tenant:t), alone governs and later removed, with no password: readmitWithPassword
// with none. Its callers decided that under the account's authority lock
// (joinOrConsent, readmitFromDirectory).
func readmitCustodian(ctx context.Context, as store.AuthScope, actor Principal, u model.User, t model.TenantID, role string, workspaceID model.ID) (model.Membership, error) {
	_, m, err := readmitWithPassword(ctx, as, actor, u, t, role, workspaceID, "")
	return m, err
}

// readmitWithPassword re-admits into t an account t itself created, or the
// deployment did (deploymentReadmits), and t later removed. The earlier retirement
// must have completed: a record that is retiring or blocked refuses with
// ErrRetirementPending and nothing is written.
// An account t does not alone govern (a member of another organization, which
// signs it in with its own ways in) refuses with ErrConsentRequired and nothing
// is written; the callers decide that first, and this is the backstop.
//
// The account comes back with none of the ways in it had, so a person who left
// is never back on the password, passkey or authenticator app she left with:
// they are removed (retireWaysIn), every session it had stays ended, and the
// re-admission's audit records what was retired. password, when not empty, is
// the hash of the one password it comes back with, an administrator's initial
// password to be changed at the first sign-in. An identity provider's subject
// stays: the provider decides each sign-in.
//
// A retired record is lifted, keeping its epoch as the account's floor in t, so
// a grant snapshot from before the retirement never authorizes the new
// incarnation. The caller holds the account's authority lock. It returns the
// account as written and the new membership.
func readmitWithPassword(ctx context.Context, as store.AuthScope, actor Principal, u model.User, t model.TenantID, role string, workspaceID model.ID, password string) (model.User, model.Membership, error) {
	rec, found, err := retirementRecord(ctx, as, u.ID, t)
	if err != nil {
		return model.User{}, model.Membership{}, err
	}
	if found && rec.RetirementState != model.RetirementLifted && rec.RetirementState != model.RetirementRetired {
		return model.User{}, model.Membership{}, ErrRetirementPending
	}
	if governed, err := tenantGoverned(ctx, as, u, t); err != nil {
		return model.User{}, model.Membership{}, err
	} else if !governed {
		return model.User{}, model.Membership{}, ErrConsentRequired
	}
	if found && rec.RetirementState == model.RetirementRetired {
		rec.RetirementState = model.RetirementLifted
		rec.NextAttemptAt = nil
		if _, err := as.TenantExclusions().Update(ctx, rec); err != nil {
			return model.User{}, model.Membership{}, err
		}
	}
	retired, err := retireWaysIn(ctx, as, u.ID)
	if err != nil {
		return model.User{}, model.Membership{}, err
	}
	retired["retired_password"] = u.PasswordHash != ""
	u.PasswordHash, u.PasswordChangeRequired = password, password != ""
	written, err := as.Users().Update(ctx, u)
	if err != nil {
		return model.User{}, model.Membership{}, err
	}
	m, err := as.Memberships().Create(ctx, model.Membership{UserID: u.ID, TargetTenantID: t, Role: role, WorkspaceID: workspaceID})
	if err != nil {
		return model.User{}, model.Membership{}, err
	}
	retired["tenant"], retired["generation"] = t.String(), rec.RetirementGeneration
	return written, m, metaAudit(ctx, as, actor, "membership.readmit", "core.membership", m.ID, retired)
}

// retireWaysIn removes the account's passkeys, its authenticator app and the
// app's recovery codes, and ends every session it still has but those begun with
// a method in keep, in the caller's transaction; the caller writes the account's
// password. It returns how many of each it removed, for the audit. The caller
// holds the account's authority lock (prepareUserAuthorityWrite), so a passkey
// registration in flight has committed, and its passkey is removed here, or it
// finds its session ended.
func retireWaysIn(ctx context.Context, as store.AuthScope, user model.ID, keep ...sessionLoginMethod) (map[string]any, error) {
	keys, err := drainList(ctx, as.WebAuthnCredentials().List, byEq("user_id", user.String(), 0))
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		if err := as.WebAuthnCredentials().Delete(ctx, k.ID); err != nil {
			return nil, err
		}
	}
	apps, err := drainList(ctx, as.TOTPCredentials().List, byEq("account_id", user.String(), 0))
	if err != nil {
		return nil, err
	}
	for _, f := range apps {
		if err := as.TOTPCredentials().Delete(ctx, f.ID); err != nil {
			return nil, err
		}
	}
	codes, err := drainList(ctx, as.TOTPRecoveryCodes().List, byEq("account_id", user.String(), 0))
	if err != nil {
		return nil, err
	}
	for _, c := range codes {
		if err := as.TOTPRecoveryCodes().Delete(ctx, c.ID); err != nil {
			return nil, err
		}
	}
	sessions, err := revokeAccountSessions(ctx, as, user, keep...)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"retired_passkeys": len(keys), "retired_authenticator_apps": len(apps),
		"retired_recovery_codes": len(codes), "retired_sessions": sessions,
	}, nil
}

// joinOrConsent decides what a tenant write that names an existing account may
// do in t: a member takes the unchanged re-grant path (member=true); an account
// t created and alone governs is re-admitted by readmitCustodian; any other
// account, whatever its state, answers ErrConsentRequired and nothing is
// written. That includes an account t created that is a member of another
// organization: that organization signs it in with its own ways in, which are
// its holder's, so t neither writes them nor re-admits it on them. The caller
// holds the account's authority lock (prepareUserAuthorityWrite), so no
// membership is granted elsewhere between this decision and t's write. An account an
// erasure anonymized joins nothing: the person, if they come back, gets a new one.
func joinOrConsent(ctx context.Context, as store.AuthScope, u model.User, t model.TenantID) (member bool, custodian bool, err error) {
	if AccountErased(u) {
		return false, false, ErrSubjectErased
	}
	if _, ok, err := membershipOf(ctx, as, u.ID, t); err != nil {
		return false, false, err
	} else if ok {
		return true, false, nil
	}
	if heldBy(u, t) {
		if governed, err := tenantGoverned(ctx, as, u, t); err != nil || governed {
			return false, governed, err
		}
	}
	return false, false, ErrConsentRequired
}

// joinOrReadmit is joinOrConsent for a write a person makes: an account the deployment
// created comes back too, when a superadmin adds it back (deploymentReadmits). It asks
// tenantGoverned like joinOrConsent, so an account another organization still has, or one
// its holder took custody of, asks its holder as before.
func joinOrReadmit(ctx context.Context, as store.AuthScope, actor Principal, u model.User, t model.TenantID) (member bool, custodian bool, err error) {
	member, custodian, err = joinOrConsent(ctx, as, u, t)
	if !errors.Is(err, ErrConsentRequired) {
		return member, custodian, err
	}
	if readmits, err := deploymentReadmits(ctx, as, actor, u, t); err != nil {
		return false, false, err
	} else if !readmits {
		return false, false, ErrConsentRequired
	}
	if governed, err := tenantGoverned(ctx, as, u, t); err != nil || governed {
		return false, governed, err
	}
	return false, false, ErrConsentRequired
}

// deploymentReadmits reports whether actor may add back to t an account no
// organization created (POST /v1/users, or one older than custody records) that t
// removed. Only the deployment's own administrator, who holds such accounts, may.
// Removed from its last organization the account cannot sign in, so its holder has
// no way to consent, and nobody else could ever add the person again.
func deploymentReadmits(ctx context.Context, as store.AuthScope, actor Principal, u model.User, t model.TenantID) (bool, error) {
	if !actor.Superadmin || u.IsSuperadmin ||
		(u.CredentialCustody != model.CustodyDeployment && u.CredentialCustody != model.CustodyLegacy) {
		return false, nil
	}
	_, removed, err := retirementRecord(ctx, as, u.ID, t)
	return removed, err
}

// heldBy reports whether tenant t created the account and holds its credentials
// (custody): only then may t give it a credential. A superadmin is never held.
func heldBy(u model.User, t model.TenantID) bool {
	return !u.IsSuperadmin && u.CredentialCustody == model.CustodyTenant && u.CustodyTenantID == t
}

// RevokeTenantCredentials ends existing credential authority in one tenant,
// without removing membership or changing the account's other organizations.
// Account-wide sessions receive only a tenant-specific exclusion, so their
// bindings cannot continue there; the person may sign in afresh as a mover.
// A leaver may already have no membership when this idempotent step runs.
func (a *Authenticator) RevokeTenantCredentials(ctx context.Context, actor Principal, tenant model.TenantID, user model.ID) error {
	if a == nil || a.st == nil || !ownSessionActor(actor) || user.IsZero() {
		return ErrUnauthenticated
	}
	if tenant.IsZero() || tenant.IsSystem() {
		return ErrInvalidToken
	}
	if _, confined := actor.ConfinedWorkspaceIn(tenant); confined {
		return ErrWorkspaceConfined
	}
	if actor.UserID == user {
		return ErrCurrentSession
	}
	ctx = a.withStepUpPolicy(ctx)
	_ = StepUpPolicyFrom(ctx)
	// The write below reads the session again, and that copy does not carry what the freshness
	// port said of the actor's rights: only the actor does, so it is asked here.
	if err := a.stepUpRefused(ctx, actor); err != nil {
		return err
	}
	return a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := prepareUserAuthorityWrite(ctx, as, actor.UserID, user); err != nil {
			return err
		}
		session, err := as.Sessions().Get(ctx, actor.CredID)
		if err != nil {
			return err
		}
		current, err := a.principalFromSession(ctx, as, session)
		if err != nil {
			return err
		}
		ref, valid := actor.Ref()
		if !valid || ref.version != session.Version || !ownsSession(actor, session) {
			return ErrUnauthenticated
		}
		if !current.SessionScope().IsZero() && current.SessionScope() != tenant {
			return ErrInvalidToken
		}
		if _, confined := current.ConfinedWorkspaceIn(tenant); confined {
			return ErrWorkspaceConfined
		}
		if current.ExcludedFrom(tenant) {
			return ErrUnauthenticated
		}
		if !StepUpSatisfied(ctx, current) {
			return stepUpOrUnavailable(ctx, current, ErrStepUpRequired)
		}
		role, _ := current.RoleIn(tenant)
		if !current.Superadmin && role != RoleOwner && role != RoleAdmin {
			return ErrRoleCeiling
		}
		target, err := as.Users().Get(ctx, user)
		if err != nil {
			return err
		}
		grants, _, _, err := loadGrants(ctx, as, user, target.IsSuperadmin)
		if err != nil {
			return err
		}
		ceiling := grants[tenant]
		if target.IsSuperadmin {
			ceiling = RoleOwner
		}
		if err := checkPersonCeiling(current, tenant, ceiling, actEndSignIns); err != nil {
			return err
		}
		if err := revokeTenantTokens(ctx, as, current, user, tenant); err != nil {
			return err
		}
		if err := excludeAccountSessions(ctx, as, current, user, tenant); err != nil {
			return err
		}
		return metaAudit(ctx, as, current, "auth.credentials.tenant_revoke", "core.user", user, map[string]any{"tenant": tenant.String()})
	})
}

// AccountGovernedByTenant reports the native account-governance rule for a
// trusted caller's known tenant subject, including after a scoped departure.
// The caller must authorize this read and establish the subject's tenant link;
// the method returns no global account attributes and makes no changes.
func (a *Authenticator) AccountGovernedByTenant(ctx context.Context, tenant model.TenantID, user model.ID) (bool, error) {
	if a == nil || a.st == nil || tenant.IsZero() || tenant.IsSystem() || user.IsZero() {
		return false, ErrInvalidToken
	}
	var governed bool
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		u, err := as.Users().Get(ctx, user)
		if err != nil {
			return err
		}
		governed, err = tenantGoverned(ctx, as, u, tenant)
		return err
	})
	return governed, err
}
