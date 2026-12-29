// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/mail"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Account/credential management errors.
var (
	// ErrSetupComplete means a superadmin already exists, so first-boot setup is
	// closed.
	ErrSetupComplete = errors.New("auth: setup already complete")

	// ErrCoordinationUnavailable means a decision that must be serialized across
	// the cluster could not take its lock, so it refused rather than race. It is
	// RETRYABLE — nothing was written — and it is deliberately distinct from the
	// domain refusals next to it: "someone already did it" and "I could not tell
	// whether anyone did" are different facts, and collapsing them would tell an
	// operator the work is done when nothing was written.
	ErrCoordinationUnavailable = errors.New("auth: coordination unavailable")
	// ErrWeakPassword means a password is shorter than the minimum length.
	ErrWeakPassword = errors.New("auth: password too short")
	// ErrInvalidEmail refuses an address that cannot identify a bare mailbox.
	ErrInvalidEmail = errors.New("Enter a valid email address.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	// ErrAccountExists reports a native account collision without storage details.
	ErrAccountExists = errors.New("An account with that email already exists on this server. To add the person to an organization: People › Invite a person, or olivares members grant.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	// ErrInvalidRole means a role name is not a built-in role.
	ErrInvalidRole = errors.New("auth: invalid role")
	// ErrRoleUnavailable means a built-in role this server does not give.
	ErrRoleUnavailable = errors.New("auth: role not available on this server")
	// ErrInvalidToken means a token specification is internally inconsistent
	// (e.g. superadmin with a bound tenant, or a bound token with no tenant/role).
	ErrInvalidToken = errors.New("auth: invalid token specification")
	// ErrRoleCeiling means the actor tried to grant or mint a role above its own
	// in the target tenant (a vertical privilege-escalation guard). The API maps
	// it to 403.
	ErrRoleCeiling = errors.New("auth: cannot grant a role above your own")
	// ErrWorkspaceConfined guards the confinement at the authority-CHANGING writer
	// paths (token issuance, membership grants) that the Scoped forbid cannot reach —
	// those are tenant-level actions with no resolvable target workspace. A workspace-confined
	// principal may not mint a tenant-wide credential nor author a membership outside its own
	// workspace (either would lift its own confinement). The API maps it to 403.
	ErrWorkspaceConfined = errors.New("auth: a workspace-confined principal cannot perform this tenant-wide action")
)

// SetMemberRoleGate lets this server give the member role: gate answers at each
// assignment whether it may (nil error) or why not. Without it the role is refused
// with ErrRoleUnavailable; a member role already stored keeps applying.
func (a *Authenticator) SetMemberRoleGate(gate func() error) {
	a.memberRole = gate
}

// GivenRoles are the built-in roles this server gives a person, in rank order: every role
// assignableRole admits now. server-info publishes them, so a client offers exactly these.
func (a *Authenticator) GivenRoles() []string {
	out := make([]string, 0, len(BuiltinRoles))
	for _, role := range BuiltinRoles {
		if a.assignableRole(role) == nil {
			out = append(out, role)
		}
	}
	return out
}

// assignableRole refuses a role that is not built in (ErrInvalidRole) and the
// member role on a server whose gate does not give it.
func (a *Authenticator) assignableRole(role string) error {
	if !IsRole(role) {
		return ErrInvalidRole
	}
	if role != RoleMember {
		return nil
	}
	return MemberRoleGiven(a.memberRole)
}

// MemberRoleGiven answers whether gate lets this server give the member role now: nil when
// it does, the gate's own refusal, or ErrRoleUnavailable without a gate. Every path that
// gives the role (a person, a token, a group mapping, a scoped grant, a custom role's base,
// an event subscription) asks it, so each refuses with the same answer.
func MemberRoleGiven(gate func() error) error {
	if gate == nil {
		return ErrRoleUnavailable
	}
	return gate()
}

// checkRoleCeiling refuses roles above the actor's role in the target tenant.
// Only an account-wide superadmin is exempt; tenant entry carries the owner role.
func checkRoleCeiling(actor Principal, tenant model.TenantID, role string) error {
	if actor.Superadmin && actor.SessionScope().IsZero() {
		return nil
	}
	actorRole, ok := actor.RoleIn(tenant)
	if !ok || !RoleCovers(actorRole, role) {
		return ErrRoleCeiling
	}
	return nil
}

// MinPasswordLen is the minimum accepted password length.
const MinPasswordLen = 8

// HasAnyUser reports whether any user exists. It is the first-boot setup gate,
// re-checked transactionally per request rather than cached in a flag.
func (a *Authenticator) HasAnyUser(ctx context.Context) (bool, error) {
	var exists bool
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		us, _, err := as.Users().List(ctx, model.Query{Limit: 1})
		exists = len(us) > 0
		return err
	})
	return exists, err
}

// NewUser is the input to CreateUser.
type NewUser struct {
	Email       string
	DisplayName string
	Password    string
	Superadmin  bool
	// Tenant, when set, is granted Role in the create transaction (optionally
	// confined to WorkspaceID), so the account and its first membership commit
	// together or not at all. An existing account is never joined afterwards.
	Tenant      model.TenantID
	Role        string
	WorkspaceID model.ID
}

// bootstrapLockKey serializes first-boot bootstrap across every process on the
// same database. It is a single global key with no tenant in it on purpose: the
// decision it protects is "does ANY user exist", which is global by definition —
// a per-tenant key would let two tenants bootstrap two "first" superadmins.
const bootstrapLockKey = "auth.bootstrap"

