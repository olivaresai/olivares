// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"slices"
	"sort"

	"github.com/olivaresai/olivares/core/model"
)

// PrincipalKind classifies an authenticated identity.
type PrincipalKind string

// The principal kinds.
const (
	// KindUser is a human operator authenticated by a session.
	KindUser PrincipalKind = "user"
	// KindToken is a programmatic caller authenticated by an API token.
	KindToken PrincipalKind = "token"
)

// PrincipalRef is the opaque, version-bound reference to the exact durable
// credential from which an authenticated request principal was built. Its
// fields deliberately remain private: callers may retain and compare a ref,
// but cannot manufacture, rebind, or serialize one from request data.
//
// A zero PrincipalRef is invalid. Ref validates the full shape again before it
// ever returns one, so a malformed in-memory Principal cannot turn into a
// reusable credential handle.
type PrincipalRef struct {
	kind         PrincipalKind
	credentialID model.ID
	version      int64
	// binding is set only on a reference ResolveCredentialBinding returned. It
	// names the binding the reference was read from, which ResolvePrincipalScope
	// proves current inside its own view, at the directory epoch the resolved
	// authority carries (verifyCredentialBindingProof).
	binding credentialBindingProof
	// installation is requested only by the engine-owned OS binding resolver.
	// It is not issued by authentication, ordinary bindings, or request input.
	installation bool
}

