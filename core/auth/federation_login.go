// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// SSO login completion: turn a validated FederatedIdentity into a first-party
// opaque session. The identity has already been verified by the Federation
// provider (its signature/nonce/conditions checked behind the seam); this code
// only maps it to a local user and mints the session — JWT never becomes a
// first-party credential (docs/SECURITY-HARDENING.md).

// WithGroupMapper sets the reserved enterprise login-time group-mapping capability
// (U2) and returns the Authenticator for chaining. Like WithLoginPolicy /
// WithSeatPolicy it is called once at boot, before serving. nil (the open build)
// means asserted IdP groups are extracted but never mapped to grants.
func (a *Authenticator) WithGroupMapper(m GroupMapper) *Authenticator {
	a.groupMapper = m
	return a
}

// GroupMapper is the mapper sign-in reconciles asserted groups with (nil in a build without
// one), so a view that explains a sign-in uses the same rule.
func (a *Authenticator) GroupMapper() GroupMapper {
	if a == nil {
		return nil
	}
	return a.groupMapper
}

// GroupMappingAvailable reports whether THIS build can turn an IdP-asserted group
// into a grant at login (a GroupMapper is wired). The API surfaces it as the
// groups_mapped_by signal so the console never implies a capability the binary
// lacks — symmetric with the login-policy enforced_by signal.
func (a *Authenticator) GroupMappingAvailable() bool { return a.groupMapper != nil }

// CompleteSSO finds or JIT-provisions the local user for a validated federated
// identity and mints a session for it. It is the callback-leg completion the API
// calls after Federation.ValidateAssertion. A disabled local account is refused
// (ErrUnauthenticated) rather than silently re-activated.
//
// tenant is the login's resolved scope — the SELECTED IdP's TargetTenantID (U5), the
// multi-IdP tenant that actually authenticated, or GlobalFederationScope/"" for the
// deployment-wide/global login. It scopes login-time directory-group reconciliation (U2).
// scimAuthoritative is the SELECTED IdP's D4 flag, passed in (not re-derived by a scope
// lookup that, with several configs per scope, could read a sibling's flag): SCIM
// authority makes SSO never JIT-create and never reconcile groups at login. Both are inert
// for a global/"" tenant and in the open build (no GroupMapper), so the open path is
// byte-identical to before.
//
// When tenant names a business tenant, the sign-in is bound to that tenant's providers
// (see findOrProvision): the session is minted only for a member of the tenant whose
// address lies in a domain claimed by the tenant's provider that claims the asserted
// address, and a new account is provisioned only under that claim, with its membership
// in the tenant; a tenant that is not an organization admits nobody. The callback has
// already confined the asserted address to the SELECTED provider's own claims
// (ResolvedIdP.AllowsEmail), so that claimant is the selected provider. A refusal by the
// binding answers ErrUnauthenticated, like any refused assertion, and leaves one audit
// record. The global/"" scope is the deployment's own provider and is not bound.
//
// Where the asserted groups apply (a GroupMapper, a business tenant, SCIM not
// authoritative), two more refusals keep "unknown" from becoming "no groups":
// ErrSSOGroupsIndeterminate before any account is looked up when the provider could not
// read the user's groups, and ErrSSOGroupReconcile when the asserted groups could not be
// stored, which withdraws the session already issued (its token never leaves this
// function). A withdrawn sign-in still leaves the sso.login record, the subject binding and
// the end of a password the person was given (endLocalWaysIn), next to the
// auth.login.blocked record that names the reason.
func (a *Authenticator) CompleteSSO(ctx context.Context, id FederatedIdentity, ip string, tenant model.TenantID, scimAuthoritative bool) (string, model.AuthSession, error) {
	return a.completeSSO(ctx, id, ip, tenant, scimAuthoritative, true)
}

// CompleteStoredSSO is CompleteSSO in a build whose license no longer carries single
// sign-on (a lower or lapsed license). A lapsed license never locks a person out, and it
// never provisions or configures anything new: an EXISTING account signs in through the
// organization's stored provider with every control the organization set (the network
// allow-list, the refusals above, require-SSO on the password path, which this path does
// not weaken), and its directory-group memberships follow what the provider asserts,
// adding and removing as CompleteSSO does, because deny-closed controls match on them
// (enterprise/federation groupmap.go). What it withholds, each with nothing stored: a
// NEW account (an identity with no account is refused, ErrUnauthenticated, before any
// write) and a NEW subject binding on an account correlated by its address.
func (a *Authenticator) CompleteStoredSSO(ctx context.Context, id FederatedIdentity, ip string, tenant model.TenantID, scimAuthoritative bool) (string, model.AuthSession, error) {
	return a.completeSSO(ctx, id, ip, tenant, scimAuthoritative, false)
}