// bootstrapRendezvous is a TEST SEAM, nil in production and called on the way in
// to the bootstrap transaction, BEFORE the lock is taken.
//
// It exists because the defect this file guards against is an INTERLEAVING, and a
// test that merely starts goroutines together does not produce one: measured on a
// live PostgreSQL, six concurrent bootstraps released by a channel close ran
// sequentially — five of them read the winner's committed row and correctly
// declined, so the suite passed WITH THE LOCK REMOVED. The same six, made to hold
// at a barrier after their read, produced SIX superadmins. A race that only
// reproduces when the scheduler cooperates is a race the suite cannot police.
//
// The seam is placed BEFORE the lock on purpose: a rendezvous placed after it
// would deadlock the very serialization it is meant to observe, and a test that
// hangs when the code is CORRECT is worse than no test.
var bootstrapRendezvous func()

// lockBootstrapTransaction takes the cluster-wide bootstrap lock on the
// transaction that is about to run count==0 + insert.
//
// WHY IT IS NOT ENOUGH TO BE ATOMIC: the check and the insert already share one
// transaction, and on SQLite the single writer serializes them. On PostgreSQL
// they do not serialize — two concurrent setup calls can both read zero users
// under READ COMMITTED and both proceed; only UNIQUE(email) stops them, and only
// when the two racing operators typed the SAME email. Two DIFFERENT emails race
// to two superadmins, which is precisely the "first user" invariant this path
// exists to hold.
//
// It FAILS CLOSED when the scope cannot lock, because store.TransactionLocker
// says a correctness-sensitive caller must: a store decorator that dropped the
// capability would otherwise silently restore the race it is meant to remove,
// and a bootstrap that races is worse than a bootstrap that refuses — the
// operator can retry a refusal, but cannot un-create a second superadmin.
func lockAuthTransaction(ctx context.Context, as store.AuthScope, key string) error {
	locker, ok := as.(store.TransactionLocker)
	if !ok {
		return fmt.Errorf("%w: %s cannot serialize: store scope provides no transaction lock", ErrCoordinationUnavailable, key)
	}
	if err := locker.LockTransaction(ctx, key); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrCoordinationUnavailable, key, err)
	}
	return nil
}

func lockBootstrapTransaction(ctx context.Context, as store.AuthScope) error {
	return lockAuthTransaction(ctx, as, bootstrapLockKey)
}

// BootstrapSuperadmin creates the first superadmin during first-boot setup,
// WITHOUT a tenant membership. It is the credential-only bootstrap used where the
// caller provisions no tenant of its own (the demo estate seeds its own org, the
// unit tests drive the authenticator directly). The first-boot API path uses
// BootstrapSuperadminOwning: a superadmin with no membership has no tenant to act
// in, which is exactly the unusable estate documented there.
func (a *Authenticator) BootstrapSuperadmin(ctx context.Context, email, password string) (model.User, error) {
	u, _, err := a.BootstrapSuperadminOwning(ctx, email, password, "")
	return u, err
}

// BootstrapSuperadminOwning creates the first superadmin during first-boot setup
// and, when tenant is non-zero, grants it the OWNER role in that tenant. It is
// atomic: it refuses (ErrSetupComplete) if any user already exists, and the
// check+insert+grant run in ONE transaction, so the account and its first
// membership commit together or not at all. On SQLite (the single-node default)
// the single writer serializes concurrent setup attempts; the UNIQUE(email) index
// is the backstop. (A Postgres advisory lock around bootstrap is a documented
// hardening follow-up.)
//
// The membership is what makes a fresh install usable: every tenant-scoped route
// resolves its tenant from the caller's grants or an explicit header, so a
// superadmin with zero grants has no tenant to select and the console can only
// ever be told "tenant required". The CALLER creates the tenant first and passes
// its id here (the auth partition holds no cross-tenant foreign key, so this
// method does not — and cannot — verify the org row exists).
func (a *Authenticator) BootstrapSuperadminOwning(ctx context.Context, email, password string, tenant model.TenantID) (model.User, model.Membership, error) {
	return a.BootstrapSuperadminNamed(ctx, email, "", password, tenant)
}

// bootstrapDefaultName is the first superadmin's display name when setup gives none:
// what people read for an administrator who did not say who they are.
const bootstrapDefaultName = "Administrator"

// maxBootstrapNameLen bounds the first superadmin's display name, in characters.
const maxBootstrapNameLen = 128

// ErrBadDisplayName refuses a display name setup cannot show as given.
var ErrBadDisplayName = errors.New("auth: display name must contain at most 128 characters without control characters")

// ValidateBootstrapName refuses a first superadmin's display name that setup cannot show
// as given; the setup route asks it before it provisions anything.
func ValidateBootstrapName(displayName string) error {
	name := strings.TrimSpace(displayName)
	if utf8.RuneCountInString(name) > maxBootstrapNameLen || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return ErrBadDisplayName
	}
	return nil
}

