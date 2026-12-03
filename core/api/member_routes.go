// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// MemberRouteRegistrar is the optional door for a module route open to every person with
// a role in the request's tenant, asking no permission of them: the handler alone decides
// what each caller reaches. The approval handlers scope decisions to the caller's
// sessions. The licensed grants list scopes reads to the caller's grants.
//
// perm is the route's permission, published in x-required-permission. A credential with a
// purpose ceiling, a session's or an agent's credential is admitted by it exactly as on a
// plain route: their authority is that permission, never a role.
//
// closedBy is not published. A default never widens an explicit policy (Supervisor ruling
// (b)): a person whose perm or closedBy is refused by anything but a plain role miss (a
// forbid, a filter, an overlay rule) gets the plain route's 403 for perm.
//
// A module that finds the door absent mounts the route with Handle: members lose the
// route, nobody else changes.
type MemberRouteRegistrar interface {
	HandleMember(method, pattern string, perm, closedBy auth.Permission, handler ModuleHandler)
}

// MemberCollectionReader registers a filtered grants read with the workspace
// selector mandatory for confined credentials. Older registrars retain the
// permission-protected collection route.
type MemberCollectionReader interface {
	HandleMemberCollectionRead(pattern string, perm auth.Permission, scope CollectionScopeRef, h ModuleHandler)
}

func (cr chiRegistrar) HandleMemberCollectionRead(pattern string, perm auth.Permission, scope CollectionScopeRef, h ModuleHandler) {
	wantScope := CollectionScopeRef{WorkspaceQueryParam: "workspace_id", AllowTenantFallback: true}
	if cr.ns != "governance" || pattern != "/rbac/grants" || perm != "governance:rbac:read" || scope != wantScope {
		panic("api: only the scoped grants list supports member collection admission")
	}
	scope.memberClosedBy = perm
	cr.collectionScope = &scope
	cr.handle("GET", pattern, perm, nil, auth.RouteMetadata{}, ungovernedRoute, h)
}

func (r recordingRegistrar) HandleMemberCollectionRead(pattern string, perm auth.Permission, _ CollectionScopeRef, _ ModuleHandler) {
	*r.out = append(*r.out, moduleRoute{ns: r.ns, method: "GET", pattern: pattern, perm: perm, member: true})
}

func (cr chiRegistrar) HandleMember(method, pattern string, perm, closedBy auth.Permission, h ModuleHandler) {
	cr.memberDoor, cr.memberClosedBy = true, closedBy
	cr.handle(method, pattern, perm, nil, auth.RouteMetadata{}, ungovernedRoute, h)
}

func (r recordingRegistrar) HandleMember(method, pattern string, perm, _ auth.Permission, _ ModuleHandler) {
	*r.out = append(*r.out, moduleRoute{ns: r.ns, method: strings.ToUpper(method), pattern: pattern, perm: perm, member: true})
}

// authzTenantMember is the member door's admission. A person with a role in the tenant (or a
// superadmin) is admitted without holding perm, unless a policy refuses them perm or closedBy; an
// account the tenant excluded (suspended, offboarded) holds no role there and is refused
// like any non-member. A credential with a purpose ceiling, a session identity or an agent
// identity takes the plain route's admission on perm. Every refusal is the plain route's:
// 401, the tenant resolution error, or the 403 for perm.
func (s *Server) authzTenantMember(w http.ResponseWriter, r *http.Request, perm, closedBy auth.Permission) (auth.Principal, model.TenantID, bool) {
	return s.authzTenantMemberResource(w, r, perm, closedBy, auth.ResourceFor(perm))
}

func (s *Server) authzTenantMemberResource(w http.ResponseWriter, r *http.Request, perm, closedBy auth.Permission, resource auth.ResourceAttrs) (auth.Principal, model.TenantID, bool) {
	p, ok := principalFrom(r.Context())
	if ok && (p.IsPurposeRestricted() || p.SessionIdentity != "" || p.AgentIdentity != "") {
		p, tenant, _, ok := s.authzTenantResourcePolicy(w, r, perm, resource, auth.RouteMetadata{}, errForbidden, ungovernedRoute)
		return p, tenant, ok
	}
	if !ok {
		s.writeError(w, r, auth.ErrUnauthenticated)
		return auth.Principal{}, "", false
	}
	tenant, err := s.resolveTenant(r, p)
	if err != nil {
		s.writeError(w, r, err)
		return auth.Principal{}, "", false
	}
	if _, member := p.RoleIn(tenant); p.ExcludedFrom(tenant) || !member && !p.Superadmin {
		s.writeError(w, r, forbiddenFor(perm, false))
		return auth.Principal{}, "", false
	}
	// Asked inside the department a person is placed in, as Admits asks: such a person acts
	// only there, and asked with no workspace the scoped engine refuses every non-read verb
	// to them, so the person who launched a session could not reach its decision route at all.
	// The handler still decides what each caller reaches.
	ask := func(q auth.Permission) auth.Request {
		res := resource
		res.Kind = auth.ResourceFor(q).Kind
		return auth.Request{Principal: p, Permission: q, Tenant: tenant, Resource: res}.WithinConfinement()
	}
	if s.memberRefused(r.Context(), ask(perm)) || closedBy != perm && s.memberRefused(r.Context(), ask(closedBy)) {
		s.writeError(w, r, forbiddenFor(perm, false))
		return auth.Principal{}, "", false
	}
	return p, tenant, true
}

// memberRefused reports whether a policy refuses req to a person the door admits by role. A
// holder of req's permission passes as before; a plain role miss passes only when the overlay,
// which Authorize does not reach after a role miss, refuses nothing. These checks are the
// door's, not the caller's acts: none is retained in the authorization history except the
// refusal that closes the door.
func (s *Server) memberRefused(ctx context.Context, req auth.Request) bool {
	dec := s.authz.Authorize(auth.WithAuthorizationRecording(ctx, nil), req)
	switch {
	case dec.Allow:
		return false
	case dec.Reason != auth.ReasonRBACNotPermitted:
		s.authz.Authorize(ctx, req) // retained as the plain route retains it
		return true
	}
	_, refused := s.authz.OverlayRefusal(ctx, req)
	return refused
}

// memberReadAvailable limits the new scoped reads to the licensed member surface.
// Restricted identities retain their ordinary resource-specific authorization.
func (s *Server) memberReadAvailable(p auth.Principal, tenant model.TenantID) bool {
	role, member := p.RoleIn(tenant)
	return member && role == auth.RoleMember && !p.Superadmin && !p.IsPurposeRestricted() && p.SessionIdentity == "" && p.AgentIdentity == "" &&
		s.authr != nil && slices.Contains(s.authr.GivenRoles(), auth.RoleMember)
}