// completeSSO is CompleteSSO; provisions is false where the license no longer carries
// single sign-on (CompleteStoredSSO).
func (a *Authenticator) completeSSO(ctx context.Context, id FederatedIdentity, ip string, tenant model.TenantID, scimAuthoritative, provisions bool) (string, model.AuthSession, error) {
	if id.AAL != 0 && id.AAL != AAL1 && id.AAL != AAL2 {
		return "", model.AuthSession{}, ErrUnauthenticated
	}
	if id.AAL == AAL2 && id.Protocol != ProtocolOIDC && id.Protocol != ProtocolSAML {
		return "", model.AuthSession{}, ErrUnauthenticated
	}
	// the network allow-list applies to EVERY login, so an SSO completion from
	// a peer outside the configured CIDRs is refused BEFORE the local user is found or
	// JIT-provisioned. require-SSO is NOT consulted here: this IS the SSO path it exists
	// to permit. A nil login policy (the open build) is a no-op — byte-identical to today.
	attempt, err := a.beginLogin(ctx, ip)
	if err != nil {
		return "", model.AuthSession{}, err
	}
	// The IdP session is qualified by the verified issuer, like the subject, so a
	// logout from another provider can never name it. An unkeyable sid is not kept.
	if id.SessionID != "" {
		if key, err := QualifiedSubjectKey(id.Issuer, id.SessionID); err == nil {
			attempt.idpSession = string(key)
		}
	}
	// D4 — a SCIM-authoritative IdP makes SCIM the sole authority: SSO never
	// JIT-creates and never reconciles groups at login. The flag is the RESOLVED IdP's,
	// so it is the policy of the config that actually authenticated the user.
	authoritative := scimAuthoritative
	// An IdP that could not send the user's full group list (Entra group overage), or a
	// provider that could not read it, leaves the asserted groups UNKNOWN. Group
	// membership is a fact deny rules reason over: the list arrives empty, nothing is
	// reconciled, and the membership a forbid relies on is never added, so the forbid
	// stops applying. Where the asserted groups would be used, the login is refused
	// before any account is looked up or provisioned. The cause goes to the log only.
	groupsApply := a.assertedGroupsApply(tenant, authoritative)
	if groupsApply && id.GroupsIndeterminate {
		a.log.Warn("auth: sso sign-in refused, the user's groups are unknown", "reason", id.GroupsIndeterminateWhy, "scope", tenant.String())
		a.auditSSORefused(ctx, "", ip, tenant, "sso_groups_indeterminate")
		return "", model.AuthSession{}, ErrSSOGroupsIndeterminate
	}
	user, err := a.findOrProvision(ctx, id, !authoritative && provisions, tenant)
	var outside outsideProviderScope
	if errors.As(err, &outside) {
		if !outside.account.IsZero() {
			a.recordLoginFailure(ctx, "user:"+outside.account.String(), ip)
		}
		a.auditSSOOutsideScope(ctx, outside.account, ip, tenant)
		return "", model.AuthSession{}, ssoRefused(SSORefusedOutsideScope, outside.reason())
	}
	if err != nil {
		return "", model.AuthSession{}, err
	}
	if user.Status != model.StatusActive {
		a.recordLoginFailure(ctx, "user:"+user.ID.String(), ip)
		return "", model.AuthSession{}, ssoRefused(SSORefusedAccount, "the account is not active")
	}
	// A superadmin — the cross-tenant/system root — must authenticate FIRST-PARTY
	// (password + a phishing-resistant step-up), NEVER via an unattended IdP email
	// assertion. Correlation is by verified email, and a superadmin is always a
	// local, password-provisioned account (external_id ""), so an SSO completion that
	// merely matched its email would bypass the password and mint a system-root
	// session. Refuse it — a defense against a (possibly second, differently-trusted
	// per-tenant) IdP asserting the superadmin's email. SSO-provisioned users are
	// never superadmin (findOrProvision creates IsSuperadmin=false), so this never
	// blocks a legitimate SSO login.
	if user.IsSuperadmin {
		a.auditLoginBlocked(ctx, "user:"+user.ID.String(), ip, "sso_into_superadmin_refused")
		return "", model.AuthSession{}, ssoRefused(SSORefusedAccount, "the account is the server's superadmin, which signs in with its password")
	}
	// R5 (ROOT-R5-SSO-COMPLETION-1): the session is issued FIRST and its whole AuthMutate
	// is awaited. The new-session commit under the login capability lock is the admission
	// point, so a refused session (for example ErrLoginEnforcementComponentAbsent) returns
	// here with no subject binding, no group membership and no completion audit event. An
	// earlier independent posture check would not serialize through that commit.
	// A sign-in through a tenant's identity provider carries only that tenant,
	// whoever created the account; any other sign-in carries the account's own
	// custody scope.
	scope := user.CustodyScope()
	if isTenantScope(tenant) {
		scope = tenant
	}
	var methods []string
	authenticatedAt := model.NewTimestamp(id.AuthenticatedAt.UTC().Truncate(time.Microsecond))
	assuranceUntil := model.NewTimestamp(authenticatedAt.Time().Add(StepUpTTL))
	now := a.clock.Now()
	if id.AAL == AAL2 && validAuthenticationInstant(authenticatedAt.Time()) &&
		!authenticatedAt.Time().After(now.Time()) && now.Before(assuranceUntil) {
		methods = []string{"mfa"}
	}
	// What was given to the person before the provider signed them in ends with the
	// session's issuance (endLocalWaysIn), and again below with the groups that raise them.
	granted, err := a.raisedByGrant(ctx, user.ID, scope, nil)
	if err != nil {
		return "", model.AuthSession{}, err
	}
	defer a.forgetPasskeys(user.ID)
	token, sess, err := a.mintSession(ctx, attempt, user, scope, "sso.login", federatedLogin, methods, func(as store.AuthScope) error {
		if err := prepareUserAuthorityWrite(ctx, as, user.ID); err != nil {
			return err
		}
		return endLocalWaysIn(ctx, as, user.ID, scope, granted, true)
	}, nil)
	if err != nil {
		var excluded loginExcludedError
		if errors.As(err, &excluded) {
			auditScope := tenant
			if !isTenantScope(auditScope) && len(excluded.scopes) == 1 {
				auditScope = excluded.scopes[0]
			}
			a.recordLoginFailure(ctx, "user:"+user.ID.String(), ip)
			a.auditSSORefused(ctx, user.ID, ip, auditScope, "sso_member_excluded")
			return "", model.AuthSession{}, ssoRefused(SSORefusedAccount, "the account is suspended or excluded in the organization")
		}
		var unconfirmed signInAwaitsOwnerError
		if errors.As(err, &unconfirmed) {
			a.recordLoginFailure(ctx, "user:"+user.ID.String(), ip)
			a.auditSSORefused(ctx, user.ID, ip, tenant, "sso_sign_in_unconfirmed")
			return "", model.AuthSession{}, ssoRefused(SSORefusedAccount, "an administrator set the address this account is linked by, and the person can now do more than an administrator: an owner confirms it by resetting the person's password")
		}
		if errors.Is(err, ErrInvalidCredentials) {
			a.recordLoginFailure(ctx, "user:"+user.ID.String(), ip)
			return "", model.AuthSession{}, ssoRefused(SSORefusedAccount, "the account cannot sign in")
		}
		return "", model.AuthSession{}, err
	}
	// Admission stays in the shared mintSession path. Verified upstream assurance
	// is persisted before this function exposes the opaque credential; a failed
	// write exposes no token and performs no subsequent completion effects.
	if len(methods) != 0 {
		err = a.st.AuthMutate(ctx, func(as store.AuthScope) error {
			current, err := as.Sessions().Get(ctx, sess.ID)
			if err != nil {
				return err
			}
			now := a.clock.Now()
			if current.Revoked || current.DeletedAt != nil || !now.Before(current.ExpiresAt) {
				return ErrUnauthenticated
			}
			if !now.Before(assuranceUntil) {
				return nil // upstream proof expired while admission was waiting
			}
			until := assuranceUntil
			if current.ExpiresAt.Before(until) {
				until = current.ExpiresAt
			}
			current.AAL, current.AALAuthenticatedAt, current.AALExpiresAt = AAL2, &authenticatedAt, &until
			updated, err := as.Sessions().Update(ctx, current)
			if err != nil {
				return err
			}
			_, err = as.Audit().Append(ctx, model.AuditDraft{
				Actor: "user:" + user.ID.String(), ActorKind: model.ActorUser,
				Action: "sso.assurance", TargetKind: "core.auth_session", TargetID: current.ID,
				Meta: map[string]any{"aal": AAL2},
			})
			if err == nil {
				sess = updated
			}
			return err
		})
		if err != nil {
			return "", model.AuthSession{}, err
		}
	}
	// Completion effects of the admitted login run in their own transactions: they are not
	// atomic with issuance. The subject binding is best-effort; the group reconciliation
	// is not (below). They finish before the token is returned. A session carries no
	// grant snapshot and every request loads grants in its own AuthView, so the first use
	// of this token already sees the reconciled membership. The audit order is sso.login,
	// then sso.user.subject_bound and sso.group.reconcile.
	//
	// U3 — bind the issuer-qualified subject onto an email-matched account that
	// has none, NOW that it has passed every eligibility guard (active, non-superadmin)
	// and its session was issued. Deferring the stamp to here — rather than to
	// findOrProvision, which runs before the guards — is the fix for the "a refused login
	// must leave no trace" invariant: a disabled or superadmin account, any assertion
	// refused above, or a refused session never persists an attacker-influenced binding
	// or audit row. Best-effort, and it never overwrites a link that holds; a no-op for a
	// JIT-created account (bound at create) or when no issuer was surfaced. The invariant
	// covers refusals up to the session's issuance: the group reconciliation below can still
	// refuse after this stamp, which then stays, on an account that passed every guard.
	if provisions {
		a.bindSubject(ctx, user.ID, id.QualifiedSubject(), tenant)
	}
	// U2 — reconcile the user's directory-group membership from the groups the
	// IdP asserted, so login-driven membership lights up the MappedRole elevation and
	// group-subject (S256) grants that already exist. A no-op in the open build (no
	// GroupMapper), for a "" tenant, when SCIM is authoritative, or with no asserted
	// groups. A reconciliation error fails the login: the IdP asserted memberships that
	// were not stored, and membership is a fact deny rules reason over, so completing
	// the sign-in would let a forbid that depends on it stop applying. The issued session
	// is revoked and the token never leaves this function. The caller is answered with a
	// fixed error: an account that lost its standing since the session was issued is
	// refused like any other (ErrUnauthenticated, no account state revealed), anything
	// else is ErrSSOGroupReconcile, which a later attempt may clear. The cause is logged.
	if groupsApply && (len(id.Groups) > 0 || id.GroupsRead) {
		if err := a.reconcileAssertedGroups(ctx, user.ID, tenant, id.Groups, id.GroupsRead); err != nil {
			a.refuseIssuedSSO(ctx, user.ID, sess.ID, ip, tenant, "sso_group_reconcile_failed", err)
			if errors.Is(err, ErrConsentRequired) || errors.Is(err, ErrRetirementPending) {
				return "", model.AuthSession{}, ssoRefused(SSORefusedAccount, "the account lost its standing in the organization while signing in")
			}
			return "", model.AuthSession{}, ErrSSOGroupReconcile
		}
	}
	return token, sess, nil
}