// BootstrapSuperadminNamed is BootstrapSuperadminOwning for a first superadmin who gives
// their name at setup, the way every person added later does: people then read who
// invited them and who acted. An empty name (after trimming) keeps bootstrapDefaultName.
func (a *Authenticator) BootstrapSuperadminNamed(ctx context.Context, email, displayName, password string, tenant model.TenantID) (model.User, model.Membership, error) {
	if err := ValidateBootstrapName(displayName); err != nil {
		return model.User{}, model.Membership{}, err
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = bootstrapDefaultName
	}
	if err := ValidateEmail(email); err != nil {
		return model.User{}, model.Membership{}, err
	}
	if len(password) < MinPasswordLen {
		return model.User{}, model.Membership{}, ErrWeakPassword
	}
	if !tenant.IsZero() && tenant.IsSystem() {
		// The reserved system tenant is the auth partition itself, never a business
		// tenant a human is granted a role in.
		return model.User{}, model.Membership{}, ClientErrorf(ErrInvalidToken, "invalid tenant")
	}
	hash, err := hashPassword(ctx, password)
	if err != nil {
		return model.User{}, model.Membership{}, err
	}
	var (
		outUser model.User
		outMem  model.Membership
	)
	mutErr := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if bootstrapRendezvous != nil {
			bootstrapRendezvous()
		}
		if err := lockBootstrapTransaction(ctx, as); err != nil {
			return err
		}
		existing, _, err := as.Users().List(ctx, model.Query{Limit: 1})
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			return ErrSetupComplete
		}
		u, err := as.Users().Create(ctx, model.User{
			Email: normalizeEmail(email), DisplayName: name,
			Status: model.StatusActive, PasswordHash: hash, IsSuperadmin: true,
			CredentialCustody: model.CustodyDeployment,
		})
		if err != nil {
			return err
		}
		outUser = u
		if _, err := as.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: "user.bootstrap", TargetKind: "core.user", TargetID: u.ID,
		}); err != nil {
			return err
		}
		if tenant.IsZero() {
			return nil
		}
		// A direct Create, not grantMembershipTx: there is provably no membership to
		// upsert (no user existed a statement ago) and no acting principal to check a
		// role ceiling against — provisioning is attributed to the system, exactly
		// like the user.bootstrap event above.
		m, err := as.Memberships().Create(ctx, model.Membership{
			UserID: u.ID, TargetTenantID: tenant, Role: RoleOwner,
		})
		if err != nil {
			return err
		}
		outMem = m
		_, err = as.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: "membership.bootstrap", TargetKind: "core.membership", TargetID: m.ID,
		})
		return err
	})
	if mutErr != nil {
		return model.User{}, model.Membership{}, mutErr
	}
	return outUser, outMem, nil
}

// TenantHasMembership reports whether ANY membership targets tenant. It is the
// ownership probe first-boot setup consults before rolling back a tenant it
// provisioned: a tenant that already has a member belongs to a superadmin that
// won the bootstrap race, and must never be dropped by the loser's compensation.
func (a *Authenticator) TenantHasMembership(ctx context.Context, tenant model.TenantID) (bool, error) {
	if tenant.IsZero() || tenant.IsSystem() {
		return false, nil
	}
	var found bool
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		ms, _, err := as.Memberships().List(ctx, model.Query{
			Filters: []model.Filter{{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()}},
			Limit:   1,
		})
		found = len(ms) > 0
		return err
	})
	return found, err
}

// CreateUser creates an operator account, recording the acting principal.
func (a *Authenticator) CreateUser(ctx context.Context, actor Principal, in NewUser) (model.User, error) {
	u, _, err := a.CreateUserWithMembership(ctx, actor, in)
	return u, err
}

// CreateUserWithMembership creates a deployment account and, when in.Tenant is
// set, grants its first membership in the same transaction. The deployment
// created the account, so its credentials are the deployment's.
func (a *Authenticator) CreateUserWithMembership(ctx context.Context, actor Principal, in NewUser) (model.User, model.Membership, error) {
	if err := ValidateEmail(in.Email); err != nil {
		return model.User{}, model.Membership{}, err
	}
	if in.Password != "" && len(in.Password) < MinPasswordLen {
		return model.User{}, model.Membership{}, ErrWeakPassword
	}
	if !in.Tenant.IsZero() {
		if in.Tenant.IsSystem() {
			return model.User{}, model.Membership{}, ClientErrorf(ErrInvalidToken, "invalid tenant")
		}
		if err := a.assignableRole(in.Role); err != nil {
			return model.User{}, model.Membership{}, err
		}
		if err := checkRoleCeiling(actor, in.Tenant, in.Role); err != nil {
			return model.User{}, model.Membership{}, err
		}
	}
	var hash string
	if in.Password != "" {
		h, err := hashPassword(ctx, in.Password)
		if err != nil {
			return model.User{}, model.Membership{}, err
		}
		hash = h
	}
	var deptJoin groupJoin
	if !in.Tenant.IsZero() && !in.WorkspaceID.IsZero() {
		var err error
		if deptJoin, err = a.departmentJoinAuthority(ctx, actor, in.Tenant, "", in.WorkspaceID); err != nil {
			return model.User{}, model.Membership{}, err
		}
	}
	var (
		out    model.User
		mem    model.Membership
		action string
	)
	err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		// The retained seat seam. Since B10 it is an unconditional no-op (accounts
		// are unlimited in every self-hosted tier); the call stays so the "no seat
		// figure gates account creation" invariant lives in ONE place (seatcap.go).
		if err := a.enforceSeatCapTx(ctx, as); err != nil {
			return err
		}
		u, err := as.Users().Create(ctx, model.User{
			Email: normalizeEmail(in.Email), DisplayName: in.DisplayName,
			Status: model.StatusActive, PasswordHash: hash, IsSuperadmin: in.Superadmin,
			// The administrator typed the password: the person chooses their own
			// first, the same as an onboarded person (OnboardMember). First-boot
			// setup (Bootstrap) is the person's own choice and is not marked.
			PasswordChangeRequired: hash != "",
			CredentialCustody:      model.CustodyDeployment,
		})
		if err != nil {
			if errors.Is(err, store.ErrConflict) {
				return ErrAccountExists
			}
			return err
		}
		out = u
		if err := auditAct(ctx, as, actor, "user.create", "core.user", u.ID); err != nil {
			return err
		}
		if in.Tenant.IsZero() {
			return nil
		}
		mem, action, err = grantMembershipJoinTx(ctx, as, actor, u, in.Tenant, in.Role, in.WorkspaceID, deptJoin)
		return err
	})
	if err != nil {
		return model.User{}, model.Membership{}, err
	}
	if !mem.ID.IsZero() {
		a.recordMembership(ctx, actor, mem, action)
	}
	return out, mem, nil
}

