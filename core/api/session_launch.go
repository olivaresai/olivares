// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"net/http"
	"regexp"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// sessionLaunchRoutes are the only routes ServeSessionLaunch serves: starting a session and
// resuming one. Both mint the new session's own credential from the caller's, which a
// session-scoped principal (ServeSession) cannot do.
var sessionLaunchRoutes = []sessionRoute{
	{http.MethodPost, regexp.MustCompile(`^/v1/m/sessions/runs$`)},
	{http.MethodPost, regexp.MustCompile(`^/v1/m/sessions/runs/[A-Za-z0-9_-]{1,128}/resume$`)},
}

// ServeSessionLaunch serves one session start or resume through the engine's own handler
// chain as p in tenant: the exact credential of a live session's launcher, as the session
// credential issuer returns it for that session after every check its bearer passes
// (auth.SessionCredentials.LauncherForRun). A session that delegates work starts its child
// this way, so the child is its launcher's own session, launched through the same route,
// approvals, limits and edition as one the launcher starts in the console, with a credential
// minted from the launcher's and never wider (superadmin is stripped on the minted session
// credential by narrowSessionPrincipal, and tenant is strictly pinned). It admits no other
// route, no principal without an exact credential, no session-scoped principal, no system
// tenant, and no principal excluded from tenant; a refusal is the same 401 an
// unauthenticated call gets.
func (s *Server) ServeSessionLaunch(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID) {
	s.serveLauncherRoute(w, r, p, tenant, sessionLaunchRoutes)
}

// sessionWakeRoutes are the only routes ServeSessionWake serves: reading a run's state,
// delivering direct input or queueing a turn onto it, resuming it, and starting a fresh
// scheduled session run.
var sessionWakeRoutes = []sessionRoute{
	{http.MethodGet, regexp.MustCompile(`^/v1/m/sessions/runs/[A-Za-z0-9_-]{1,128}$`)},
	{http.MethodPost, regexp.MustCompile(`^/v1/m/sessions/runs/[A-Za-z0-9_-]{1,128}/input$`)},
	{http.MethodPost, regexp.MustCompile(`^/v1/m/sessions/runs/[A-Za-z0-9_-]{1,128}/queue$`)},
	{http.MethodPost, regexp.MustCompile(`^/v1/m/sessions/runs/[A-Za-z0-9_-]{1,128}/resume$`)},
	{http.MethodPost, regexp.MustCompile(`^/v1/m/sessions/runs$`)},
}

// ServeSessionWake serves one in-process session wake, input delivery, queue enqueue,
// resume, or scheduled fresh-session launch through the engine's own handler chain as p
// in tenant. Starting or resuming a run requires p to carry an exact credential reference
// (p.Ref()) so the child's session credential is minted from it; reading a run or
// delivering/queueing input onto a live run also admits a launcher principal resolved for
// an accountable user. It admits no other route, no session-scoped principal, no
// purpose-restricted credential, no system tenant, and no principal excluded from tenant.
// Only an in-process wake is admitted: a request the engine builds itself carries no remote
// address, so one that arrived over a connection is refused whatever principal it names.
func (s *Server) ServeSessionWake(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID) {
	if r == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.RemoteAddr != "" || p.Kind == "" || p.IsPurposeRestricted() || !p.SessionScope().IsZero() || p.SessionIdentity != "" ||
		tenant.IsZero() || tenant.IsSystem() || p.ExcludedFrom(tenant) || (!p.IsMember(tenant) && !p.Superadmin) ||
		!routeIn(sessionWakeRoutes, r.Method, r.URL.Path) {
		s.writeError(w, r, auth.ErrUnauthenticated)
		return
	}
	if routeIn(sessionLaunchRoutes, r.Method, r.URL.Path) {
		if _, ok := p.Ref(); !ok {
			s.writeError(w, r, auth.ErrUnauthenticated)
			return
		}
	} else if _, ok := p.Ref(); !ok && p.UserID.IsZero() {
		s.writeError(w, r, auth.ErrUnauthenticated)
		return
	}
	s.serveExactCredential(w, r, p, tenant)
}

// sessionLauncherChannelRoutes are the channel reads a session makes as its launcher: which
// channels the launcher reads, and one of them.
var sessionLauncherChannelRoutes = []sessionRoute{
	{http.MethodGet, regexp.MustCompile(`^/v1/m/sessions/channels$`)},
	{http.MethodGet, regexp.MustCompile(`^/v1/m/sessions/channels/[0-9a-f-]{36}$`)},
}