// Principal is the authenticated identity of a request. It carries everything
// authorization needs WITHOUT another store read: the tenant→role grants, the
// tenant→group memberships, the superadmin flag, and the audit-actor string. A
// session principal carries the user's full membership set (roles AND directory
// groups); a token principal carries only its single bound grant (least
// privilege — a token is never the user's whole membership set, so it carries no
// group memberships either). The groups of the token's person bind it all the same:
// they travel apart, in a list that only restricts (RestrictingGroupsIn).
type Principal struct {
	// Kind is whether this is a user (session) or a token.
	Kind PrincipalKind
	// UserID is the acting user (for a token: its owner; may be zero for a
	// standalone system token).
	UserID model.ID
	// CredID is the credential's id: the session id (KindUser) or token id
	// (KindToken). It is the revocation handle and part of the audit actor.
	CredID model.ID
	// Superadmin identifies a system-role account. An account-wide principal can
	// act across tenants; explicit tenant entry retains this flag for attribution
	// while SessionScope confines its authority to that tenant's owner role.
	Superadmin bool
	// DisplayName is a non-sensitive label for UI/logs.
	DisplayName string
	// Email identifies the signed-in user; token principals do not carry it.
	Email string
	// PasswordChangeRequired is the account's mark of a password someone else
	// typed (model.User): the session reaches nothing but its own password
	// change, sign-out and identity until it is cleared.
	PasswordChangeRequired bool
	// AAL is the EFFECTIVE authenticator assurance level of the credential
	// (NIST SP 800-63B-4 vocabulary, target standard — no conformance
	// claim): 1 = single factor, 3 = a phishing-resistant hardware ceremony
	// (WebAuthn UV / PIV) this engine verified and whose step-up freshness
	// window is still open. It is 0 for a non-session principal (an API token
	// carries NO human assurance) — consumers treat anything below their floor
	// as not elevated, so the zero value fails closed.
	AAL int
	// AMR lists the authentication methods used on the session ("pwd", "sso",
	// "webauthn", "piv"); empty for token principals and legacy sessions.
	AMR []string

	// AgentIdentity is the authenticated agent/NHI external_id, populated when
	// the credential identifies an agent (e.g. a token whose subject maps to an
	// agent row). When non-empty, the source-scope resolver uses it as the
	// effective actor reference instead of a caller-declared agent_ref — closing
	// the confused-deputy path. Empty for a human session or a
	// token with no agent binding.
	AgentIdentity string

	// SessionIdentity is the authenticated canonical session SID carried by
	// a server-issued session credential. It is deliberately separate from
	// CredID (the API-token revocation handle) and from AgentIdentity (the wider
	// NHI identity): neither one proves which sibling session is calling.
	SessionIdentity string
	// SessionWorkspaceID is the exact core authz workspace bound into a
	// server-issued communication-session credential. It is deliberately not a
	// sessions.workspace filesystem-root id. The principal is also confined to
	// this value so module/store reads cannot widen it to the tenant.
	SessionWorkspaceID model.ID
	// SessionRunRef is the exact supervised runtime generation bound into a
	// server-issued runtime credential. Work-session parses it from its legacy
	// private Name shape; communication-session reads its dedicated server-authored
	// column. It is never accepted from request input. Sessions uses it to reject a
	// holder_run_ref for a different run even when that run belongs to the same
	// SID or agent.
	SessionRunRef string
	// SessionFence is the exact admission-Claim generation that authorized a
	// server-issued runtime credential. A resumed/taken-over SID has a
	// higher fence, so a bearer from the dead generation cannot revive merely
	// because the canonical SID is live again.
	SessionFence int64

	// grants maps each tenant the principal may act in to its role there. For a
	// token principal it holds at most one entry (the bound tenant).
	grants map[model.TenantID]string

	// groups maps each tenant to the directory groups the principal is a GATED
	// member of there: the group ids (model.UserGroup.ID as strings), including
	// every ancestor reached through group nesting (S256). It is the subject-side
	// of the authorization graph — buildPrincipalEntity turns each id into a Cedar
	// `Group::"<id>"` principal parent so a scoped grant whose subject is the group
	// (or any group it is nested under) matches every member. A group appears here
	// where the user holds a direct membership or is an admitted superadmin.
	// MappedRole still requires a direct membership, so an IdP roster push never
	// admits an ordinary non-member. Empty for a token principal (least
	// privilege) and for a synthetic ScopedPrincipal.
	groups map[model.TenantID][]string

	// restricting maps each tenant to groups that bind the principal without its
	// being in them: for a token, those its person (and the person it acts for) is in
	// now. Whatever refuses, stops, limits or requires reads it (RestrictingGroupsIn);
	// nothing is ever granted from it. Empty for a session, whose groups already bind
	// it, and for a credential no person holds.
	restricting map[model.TenantID][]string

	// audiences is the set of resource indicators / audiences a delegated
	// (token-exchanged) credential is bound to (RFC 8707/8693). It is empty for a
	// session and for an ordinary (non-exchanged) token. A resource server checks
	// HasAudience before honoring the token, which defeats the confused-deputy
	// attack. ActAs is the principal a delegated token acts on behalf of.
	audiences []string
	actAs     model.ID

	// confined maps each tenant where the principal's membership is CONFINED to a
	// workspace (Membership.WorkspaceID) to that workspace id. A confined
	// principal holds its tenant role only WITHIN that workspace: the engine forbids
	// any action targeting a different workspace, overriding the tenant-wide RBAC grant.
	// A workspace-scoped SESSION membership populates it through loadGrants. The
	// private communication-session parser also populates it from the token's
	// server-authored WorkspaceID. A tenant-wide membership, an ordinary token
	// and a synthetic principal carry none. Empty is the historical, unconfined
	// behavior — so this is back-compat.
	confined map[model.TenantID]model.ID

	// restricted is a hard, server-authored permission ceiling for a
	// purpose-specific bearer. Unlike a role or a scoped grant, it can only
	// narrow: Authorizer refuses every permission absent from this set before a
	// positive scoped grant is considered. Ordinary principals leave it nil.
	restricted map[model.TenantID]map[Permission]struct{}
	// askOrigin marks a principal Ask Olivares acts under (ask.go). Only
	// Authenticator.AskPrincipal sets it, so request input cannot.
	askOrigin bool

	// localVia / localSubject / localMeta identify a LOCAL OPERATOR: somebody
	// acting through a locally authenticated privileged path (the CLI, boot
	// seeding, a host SIGHUP) rather than through an account. They are unexported
	// and set only by NewLocalOperator (localoperator.go), so a caller cannot
	// assert an attribution by writing a struct literal — which is exactly how
	// five distinct authorities came to share one anonymous audit subject.
	localVia     string
	localSubject string
	localMeta    map[string]any
	// localSystem marks a local path NO human triggered (boot seeding, a host
	// SIGHUP). It changes ActorKind to system, so an auditor filtering for human
	// privileged activity does not find an event nobody performed.
	localSystem bool

	// credentialRef is set only by Authenticate after it has resolved the exact
	// durable session/token row. Synthetic, lookup, PEP, local and delegation
	// principals therefore have no reusable credential reference.
	credentialRef PrincipalRef
	// scheduleLaunchRun is the one run a schedule-launch credential was issued
	// for (schedulelaunch.go). Only scheduleLaunchPrincipal sets it; Mint refuses
	// to launch any other run with it.
	scheduleLaunchRun string
	// sessionOrigin is installed only by the in-process session issuer.
	sessionOrigin *sessionPrincipalOrigin
	// evidence carries private, tenant-bound provenance installed only by
	// ResolvePrincipalScope or, for an engine system principal,
	// ResolveSystemScope. AuthorizeEvidence consumes it to attest a candidate
	// positive core decision, but product routes and readiness remain OFF until
	// the later K3 composition cut.
	evidence principalEvidenceProvenance
	// rightsStale is set only by the Authenticator when the freshness port says
	// the data granting this session's rights is past its instant, or does not answer
	// (freshness.go).
	// It refuses the administrative step-up and changes nothing else.
	rightsStale rightsMark
	// stepUpOwed is a stored token's mark (model.APIToken.StepUpOwed): its person still owed
	// the administrative step-up when they obtained it (TokenStepUpRefusal).
	stepUpOwed bool

	// excluded holds every tenant the account, or this one session, was removed
	// from and has not been re-admitted to. The builders drop the grant, groups,
	// confinement and ceiling there, and the authorizer refuses the tenant before
	// any grant is evaluated.
	excluded map[model.TenantID]struct{}
	// suspended holds every tenant that suspended the account (a subset of
	// excluded): a request to one of them is refused as unauthenticated.
	suspended map[model.TenantID]struct{}
	// sessionScope confines a scoped session to one tenant. It is zero for an
	// account-scope credential.
	sessionScope model.TenantID
	// floors maps a tenant to the authorization epoch at which it last retired
	// the account. A grant snapshot older than the floor does not authorize the
	// principal there.
	floors map[model.TenantID]int64
	// agents are the agents a stored token acts as or was obtained through. The
	// auth view that rebuilds the principal names them; the path that opened the
	// view asks agentsMayAct about them once it has closed (agentstanding.go).
	agents []credentialAgent
}