// ValidateEmail accepts a bare mailbox after the existing account normalization.
// Internal domains remain valid; display names, address lists and malformed
// mailboxes cannot become native login identifiers. It does not check delivery.
func ValidateEmail(email string) error {
	email = normalizeEmail(email)
	address, err := mail.ParseAddress(email)
	if err != nil || address.Name != "" || address.Address != email {
		return ErrInvalidEmail
	}
	return nil
}

// SetPassword sets a user's password (admin reset or self-service), re-hashing
// with the current parameters. The hash, all account-session revocations and
// audit commit together; callers and derived managed bearers must reauthenticate.
// The account's passkeys and authenticator app stay (RecoverPasskeys removes passkeys);
// an organization's own reset of a member ends them (ResetMemberPassword).
// The server's administrator also confirms with it the address of another account, as
// an owner does with a reset (ResetMemberPassword), for one that no organization holds.
func (a *Authenticator) SetPassword(ctx context.Context, actor Principal, userID model.ID, password string) error {
	if len(password) < MinPasswordLen {
		return ErrWeakPassword
	}
	hash, err := hashPassword(ctx, password)
	if err != nil {
		return err
	}
	defer a.forgetPasskeys(userID)
	return a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := prepareUserAuthorityWrite(ctx, as, userID); err != nil {
			return err
		}
		u, err := as.Users().Get(ctx, userID)
		if err != nil {
			return err
		}
		var ended map[string]any
		if actor.Superadmin && actor.SessionScope().IsZero() && actor.UserID != userID {
			if u, ended, err = confirmSignIn(ctx, as, actor, u, "", u.SsoLinkUnconfirmed); err != nil {
				return err
			}
		}
		return setPasswordTx(ctx, as, actor, u, hash, ended)
	})
}

// setPasswordTx gives u the password hash, ends every session of the account and
// audits user.set_password, with what else the caller ended (nil for nothing), in the
// caller's transaction under the account's authority lock. A password someone else typed
// is changed by its person at the next sign-in.
func setPasswordTx(ctx context.Context, as store.AuthScope, actor Principal, u model.User, hash string, ended map[string]any) error {
	u.PasswordHash = hash
	u.PasswordChangeRequired = actor.UserID != u.ID
	if _, err := as.Users().Update(ctx, u); err != nil {
		return err
	}
	if _, err := revokeAccountSessions(ctx, as, u.ID); err != nil {
		return err
	}
	subject, err := actor.AttributableActor()
	if err != nil {
		return err
	}
	meta := actor.AuditMeta()
	if meta == nil {
		meta = ended
	} else {
		maps.Copy(meta, ended)
	}
	event, err := as.Audit().Append(ctx, model.AuditDraft{
		Actor: subject, ActorKind: actor.ActorKind(),
		Action: "user.set_password", TargetKind: "core.user", TargetID: u.ID,
		Meta: meta,
	})
	if err != nil {
		return err
	}
	if event.Seq <= 0 {
		return store.ErrDirectoryUnavailable
	}
	return nil
}

// revokeAccountSessions ends every session of the account but those begun with a
// method in keep, in the caller's transaction, and returns how many were still
// live: after a password change the person, and the bearers derived from their
// sessions, authenticate again.
func revokeAccountSessions(ctx context.Context, as store.AuthScope, user model.ID, keep ...sessionLoginMethod) (int, error) {
	ids, err := revokeAccountSessionsIDs(ctx, as, user, keep...)
	return len(ids), err
}

// revokeAccountSessionsIDs revokes every non-revoked session (including pending
// pairing rows) of user but those begun with a method in keep, in the caller's
// transaction, and returns their IDs.
func revokeAccountSessionsIDs(ctx context.Context, as store.AuthScope, user model.ID, keep ...sessionLoginMethod) ([]model.ID, error) {
	sessions, err := drainList(ctx, as.Sessions().List, byEq("user_id", user.String(), 0))
	if err != nil {
		return nil, err
	}
	var ended []model.ID
	for _, session := range sessions {
		if session.Revoked || slices.ContainsFunc(keep, func(m sessionLoginMethod) bool { return slices.Contains(session.AMR, string(m)) }) {
			continue
		}
		session.Revoked = true
		if _, err := as.Sessions().Update(ctx, session); err != nil {
			return ended, err
		}
		ended = append(ended, session.ID)
	}
	return ended, nil
}