// assertedGroupsApply reports whether a login under tenant uses the groups its IdP
// asserts: a GroupMapper is wired (not the open build), the scope is a tenant (the
// deployment-wide provider maps nothing) and SCIM is not the authority for groups.
// Reconciliation and the refusal of indeterminate groups share it, so the login that
// would have used the groups is exactly the one that is refused when they are unknown.
func (a *Authenticator) assertedGroupsApply(tenant model.TenantID, scimAuthoritative bool) bool {
	return a.groupMapper != nil && !scimAuthoritative && isTenantScope(tenant)
}

// FindOrProvisionByEmail returns the local user for a federated identity, JIT-
// provisioning an SSO-only account (no local password) on first login. The name is
// historical: correlation is now issuer-qualified-subject first with email as the
// fallback (see findOrProvision U3), not email-only. It is the backward-
// compatible entry (JIT always allowed); CompleteSSO uses the internal findOrProvision
// so a SCIM-authoritative scope can refuse JIT (D4). The
// provisioning actor is the system (an unattended SSO login is never attributed
// to the raw federated email — docs/SECURITY-HARDENING.md). A newly provisioned user has NO tenant
// membership; tenant access is granted separately (SCIM/admin), so a first SSO
// login authenticates the person without granting estate access by default.
func (a *Authenticator) FindOrProvisionByEmail(ctx context.Context, id FederatedIdentity) (model.User, error) {
	return a.findOrProvision(ctx, id, true, "")
}

