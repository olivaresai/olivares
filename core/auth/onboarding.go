// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Console onboarding (FASE X): bring a NON-federated person into a tenant
// from the console — create the account and grant its membership in ONE
// transaction. An address that already has an account never joins it: a member
// takes the unchanged re-grant path, an account this tenant created and later
// removed is re-admitted once its removal completed, with none of the ways in it
// had, and any other account answers ErrConsentRequired with nothing written. It is the tenant-scoped counterpart to the superadmin-only
// CreateUser: the actor needs membership:write in the target tenant (RBAC, gated
// at the handler) and the granted role passes the actor's role ceiling, and a new
// account can NEVER be made a superadmin here. Two delivery modes:
//
//   - password: the admin sets the initial password; the account is active at once.
//   - invite:   a single-use token is minted; the invitee sets their own password
//     at AcceptInvite. The membership is granted up front so access is live the
//     moment the account is activated.
//
// SSO-only remains the federated path (FindOrProvisionByEmail) and is untouched.

// How long an onboarding invitation may sit unaccepted is the deployment's invitations policy
// (invitation_policy.go): seven days until a window is saved.

// ErrInviteInvalid means an onboarding invite token is unknown, expired or
// already used. It is deliberately coarse (one error for all three) so the accept
// endpoint is never an oracle for which tokens exist. Mapped to 400.
var ErrInviteInvalid = errors.New("auth: invite is invalid, expired or already used")