// Ref returns the opaque, exact credential reference for an authenticated
// session or API-token principal. It returns false for every synthetic or
// otherwise unbound principal, including local, lookup, PEP and delegation
// identities.
func (p Principal) Ref() (PrincipalRef, bool) {
	ref := p.credentialRef
	if p.Kind != KindUser && p.Kind != KindToken ||
		ref.kind != p.Kind || ref.credentialID != p.CredID || !validPrincipalRef(ref) {
		return PrincipalRef{}, false
	}
	return ref, true
}

// HasAudience reports whether this principal's credential is bound to target. A
// token with NO audience binding (a session, or an ordinary token) is unbound and
// HasAudience always reports false: an unbound credential is never accepted by a
// resource server that requires audience binding. A resource server that does not
// require binding simply does not call this.
func (p Principal) HasAudience(target string) bool {
	for _, a := range p.audiences {
		if a == target {
			return true
		}
	}
	return false
}

// Audiences returns the resource indicators / audiences this credential is bound
// to (empty when unbound).
func (p Principal) Audiences() []string {
	out := make([]string, len(p.audiences))
	copy(out, p.audiences)
	return out
}

// ActAs returns the principal this (delegated) credential acts on behalf of, and
// whether it is a delegation at all.
func (p Principal) ActAs() (model.ID, bool) { return p.actAs, !p.actAs.IsZero() }