// jitRole is the role an account provisioned through a tenant's provider receives in
// that tenant: the provider's configured default role (step 5 of the SSO default-role work), else the
// least built-in role, the one SCIM provisions with (SCIMDefaultRole).
func jitRole(c model.FederationConfig) string {
	return jitRoleOr(c, RoleViewer)
}

// jitRoleOr is jitRole with orgDefault, the organization's default role
// (default_role.go), for a provider that names none: the provider's own default role
// is the narrower setting and wins.
func jitRoleOr(c model.FederationConfig, orgDefault string) string {
	if c.DefaultRole != "" {
		return c.DefaultRole
	}
	return orgDefault
}

// outsideProviderScope refuses a federated identity that the tenant's provider has no
// claim on. account is the correlated account, or zero when the refusal came before any
// account was looked up; why says which claim is missing, for the journal. CompleteSSO
// answers it as the SSORefusedOutsideScope refusal.
type outsideProviderScope struct {
	account model.ID
	why     string
}

func (outsideProviderScope) Error() string {
	return "auth: federated identity outside the scope of its identity provider"
}

func (o outsideProviderScope) reason() string {
	if o.why != "" {
		return o.why
	}
	return "the identity provider does not vouch for this account in this organization"
}

// findOrProvision correlates a federated identity to a local user and, when allowJIT
// is true, JIT-creates an SSO-only account (no local password) on first login. When
// allowJIT is false (a SCIM-authoritative scope D4), an identity with no
// existing local user is refused (ErrUnauthenticated) rather than silently created.
//
// Correlation order (U3):
//  1. the issuer-qualified SSO subject (sso_subject = "<issuer>\x1f<subject>"), when
//     the provider surfaced a VERIFIED issuer. This is rename-resilient (an email
//     change never forks the account) and cross-IdP-safe: a bare subject value can
//     never select an account provisioned by a DIFFERENT issuer — the collision the
//     unqualified external_id column could not prevent (§D5).
//  2. the verified, globally-unique EMAIL — the fallback for accounts that predate
//     their subject binding (local/SCIM-provisioned users, or any account created
//     before U3), and for the accounts of a directory the organization has left
//     (leftDirectory). This is a PURE READ: it never mutates the matched account. The
//     subject binding is bootstrapped onto an email-matched account by CompleteSSO
//     AFTER its eligibility guards (bindSubject), so a REFUSED login (disabled
//     or superadmin account) never persists an attacker-influenced binding here.
//
// A JIT-created account is written WITH its subject binding: it is brand-new, active
// and non-superadmin, so it is eligible by construction — the hazard is only in
// stamping a PRE-EXISTING account, which is why only that stamp is deferred past the
// guards. external_id is deliberately NOT a correlation key here: it is SCIM's
// unqualified externalId (RFC 7643), shared-namespace with the raw subject. It is
// still written on JIT create so SCIM/CAEP can correlate THEIR OWN PATCH/DELETE by it.
// A subject that is an id of the directory sync creates nothing (refuseDirectorySyncID).
//
// When scope names a business tenant, the sign-in is bound to it before anything is
// written:
//   - a tenant that is not an organization has no members and can receive none, so it
//     is refused first, before any account is looked up;
//   - then, in this transaction, the tenant's ACTIVE providers that claim the domain of
//     the asserted address are the only ones entitled to vouch for it; with none, the
//     identity is refused before any account is looked up, so the answer cannot depend
//     on whether it exists;
//   - an existing account, however it was correlated, is admitted only if its own
//     address lies in a domain those providers claim and it holds a membership in the
//     tenant. A subject match is not proof on its own: the stored link names an
//     issuer, not the provider that made it;
//   - a new account is provisioned with its membership in the tenant (jitRole of the
//     provider that claims its domain, else the organization's default role,
//     default_role.go).
//
// A refusal is an outsideProviderScope error and writes nothing.
func (a *Authenticator) findOrProvision(ctx context.Context, id FederatedIdentity, allowJIT bool, scope model.TenantID) (model.User, error) {
	email := normalizeEmail(id.Email)
	if email == "" {
		return model.User{}, ssoRefused(SSORefusedNoEmail, "the identity provider sent no email address")
	}
	qualified := id.QualifiedSubject()
	bound := isTenantScope(scope)
	// The role a new account receives in the provider's tenant: the organization's
	// default role (default_role.go), read before the sign-in's transaction.
	joinRole := RoleViewer
	if bound {
		org, err := a.isOrganization(ctx, scope)
		if err != nil {
			return model.User{}, err
		}
		if !org {
			return model.User{}, outsideProviderScope{why: "the identity provider's scope is not an organization"}
		}
		if joinRole, err = a.tenantJoinRole(ctx, scope); err != nil {
			return model.User{}, err
		}
	}
	var out model.User
	var joined joinedMembership
	err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		var claimed []string
		role := RoleViewer
		if bound {
			c, r, err := scopeClaims(ctx, as, scope, email, joinRole)
			if err != nil {
				return err
			}
			if len(c) == 0 {
				return outsideProviderScope{why: "the email address's domain is not one the organization's identity providers claim"}
			}
			claimed, role = c, r
		}
		// 1. Issuer-qualified subject: the safe, rename-resilient key.
		if qualified != "" {
			bySub, _, err := as.Users().List(ctx, byEq("sso_subject", qualified, 1))
			if err != nil {
				return err
			}
			if len(bySub) > 0 {
				out = bySub[0]
				return admitToScope(ctx, as, out, scope, claimed)
			}
		}
		// 2. Email fallback — a PURE READ. The subject-binding bootstrap for an
		// email-matched account is done by CompleteSSO after its eligibility guards
		// (bindSubject), never here, so a refused login leaves no trace.
		byMail, _, err := as.Users().List(ctx, byEq("email", email, 1))
		if err != nil {
			return err
		}
		if len(byMail) > 0 {
			out = byMail[0]
			// Email may bootstrap only an unbound account. A failed exact subject
			// lookup cannot select an account already owned by any other subject,
			// except one of a directory the organization has left.
			if out.SsoSubject != "" {
				left, err := leftDirectory(ctx, as, out, scope)
				if err != nil {
					return err
				}
				if left.IsZero() {
					return ssoRefused(SSORefusedAccount, "the account with this email address is linked to another sign-in")
				}
			}
			if id.Protocol == ProtocolOIDC && !id.EmailVerified {
				return ssoRefused(SSORefusedNoEmail, "the identity provider did not say the email address is verified, so it cannot sign in an existing account by it")
			}
			return admitToScope(ctx, as, out, scope, claimed)
		}
		// D4 — a SCIM-authoritative scope never provisions from a login.
		if !allowJIT {
			return ssoRefused(SSORefusedAccount, "accounts here come from the identity provider's directory sync (SCIM), which has not created this one")
		}
		if err := refuseDirectorySyncID(id.Subject); err != nil {
			return err
		}
		name := id.DisplayName
		if name == "" {
			name = email
		}
		// The account's credentials belong to whoever provisioned it: the tenant
		// whose provider vouched for it, or the deployment's own provider.
		custody, custodyTenant := model.CustodyDeployment, model.TenantID("")
		if bound {
			custody, custodyTenant = model.CustodyTenant, scope
		}
		externalID, err := unclaimedExternalID(ctx, as, scope, id.Subject)
		if err != nil {
			return err
		}
		u, err := as.Users().Create(ctx, model.User{
			Email: email, DisplayName: name, Status: model.StatusActive,
			PasswordHash:      "",         // SSO-only: no local password
			ExternalID:        externalID, // SCIM/CAEP correlate their own ops by this
			SsoSubject:        qualified,  // "" when no issuer ⇒ NULL; email stays the key
			CredentialCustody: custody, CustodyTenantID: custodyTenant,
		})
		if err != nil {
			return err
		}
		out = u
		if _, err := as.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: "sso.user.provision", TargetKind: "core.user", TargetID: u.ID,
		}); err != nil {
			return err
		}
		if !bound {
			return nil
		}
		// The account is new and its address is claimed by the tenant's provider (checked
		// above), so it joins that tenant, and only that tenant.
		m, err := as.Memberships().Create(ctx, model.Membership{UserID: u.ID, TargetTenantID: scope, Role: role})
		if err != nil {
			return err
		}
		joined = joinedMembership{membership: m, action: "sso.user.join"}
		_, err = as.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: "sso.user.join", TargetKind: "core.membership", TargetID: m.ID,
		})
		return err
	})
	if err == nil {
		// The organization reads who joined it on its own ledger, as for any grant.
		a.recordJoined(ctx, joined)
	}
	return out, err
}