// ErrSSOAccount refuses an initial or reset password for a person who signs in through
// the organization's single sign-on: a local password would be a second way in around
// it. Nothing is written. Mapped to 409 sso_account.
var ErrSSOAccount = errors.New("This person signs in through the organization's single sign-on; a password cannot be set.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written

// ErrAccountHasOwnCredentials refuses an initial or reset password for a member whose
// account this tenant did not create or does not hold the credentials of: setting
// it would hand this organization the person's own account. Nothing is written.
// Mapped to 409 account_has_own_credentials.
var ErrAccountHasOwnCredentials = errors.New("This person already has their own sign-in, which this organization does not hold; a password cannot be set for them.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written

// ErrAlreadyMember refuses an initial password for a person who is already a
// member, of an account this tenant holds: onboarding is no second, implicit way to
// reset a password. Nothing is written. Mapped to 409 already_member.
var ErrAlreadyMember = errors.New("This person is already a member; a password cannot be set for them here. An administrator resets a member's password from the member, in People.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written

// OnboardInput is the input to OnboardMember.
type OnboardInput struct {
	// Email is the invitee's login identifier.
	Email string
	// DisplayName is a human label for a newly created account.
	DisplayName string
	// Role is the built-in role to grant in the tenant (ceiling-checked).
	Role string
	// Password sets the initial password (password mode). Empty selects invite mode.
	Password string
	// Invite selects invite mode (mint a single-use token) instead of a password.
	Invite bool
	// Mailed says that the invitation's token goes to the invitee's mail alone. A caller that
	// says nothing shows it to the actor, who then holds a way in to the account, as with a
	// password.
	Mailed bool
}

// OnboardResult is the outcome of OnboardMember.
type OnboardResult struct {
	// User is the created or reused account.
	User model.User
	// Membership is the granted (or updated) membership.
	Membership model.Membership
	// Created reports whether a NEW account was created (false = the email already
	// had an account and only the membership was granted/updated).
	Created bool
	// InviteToken is the single-use token (invite mode, new account only). It
	// goes down one path, the invitation mail or the administrator's own
	// response for a link shown on the screen, never into a log or the audit.
	InviteToken string
	// InviteID is the stored invite's id (for revocation/listing).
	InviteID model.ID
	// ExpiresAt is when the invite expires (invite mode only).
	ExpiresAt *model.Timestamp
}

// OnboardMember creates-or-reuses an account and grants its tenant membership in
// one transaction. A new account is NEVER a superadmin. The role is validated and
// ceiling-checked against the actor before any write.
func (a *Authenticator) OnboardMember(ctx context.Context, actor Principal, tenant model.TenantID, in OnboardInput) (OnboardResult, error) {
	if err := a.assignableRole(in.Role); err != nil {
		return OnboardResult{}, err
	}
	if tenant.IsZero() || tenant.IsSystem() {
		return OnboardResult{}, ErrInvalidToken
	}
	if err := checkRoleCeiling(actor, tenant, in.Role); err != nil {
		return OnboardResult{}, err
	}
	// onboarding grants a TENANT-WIDE membership (grantMembershipTx with a zero
	// workspace, below), so a workspace-confined actor may not onboard — it has no tenant-level
	// authority and cannot mint members outside its fence (mirrors the GrantMembership guard;
	// the HTTP PEP already forbids the collection write, this is the service-layer backstop).
	if _, confined := actor.ConfinedWorkspaceIn(tenant); confined {
		return OnboardResult{}, ErrWorkspaceConfined
	}
	email := normalizeEmail(in.Email)
	if err := ValidateEmail(email); err != nil {
		return OnboardResult{}, err
	}
	if !in.Invite { // password mode validates the password up front
		if len(in.Password) < MinPasswordLen {
			return OnboardResult{}, ErrWeakPassword
		}
	}
	var (
		passwordHash string
		res          OnboardResult
		inviteCred   Credential
	)
	if !in.Invite {
		h, err := hashPassword(ctx, in.Password)
		if err != nil {
			return OnboardResult{}, err
		}
		passwordHash = h
	} else {
		c, err := NewCredential(PrefixInvite)
		if err != nil {
			return OnboardResult{}, err
		}
		inviteCred = c
	}

	raised, err := a.askRaised(ctx, actor, tenant, roleOf(actor, tenant), in.Role, func(ctx context.Context, as store.AuthScope) (model.ID, error) {
		existing, _, err := as.Users().List(ctx, byEq("email", email, 1))
		if err != nil || len(existing) == 0 {
			return "", err
		}
		return existing[0].ID, nil
	})
	if err != nil {
		return OnboardResult{}, err
	}
	var action string
	err = a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		// A foreign-claimed domain is refused before the address is looked up, so
		// the answer reveals configuration, never an account.
		if err := refuseForeignDomain(ctx, as, tenant, email, ""); err != nil {
			return err
		}
		existing, _, err := as.Users().List(ctx, byEq("email", email, 1))
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			// The person already has an account. This tenant never joins another
			// tenant's account; one it created and removed comes back with none of
			// the ways in it had and takes the credential chosen here (below).
			if err := prepareUserAuthorityWrite(ctx, as, existing[0].ID); err != nil {
				return err
			}
			u, err := as.Users().Get(ctx, existing[0].ID)
			if err != nil {
				return err
			}
			member, custodian, err := joinOrReadmit(ctx, as, actor, u, tenant)
			if err != nil {
				return err
			}
			res.Created = false
			// A password for a person who signs in through the organization's single
			// sign-on would open a second way in around it: refused with nothing
			// written, never dropped in silence. An owner who brings back a person they
			// removed can: the password replaces the link, which is how an owner ends one
			// that is somebody else's (sso_link.go).
			replacesLink := custodian && actsAsOwner(actor, tenant)
			if !in.Invite && u.SsoSubject != "" && !replacesLink {
				return ErrSSOAccount
			}
			// Nor is a password ever set on, or said to be set on, a member: an
			// account this tenant does not hold is the person's own, and one it holds
			// is not reset by adding the person again (an account that is no member
			// asks consent above, in either mode).
			if !in.Invite && member {
				if !heldBy(u, tenant) {
					return ErrAccountHasOwnCredentials
				}
				return ErrAlreadyMember
			}
			if custodian {
				// An account this tenant created, removed and alone governs
				// (joinOrConsent) comes back with none of the ways in it had
				// (readmitWithPassword) and takes the credential the administrator chose
				// now, as a new account does: the initial password, or a pending
				// invitation through which the person chooses her own. One that signs
				// in through the organization's single sign-on comes back to that
				// sign-on alone, with no link to set a password.
				if u.SsoSubject == "" && (!in.Invite || !in.Mailed) {
					if err := checkDirectoryPerson(actor, tenant, u, actGiveWayIn); err != nil {
						return err
					}
					// A policy can still name a person who was removed.
					if err := raised.refuse(u.ID, in.Role, nil, actGiveWayIn); err != nil {
						return err
					}
				}
				u, m, err := readmitWithPassword(ctx, as, actor, u, tenant, in.Role, "", passwordHash)
				if err != nil {
					return err
				}
				if !in.Invite && replacesLink {
					if u, _, err = confirmSignIn(ctx, as, actor, u, tenant, true); err != nil {
						return err
					}
				}
				res.User, res.Membership, action = u, m, "membership.readmit"
				switch {
				case !in.Invite:
					return auditAct(ctx, as, actor, "user.set_password", "core.user", u.ID)
				case u.SsoSubject == "":
					return a.issueInvite(ctx, as, actor, tenant, email, in.Role, inviteCred, &res)
				}
				return nil
			}
			res.User = u
			if !member {
				return ErrConsentRequired
			}
		} else {
			// The retained seat seam over a NEW account (reusing an existing one,
			// the branch above, never went through it). Since B10 it is an
			// unconditional no-op: onboarding is never refused for seat reasons.
			if err := a.enforceSeatCapTx(ctx, as); err != nil {
				return err
			}
			u, err := as.Users().Create(ctx, model.User{
				Email: email, DisplayName: in.DisplayName, Status: model.StatusActive,
				PasswordHash: passwordHash, IsSuperadmin: false, // deny-closed: never superadmin
				// The administrator typed the password: the person chooses their own first.
				PasswordChangeRequired: passwordHash != "",
				// This tenant created the account: its credentials are the tenant's.
				CredentialCustody: model.CustodyTenant, CustodyTenantID: tenant,
			})
			if err != nil {
				return err
			}
			if err := auditAct(ctx, as, actor, "user.create", "core.user", u.ID); err != nil {
				return err
			}
			res.User = u
			res.Created = true
			// An invitation of whoever had the address before is not this person's (invitedAccount).
			if err := deleteTenantInvites(ctx, as, email, tenant, false); err != nil {
				return err
			}
			if in.Invite {
				if err := a.issueInvite(ctx, as, actor, tenant, email, in.Role, inviteCred, &res); err != nil {
					return err
				}
			}
		}
		// Onboarding grants a tenant-wide membership (no workspace confinement).
		m, act, err := grantMembershipTx(ctx, as, actor, res.User, tenant, in.Role, model.ID(""))
		if err != nil {
			return err
		}
		res.Membership, action = m, act
		return nil
	})
	if err != nil {
		return OnboardResult{}, err
	}
	a.forgetPasskeys(res.User.ID)
	// The organization reads who was added to it on its own ledger, as for any grant.
	if !res.Membership.ID.IsZero() {
		a.recordMembership(ctx, actor, res.Membership, action)
	}
	return res, nil
}

