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

// superadminQuery lists rows whose bool is_superadmin column is true. It is built
// inline (not via byEq, which binds a string) because the column is KindBool — a
// string "true" would not match (cf. superadmin.go's lockout query).
func superadminQuery() model.Query {
	return model.Query{Filters: []model.Filter{{Column: "is_superadmin", Op: model.OpEq, Value: true}}}
}

// building the authorization principal for an ARBITRARY subject (not the
// request caller), so a reverse query / the AuthZEN PDP can ask "what can THIS
// subject access" honestly.
//
// The honesty hinge: these reuse the EXACT path authentication uses — loadGrants
// (the user's real roles AND the S256 gated, nested directory-group closure) and
// newPrincipal — so the principal handed to Authorize is identical to the one the
// subject's own live session/token would carry. There is no second, looser notion
// of "this user's roles" that could drift from what a real login computes. A
// decision made about a simulated subject is therefore exactly the decision the
// enforced path would make for that subject.
//
// What is NOT trusted: nothing about the subject comes from the caller's input
// except its identity (the id/email to look up). Roles, group membership and the
// superadmin flag are read from the store, so a PEP can never widen a decision by
// asserting attributes about the subject it asks about.

// PrincipalForUser builds the authorization principal for the stored user named by
// ref (its id or, as an AuthZEN-interop convenience, its email). It loads the user's
// real roles and gated nested-group memberships exactly as a login does, so the
// returned principal authorizes identically to that user's live session.
//
// assurance is the authenticator-assurance level to evaluate the user AT (clamped to
// [AAL1, AAL3]); pass AAL3 to see the user's MAXIMUM standing entitlement (what they
// reach after a step-up — the safe direction for an access review, which must not
// under-report), or AAL1 to see access without a step-up. A user is, by the model,
// always at least AAL1.
//
// found is false (with a nil error) when no such ACTIVE user exists — an absent,
// disabled or SSO-suspended account can authorize nothing, so the honest answer for
// it is "no access", never a fabricated principal.
func (a *Authenticator) PrincipalForUser(ctx context.Context, ref string, assurance int) (p Principal, found bool, err error) {
	verr := a.st.AuthView(ctx, func(as store.AuthScope) error {
		var e error
		p, found, e = principalForUserInScope(ctx, as, ref, assurance)
		return e
	})
	if verr != nil {
		return Principal{}, false, verr
	}
	return p, found, nil
}

// principalForUserInScope is PrincipalForUser's callback without the transaction: it
// builds the same standing principal from an auth view the CALLER already holds, so a
// caller that must read other authorization facts in that one read transaction — a
// directory generation before the reconstruction and the same one after, say — can
// rebuild the principal between them. The store's evidence contract asks for exactly
// that (auth_evidence.go: such a caller "must not open a second Store transaction"),
// and on the SQLite engine, whose pool is a single connection, a nested view would
// block rather than read.
//
// Its semantics are PrincipalForUser's, unchanged and deliberately not duplicated: an
// absent or inactive account is (zero, false, nil) because it authorizes nothing,
// CredID is the user id, the assurance is clamped to [AAL1, AAL3], and the
// workspace confinements and the account's standing (its tenant exclusions and their
// retirement floors) are applied. It stays unexported because it is a seam inside this
// package, not a second public way to build a principal.
func principalForUserInScope(ctx context.Context, as store.AuthScope, ref string, assurance int) (Principal, bool, error) {
	u, ok, err := lookupUser(ctx, as, ref)
	if err != nil || !ok {
		return Principal{}, false, err
	}
	if u.Status != model.StatusActive {
		return Principal{}, false, nil // inactive ⇒ not found: it authorizes nothing
	}
	p, err := standingPrincipal(ctx, as, u, u.IsSuperadmin, assurance)
	return p, err == nil, err
}

// standingPrincipal builds an active account's standing principal. superadmin says
// whether its account-wide role is part of what is evaluated.
func standingPrincipal(ctx context.Context, as store.AuthScope, u model.User, superadmin bool, assurance int) (Principal, error) {
	grants, groups, confined, err := loadGrants(ctx, as, u.ID, superadmin)
	if err != nil {
		return Principal{}, err
	}
	standing, err := loadStanding(ctx, as, u.ID, "")
	if err != nil {
		return Principal{}, err
	}
	// CredID is the user id (not a live session id): a simulated principal stands
	// for the user's STANDING entitlement, not one credential. No authored grant
	// keys on a specific credential id (targets Role/User/Group), so this is
	// decision-irrelevant; it gives the Cedar principal a stable, meaningful UID.
	p := newPrincipal(KindUser, u.ID, u.ID, superadmin, u.DisplayName, grants, groups).
		withConfinements(confined).withStanding(standing)
	p.AAL = clampUserAAL(assurance)
	return p, nil
}