// unclaimedExternalID is the external id that a new account of scope takes from its sign-in's
// subject: the subject, or none when a member of scope already carries it. The directory keeps that
// member by it, and with two it would manage the new account as the member.
func unclaimedExternalID(ctx context.Context, as store.AuthScope, scope model.TenantID, subject string) (string, error) {
	if subject == "" || !isTenantScope(scope) {
		return subject, nil
	}
	holders, err := drainList(ctx, as.Users().List, byEq("external_id", subject, 0))
	if err != nil {
		return "", err
	}
	for _, u := range holders {
		if _, member, err := membershipOf(ctx, as, u.ID, scope); err != nil {
			return "", err
		} else if member {
			return "", nil
		}
	}
	return subject, nil
}

// scopeClaims returns the normalized domains claimed by the active providers of scope
// that claim the domain of email — the providers entitled to vouch for that address —
// or nil when none does (or the address has no domain), and the role a first sign-in
// through them provisions with (jitRoleOr with orgDefault). A claimed domain is unique
// across providers, so one provider claims it; should several, the least of their roles
// applies.
func scopeClaims(ctx context.Context, as store.AuthScope, scope model.TenantID, email, orgDefault string) ([]string, string, error) {
	dom := emailDomain(email)
	if dom == "" {
		return nil, RoleViewer, nil
	}
	configs, err := drainList(ctx, as.FederationConfigs().List, byEq("target_tenant_id", scope.String(), 0))
	if err != nil {
		return nil, RoleViewer, err
	}
	var claimed []string
	role := ""
	for _, c := range configs {
		if c.Status != model.StatusActive || c.Protocol == "" || !domainClaimed(c, dom) {
			continue
		}
		for _, d := range c.ClaimedDomains {
			claimed = append(claimed, model.NormalizeFederationDomain(d))
		}
		if r := jitRoleOr(c, orgDefault); role == "" || RoleRank(r) < RoleRank(role) {
			role = r
		}
	}
	if role == "" {
		role = RoleViewer
	}
	return claimed, role, nil
}