// issueInvite stores a pending invitation of email into tenant under the
// deployment's invitations policy, audits it, and puts it in res: its id, its
// expiry and the single-use token, which leaves only through res.
func (a *Authenticator) issueInvite(ctx context.Context, as store.AuthScope, actor Principal, tenant model.TenantID, email, role string, cred Credential, res *OnboardResult) error {
	policy, err := invitationPolicyIn(ctx, as)
	if err != nil {
		return err
	}
	exp := model.NewTimestamp(a.clock.Now().Time().Add(policy.TTL()))
	inv, err := as.Invites().Create(ctx, model.UserInvite{
		Email: email, TargetTenantID: tenant, Role: role,
		Selector: cred.Selector, SecretHash: cred.SecretHash,
		ExpiresAt: exp, CreatedBy: actor.Actor(),
	})
	if err != nil {
		return err
	}
	if err := auditAct(ctx, as, actor, "user.invite", "core.user_invite", inv.ID); err != nil {
		return err
	}
	res.InviteID = inv.ID
	res.InviteToken = cred.Token
	res.ExpiresAt = &exp
	return nil
}

// hasOwnSignIn reports whether the account has a way in of its own: a password,
// an identity provider subject, a registered passkey or an authenticator app
// (whose enrolment needed a sign-in). An invitation owns only an account with
// none (inviteStillOwnsAccount).
func hasOwnSignIn(ctx context.Context, as store.AuthScope, u model.User) (bool, error) {
	if u.PasswordHash != "" || u.SsoSubject != "" {
		return true, nil
	}
	keys, _, err := as.WebAuthnCredentials().List(ctx, byEq("user_id", u.ID.String(), 1))
	if err != nil || len(keys) > 0 {
		return len(keys) > 0, err
	}
	apps, _, err := as.TOTPCredentials().List(ctx, byEq("account_id", u.ID.String(), 1))
	return len(apps) > 0, err
}