// PrincipalForToken builds the authorization principal for the stored API token with
// the given id, exactly as token authentication would (a single bound grant, or the
// system role for a superadmin token; never any directory groups; AAL stays 0 — a
// token carries no human assurance, an invariant a simulation must not break).
//
// found is false (nil error) for an absent, revoked, expired or MISCONFIGURED token
// (a bound token with no tenant/role authenticates to nothing) — each can authorize
// nothing, so the honest answer is "no access".
func (a *Authenticator) PrincipalForToken(ctx context.Context, tokenID model.ID) (p Principal, found bool, err error) {
	verr := a.st.AuthView(ctx, func(as store.AuthScope) error {
		t, e := as.Tokens().Get(ctx, tokenID)
		if e != nil {
			if errors.Is(e, store.ErrNotFound) {
				return nil
			}
			return e
		}
		pr, ok, e := a.principalFromToken(ctx, as, t)
		if e != nil || !ok {
			return e
		}
		p, found = pr, true
		return nil
	})
	if verr != nil {
		return Principal{}, false, verr
	}
	return a.standingToken(ctx, p, found)
}

// standingToken completes a stored token's principal once its auth view has closed: a
// token whose agent may no longer act authenticates to nothing, so it is not found.
func (a *Authenticator) standingToken(ctx context.Context, p Principal, found bool) (Principal, bool, error) {
	err := a.agentsMayAct(ctx, p.agents)
	if errors.Is(err, ErrUnauthenticated) {
		return Principal{}, false, nil
	}
	if err != nil {
		return Principal{}, false, err
	}
	return p, found, nil
}