// admitToScope admits an existing account to a sign-in bound to scope: its own address
// lies in one of the claimed domains and it holds a membership in the tenant. A sign-in
// under the global/"" scope is not bound, so every account passes.
func admitToScope(ctx context.Context, as store.AuthScope, u model.User, scope model.TenantID, claimed []string) error {
	if !isTenantScope(scope) {
		return nil
	}
	if dom := emailDomain(u.Email); dom == "" || !slices.Contains(claimed, dom) {
		return outsideProviderScope{account: u.ID, why: "the account's own email domain is not one the organization's identity providers claim"}
	}
	if _, ok, err := membershipOf(ctx, as, u.ID, scope); err != nil {
		return err
	} else if !ok {
		return outsideProviderScope{account: u.ID, why: "the account is not a member of the organization"}
	}
	return nil
}

// emailDomain returns the normalized domain of an address, or "" when it has none.
func emailDomain(email string) string {
	at := strings.LastIndexByte(email, '@')
	if at < 0 || at == len(email)-1 {
		return ""
	}
	return model.NormalizeFederationDomain(email[at+1:])
}

// isOrganization reports whether tenant is an organization of this deployment: its
// organization row exists, whatever its status or residency pin. It reads through the
// System path, which the service guards (suspension, residency) pass through as they
// pass authentication through: a tenant withdrawn from service or pinned to another
// region is still an organization, and its sign-in goes on as before this check. Only
// store.ErrNotFound means "not an organization". It reads in its own transaction, so
// it runs before the sign-in's auth transaction, never inside it.
func (a *Authenticator) isOrganization(ctx context.Context, tenant model.TenantID) (bool, error) {
	err := a.st.System(ctx, func(sys store.SystemScope) error {
		_, err := sys.GetOrg(ctx, tenant)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// RecordSSOOutsideScope records a federated sign-in that the callback refuses because the
// asserted address lies outside the domains claimed by the provider selected for it
// (ResolvedIdP.AllowsEmail): the same blocked-login record the binding in CompleteSSO
// writes, with no account looked up. The caller answers ErrUnauthenticated.
func (a *Authenticator) RecordSSOOutsideScope(ctx context.Context, ip string, scope model.TenantID) {
	a.auditSSOOutsideScope(ctx, "", ip, scope)
}

// auditSSOOutsideScope records a federated sign-in refused because the identity lies
// outside the scope of the tenant's provider that vouched for it. The actor is
// "user:<id>" when an account was correlated, else "anonymous"; the address is never
// recorded. Best-effort, like auditLoginBlocked: the refusal is already decided.
func (a *Authenticator) auditSSOOutsideScope(ctx context.Context, account model.ID, ip string, scope model.TenantID) {
	a.auditSSORefused(ctx, account, ip, scope, "sso_outside_provider_scope")
}

// auditSSORefused records a federated sign-in refused for reason (a stable code, never
// assertion data). Same record and actor rule as auditSSOOutsideScope.
func (a *Authenticator) auditSSORefused(ctx context.Context, account model.ID, ip string, scope model.TenantID, reason string) {
	actor := "anonymous"
	if !account.IsZero() {
		actor = "user:" + account.String()
	}
	if aerr := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Audit().Append(ctx, model.AuditDraft{
			Actor: actor, ActorKind: model.ActorUser, Action: "auth.login.blocked",
			Meta: map[string]any{"ip": ip, "reason": reason, "scope": scope.String()},
		})
		return err
	}); aerr != nil {
		a.log.Error("auth: recording blocked login", "err", aerr, "reason", reason)
	}
}

// ssoWithdrawTimeout bounds the writes that withdraw a refused sign-in, which run even
// when the request that began it has gone.
const ssoWithdrawTimeout = 10 * time.Second

// refuseIssuedSSO withdraws a sign-in whose session was already issued and whose token
// was not returned: the session is revoked and one audit record carries reason (a stable
// code, never assertion data) like auditSSORefused. The cause goes to the operator's log
// under the same code. The two writes are independent and outlive a canceled request
// (a gone client is a likely reason the reconcile failed); a failure of either is
// logged and the refusal stands. A session left unrevoked has a token nobody holds and
// expires on its own.
func (a *Authenticator) refuseIssuedSSO(ctx context.Context, account model.ID, session model.ID, ip string, scope model.TenantID, reason string, cause error) {
	a.log.Warn("auth: sso sign-in refused after the session was issued", "reason", reason, "user", account.String(), "session", session.String(), "err", cause)
	// Each write has its own budget: a slow store that used it all on the revoke must not
	// cost the audit record too.
	revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(ctx), ssoWithdrawTimeout)
	defer cancelRevoke()
	if err := a.st.AuthMutate(revokeCtx, func(as store.AuthScope) error {
		s, err := as.Sessions().Get(revokeCtx, session)
		if err != nil {
			return err
		}
		s.Revoked = true
		_, err = as.Sessions().Update(revokeCtx, s)
		return err
	}); err != nil {
		a.log.Error("auth: withdrawing a refused sso session", "err", err, "reason", reason, "session", session.String())
	}
	auditCtx, cancelAudit := context.WithTimeout(context.WithoutCancel(ctx), ssoWithdrawTimeout)
	defer cancelAudit()
	a.auditSSORefused(auditCtx, account, ip, scope, reason)
}