// AcceptInvite redeems a single-use onboarding token: it sets the account's
// password, activates it, marks the invite used, and mints a fresh session — all
// atomically. An unknown/expired/used token is ErrInviteInvalid (coarse, no
// oracle). It throttles nothing here because the token itself is the high-entropy
// gate; a brute force would have to guess a 256-bit secret.
func (a *Authenticator) AcceptInvite(ctx context.Context, token, password, ip string) (string, model.AuthSession, error) {
	attempt, err := a.beginLogin(ctx, ip)
	if err != nil {
		return "", model.AuthSession{}, err
	}
	if len(password) < MinPasswordLen {
		return "", model.AuthSession{}, ErrWeakPassword
	}
	_, selector, secret, ok := ParseToken(token)
	if !ok {
		return "", model.AuthSession{}, ErrInviteInvalid
	}
	var user model.User
	var invite model.UserInvite
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		var err error
		invite, user, err = a.pendingInvite(ctx, as, selector, secret)
		return err
	}); err != nil {
		return "", model.AuthSession{}, err
	}
	// The invitation proves identity before password-policy evaluation. Hashing is
	// outside the write transaction, like password Login, and invalid tokens never
	// reach it. Both decisive records are revalidated before their first mutation.
	hash, err := hashPassword(ctx, password)
	if err != nil {
		return "", model.AuthSession{}, err
	}
	// The password-login policy decision runs here, once, before the mint (the
	// SSO-mandated account refuses on that reason alone).
	if err := a.enforceRequireSSO(ctx, user); err != nil {
		a.auditLoginBlocked(ctx, "user:"+user.ID.String(), attempt.ip, "sso_required")
		return "", model.AuthSession{}, err
	}
	tok, sess, err := a.mintSession(ctx, attempt, user, user.CustodyScope(), "user.invite.accept", passwordLogin, nil, func(as store.AuthScope) error {
		inv, u, err := a.pendingInvite(ctx, as, selector, secret)
		if err != nil {
			return err
		}
		if inv.ID != invite.ID || inv.Version != invite.Version || u.ID != user.ID || u.Version != user.Version {
			return ErrInviteInvalid
		}
		if err := prepareUserAuthorityWrite(ctx, as, u.ID); err != nil {
			return err
		}
		if err := inviteStillOwnsAccount(ctx, as, inv, u); err != nil {
			return err
		}
		u.PasswordHash = hash
		if _, err := as.Users().Update(ctx, u); err != nil {
			return err
		}
		now := a.clock.Now()
		inv.AcceptedAt = &now
		if _, err := as.Invites().Update(ctx, inv); err != nil {
			return err
		}
		_, err = as.Audit().Append(ctx, model.AuditDraft{
			Actor: "user:" + u.ID.String(), ActorKind: model.ActorUser,
			Action: "user.invite.accept", TargetKind: "core.user_invite", TargetID: inv.ID,
		})
		return err
	}, nil)
	if err != nil {
		if errors.Is(err, ErrInviteInvalid) || errors.Is(err, ErrInvalidCredentials) {
			a.recordLoginFailure(ctx, "user:"+user.ID.String(), ip)
			return "", model.AuthSession{}, ErrInviteInvalid
		}
		return "", model.AuthSession{}, err
	}
	return tok, sess, nil
}

// InvitePreview is what the invitee's page shows before a password is set: the
// address, the role, the organization and who invited them. It carries no secret.
type InvitePreview struct {
	Email  string
	Role   string
	Tenant model.TenantID
	// InvitedBy is the issuing administrator's display name; empty when the
	// invitation was issued by a token or the account has no name.
	InvitedBy string
}