// ServeSessionLauncherChannels serves a channel read through the engine's own handler chain
// as p in tenant, the exact credential of a live session's launcher as ServeSessionLaunch
// takes it: a session's own channel identity cannot list channels (its credential holds
// deliveries, sends and handoff answers only), so it learns which channels exist as its
// launcher reads them in the console. It admits only those two reads.
func (s *Server) ServeSessionLauncherChannels(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID) {
	s.serveLauncherRoute(w, r, p, tenant, sessionLauncherChannelRoutes)
}

func (s *Server) serveLauncherRoute(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID, routes []sessionRoute) {
	if _, ok := p.Ref(); !ok || p.IsPurposeRestricted() || !p.SessionScope().IsZero() || p.SessionIdentity != "" ||
		tenant.IsZero() || tenant.IsSystem() || p.ExcludedFrom(tenant) || (!p.IsMember(tenant) && !p.Superadmin) || !routeIn(routes, r.Method, r.URL.Path) {
		s.writeError(w, r, auth.ErrUnauthenticated)
		return
	}
	s.serveExactCredential(w, r, p, tenant)
}

// sessionCommunicationRoutes are the channel and handoff routes a session's own channel
// identity reaches: its inbox and handoff inbox, one delivery, message or handoff, an
// acknowledgment, a send, a handoff offer and a handoff answer. They are the routes its
// credential's four permissions open, and no other.
var sessionCommunicationRoutes = []sessionRoute{
	{http.MethodGet, regexp.MustCompile(`^/v1/m/sessions/inbox$`)},
	{http.MethodGet, regexp.MustCompile(`^/v1/m/sessions/inbox/handoffs$`)},
	{http.MethodGet, regexp.MustCompile(`^/v1/m/sessions/deliveries/[0-9a-f-]{36}$`)},
	{http.MethodGet, regexp.MustCompile(`^/v1/m/sessions/deliveries/[0-9a-f-]{36}/handoff$`)},
	{http.MethodPost, regexp.MustCompile(`^/v1/m/sessions/deliveries/[0-9a-f-]{36}/ack$`)},
	{http.MethodGet, regexp.MustCompile(`^/v1/m/sessions/messages/[0-9a-f-]{36}$`)},
	{http.MethodPost, regexp.MustCompile(`^/v1/m/sessions/messages/send$`)},
	{http.MethodPost, regexp.MustCompile(`^/v1/m/sessions/handoffs$`)},
	{http.MethodPost, regexp.MustCompile(`^/v1/m/sessions/handoffs/[0-9a-f-]{36}/responses$`)},
}

// ServeSessionCommunication serves one channel or handoff route through the engine's own
// handler chain as p: a session's own communication-session principal, rebuilt by the engine
// from the credential it minted for that session generation
// (auth.Authenticator.CommunicationSessionPrincipal). Every route then resolves, authorizes and
// seals the session's current authority from the credential reference exactly as for its
// bearer, and records the session as the actor. It admits only that principal kind, only in
// its one tenant, and only the routes its four permissions open; a refusal is the same 401
// an unauthenticated call gets.
func (s *Server) ServeSessionCommunication(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	tenants := p.Tenants()
	if _, ok := p.Ref(); !ok || !p.IsCommunicationSessionCredential() || len(tenants) != 1 ||
		!routeIn(sessionCommunicationRoutes, r.Method, r.URL.Path) {
		s.writeError(w, r, auth.ErrUnauthenticated)
		return
	}
	s.serveExactCredential(w, r, p, tenants[0])
}

// serveExactCredential runs r through the handler chain as p in tenant: a fresh route
// context, as for every in-process loopback, and no header that could name another
// credential or tenant.
func (s *Server) serveExactCredential(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID) {
	ctx := context.WithValue(DetachRequestContext(r.Context()), chi.RouteCtxKey, nil)
	r = r.Clone(s.withStepUpPolicy(withPrincipal(ctx, p)))
	if r.Header == nil {
		r.Header = http.Header{}
	}
	r.Header.Del("Authorization")
	r.Header.Del("Cookie")
	r.Header.Del("X-Olivares-Session")
	r.Header.Set("X-Olivares-Tenant", tenant.String())
	s.handler.ServeHTTP(w, r)
}

type sessionRoute struct {
	method string
	path   *regexp.Regexp
}

func routeIn(routes []sessionRoute, method, path string) bool {
	for _, route := range routes {
		if route.method == method && route.path.MatchString(path) {
			return true
		}
	}
	return false
}