// leftDirectory returns the stored configuration of the directory that u's link names when
// the organization has left that directory: it is turned off, and it no longer claims the
// domain of u's address, which was given to another provider. Nobody can sign in with such a
// link any more, so to a sign-in under scope the account is one with no link. The zero ID
// says that the link holds: it is an identity provider's, or the directory's is on, still
// answers for the domain, or belongs to an organization scope does not speak for.
func leftDirectory(ctx context.Context, as store.AuthScope, u model.User, scope model.TenantID) (model.ID, error) {
	issuer, _, _ := strings.Cut(u.SsoSubject, ssoSubjectSep)
	if issuer == "" {
		return "", nil // no directory is named: the stored providers without an issuer are not it
	}
	configs, err := drainList(ctx, as.FederationConfigs().List, byEq("external_issuer", issuer, 0))
	if err != nil {
		return "", err
	}
	var left model.ID
	for _, c := range configs {
		if !givesUpDomains(c, scope) || domainClaimed(c, emailDomain(u.Email)) {
			return "", nil
		}
		left = c.ID
	}
	return left, nil
}

// bindSubject stamps the issuer-qualified subject onto an account that has none, or whose
// link is one of a directory the organization has left (leftDirectory), so a later login
// correlates by subject (rename-resilient). It runs ONLY from CompleteSSO, AFTER
// the eligibility guards (active + non-superadmin) and a successful session issuance, so a
// login refused before that, or a refused session, never persists a binding or an audit
// row. It re-reads the account in its own transaction and NEVER overwrites a link that
// holds — a second issuer that merely matched the account's email cannot seize its
// identity. Best-effort: any error (including a lost race on the unique index) is
// swallowed, the login still succeeds, and the binding is set on a subsequent login. A
// no-op when qualified is "" (no issuer surfaced) or the account is already bound.
func (a *Authenticator) bindSubject(ctx context.Context, userID model.ID, qualified string, scope model.TenantID) {
	if qualified == "" {
		return
	}
	_ = a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		u, err := as.Users().Get(ctx, userID)
		if err != nil {
			return err
		}
		if u.SsoSubject == qualified {
			return nil
		}
		var meta map[string]any
		if u.SsoSubject != "" {
			left, err := leftDirectory(ctx, as, u, scope)
			if err != nil || left.IsZero() {
				return err // bound to a link that holds — never overwrite
			}
			meta = map[string]any{"replaced_provider": left.String()}
		}
		// The link is worth what the address that found the account is (sso_link.go).
		u.SsoSubject, u.SsoLinkUnconfirmed = qualified, u.AddressUnconfirmed
		if _, err := as.Users().Update(ctx, u); err != nil {
			return err
		}
		_, err = as.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: "sso.user.subject_bound", TargetKind: "core.user", TargetID: userID, Meta: meta,
		})
		return err
	})
}