// PreviewInvite reads a pending invitation by its token without spending it. It
// answers every unknown, expired or used token with ErrInviteInvalid, exactly as
// AcceptInvite does, so it is no oracle; the token is the gate.
func (a *Authenticator) PreviewInvite(ctx context.Context, token, ip string) (InvitePreview, error) {
	if _, err := a.beginLogin(ctx, ip); err != nil {
		return InvitePreview{}, err
	}
	_, selector, secret, ok := ParseToken(token)
	if !ok {
		return InvitePreview{}, ErrInviteInvalid
	}
	var out InvitePreview
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		inv, _, err := a.pendingInvite(ctx, as, selector, secret)
		if err != nil {
			return err
		}
		out = InvitePreview{Email: inv.Email, Role: inv.Role, Tenant: inv.TargetTenantID}
		if id, ok := strings.CutPrefix(inv.CreatedBy, "user:"); ok {
			if u, err := as.Users().Get(ctx, model.ID(id)); err == nil {
				out.InvitedBy = u.DisplayName
			}
		}
		return nil
	})
	return out, err
}

// inviteStillOwnsAccount refuses an invitation whose account is no longer
// exactly what the invitation created: active, never a superadmin, with no way
// in of its own (hasOwnSignIn) and no live session, and a member of the
// invitation's tenant only. A person re-admitted after a removal had sessions,
// all ended: only a live one refuses. Redeeming it never writes the account's
// status.
func inviteStillOwnsAccount(ctx context.Context, as store.AuthScope, inv model.UserInvite, u model.User) error {
	if u.Status != model.StatusActive || u.IsSuperadmin {
		return ErrInviteInvalid
	}
	if own, err := hasOwnSignIn(ctx, as, u); err != nil {
		return err
	} else if own {
		return ErrInviteInvalid
	}
	ms, err := drainList(ctx, as.Memberships().List, byEq("user_id", u.ID.String(), 0))
	if err != nil {
		return err
	}
	if len(ms) != 1 || ms[0].TargetTenantID != inv.TargetTenantID {
		return ErrInviteInvalid
	}
	sessions, err := drainList(ctx, as.Sessions().List, byEq("user_id", u.ID.String(), 0))
	if err != nil {
		return err
	}
	for _, session := range sessions {
		if !session.Revoked {
			return ErrInviteInvalid
		}
	}
	return nil
}

// pendingInvite reads both authority records without writing. The caller must
// revalidate them in its mutation after work performed outside the store scope.
func (a *Authenticator) pendingInvite(ctx context.Context, as store.AuthScope, selector, secret string) (model.UserInvite, model.User, error) {
	invites, _, err := as.Invites().List(ctx, byEq("selector", selector, 1))
	if err != nil {
		return model.UserInvite{}, model.User{}, err
	}
	if len(invites) == 0 {
		return model.UserInvite{}, model.User{}, ErrInviteInvalid
	}
	inv := invites[0]
	if inv.AcceptedAt != nil || !a.clock.Now().Before(inv.ExpiresAt) || !SecretMatches(secret, inv.SecretHash) {
		return model.UserInvite{}, model.User{}, ErrInviteInvalid
	}
	u, found, err := invitedAccount(ctx, as, inv)
	if err != nil {
		return model.UserInvite{}, model.User{}, err
	}
	if !found {
		return model.UserInvite{}, model.User{}, ErrInviteInvalid
	}
	return inv, u, nil
}

// invitedAccount is the account that inv invites: the one with its address, which was there when the
// invitation was made (OnboardMember). An address passes to somebody else once its person has another one,
// so an account made after the invitation is not found, and the invitation opens nothing.
func invitedAccount(ctx context.Context, as store.AuthScope, inv model.UserInvite) (u model.User, found bool, err error) {
	users, _, err := as.Users().List(ctx, byEq("email", normalizeEmail(inv.Email), 1))
	if err != nil || len(users) == 0 || inv.CreatedAt.Before(users[0].CreatedAt) {
		return model.User{}, false, err
	}
	return users[0], true, nil
}