// GrantMembership grants (or updates) a user's role in a tenant, OPTIONALLY confining the
// membership to one workspace (a non-zero workspaceID scopes the grant to that
// workspace; zero is the historical tenant-wide membership). The workspace id belongs to
// the GRANTED tenant's space; the CALLER (the API handler) validates it exists there before
// calling — the auth store holds no cross-tenant foreign key.
func (a *Authenticator) GrantMembership(ctx context.Context, actor Principal, userID model.ID, tenant model.TenantID, role string, workspaceID model.ID) (model.Membership, error) {
	if err := a.assignableRole(role); err != nil {
		return model.Membership{}, err
	}
	if tenant.IsZero() || tenant.IsSystem() {
		return model.Membership{}, ClientErrorf(ErrInvalidToken, "invalid tenant")
	}
	if err := checkRoleCeiling(actor, tenant, role); err != nil {
		return model.Membership{}, err
	}
	// a workspace-confined actor may author memberships ONLY within its OWN workspace.
	// A tenant-wide (zero) or foreign-workspace grant would lift a confinement — its own (if it
	// re-grants itself tenant-wide) or another member's — and reach outside the fence. This is
	// the authority-changing writer the Scoped forbid cannot gate (membership:write is a
	// tenant-level action with no resolvable target workspace), so it is enforced here.
	if confinedWS, confined := actor.ConfinedWorkspaceIn(tenant); confined && workspaceID != confinedWS {
		return model.Membership{}, ErrWorkspaceConfined
	}
	if err := a.requireAccount(ctx, userID); err != nil {
		return model.Membership{}, err
	}
	var deptJoin groupJoin
	if !workspaceID.IsZero() {
		var err error
		if deptJoin, err = a.departmentJoinAuthority(ctx, actor, tenant, userID, workspaceID); err != nil {
			return model.Membership{}, err
		}
	}
	var (
		out    model.Membership
		action string
	)
	defer a.forgetPasskeys(userID)
	err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		// A grant never joins an account that is not already a member: a member
		// takes the re-grant path, an account this tenant created and removed is
		// re-admitted once its removal completed, and any other account answers
		// ErrConsentRequired with nothing written.
		if err := prepareUserAuthorityWrite(ctx, as, userID); err != nil {
			return err
		}
		u, err := as.Users().Get(ctx, userID)
		if err != nil {
			return err
		}
		member, custodian, err := joinOrReadmit(ctx, as, actor, u, tenant)
		if err != nil {
			return err
		}
		if custodian {
			if !workspaceID.IsZero() {
				if err := deptJoin.checkDepartmentChain(ctx, as, actor, tenant, workspaceID); err != nil {
					return err
				}
				if deptJoin.granted {
					if err := refuseSelfRaise(ctx, as, actor, tenant, u.ID, RoleOwner); err != nil {
						return err
					}
				}
				if deptJoin.raises && RoleCovers(RoleAdmin, role) {
					if err := endGivenWaysIn(ctx, as, actor, u.ID, tenant, RoleOwner); err != nil {
						return err
					}
				}
			}
			action = "membership.readmit"
			out, err = readmitCustodian(ctx, as, actor, u, tenant, role, workspaceID)
			return err
		}
		if !member {
			return ErrConsentRequired
		}
		out, action, err = grantMembershipJoinTx(ctx, as, actor, u, tenant, role, workspaceID, deptJoin)
		return err
	})
	if err == nil {
		a.recordMembership(ctx, actor, out, action)
	}
	return out, err
}

// recordMembership puts a membership act that has committed on the granted
// tenant's own chain, as recordLeaver does for a departure. The auth partition's
// events land on the system chain, which the organization's administrator cannot
// read, so without this the organization holds no record of who was added to it,
// with which role, by whom. The event names the account, the membership, its role
// and its workspace confinement in this tenant, and the actor without its local
// provenance, which stays on the system chain. action is the one the system chain
// recorded for the same act.
//
// It has recordLeaver's limits and for the same reason: no one transaction spans
// both chains, so the append follows the commit, is detached from the request's
// cancellation, and a failure is logged with the system chain's event as the only
// record.
func (a *Authenticator) recordMembership(ctx context.Context, actor Principal, m model.Membership, action string) {
	subject, err := actor.AttributableActor()
	if err != nil {
		a.log.Error("auth: membership not recorded on the tenant ledger; "+action+" is on the system chain",
			"tenant", m.TargetTenantID.String(), "user", m.UserID.String(), "membership", m.ID.String(), "err", err)
		return
	}
	a.recordMembershipAs(ctx, subject, actor.ActorKind(), m, action)
}

// joinedMembership is a membership a sign-in's transaction created or readmitted, recorded on
// the organization's own chain once that transaction has committed. A zero ID records nothing.
type joinedMembership struct {
	membership model.Membership
	action     string
	// actor is the principal the system chain named; nil is the system itself.
	actor *Principal
}

func (a *Authenticator) recordJoined(ctx context.Context, j joinedMembership) {
	switch {
	case j.membership.ID.IsZero():
	case j.actor != nil:
		a.recordMembership(ctx, *j.actor, j.membership, j.action)
	default:
		a.recordMembershipAs(ctx, model.ActorSystem, model.ActorSystem, j.membership, j.action)
	}
}

// recordMembershipAs is recordMembership for an actor already resolved to its subject.
func (a *Authenticator) recordMembershipAs(ctx context.Context, subject string, kind string, m model.Membership, action string) {
	meta := map[string]any{"membership": m.ID.String(), "role": m.Role}
	if !m.WorkspaceID.IsZero() {
		meta["workspace_id"] = m.WorkspaceID.String()
	}
	if err := a.appendTenantEventAs(context.WithoutCancel(ctx), subject, kind, m.TargetTenantID, action, m.UserID, meta); err != nil {
		a.log.Error("auth: membership not recorded on the tenant ledger; "+action+" is on the system chain",
			"tenant", m.TargetTenantID.String(), "user", m.UserID.String(), "membership", m.ID.String(), "err", err)
	}
}

// grantMembershipTx upserts u's membership of tenant at role and audits it,
// INSIDE the caller's auth transaction. It is the shared core of GrantMembership
// and the onboarding path (OnboardMember), so a user created and granted access in
// one transaction shares its atomicity. The caller is responsible for the validity
// of role and for its ceiling (GrantMembership checks them up front; OnboardMember
// before opening its transaction); the ceiling on the person is checked here.
func grantMembershipTx(ctx context.Context, as store.AuthScope, actor Principal, u model.User, tenant model.TenantID, role string, workspaceID model.ID) (model.Membership, string, error) {
	return grantMembershipJoinTx(ctx, as, actor, u, tenant, role, workspaceID, groupJoin{})
}