// TenantPrincipals lists the candidate principal POPULATION for a "who can access R"
// review in tenant: every user with a direct membership there, every superadmin (the
// system role reaches every tenant) and every active API token bound to the tenant
// (plus active unbound superadmin tokens). Each is built with PrincipalForUser-grade
// fidelity (real roles + nested groups), users at the given assurance.
//
// HONEST LIMIT — the population is the set of principals with a tenant relationship.
// It is a superset of everyone the RBAC, role- and group-scoped grant paths can
// authorize. It does NOT include a user a free-form Cedar grant names DIRECTLY by
// `User::"<id>"` while that user holds no membership in the tenant (such a user
// authenticates with an empty membership set yet still matches the grant). Callers
// surface the enumerated population so completeness is never implicitly overclaimed;
// closing that edge would require parsing the tenant's authored grant policy for
// direct subject references (a documented follow-up).
func (a *Authenticator) TenantPrincipals(ctx context.Context, tenant model.TenantID, assurance int) ([]Principal, error) {
	if tenant.IsZero() || tenant.IsSystem() {
		return nil, nil
	}
	var out []Principal
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		seenUser := map[model.ID]bool{}
		addUser := func(id model.ID) error {
			if id.IsZero() || seenUser[id] {
				return nil
			}
			seenUser[id] = true
			u, e := as.Users().Get(ctx, id)
			if e != nil {
				if errors.Is(e, store.ErrNotFound) {
					return nil
				}
				return e
			}
			if u.Status != model.StatusActive {
				return nil
			}
			grants, groups, confined, e := loadGrants(ctx, as, u.ID, u.IsSuperadmin)
			if e != nil {
				return e
			}
			standing, e := loadStanding(ctx, as, u.ID, "")
			if e != nil {
				return e
			}
			pr := newPrincipal(KindUser, u.ID, u.ID, u.IsSuperadmin, u.DisplayName, grants, groups).
				withConfinements(confined).withStanding(standing)
			pr.AAL = clampUserAAL(assurance)
			out = append(out, pr)
			return nil
		}

		// Users with a direct membership in the tenant.
		ms, e := drainList(ctx, as.Memberships().List, byEq("target_tenant_id", tenant.String(), 0))
		if e != nil {
			return e
		}
		for _, m := range ms {
			if e := addUser(m.UserID); e != nil {
				return e
			}
		}
		// Superadmins — the system role reaches every tenant, so they are candidates
		// for any tenant's review regardless of a membership row.
		sas, e := drainList(ctx, as.Users().List, superadminQuery())
		if e != nil {
			return e
		}
		for _, u := range sas {
			if e := addUser(u.ID); e != nil {
				return e
			}
		}
		// Active API tokens bound to the tenant, plus active unbound superadmin tokens
		// (which reach every tenant). principalFromToken drops revoked/expired/
		// misconfigured tokens — they authorize nothing.
		bound, e := drainList(ctx, as.Tokens().List, byEq("bound_tenant_id", tenant.String(), 0))
		if e != nil {
			return e
		}
		saTokens, e := drainList(ctx, as.Tokens().List, superadminQuery())
		if e != nil {
			return e
		}
		seenTok := map[model.ID]bool{}
		for _, t := range append(bound, saTokens...) {
			if seenTok[t.ID] {
				continue
			}
			seenTok[t.ID] = true
			pr, ok, e := a.principalFromToken(ctx, as, t)
			if e != nil {
				return e
			}
			if ok {
				out = append(out, pr)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// One question per agent, however many tokens it holds.
	stopped := map[credentialAgent]bool{}
	standing := out[:0]
	for _, pr := range out {
		acts := true
		for _, agent := range pr.agents {
			if _, asked := stopped[agent]; !asked {
				err := a.agentsMayAct(ctx, []credentialAgent{agent})
				if err != nil && !errors.Is(err, ErrUnauthenticated) {
					return nil, err
				}
				stopped[agent] = err != nil
			}
			acts = acts && !stopped[agent]
		}
		if acts {
			standing = append(standing, pr)
		}
	}
	return standing, nil
}

// Person is one of a tenant's people as an administrator is shown them: the principal their
// decisions are asked for, and the address they sign in with.
type Person struct {
	Principal Principal
	Email     string
}

// TenantPeople is the people of TenantPrincipals: its users, each once, with their email. An
// API token is not a person; its owner is listed as a user.
func (a *Authenticator) TenantPeople(ctx context.Context, tenant model.TenantID, assurance int) ([]Person, error) {
	all, err := a.TenantPrincipals(ctx, tenant, assurance)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	var out []Person
	err = a.st.AuthView(ctx, func(as store.AuthScope) error {
		for _, p := range all {
			if p.Kind != KindUser || p.UserID.IsZero() {
				continue
			}
			u, e := as.Users().Get(ctx, p.UserID)
			if errors.Is(e, store.ErrNotFound) {
				continue
			}
			if e != nil {
				return e
			}
			out = append(out, Person{Principal: p, Email: u.Email})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// principalFromToken builds the principal for a stored token exactly as authToken
// does (minus the secret check — the caller is enumerating, not authenticating) and
// reports whether the token can authorize anything at all: a revoked, expired or
// misconfigured (bound-but-no-tenant/role) token reports false. AAL stays 0. The
// owner's standing applies exactly as on the authenticated path. The agents behind the
// token are named on the principal: the caller asks agentsMayAct once its view has closed.
func (a *Authenticator) principalFromToken(ctx context.Context, as store.AuthScope, t model.APIToken) (p Principal, ok bool, err error) {
	if p, ok, err = a.principalFromTokenRow(ctx, as, t); err != nil || !ok {
		return Principal{}, false, err
	}
	p.agents, err = agentsBehindToken(ctx, as, t)
	if errors.Is(err, ErrUnauthenticated) {
		return Principal{}, false, nil
	}
	if err != nil {
		return Principal{}, false, err
	}
	return p, true, nil
}

// principalFromTokenRow is principalFromToken for the token's own row, without its agents.
func (a *Authenticator) principalFromTokenRow(ctx context.Context, as store.AuthScope, t model.APIToken) (Principal, bool, error) {
	if t.Revoked {
		return Principal{}, false, nil
	}
	if t.ExpiresAt != nil {
		now := a.clock.Now()
		switch t.Purpose {
		case WorkSessionCredentialPurpose:
			if workSessionCredentialExpired(*t.ExpiresAt, now) {
				return Principal{}, false, nil
			}
		case CommunicationSessionCredentialPurpose, OrchestrationSessionCredentialPurpose:
			if communicationSessionCredentialExpired(*t.ExpiresAt, now) {
				return Principal{}, false, nil
			}
		default:
			if t.ExpiresAt.Before(now) {
				return Principal{}, false, nil
			}
		}
	}
	// Runtime session credentials authenticate on the ordinary HTTP edge but
	// carry separate exact private ceilings. Reconstruct the same principal here;
	// every other purpose remains confined to its dedicated protocol path.
	switch t.Purpose {
	case WorkSessionCredentialPurpose:
		p, ok := workSessionPrincipal(t)
		return p, ok, nil
	case OrchestrationSessionCredentialPurpose:
		p, ok := orchestrationSessionPrincipal(t)
		return p, ok, nil
	case CommunicationSessionCredentialPurpose:
		p, ok := communicationSessionPrincipal(t)
		return p, ok, nil
	case AgentLaunchCredentialPurpose:
		p, ok := agentLaunchPrincipal(t)
		return p, ok, nil
	case ScheduleLaunchCredentialPurpose:
		return a.scheduleLaunchPrincipal(ctx, as, t)
	case "":
		// Continue through ordinary token validation below.
	default:
		return Principal{}, false, nil
	}
	if t.SessionRef != "" || !t.WorkspaceID.IsZero() || t.SessionRunRef != "" ||
		t.SessionFence != 0 {
		return Principal{}, false, nil
	}
	grants := map[model.TenantID]string{}
	if !t.IsSuperadmin {
		role, ok, err := currentTokenRole(ctx, as, t)
		if err != nil {
			return Principal{}, false, err
		}
		if !ok {
			return Principal{}, false, nil
		}
		grants[t.BoundTenantID] = role
	}
	p, err := withTokenStanding(ctx, as, newPrincipal(KindToken, t.UserID, t.ID, t.IsSuperadmin, t.Name, grants, nil), t)
	if errors.Is(err, ErrUnauthenticated) {
		return Principal{}, false, nil // suspended where it is bound: it authenticates to nothing
	}
	if err != nil {
		return Principal{}, false, err
	}
	// Carry the delegation binding exactly as authToken does, so a simulated
	// (token-exchanged) principal is byte-identical to the authenticated one. Authorize
	// does not read these, but matching them removes any doubt about divergence.
	if t.Audience != "" {
		p.audiences = strings.Split(t.Audience, "\n")
	}
	p.actAs = t.ActAsUserID
	// Agent-OBO parity: the live path binds the token to its agent identity, and
	// agent-scoped policy only matches through Principal.AgentIdentity — a simulated
	// principal without it answers reverse queries differently than enforcement acts.
	if t.AgentRef != "" {
		p = p.WithAgentIdentity(t.AgentRef)
	}
	return p, true, nil
}

// lookupUser resolves a user by id first, then (AuthZEN-interop convenience) by
// normalized email. It returns ok=false (nil error) when neither matches.
func lookupUser(ctx context.Context, as store.AuthScope, ref string) (model.User, bool, error) {
	if id, err := model.ParseID(ref); err == nil && !id.IsZero() {
		u, e := as.Users().Get(ctx, id)
		switch {
		case e == nil:
			return u, true, nil
		case !errors.Is(e, store.ErrNotFound):
			return model.User{}, false, e
		}
	}
	us, _, e := as.Users().List(ctx, byEq("email", normalizeEmail(ref), 1))
	if e != nil {
		return model.User{}, false, e
	}
	if len(us) == 0 {
		return model.User{}, false, nil
	}
	return us[0], true, nil
}

// clampUserAAL bounds a requested assurance to the user range [AAL1, AAL3]: a user
// session is never below AAL1, and AAL3 is the ceiling the engine recognizes.
func clampUserAAL(assurance int) int {
	if assurance < AAL1 {
		return AAL1
	}
	if assurance > AAL3 {
		return AAL3
	}
	return assurance
}

// TenantEvaluationPrincipal builds a standing principal only after establishing
// membership or token binding in the same auth view. No foreign subject enters
// the grant, group or credential reconstruction path.
func (a *Authenticator) TenantEvaluationPrincipal(ctx context.Context, tenant model.TenantID, caller Principal, kind PrincipalKind, ref string, external bool, assurance int) (out Principal, found bool, err error) {
	if tenant.IsZero() || tenant.IsSystem() {
		return Principal{}, false, nil
	}
	err = a.st.AuthView(ctx, func(as store.AuthScope) error {
		if kind == KindToken {
			id, e := model.ParseID(ref)
			if e != nil || id.IsZero() {
				return nil
			}
			self := caller.Kind == KindToken && caller.Superadmin && caller.CredID == id && caller.SessionScope().IsZero()
			if !self {
				scoped, ok := as.(interface {
					EvaluationTokenID(context.Context, model.TenantID, model.ID) (bool, error)
				})
				if !ok {
					return store.ErrDirectoryUnavailable
				}
				visible, err := scoped.EvaluationTokenID(ctx, tenant, id)
				if err != nil || !visible {
					return err
				}
			}
			token, e := as.Tokens().Get(ctx, id)
			if errors.Is(e, store.ErrNotFound) {
				return nil
			}
			if e != nil {
				return e
			}
			out, found, e = a.principalFromToken(ctx, as, token)
			return e
		}
		if kind != KindUser {
			return nil
		}
		lookup, ok := as.(interface {
			EvaluationUserID(context.Context, model.TenantID, model.ID, string, string) (model.ID, bool, error)
		})
		if !ok {
			return store.ErrDirectoryUnavailable
		}
		var self model.ID
		if caller.Kind == KindUser && caller.Superadmin && caller.SessionScope().IsZero() && !caller.ExcludedFrom(tenant) {
			self = caller.UserID
		}
		var id model.ID
		var matched bool
		var e error
		if external {
			id, matched, e = lookup.EvaluationUserID(ctx, tenant, self, "external_id", ref)
			if e != nil {
				return e
			}
		}
		if !matched {
			column, value := "email", normalizeEmail(ref)
			if parsed, e := model.ParseID(ref); e == nil && !parsed.IsZero() {
				column, value = "id", parsed.String()
			}
			id, matched, e = lookup.EvaluationUserID(ctx, tenant, self, column, value)
			if e != nil || !matched {
				return e
			}
		}
		out, found, e = principalForUserInScope(ctx, as, id.String(), assurance)
		return e
	})
	if err != nil || !found || out.ExcludedFrom(tenant) {
		return Principal{}, false, err
	}
	return a.standingToken(ctx, out, true)
}

// EffectiveRightsPrincipal builds the standing principal of a subject an administrator
// of tenant may inspect. The ID is matched inside the population that administrator can
// see before anything about the subject is read, so a subject outside it and an absent
// one take the same lookup and the same answer. A tenant administrator sees the
// tenant's members and its bound tokens. An unconfined deployment administrator also
// sees the account-wide administrators and their unbound tokens. For a tenant
// administrator, a member is evaluated for what its membership here gives, without an
// account-wide role; the deployment administrator sees every right a member account-wide
// administrator holds. A user is evaluated at AAL3, its maximum standing entitlement.
func (a *Authenticator) EffectiveRightsPrincipal(ctx context.Context, tenant model.TenantID, caller Principal, kind PrincipalKind, id model.ID) (out Principal, found bool, err error) {
	if tenant.IsZero() || tenant.IsSystem() || id.IsZero() || (kind != KindUser && kind != KindToken) {
		return Principal{}, false, nil
	}
	deployment := caller.Superadmin && caller.SessionScope().IsZero() && !caller.ExcludedFrom(tenant)
	err = a.st.AuthView(ctx, func(as store.AuthScope) error {
		scoped, ok := as.(interface {
			EffectiveRightsUserID(context.Context, model.TenantID, model.ID, bool) (bool, error)
			EffectiveRightsTokenID(context.Context, model.TenantID, model.ID, bool) (bool, error)
		})
		if !ok {
			return store.ErrDirectoryUnavailable
		}
		if kind == KindToken {
			visible, e := scoped.EffectiveRightsTokenID(ctx, tenant, id, deployment)
			if e != nil || !visible {
				return e
			}
			token, e := as.Tokens().Get(ctx, id)
			if errors.Is(e, store.ErrNotFound) {
				return nil
			}
			if e != nil {
				return e
			}
			out, found, e = a.principalFromToken(ctx, as, token)
			return e
		}
		visible, e := scoped.EffectiveRightsUserID(ctx, tenant, id, deployment)
		if e != nil || !visible {
			return e
		}
		u, e := as.Users().Get(ctx, id)
		if errors.Is(e, store.ErrNotFound) {
			return nil
		}
		if e != nil || u.Status != model.StatusActive {
			return e
		}
		out, e = standingPrincipal(ctx, as, u, u.IsSuperadmin, AAL3)
		// A tenant administrator sees a member account-wide administrator for what the
		// membership gives here; the deployment administrator, from whom nothing is hidden,
		// sees every right held, as for one without a membership.
		if e == nil && out.Superadmin && out.IsMember(tenant) && !deployment {
			out, e = standingPrincipal(ctx, as, u, false, AAL3)
		}
		found = e == nil
		return e
	})
	if err != nil || !found || out.ExcludedFrom(tenant) {
		return Principal{}, false, err
	}
	if (out.Superadmin && !deployment) || (!out.Superadmin && !out.IsMember(tenant)) {
		return Principal{}, false, nil
	}
	return a.standingToken(ctx, out, true)
}