// Person returns the account of the person this credential speaks for: the one a delegated
// token acts for, or the one it belongs to. It is zero when no person is behind it.
func (p Principal) Person() model.ID {
	if person, delegated := p.ActAs(); delegated {
		return person
	}
	return p.UserID
}

// Actor returns the audit-actor string for this principal: "user:<id>",
// "token:<id>", or "local:<path>:<subject>" for a locally authenticated
// privileged operation — never a secret, never an email (docs/SECURITY-HARDENING.md,
// model.AuditEvent).
//
// It is total because many callers cannot handle an error here. The path that
// must NOT be total is the one that writes evidence: use AttributableActor there,
// which refuses a principal that cannot name anybody (localoperator.go).
func (p Principal) Actor() string {
	if p.IsLocalOperator() {
		return p.localActorString()
	}
	if p.Kind == KindToken {
		return "token:" + p.CredID.String()
	}
	return "user:" + p.UserID.String()
}

// ActorKind returns the audit actor-kind for this principal.
func (p Principal) ActorKind() string {
	if p.localSystem {
		return model.ActorSystem
	}
	if p.Kind == KindToken {
		return "token"
	}
	return model.ActorUser
}

// WithAgentIdentity returns a copy of the principal carrying the given
// authenticated agent identity. The resolver uses it to override a
// caller-declared agent_ref (confused-deputy hardening).
func (p Principal) WithAgentIdentity(agentID string) Principal {
	p.AgentIdentity = agentID
	return p
}

// WithActAs returns a copy of the principal carrying the user this delegated
// credential acts on behalf of.
func (p Principal) WithActAs(userID model.ID) Principal {
	p.actAs = userID
	return p
}

// RoleIn returns the principal's role in tenant, and whether it has any.
func (p Principal) RoleIn(tenant model.TenantID) (string, bool) {
	r, ok := p.grants[tenant]
	return r, ok
}

// ConfinedWorkspaceIn reports the workspace the principal's membership in tenant is
// confined to (Membership.WorkspaceID), and whether it is confined at all. A
// confined principal may act ONLY within that workspace — the scoped engine forbids
// any action targeting another workspace, overriding its tenant-wide RBAC role. A
// tenant-wide membership (WorkspaceID zero) and a synthetic principal are never
// confined (ok=false). An ordinary token is confined as its owner, and the person it
// acts for, are now (withTokenMembership); a private communication-session token by
// its own durable server-authored workspace.
func (p Principal) ConfinedWorkspaceIn(tenant model.TenantID) (model.ID, bool) {
	ws, ok := p.confined[tenant]
	return ws, ok && !ws.IsZero()
}

// OrganizationOwnerIn reports whether p is the organization's owner in tenant: an
// account-wide superadmin or a holder of the owner role, not confined to a department. A
// department's owner is not the organization's (core/api isOwner with !confined).
func (p Principal) OrganizationOwnerIn(tenant model.TenantID) bool {
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		return false
	}
	if p.Superadmin {
		return true
	}
	role, ok := p.RoleIn(tenant)
	return ok && role == RoleOwner
}

// OrganizationAdminIn reports whether p administers the organization in tenant: an
// account-wide superadmin or a holder of the admin or owner role, not confined to a
// department.
func (p Principal) OrganizationAdminIn(tenant model.TenantID) bool {
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		return false
	}
	if p.Superadmin {
		return true
	}
	role, ok := p.RoleIn(tenant)
	return ok && RoleRank(role) >= RoleRank(RoleAdmin)
}

// withConfinements returns a copy of the principal carrying the per-tenant workspace
// confinements resolved from server-authoritative facts (a defensive copy;
// empty leaves the principal unconfined). It is unexported: loadGrants and
// withTokenMembership supply membership confinements and the private
// communication-session parser supplies its durable token binding; request input can
// supply neither.
func (p Principal) withConfinements(confined map[model.TenantID]model.ID) Principal {
	if len(confined) == 0 {
		return p
	}
	cp := make(map[model.TenantID]model.ID, len(confined))
	for k, v := range confined {
		cp[k] = v
	}
	p.confined = cp
	return p
}