// ListPendingInvites returns a tenant's unaccepted, unexpired invitations (no
// token material). It is the console's "pending invites" list.
func (a *Authenticator) ListPendingInvites(ctx context.Context, tenant model.TenantID) ([]model.UserInvite, error) {
	var out []model.UserInvite
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		invites, _, err := as.Invites().List(ctx, model.Query{
			Filters: []model.Filter{{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()}},
			Limit:   1000,
		})
		if err != nil {
			return err
		}
		now := a.clock.Now()
		for _, inv := range invites {
			// Same half-open window as AcceptInvite: pending means strictly before
			// ExpiresAt, so an invite at its exact expiration instant is already gone
			// from the list and the console never offers a token the accept leg refuses.
			if inv.AcceptedAt == nil && now.Before(inv.ExpiresAt) {
				out = append(out, inv)
			}
		}
		return nil
	})
	return out, err
}

// ResendInvite rotates a pending invitation's secret and restarts its expiry,
// so only the new token redeems it. An invitation that opens nobody's account any
// more is refused (ErrInviteInvalid): its mail would reach whoever has the address
// now. It returns the invitation and the new token
// for its one path (see OnboardResult.InviteToken): with toActor the actor's own
// screen, which takes the ceiling of the invited person (checkInvitedCeiling),
// else the invitee's mail.
func (a *Authenticator) ResendInvite(ctx context.Context, actor Principal, tenant model.TenantID, id model.ID, toActor bool) (model.UserInvite, string, error) {
	cred, err := NewCredential(PrefixInvite)
	if err != nil {
		return model.UserInvite{}, "", err
	}
	var raised raisedAnswer
	if toActor {
		if raised, err = a.askRaised(ctx, actor, tenant, roleOf(actor, tenant), "", func(ctx context.Context, as store.AuthScope) (model.ID, error) {
			inv, err := as.Invites().Get(ctx, id)
			if err != nil || inv.TargetTenantID != tenant {
				return "", err
			}
			u, _, err := invitedAccount(ctx, as, inv)
			return u.ID, err
		}); err != nil {
			return model.UserInvite{}, "", err
		}
	}
	var out model.UserInvite
	err = a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		// The same lock order as RevokeInvite: global admission before the row.
		if err := prepareUserAuthorityWrite(ctx, as); err != nil {
			return err
		}
		inv, err := as.Invites().Get(ctx, id)
		if err != nil {
			return err
		}
		if inv.TargetTenantID != tenant {
			return store.ErrNotFound
		}
		if inv.AcceptedAt != nil {
			return ErrInviteInvalid
		}
		// Whoever sends it, a link that opens nobody's account goes to nobody (invitedAccount).
		u, found, err := invitedAccount(ctx, as, inv)
		if err != nil {
			return err
		}
		if !found {
			return ErrInviteInvalid // as at its redemption (pendingInvite)
		}
		if toActor {
			if err := checkInvitedCeiling(ctx, as, actor, inv.TargetTenantID, u, raised); err != nil {
				return err
			}
		}
		inv.Selector, inv.SecretHash = cred.Selector, cred.SecretHash
		policy, err := invitationPolicyIn(ctx, as)
		if err != nil {
			return err
		}
		inv.ExpiresAt = model.NewTimestamp(a.clock.Now().Time().Add(policy.TTL()))
		if out, err = as.Invites().Update(ctx, inv); err != nil {
			return err
		}
		return auditAct(ctx, as, actor, "user.invite.resend", "core.user_invite", id)
	})
	if err != nil {
		return model.UserInvite{}, "", err
	}
	return out, cred.Token, nil
}

// checkInvitedCeiling refuses actor the link of u, invited to tenant, when u is above their
// role, or actor is no owner and u is of the directory or raised: whoever holds it chooses the account's
// password and signs in as that person. The role is the one the person has now, which can
// have changed since the invitation gave it. An actor confined to a workspace gets no link,
// as in OnboardMember: the HTTP PEP refuses the request already, this is the service-layer
// backstop.
func checkInvitedCeiling(ctx context.Context, as store.AuthScope, actor Principal, tenant model.TenantID, u model.User, raised raisedAnswer) error {
	if _, confined := actor.ConfinedWorkspaceIn(tenant); confined {
		return ErrWorkspaceConfined
	}
	grants, subjects, _, err := loadGrants(ctx, as, u.ID, u.IsSuperadmin)
	if err != nil {
		return err
	}
	if err := checkPersonCeiling(actor, tenant, grants[tenant], actNewLink); err != nil {
		return err
	}
	if err := raised.refuse(u.ID, grants[tenant], subjects[tenant], actNewLink); err != nil {
		return err
	}
	return checkDirectoryPerson(actor, tenant, u, actNewLink)
}