func grantMembershipJoinTx(ctx context.Context, as store.AuthScope, actor Principal, u model.User, tenant model.TenantID, role string, workspaceID model.ID, deptJoin groupJoin) (model.Membership, string, error) {
	existing, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{
		{Column: "user_id", Op: model.OpEq, Value: u.ID.String()},
		{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()},
	}, Limit: 1})
	if err != nil {
		return model.Membership{}, "", err
	}
	if len(existing) > 0 {
		m := existing[0]
		// Guard the TARGET's current role too: a non-superadmin actor may not modify
		// (e.g. demote or confine) a member who already outranks the actor — checking only
		// the NEW role would let an admin overwrite an owner's membership. It is the role the
		// person holds now, which a group may give them, as for their removal
		// (checkMemberRemovable). A re-grant that changes nothing takes nothing from them.
		if m.Role != role || m.WorkspaceID != workspaceID {
			grants, _, _, err := loadGrants(ctx, as, u.ID, u.IsSuperadmin)
			if err != nil {
				return model.Membership{}, "", err
			}
			ceiling, act := grants[tenant], actChangeRole
			if u.IsSuperadmin {
				ceiling = RoleOwner
			}
			if m.Role == role {
				act = actConfine
			}
			if err := checkPersonCeiling(actor, tenant, ceiling, act); err != nil {
				return model.Membership{}, "", err
			}
		}
		// A person's role is changed by another administrator, never by themselves: one
		// who lowered their own role could not take it back, and one who raised it would
		// grant themselves what nobody gave them. A re-grant at the same role, which may
		// change the workspace confinement, is not a role change. An API token of theirs is
		// themselves here: with it, a request that began before another administrator lowered
		// them could give them back the role that was taken.
		if actsAsPerson(actor, u.ID) && m.Role != role {
			return model.Membership{}, "", ErrSelfRoleChange
		}
		// The organization keeps an active owner: a re-grant that takes a tenant-wide
		// owner out of that role, by a lower role or a workspace confinement, needs
		// another one.
		if m.Role == RoleOwner && m.WorkspaceID.IsZero() && (role != RoleOwner || !workspaceID.IsZero()) {
			if err := keepsAnActiveOwner(ctx, as, tenant, u.ID); errors.Is(err, ErrLastOwner) {
				return model.Membership{}, "", lastOwnerRoleChange{}
			} else if err != nil {
				return model.Membership{}, "", err
			}
		}
		// A re-grant fully specifies the membership: it sets both the role AND the workspace
		// confinement, so a re-grant can narrow a tenant-wide member to a workspace or
		// widen a confined one back (both within the granter's role ceiling, checked above).
		// A changed role is audited as membership.role_change; a re-grant at the same role
		// (a workspace confinement changed) stays membership.update.
		action := "membership.update"
		if m.Role != role {
			action = "membership.role_change"
		}
		if !workspaceID.IsZero() && m.WorkspaceID != workspaceID {
			if err := deptJoin.checkDepartmentChain(ctx, as, actor, tenant, workspaceID); err != nil {
				return model.Membership{}, "", err
			}
			if deptJoin.granted {
				if err := refuseSelfRaise(ctx, as, actor, tenant, m.UserID, RoleOwner); err != nil {
					return model.Membership{}, "", err
				}
			}
		}
		// A new owner, or a member placed in a department with an admin-capable scoped
		// grant, keeps nothing they were given to sign in with and have not made their own.
		waysInRole := role
		if deptJoin.raises && RoleCovers(RoleAdmin, waysInRole) {
			waysInRole = RoleOwner
		}
		if err := endGivenWaysIn(ctx, as, actor, m.UserID, tenant, waysInRole); err != nil {
			return model.Membership{}, "", err
		}
		m.Role = role
		m.WorkspaceID = workspaceID
		updated, err := as.Memberships().Update(ctx, m)
		if err != nil {
			return model.Membership{}, "", err
		}
		return updated, action, auditAct(ctx, as, actor, action, "core.membership", updated.ID)
	}
	if !workspaceID.IsZero() {
		if err := deptJoin.checkDepartmentChain(ctx, as, actor, tenant, workspaceID); err != nil {
			return model.Membership{}, "", err
		}
	}
	created, err := as.Memberships().Create(ctx, model.Membership{UserID: u.ID, TargetTenantID: tenant, Role: role, WorkspaceID: workspaceID})
	if err != nil {
		return model.Membership{}, "", err
	}
	return created, "membership.grant", auditAct(ctx, as, actor, "membership.grant", "core.membership", created.ID)
}

// TokenSpec is the input to IssueToken.
type TokenSpec struct {
	Name        string
	BoundTenant model.TenantID
	Role        string
	Superadmin  bool
	ExpiresAt   *model.Timestamp
}

// IssueToken mints an API token and returns the secret token string (shown once)
// plus the stored record (without the secret). A superadmin token must be
// unbound; a bound token must name a tenant and a valid role. A token an agent
// issues acts as that agent, and ends with it.
func (a *Authenticator) IssueToken(ctx context.Context, actor Principal, spec TokenSpec) (string, model.APIToken, error) {
	if err := a.checkTokenSpec(actor, spec, true); err != nil {
		return "", model.APIToken{}, err
	}
	agentRef, err := a.registeredAgentOf(ctx, actor, spec.BoundTenant)
	if err != nil {
		return "", model.APIToken{}, err
	}
	binding := agentBinding(actor, spec.Role, agentRef)
	cred, err := NewCredential(PrefixToken)
	if err != nil {
		return "", model.APIToken{}, err
	}
	owed := a.owesStepUp(ctx, actor)
	var stored model.APIToken
	err = a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		var err error
		stored, err = createToken(ctx, as, actor, spec, cred, binding, owed)
		return err
	})
	if err != nil {
		return "", model.APIToken{}, err
	}
	return cred.Token, stored, nil
}