// withRestrictedPermissions returns a purpose-specific principal whose
// authority is capped to the exact permissions supplied for tenant. It is kept
// private so request input can never manufacture this ceiling or its grants.
func (p Principal) withRestrictedPermissions(tenant model.TenantID, permissions ...Permission) Principal {
	set := make(map[Permission]struct{}, len(permissions))
	for _, permission := range permissions {
		if permission != "" {
			set[permission] = struct{}{}
		}
	}
	p.restricted = map[model.TenantID]map[Permission]struct{}{tenant: set}
	return p
}

// restrictedPermission reports whether p is purpose-restricted and, when it
// is, whether the exact tenant+permission pair is inside its hard ceiling.
func (p Principal) restrictedPermission(tenant model.TenantID, permission Permission) (bool, bool) {
	if p.restricted == nil {
		return false, false
	}
	set, ok := p.restricted[tenant]
	if !ok {
		return true, false
	}
	_, allowed := set[permission]
	return true, allowed
}

// IsWorkSessionCredential reports whether this principal was authenticated
// from the server-issued, exact-session work credential. It does not grant
// authority; Authorizer enforces the private hard ceiling above. The sessions
// handler uses this marker only to narrow its shared work:write route to fenced
// execution commands.
func (p Principal) IsWorkSessionCredential() bool {
	restricted, lease := p.restrictedPermission(singleRestrictedTenant(p), WorkSessionLeaseWrite)
	_, work := p.restrictedPermission(singleRestrictedTenant(p), WorkSessionWorkWrite)
	return restricted && lease && work && p.SessionIdentity != "" && p.SessionRunRef != "" &&
		p.SessionFence > 0
}

// IsCommunicationSessionCredential reports whether this principal was built
// from the dedicated communication runtime credential with its exact immutable
// four-permission ceiling and durable session binding. It is a marker only;
// Authorizer and the sessions service still enforce permission, grant, resource,
// causal-recipient and live-Claim guards independently.
func (p Principal) IsCommunicationSessionCredential() bool {
	tenant := singleRestrictedTenant(p)
	if tenant.IsZero() || p.SessionIdentity == "" || p.SessionWorkspaceID.IsZero() ||
		p.SessionRunRef == "" || p.SessionFence < 1 {
		return false
	}
	set := p.restricted[tenant]
	if len(set) != 4 {
		return false
	}
	for _, permission := range []Permission{
		CommunicationSessionDeliveryRead,
		CommunicationSessionDeliveryWrite,
		CommunicationSessionMessageSendWrite,
		CommunicationSessionHandoffResponseWrite,
	} {
		if _, ok := set[permission]; !ok {
			return false
		}
	}
	workspace, confined := p.ConfinedWorkspaceIn(tenant)
	return confined && workspace == p.SessionWorkspaceID
}

// IsPurposeRestricted reports whether this authenticated principal carries a
// server-authored hard permission ceiling. Non-Authorizer protocol edges that
// historically treat tenant membership alone as authority must reject it before
// consulting IsMember/Tenants; otherwise they would bypass that ceiling.
func (p Principal) IsPurposeRestricted() bool { return p.restricted != nil }

// IsSessionCredential reports an issuer-resolved session principal. Public run
// identity fields alone do not establish credential provenance.
func (p Principal) IsSessionCredential() bool {
	return !p.IsPurposeRestricted() && p.sessionOrigin != nil
}

// PurposePermissionsIn returns a defensive, sorted copy of the hard permission
// ceiling for tenant and whether this is a purpose-restricted principal. It is
// used by introspection surfaces so they report the same ceiling Authorizer
// enforces; callers cannot use the returned slice to widen the private set.
func (p Principal) PurposePermissionsIn(tenant model.TenantID) ([]Permission, bool) {
	if p.restricted == nil {
		return nil, false
	}
	set := p.restricted[tenant]
	out := make([]Permission, 0, len(set))
	for permission := range set {
		out = append(out, permission)
	}
	sortPerms(out)
	return out, true
}