// reconcileAssertedGroups ADDS the user to the tenant's directory groups the IdP
// asserted at login (U2), via the reserved enterprise GroupMapper (which owns
// the asserted→group MATCHING the open build lacks). For a group the IdP provisions
// (NULL origin, SCIM's) it is ADD-ONLY: it never removes such a membership, so it can
// never fight SCIM or an operator over that roster (SCIM/operator own removal); the
// SCIM-authoritative toggle (D4) is the escape hatch for deployments that want SCIM to be
// the only writer. A group an administrator made for the sign-in (origin
// GroupProvisionerSignIn) has no other writer: it is filled here, and, when groupsRead
// says the provider was asked for groups, the user is taken out of each such group the
// assertion no longer maps, so the role it gave ends at their next sign-in. An error means
// the asserted memberships were not stored: CompleteSSO then refuses the login.
// CompleteSSO calls it only after the session was issued, so a refused session adds no
// membership.
//
// No per-add role-ceiling is applied here (unlike the SCIM member-add path,
// scim_groups.go: "a role grant by the ACTOR … NOT by the IdP"). Login membership
// IS the IdP directly asserting who is in a group — the case that comment excludes.
// The escalation ceiling for this path is enforced ELSEWHERE and earlier: the
// group→role MAPPING is set only via ConfigureGroupRole, which is ceiling-checked
// (an operator can map a group only to a role at or below their own). So a login can
// grant at most the role an authorized operator already bound to a group the IdP
// vouches the user into — the trust split is: operator owns the mapping, IdP owns
// membership. The per-tenant gate (authenticator.go loadGrants) still requires a
// direct membership before any group confers anything, so a bare group row never
// admits on its own.
//
// A group that raises the person above an administrator ends, in the same transaction, the
// ways into the account that were there before the provider signed them in (endLocalWaysIn).
func (a *Authenticator) reconcileAssertedGroups(ctx context.Context, userID model.ID, tenant model.TenantID, asserted []string, groupsRead bool) error {
	granted, err := a.raisedByGrant(ctx, userID, tenant, func(ctx context.Context, as store.AuthScope) ([]model.UserGroup, error) {
		_, want, err := a.assertedGroups(ctx, as, tenant, asserted)
		return want, err
	})
	if err != nil {
		return err
	}
	defer a.forgetPasskeys(userID)
	return a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		// Session issuance and completion are separate transactions: pin and
		// recheck standing so a late assertion cannot restore offboarded rows.
		if err := prepareUserAuthorityWrite(ctx, as, userID); err != nil {
			return err
		}
		if _, member, err := membershipOf(ctx, as, userID, tenant); err != nil {
			return err
		} else if !member {
			return ErrConsentRequired
		}
		if excluded, err := subjectExcluded(ctx, as, tenant, userID); err != nil {
			return err
		} else if excluded {
			return ErrRetirementPending
		}
		signIn, want, err := a.assertedGroups(ctx, as, tenant, asserted)
		if err != nil || len(want) == 0 && !groupsRead {
			return err
		}
		// Add only the memberships the user does not already hold (idempotent, and it
		// keeps the unique (group,user) index from rejecting a duplicate).
		existing, err := drainList(ctx, as.GroupMembers().List, byEq("user_id", userID.String(), 0))
		if err != nil {
			return err
		}
		have := make(map[model.ID]bool, len(existing))
		for _, m := range existing {
			have[m.GroupID] = true
		}
		// The provider was asked for groups: a sign-in group it no longer asserts is left.
		if groupsRead {
			asserted := make(map[model.ID]bool, len(want))
			for _, g := range want {
				asserted[g.ID] = true
			}
			for _, m := range existing {
				if !signIn[m.GroupID] || asserted[m.GroupID] {
					continue
				}
				if err := as.GroupMembers().Delete(ctx, m.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
					return err
				}
				delete(have, m.GroupID)
				if _, err := as.Audit().Append(ctx, model.AuditDraft{
					Actor: model.ActorSystem, ActorKind: model.ActorSystem,
					Action: "sso.group.leave", TargetKind: "core.user_group", TargetID: m.GroupID,
				}); err != nil {
					return err
				}
			}
		}
		for _, g := range want {
			if have[g.ID] {
				continue
			}
			if _, err := as.GroupMembers().Create(ctx, model.UserGroupMember{GroupID: g.ID, UserID: userID}); err != nil {
				return err
			}
			have[g.ID] = true
			if _, err := as.Audit().Append(ctx, model.AuditDraft{
				Actor: model.ActorSystem, ActorKind: model.ActorSystem,
				Action: "sso.group.reconcile", TargetKind: "core.user_group", TargetID: g.ID,
			}); err != nil {
				return err
			}
		}
		return endLocalWaysIn(ctx, as, userID, tenant, granted, false)
	})
}

// assertedGroups are the groups of tenant that a sign-in whose provider asserts asserted puts the person
// in, and signIn has the groups made for the sign-in: the only ones that a sign-in both fills and empties.
//
// An asserted membership confers the IdP's vouching, so it may only land on a group the IdP provisions
// (NULL origin) or one made for the sign-in, under no group that another writer owns. Console-managed and
// other provisioner-owned groups keep membership to whoever owns the origin: the assertion is skipped,
// never an error (the login itself is not the IdP's to fail).
func (a *Authenticator) assertedGroups(ctx context.Context, as store.AuthScope, tenant model.TenantID, asserted []string) (signIn map[model.ID]bool, want []model.UserGroup, err error) {
	// The tenant's directory groups (auth rows share the system tenant; the
	// target_tenant_id column isolates one tenant's groups from another's).
	groups, err := drainList(ctx, as.Groups().List, byEq("target_tenant_id", tenant.String(), 0))
	if err != nil {
		return nil, nil, err
	}
	signIn = make(map[model.ID]bool, len(groups))
	byID := make(map[model.ID]model.UserGroup, len(groups))
	for _, g := range groups {
		signIn[g.ID], byID[g.ID] = g.ProvisionedBy == GroupProvisionerSignIn, g
	}
	for _, id := range a.groupMapper.MapAssertedGroups(asserted, groups) {
		g, ok := byID[id]
		if !ok || g.ProvisionedBy != "" && !signIn[id] {
			continue
		}
		claims, err := readOnlyGroupAncestors(ctx, as, tenant, g.ParentGroupID, g.ProvisionedBy)
		if err != nil {
			return nil, nil, err
		}
		if len(claims) == 0 {
			want = append(want, g)
		}
	}
	return signIn, want, nil
}