// RotateToken replaces the stored token old with a new one of the same name, tenant,
// role, expiry and delegation binding, and revokes old with its exchanged subtree, in one
// transaction: the replacement exists exactly when the old token is gone. The role is
// carried, not given anew, so the member role gate is not asked: a member token stored on a
// server that no longer gives the role (Community) still rotates. The actor's ceiling and
// confinement are asked as at issue.
func (a *Authenticator) RotateToken(ctx context.Context, actor Principal, old model.APIToken) (string, model.APIToken, error) {
	spec := TokenSpec{
		Name: old.Name, BoundTenant: old.BoundTenantID,
		Role: old.Role, Superadmin: old.IsSuperadmin, ExpiresAt: old.ExpiresAt,
	}
	if err := a.checkTokenSpec(actor, spec, false); err != nil {
		return "", model.APIToken{}, err
	}
	binding, err := a.rotatedBinding(ctx, actor, old)
	if err != nil {
		return "", model.APIToken{}, err
	}
	cred, err := NewCredential(PrefixToken)
	if err != nil {
		return "", model.APIToken{}, err
	}
	owed := a.owesStepUp(ctx, actor)
	var stored model.APIToken
	err = a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		current, err := as.Tokens().Get(ctx, old.ID)
		if err != nil {
			return err
		}
		if current.Revoked {
			return fmt.Errorf("%w: the token is revoked", ErrInvalidToken)
		}
		if stored, err = createToken(ctx, as, actor, spec, cred, binding, owed); err != nil {
			return err
		}
		return revokeTokenTree(ctx, as, actor, old.ID)
	})
	if err != nil {
		return "", model.APIToken{}, err
	}
	return cred.Token, stored, nil
}

// checkTokenSpec refuses a token spec the actor may not hold. give says the role is
// given by this call (an issue), so the server's gate for the member role is asked; a
// rotation carries the stored role and does not ask it.
func (a *Authenticator) checkTokenSpec(actor Principal, spec TokenSpec, give bool) error {
	if spec.Superadmin {
		if !spec.BoundTenant.IsZero() {
			return ClientErrorf(ErrInvalidToken, "superadmin token must be unbound")
		}
		// Only a superadmin may mint a superadmin (system-role) token.
		if !actor.Superadmin || !actor.SessionScope().IsZero() {
			return ErrRoleCeiling
		}
		return nil
	}
	if spec.BoundTenant.IsZero() || spec.BoundTenant.IsSystem() || !IsRole(spec.Role) {
		return ClientErrorf(ErrInvalidToken, "bound token needs a non-system tenant and a role")
	}
	if give {
		if err := a.assignableRole(spec.Role); err != nil {
			return err
		}
	}
	// A token may not carry a role above the actor's own role in that tenant.
	if err := checkRoleCeiling(actor, spec.BoundTenant, spec.Role); err != nil {
		return err
	}
	// A workspace-confined principal cannot mint a token. The token stores no confinement
	// of its own: it follows its owner's while that lasts, and would be tenant-wide once it
	// is lifted (deny-closed; no scoped policy sees this tenant-level issuance path).
	if _, confined := actor.ConfinedWorkspaceIn(spec.BoundTenant); confined {
		return ErrWorkspaceConfined
	}
	return nil
}

// tokenBinding is what a token is bound to beside its tenant and role: the agent it acts
// as and what its exchange narrowed it to. The zero value binds nothing.
type tokenBinding struct {
	agentRef, scope, audience string
	actAs, parent             model.ID
}

// agentBinding binds a token of role that holder makes to the agent holder acts as, for the
// same person, in the form an exchange stores, so it is read as the same thing: one agent
// acting as itself (principalEvidenceAgentOBOToken).
func agentBinding(holder Principal, role, agentRef string) tokenBinding {
	if agentRef == "" {
		return tokenBinding{}
	}
	actAs, _ := holder.ActAs()
	return tokenBinding{agentRef: agentRef, scope: canonicalAgentScope(role), actAs: actAs}
}

// rotatedBinding is what the replacement of old is bound to: what old was. Only the agent
// old acts as, or that agent's sponsor, may hold a token that acts as it. A token of no
// agent that an agent rotates is that agent's from then on, like one it issues.
func (a *Authenticator) rotatedBinding(ctx context.Context, actor Principal, old model.APIToken) (tokenBinding, error) {
	holder, err := a.registeredAgentOf(ctx, actor, old.BoundTenantID)
	if err != nil {
		return tokenBinding{}, err
	}
	if old.Purpose != "" || !tokenCarriesDelegationBinding(old) {
		return agentBinding(actor, old.Role, holder), nil
	}
	kept := tokenBinding{
		agentRef: old.AgentRef, scope: old.Scope, audience: old.Audience,
		actAs: old.ActAsUserID, parent: old.ParentTokenID,
	}
	switch {
	case kept.agentRef == holder:
		if kept.actAs.IsZero() {
			kept.actAs, _ = actor.ActAs()
		}
		return kept, nil
	case kept.agentRef == "":
		kept.agentRef = holder
		return kept, nil
	case holder != "":
		return tokenBinding{}, ClientErrorf(ErrInvalidToken, "only agent %q or its sponsor can rotate it", kept.agentRef)
	}
	why, err := a.checkAgentSponsor(ctx, old.BoundTenantID, kept.agentRef, actor.UserID)
	if err != nil {
		return tokenBinding{}, err
	}
	if why != "" {
		return tokenBinding{}, ClientErrorf(ErrInvalidToken, "only agent %q or its sponsor can rotate it, and the agent %s", kept.agentRef, why)
	}
	return kept, nil
}