// RevokeInvite deletes a pending invitation. It is bound to tenant so a caller
// can only revoke its own tenant's invites (a cross-tenant id reads as not-found).
//
// An invitation grants its membership when it is issued (OnboardMember), so
// revoking one that was never accepted also takes that membership back
// (withdrawInvitedAccount): the address is no member afterwards and nothing it
// was given still works. Deleting an accepted invitation removes nobody.
func (a *Authenticator) RevokeInvite(ctx context.Context, actor Principal, tenant model.TenantID, id model.ID) error {
	return a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		// LOCK ORDER, not authorization. This callback deletes an invitation row and
		// then appends an audit event, and the audit log the auth scope hands out
		// takes the GLOBAL directory lock BEFORE any audit lock. Reaching the
		// invitation row first therefore ran the pair in the INVERSE order to
		// AcceptInvite, which already reaches global through Users().Update and only
		// then locks that same invitation row. On PostgreSQL the two form a real
		// cycle — Accept holds global and waits for the row, Revoke holds the row and
		// waits for global — and one of them dies with a deadlock.
		//
		// The admission door is the compound-callback helper with an EMPTY User set:
		// the invitation's account is not known yet, so it declares none.
		// PrepareUserAuthorityWrite still runs the directory prepare for a
		// zero-length set, which is precisely what is wanted here — it takes global
		// before the first source write and restores the transaction's tenant
		// presentation without bumping H or any tenant epoch. Withdrawing a pending
		// invitation's membership (withdrawInvitedAccount) then declares that one
		// account before its first write, with global already held. Nothing below
		// is relaxed: the tenant check, the coarse not-found and the delete/audit
		// atomicity are unchanged.
		if err := prepareUserAuthorityWrite(ctx, as); err != nil {
			return err
		}
		inv, err := as.Invites().Get(ctx, id)
		if err != nil {
			return err
		}
		if inv.TargetTenantID != tenant {
			return store.ErrNotFound // never a cross-tenant existence oracle
		}
		if inv.AcceptedAt == nil {
			if err := a.withdrawInvitedAccount(ctx, as, actor, inv); err != nil {
				return err
			}
		}
		if err := as.Invites().Delete(ctx, id); err != nil {
			return err
		}
		return auditAct(ctx, as, actor, "user.invite.revoke", "core.user_invite", id)
	})
}

// withdrawInvitedAccount takes back the membership a pending invitation granted
// when it was issued, through the same guards (checkMemberRemovable) and the same
// scoped offboard as a member's removal (membership, group rows, tenant tokens
// and sessions, the retirement record).
// It acts only on the account the invitation still owns (inviteStillOwnsAccount:
// active, never a superadmin, no password, no sign-in subject, no session, a
// member of the invitation's tenant only); any other account behind the address
// is a person in their own right and keeps everything. The account stays, with
// no membership, no password and no invitation: nothing signs in as it, and an
// administrator who invites the address again starts from that account.
func (a *Authenticator) withdrawInvitedAccount(ctx context.Context, as store.AuthScope, actor Principal, inv model.UserInvite) error {
	u, found, err := invitedAccount(ctx, as, inv)
	if err != nil || !found {
		return err
	}
	// RevokeInvite's admission already holds the global directory lock, so no
	// writer moves the account between this check and the offboard, which
	// declares the account before its first write.
	if err := inviteStillOwnsAccount(ctx, as, inv, u); errors.Is(err, ErrInviteInvalid) {
		return nil
	} else if err != nil {
		return err
	}
	// Taking the membership back is a removal of a member, so it runs the guards
	// every removal runs (the admin identity contract): workspace
	// confinement, the role ceiling, self-removal and the last active owner. A
	// refusal refuses the whole revocation, with nothing written.
	if err := checkMemberRemovable(ctx, as, actor, inv.TargetTenantID, u.ID); err != nil {
		return err
	}
	_, err = a.scopedOffboard(ctx, as, actor, u.ID, inv.TargetTenantID, inviteRevokeCause)
	return err
}