func singleRestrictedTenant(p Principal) model.TenantID {
	if len(p.restricted) != 1 {
		return ""
	}
	for tenant := range p.restricted {
		return tenant
	}
	return ""
}

// IsMember reports whether the principal has any grant in tenant.
func (p Principal) IsMember(tenant model.TenantID) bool {
	_, ok := p.grants[tenant]
	return ok
}

// GroupsIn returns the directory group ids the principal is a gated member of in
// tenant — the user's direct groups plus every group they are nested under
// (S256) — as a defensive copy (nil when none). Each id materializes a Cedar
// `Group::"<id>"` principal parent, so a scoped grant whose subject is a group
// matches every member. A token/synthetic principal carries none. What grants asks
// this list; what refuses, stops, limits or requires asks RestrictingGroupsIn.
func (p Principal) GroupsIn(tenant model.TenantID) []string {
	src := p.groups[tenant]
	if len(src) == 0 {
		return nil
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}

// RestrictingGroupsIn returns the groups that bind the principal in tenant: what the
// organization forbids, stops, limits or requires for any of them holds for the principal.
// For somebody signed in it is GroupsIn. An API token is in no group, so for a token it is
// the groups of its person as they are now, and of the person it acts for; a grant to one of
// those groups still gives the token nothing, because a grant asks GroupsIn. The result is a
// defensive copy (nil when none).
func (p Principal) RestrictingGroupsIn(tenant model.TenantID) []string {
	own := p.groups[tenant]
	out := p.GroupsIn(tenant)
	for _, id := range p.restricting[tenant] {
		if !slices.Contains(own, id) {
			out = append(out, id)
		}
	}
	return out
}

// Tenants returns the tenants the principal may act in, sorted.
func (p Principal) Tenants() []model.TenantID {
	out := make([]model.TenantID, 0, len(p.grants))
	for t := range p.grants {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// newPrincipal builds a principal with a defensive copy of grants and group
// memberships (groups may be nil — a token/synthetic principal carries none).
func newPrincipal(kind PrincipalKind, userID, credID model.ID, superadmin bool, name string, grants map[model.TenantID]string, groups map[model.TenantID][]string) Principal {
	g := make(map[model.TenantID]string, len(grants))
	for k, v := range grants {
		g[k] = v
	}
	var grp map[model.TenantID][]string
	if len(groups) > 0 {
		grp = make(map[model.TenantID][]string, len(groups))
		for k, v := range groups {
			cp := make([]string, len(v))
			copy(cp, v)
			grp[k] = cp
		}
	}
	return Principal{Kind: kind, UserID: userID, CredID: credID, Superadmin: superadmin, DisplayName: name, grants: g, groups: grp}
}

// withRestrictingGroups returns p bound by groups it is not in, in place of the ones it was
// bound by (RestrictingGroupsIn), on a fresh copy of the lists.
func (p Principal) withRestrictingGroups(groups map[model.TenantID][]string) Principal {
	p.restricting = nil
	for tenant, ids := range groups {
		if len(ids) == 0 {
			continue
		}
		if p.restricting == nil {
			p.restricting = make(map[model.TenantID][]string, len(groups))
		}
		p.restricting[tenant] = slices.Clone(ids)
	}
	return p
}

// ExcludedFrom reports whether the principal is excluded from tenant: its
// account, or this one session, was removed there and has not been re-admitted.
// The authorizer refuses an excluded principal before any grant is evaluated.
func (p Principal) ExcludedFrom(tenant model.TenantID) bool {
	_, excluded := p.excluded[tenant]
	return excluded
}

// SuspendedFrom reports whether tenant has suspended the principal's account.
// A suspended person's credentials authenticate nothing there: the
// API edge answers a request to that tenant 401, self-only routes included.
func (p Principal) SuspendedFrom(tenant model.TenantID) bool {
	_, suspended := p.suspended[tenant]
	return suspended
}

// SessionScope returns the tenant a scoped session is confined to, or the zero
// tenant for an account-scope credential.
func (p Principal) SessionScope() model.TenantID { return p.sessionScope }

// RetirementFloor returns the tenant authorization epoch at which the account
// was last retired from tenant, if it was. A grant snapshot older than the floor
// may not authorize the principal there.
func (p Principal) RetirementFloor(tenant model.TenantID) (int64, bool) {
	floor, ok := p.floors[tenant]
	return floor, ok
}

// withStanding applies what the account's tenant exclusions say: every tenant
// it is excluded from loses its grant, groups, confinement and ceiling, and each
// retirement floor is recorded.
func (p Principal) withStanding(s accountStanding) Principal {
	if len(s.excluded) > 0 {
		p.excluded = make(map[model.TenantID]struct{}, len(s.excluded))
		for tenant := range s.excluded {
			p.excluded[tenant] = struct{}{}
		}
		p = p.keepTenants(func(tenant model.TenantID) bool {
			_, excluded := s.excluded[tenant]
			return !excluded
		})
	}
	if len(s.suspended) > 0 {
		p.suspended = make(map[model.TenantID]struct{}, len(s.suspended))
		for tenant := range s.suspended {
			p.suspended[tenant] = struct{}{}
		}
	}
	if len(s.floors) > 0 {
		p.floors = make(map[model.TenantID]int64, len(s.floors))
		for tenant, floor := range s.floors {
			p.floors[tenant] = floor
		}
	}
	return p
}

// withSuspensions records the tenants that suspended the account and nothing
// else of its standing: a superadmin token keeps its grants and exclusions as
// they are, and the API edge refuses it in a suspending tenant.
func (p Principal) withSuspensions(s accountStanding) Principal {
	return p.withStanding(accountStanding{suspended: s.suspended})
}

// withSessionScope confines the principal to tenant: it keeps that tenant's
// grant, groups, confinement and ceiling only, and never the superadmin role,
// which is account-wide.
func (p Principal) withSessionScope(tenant model.TenantID) Principal {
	p.sessionScope = tenant
	p.Superadmin = false
	return p.keepTenants(func(t model.TenantID) bool { return t == tenant })
}

// keepTenants returns p with the per-tenant authority of every tenant keep
// refuses removed, on fresh copies of the maps.
func (p Principal) keepTenants(keep func(model.TenantID) bool) Principal {
	grants := make(map[model.TenantID]string, len(p.grants))
	for tenant, role := range p.grants {
		if keep(tenant) {
			grants[tenant] = role
		}
	}
	p.grants = grants
	if p.groups != nil {
		groups := make(map[model.TenantID][]string, len(p.groups))
		for tenant, ids := range p.groups {
			if keep(tenant) {
				groups[tenant] = append([]string(nil), ids...)
			}
		}
		p.groups = groups
	}
	if p.restricting != nil {
		restricting := make(map[model.TenantID][]string, len(p.restricting))
		for tenant, ids := range p.restricting {
			if keep(tenant) {
				restricting[tenant] = append([]string(nil), ids...)
			}
		}
		p.restricting = restricting
	}
	if p.confined != nil {
		confined := make(map[model.TenantID]model.ID, len(p.confined))
		for tenant, ws := range p.confined {
			if keep(tenant) {
				confined[tenant] = ws
			}
		}
		p.confined = confined
	}
	if p.restricted != nil {
		restricted := make(map[model.TenantID]map[Permission]struct{}, len(p.restricted))
		for tenant, perms := range p.restricted {
			if keep(tenant) {
				restricted[tenant] = perms
			}
		}
		p.restricted = restricted
	}
	return p
}

// withCredentialRef binds an already-authenticated principal to the exact
// durable credential version just resolved by Authenticate. The caller keeps
// malformed rows from reaching this helper; Ref independently validates the
// result before exposing it.
func (p Principal) withCredentialRef(version int64) Principal {
	p.credentialRef = PrincipalRef{
		kind:         p.Kind,
		credentialID: p.CredID,
		version:      version,
	}
	return p
}

// sortPerms sorts a permission slice in place (stable display order).
func sortPerms(p []Permission) {
	sort.Slice(p, func(i, j int) bool { return p[i] < p[j] })
}