// createToken stores the token cred names for spec, owned by actor, with its audit entry;
// owed is what owesStepUp says of actor.
func createToken(ctx context.Context, as store.AuthScope, actor Principal, spec TokenSpec, cred Credential, binding tokenBinding, owed bool) (model.APIToken, error) {
	groupDerived := false
	if !spec.Superadmin && !actor.Superadmin {
		direct, found, err := directMembershipRole(ctx, as, actor.UserID, spec.BoundTenant)
		if err != nil {
			return model.APIToken{}, err
		}
		groupDerived = found && !RoleCovers(direct, spec.Role)
	}
	t, err := as.Tokens().Create(ctx, model.APIToken{
		Name: spec.Name, UserID: actor.UserID, Selector: cred.Selector, SecretHash: cred.SecretHash,
		BoundTenantID: spec.BoundTenant, Role: spec.Role, GroupDerivedRole: groupDerived, IsSuperadmin: spec.Superadmin,
		ExpiresAt: spec.ExpiresAt, StepUpOwed: owed,
		AgentRef: binding.agentRef, Scope: binding.scope, Audience: binding.audience,
		ActAsUserID: binding.actAs, ParentTokenID: binding.parent,
	})
	if err != nil {
		return model.APIToken{}, err
	}
	if spec.Superadmin && !actor.UserID.IsZero() {
		// SetSuperadminActive cuts the tokens a disabled account holds, and nothing reads the
		// account when a system token is used. The row above holds the directory writer: a
		// disable that committed while this request was under way is seen here, and one that
		// comes later finds this token and cuts it.
		holder, err := as.Users().Get(ctx, actor.UserID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return model.APIToken{}, err
		}
		if err == nil && (holder.Status != model.StatusActive || holder.DeletedAt != nil) {
			return model.APIToken{}, ErrUnauthenticated
		}
	}
	var meta map[string]any
	if binding.agentRef != "" {
		meta = map[string]any{"agent_ref": binding.agentRef}
	}
	return t, metaAudit(ctx, as, actor, "token.issue", "core.api_token", t.ID, meta)
}

// GetToken returns a stored API token by id (so a caller can authorize against
// its bound tenant before revoking). The secret hash is present in the returned
// value but the API never exposes it.
func (a *Authenticator) GetToken(ctx context.Context, id model.ID) (model.APIToken, error) {
	var t model.APIToken
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		got, e := as.Tokens().Get(ctx, id)
		t = got
		return e
	})
	return t, err
}

// RevokeToken marks an API token revoked, cascading to any tokens that were
// exchanged FROM it (RFC 8693 delegation chain): revoking a parent invalidates
// the whole down-scoped subtree, so offboarding a credential closes every
// delegated token it spawned. The cascade is idempotent.
func (a *Authenticator) RevokeToken(ctx context.Context, actor Principal, tokenID model.ID) error {
	return a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		return revokeTokenTree(ctx, as, actor, tokenID)
	})
}

// revokeTokenTree revokes a token and, recursively, every token that names it as
// ParentTokenID. It is safe to call on an already-revoked token (it still walks
// the subtree, so a partially-revoked chain is fully closed).
func revokeTokenTree(ctx context.Context, as store.AuthScope, actor Principal, tokenID model.ID) error {
	t, err := as.Tokens().Get(ctx, tokenID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	if !t.Revoked {
		t.Revoked = true
		if _, err := as.Tokens().Update(ctx, t); err != nil {
			return err
		}
		if err := auditAct(ctx, as, actor, "token.revoke", "core.api_token", tokenID); err != nil {
			return err
		}
	}
	children, _, err := as.Tokens().List(ctx, model.Query{
		Filters: []model.Filter{{Column: "parent_token_id", Op: model.OpEq, Value: tokenID.String()}},
		Limit:   1000,
	})
	if err != nil {
		return err
	}
	for _, c := range children {
		if c.ID == tokenID {
			continue // defensive: never recurse into self
		}
		if err := revokeTokenTree(ctx, as, actor, c.ID); err != nil {
			return err
		}
	}
	return nil
}

// auditAct appends an audit event attributed to the acting principal.
func auditAct(ctx context.Context, as store.AuthScope, actor Principal, action string, targetKind model.Kind, target model.ID) error {
	return metaAudit(ctx, as, actor, action, targetKind, target, nil)
}

// metaAudit is auditAct plus structured Meta (counts, role names — never an
// email, never a secret; docs/SECURITY-HARDENING.md).
func metaAudit(ctx context.Context, as store.AuthScope, actor Principal, action string, targetKind model.Kind, target model.ID, meta map[string]any) error {
	// FAIL CLOSED on an unattributable principal (B-12). Appending an event
	// whose actor is the bare string "user:" is worse than refusing the write: it
	// produces evidence that looks complete, reads as a real subject in a SIEM,
	// and cannot be told apart from the four other authorities that produced the
	// identical string. A privileged write we cannot attribute is one we do not do.
	subject, err := actor.AttributableActor()
	if err != nil {
		return err
	}
	// The principal's own provenance (who/how/why/host/uid/pid for a local
	// operator) rides EVERY event it causes, so a privileged command added later
	// inherits the attribution instead of having to remember it. Action meta is
	// merged on top; the provenance keys are namespaced actor_* so neither can
	// silently overwrite the other.
	if prov := actor.AuditMeta(); len(prov) > 0 {
		merged := prov
		for k, v := range meta {
			merged[k] = v
		}
		meta = merged
	}
	_, err = as.Audit().Append(ctx, model.AuditDraft{
		Actor: subject, ActorKind: actor.ActorKind(),
		Action: action, TargetKind: targetKind, TargetID: target, Meta: meta,
	})
	return err
}
