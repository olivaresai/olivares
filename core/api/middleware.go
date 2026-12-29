// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/webaddr"
)

// statusRecorder captures the response status for the access log.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap exposes the wrapped ResponseWriter so http.ResponseController can reach
// the base writer's optional capabilities (Flush, SetWriteDeadline, Hijack). A
// streaming module route — server-sent events for live operation (module II),
// later voice/realtime (module XVI) — needs to flush each event and clear the
// hardened WriteTimeout for the duration of the stream; without this Unwrap the
// access-log wrapper would hide those capabilities. It does not change the
// status capture for any non-streaming response.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// recoverer turns a handler panic into a 500 (and logs it) so one bad handler
// cannot crash the server. It composes with — does not replace — the eventbus /
// runtime panic isolation (S02), which guards background work.
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				// A proxied stream that broke mid-body aborts the connection on
				// purpose (net/http); a 500 appended to it would read as complete.
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				s.log.Error("api: handler panic", "panic", rec, "path", logPath(r.URL.Path), "request_id", requestID(r.Context()))
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"code":"internal","message":"internal error"}}`))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// requestIDMW assigns or propagates a request id, exposed as X-Request-ID.
func (s *Server) requestIDMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = uuid.NewString()
		}
		w.Header().Set("X-Request-ID", id)
		ctx := withRequestLog(withRequestID(r.Context(), id), s.log, r.URL.Path)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// secureHeaders sets conservative security headers on every response.
func (s *Server) secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		// HSTS is safe because the server is TLS-by-default.
		h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		next.ServeHTTP(w, r)
	})
}

// accessLog logs one line per request AFTER it completes. It never logs the
// request body or the Authorization header (so a token or setup token cannot leak
// into logs). It installs an actor holder that the authenticate middleware (which
// runs inside) fills, so the line is attributed to the real principal.
func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := s.clock.Now().Time()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		ctx, holder := withActorHolder(r.Context())
		s.mInflight.Inc()
		// A handler that panics (an aborted proxy stream included) still leaves
		// the gauge and gets its line; the panic goes on to the recoverer.
		defer func() {
			p := recover()
			dur := time.Since(start)
			status := rec.status
			if p != nil && p != http.ErrAbortHandler {
				status = http.StatusInternalServerError
			}
			s.mInflight.Dec()
			s.recordRequest(r.Method, status, dur)
			s.log.Log(r.Context(), accessLogLevel(r.Method, status), "api request",
				"method", r.Method, "path", logPath(r.URL.Path), "status", status,
				"dur_ms", dur.Milliseconds(), "actor", holder.actor,
				"request_id", requestID(r.Context()))
			if p != nil {
				panic(p)
			}
		}()
		next.ServeHTTP(rec, r.WithContext(ctx))
	})
}

// accessLogLevel is DEBUG for a read that succeeded and INFO for everything else: a
// write, a refusal, an error. The console polls (GET /v1/m/sessions/runs about
// twice a second with a session open), and one INFO line per poll filled
// olivares.log with polling. The request metrics still count every read.
func accessLogLevel(method string, status int) slog.Level {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		if status < http.StatusBadRequest {
			return slog.LevelDebug
		}
	}
	return slog.LevelInfo
}

// authenticate resolves an explicit bearer or browser cookie into the request context. A present
// but invalid credential is rejected immediately (401); an absent credential
// leaves the request anonymous for routes that allow it (login, setup, health).
//
// when a metricsGate is configured, /metrics handles its OWN bearer auth
// (a static scrape token, not an API credential) — the middleware passes through
// so the endpoint's allowMetrics gate resolves it. Without a gate the original
// behavior is unchanged (the scraper presents no bearer and passes through as
// anonymous).
//
// The same holds for the token endpoint of a wired JWT-bearer grant: its HTTP Basic header is
// the OAuth client's authentication, which the handler checks (isTokenClientAuthentication).
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.isMCPProtocolRequest(r) || s.isSessionPreviewRequest(r) || (r.URL.Path == "/metrics" && s.metricsGate != nil) ||
			s.isTokenClientAuthentication(r) {
			next.ServeHTTP(w, r)
			return
		}
		clientKind := model.SessionClientToken
		if wantsBrowserSession(r) || r.URL.Query().Get("browser_session") == "1" {
			clientKind = model.SessionClientBrowser
		}
		r = r.WithContext(auth.WithSessionClientKind(r.Context(), clientKind))
		token, cookieAuth, err := s.requestCredential(r)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		if token == "" {
			// A session call (ServeSession) arrives with its principal already resolved.
			if p, ok := principalFrom(r.Context()); ok {
				if h := actorHolderFrom(r.Context()); h != nil {
					h.actor = p.Actor()
				}
			}
			next.ServeHTTP(w, r)
			return
		}
		if cookieAuth {
			r = r.WithContext(auth.WithSessionClientKind(r.Context(), model.SessionClientBrowser))
		}
		p, err := s.authr.Authenticate(r.Context(), token)
		if err != nil && s.drSvc != nil && s.drSvc.restartRequired.Load() {
			// restoreMaintenance admitted this request just before the restore
			// began, and the restore drained the store under it. The failed
			// lookup says nothing about the credential, and a 401 would sign the
			// console out mid-restore: answer as for every later request, the
			// receipt for the restore administrator, else the 503. The flag is
			// set before the drain and only restart clears it.
			s.restoreMaintenance(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				s.writeError(w, r, auth.ErrUnauthenticated)
			})).ServeHTTP(w, r)
			return
		}
		if err != nil && !errors.Is(err, auth.ErrUnauthenticated) {
			// The credential could not be checked, which says nothing about it.
			// A 401 tells the client to sign in again (the console drops its
			// session on it); the first request after a pool reset got one, and
			// so did one that met a busy SQLite writer. Still refused,
			// deny-closed: 503, retryable. Only the credential's own refusal
			// (ErrUnauthenticated) is a 401.
			s.writeError(w, r, uncheckableCredential(err))
			return
		}
		if err != nil || (cookieAuth && p.Kind != auth.KindUser) {
			// A late response for a rotated cookie must not delete its successor.
			// Logout deletes the cookie; browser expiry mirrors the session deadline.
			s.writeError(w, r, auth.ErrUnauthenticated)
			return
		}
		if suspendedFromNamedTenant(r, p) {
			// The organization the request names suspended this person: their
			// credential authenticates nothing there, self-only routes included.
			s.writeError(w, r, auth.ErrUnauthenticated)
			return
		}
		if cookieAuth {
			w.Header().Set("Cache-Control", "no-store")
			if !validBrowserCSRF(r, token) {
				s.writeError(w, r, s.originRefusal(r))
				return
			}
			r = withBrowserCredential(r, token)
		}
		if h := actorHolderFrom(r.Context()); h != nil {
			h.actor = p.Actor() // attribute the access-log line to the real principal
		}
		if !passwordChangeAllows(r) {
			if err := auth.RequireOwnPassword(p); err != nil {
				s.writeError(w, r, err)
				return
			}
		}
		// The request is watched while it is served: a person who loses their access while
		// it is still open (a stream) stops receiving on it (standing_watch.go).
		tenant, _ := s.resolveTenant(r, p)
		ctx, stop := s.watchStanding(r.Context(), p, token, tenant, r.Method == http.MethodGet || r.Method == http.MethodHead)
		defer stop()
		next.ServeHTTP(w, r.WithContext(s.withStepUpPolicy(withPrincipal(ctx, p))))
	})
}

// uncheckableCredential is the error for a credential that Authenticate could not
// decide: any error other than auth.ErrUnauthenticated, which is the only way the
// authenticator says "this credential is invalid". A store outage already carries
// store.ErrStoreUnavailable; anything else, a busy SQLite writer, a deadline under
// contention or a cancellation included, is reported as the same retryable
// store_unavailable. It never admits and never signs the client out. The
// original chain stays matchable and goes to the log, not to the client, so a
// caller who left is still answered 408: statusForRequest asks that of the
// request (auth.CanceledByCaller) before it reads the store's sentinel. A
// cancellation under a caller who is still there (a child context the server
// canceled) says nothing about the credential either, and is the 503.
func uncheckableCredential(err error) error {
	if errors.Is(err, store.ErrStoreUnavailable) {
		return err
	}
	return fmt.Errorf("%w: %w", store.ErrStoreUnavailable, err)
}

// suspendedFromNamedTenant reports whether the request names, in
// X-Olivares-Tenant, an organization that suspended the principal.
// A malformed header is left to resolveTenant to refuse.
func suspendedFromNamedTenant(r *http.Request, p auth.Principal) bool {
	raw := strings.TrimSpace(r.Header.Get("X-Olivares-Tenant"))
	if raw == "" {
		return false
	}
	t, err := model.ParseTenantID(raw)
	return err == nil && p.SuspendedFrom(t)
}

// passwordChangeAllows names what a session still holding a password someone
// else typed may reach: the change itself, sign-out, and the reads the console
// makes to know who signed in and keep that session.
func passwordChangeAllows(r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "POST /v1/account/password", "POST /v1/auth/logout", "GET /v1/auth/whoami",
		"GET /v1/auth/browser-session", "POST /v1/auth/browser-session", "POST /v1/auth/refresh":
		return true
	}
	return false
}

// requestCredential is the shared bearer/cookie transport parser. A restore
// receipt uses the identical origin rules as normal authentication.
func (s *Server) requestCredential(r *http.Request) (string, bool, error) {
	if r.Header.Get("X-Olivares-Session") == "cookie" && !BrowserSameOrigin(r) {
		return "", false, s.originRefusal(r)
	}
	if h := r.Header.Get("Authorization"); h != "" {
		token, ok := strings.CutPrefix(h, "Bearer ")
		if !ok {
			return "", false, auth.ErrUnauthenticated
		}
		return strings.TrimSpace(token), false, nil
	}
	if browserCookieApplies(r) {
		if cookie, err := r.Cookie(browserSessionCookie); err == nil {
			return cookie.Value, true, nil
		}
	}
	return "", false, nil
}

// RootEnginePaths are the engine's root-level, non-/v1, unauthenticated endpoints:
// the health check, the OpenAPI document, the Prometheus scrape target and the
// liveness/readiness probes. They are the SINGLE SOURCE shared by the setup-gate
// exemption (below) and the SPA-vs-API router in the single-binary composition root
// (cmd/olivares's isAPIPath), so the two lists can never drift apart. That drift
// once shadowed /livez, /readyz and /metrics behind the SPA shell — they returned
// index.html 200 instead of the engine handlers, so the Helm readinessProbe never
// saw the store-down 503 and the LB kept routing to wedged pods (C1).
var RootEnginePaths = []string{"/healthz", "/openapi.json", "/openapi.beta.json", "/metrics", "/livez", "/readyz", "/pod-readyz", "/status", AuthZenConfigPath, OAuthAuthorizationServerMetadataPath}

// leaderGate is the HA leader-routing backstop (stage-2, design §B.1). In the
// leader-routing layout every healthy replica is Pod-Ready, so a standby IS
// reachable: the leader-selecting Service resolves traffic from a label the engine
// publishes, and a label is not transactional with the Postgres election lock. A
// brief stale label — or a direct dial to a pod IP — could otherwise land an
// application request on a standby, which would serve READS from a node that is
// not the active writer (the store's write fence stops writes, not reads).
//
// So every application route re-checks leadership at the edge and answers the same
// retryable 503 not_leader the write fence produces. Labels affect discovery;
// leadership authority stays with the Postgres lock. The operational endpoints
// (probes, metrics, status, discovery documents) are exempt — the kubelet and the
// scraper MUST reach a standby, and /readyz's own leader verdict is precisely the
// signal a failover test reads.
//
// It is opt-in (Options.LeaderRouteGate): only pods deployed in the leader-routing
// layout enable it, so a legacy HA deployment — where standbys are drained from
// the Service by /readyz and reads to them are deliberate — is unchanged.
//
// The predicate is IsLeader(), NOT Active(). The store-private bootstrap gate can
// remain open during PROMOTION, but public Active and IsLeader stay false until
// the callback establishes leadership. IsLeader() is the signal the label
// publisher advertises on, so the gate and the routing label can never disagree.
// prepareGovernedPrincipal installs the principal's SEALED authority evidence for a governed
// route, and it is the only place in this package that calls the evidence producer.
//
// ⛔ THIS WAS THE GAP, AND A WITNESS FOUND IT, NOT A READING. `PrincipalEvidenceProducer` was
// declared, wired at boot and checked AT MOUNT (checkGovernedRoutes), and nobody called its method:
// the request's principal never received evidence, so PrincipalAuthorityAvailable ALWAYS failed and
// every governed route answered 503. Wiring without a call is a declaration, and only a case that
// EXERCISES the success path can tell them apart.
//
// ⛔ AND THE PRINCIPAL IS REPLACED IN THE ORIGINAL CONTEXT, NOT THE CHILD. The child carries the
// five-second deadline that bounds THIS read and is canceled on return; propagating it would
// cancel the rest of the request as soon as it expired. They are two different durations, and the
// producer's is not the client's. `Retry-After` is not that deadline either: one bounds the read,
// the other guides the retry.
//
// The order of the statuses is that of K3-EVIDENCE-HTTP-SPEC §2.3, not a choice made here: 401 with
// no principal and for a conclusively invalid credential; the tenant's 400/403 is kept; and
// everything else collapses to a UNIFORM 503 whose cause goes to the log and never to the body,
// because telling «no reference» from «no producer» from «unusable evidence» is an oracle about
// the authority's internal state.
func (s *Server) prepareGovernedPrincipal(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	raw, ok := principalFrom(r.Context())
	if !ok {
		s.writeError(w, r, auth.ErrUnauthenticated)
		return r, false
	}
	tenant, err := s.resolveTenant(r, raw)
	if err != nil {
		// An invalid tenant, or one that contradicts the token's binding, is NOT «could not decide»:
		// it keeps the 400/403 it already gave, and the producer is not even called.
		s.writeError(w, r, err)
		return r, false
	}

	// Declared BEFORE the closure that reads it: `undecided` is defined up here and the measurement
	// is taken further down, so a `:=` at the measurement would leave it out of scope.
	var elapsed time.Duration
	undecided := func(why string, cause error) (*http.Request, bool) {
		if s.log != nil {
			s.log.Info("api: the principal's authority could not be reconstructed",
				"why", why, "err", cause, "path", logPath(r.URL.Path), "producer_ms", elapsed.Milliseconds())
		}
		w.Header().Set("Retry-After", "5")
		s.writeError(w, r, auth.ErrRouteUndecided)
		return r, false
	}

	ref, ok := raw.Ref()
	if !ok {
		return undecided("the principal carries no credential reference", nil)
	}
	if s.principalEvidence == nil {
		return undecided("no evidence producer is installed", nil)
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	// The cost of the reconstruction is MEASURED, not assumed: it is one store read per governed
	// request, and one number in the log tells «the producer is expensive» from «the cost is
	// elsewhere». The first run of this path made the producer suspect and the timings said
	// otherwise: the case whose double fails at once took just as long.
	start := time.Now()
	resolved, perr := s.principalEvidence.ResolvePrincipalScope(ctx, ref, tenant)
	elapsed = time.Since(start)
	if perr != nil {
		// A conclusively invalid credential is answered 401, not 503: they are two different
		// remedies, and telling someone who must sign in again to «retry» is a wait that never ends.
		if errors.Is(perr, auth.ErrUnauthenticated) {
			s.writeError(w, r, auth.ErrUnauthenticated)
			return r, false
		}
		// Nor is a global credential's: it never holds authority inside a tenant, so a retry
		// would be answered the same.
		if errors.Is(perr, auth.ErrPrincipalScopeAdmissionRequired) {
			s.writeError(w, r, auth.ClientErrorf(errForbidden, "a system administrator's API token cannot do this in an organization; sign in, or use a token of the organization"))
			return r, false
		}
		return undecided("the producer could not reconstruct the scope", perr)
	}
	if got, ok := resolved.Ref(); !ok || got != ref {
		// The reference out must be the reference in: a producer that returned another would have
		// changed the subject halfway through the decision.
		return undecided("the reconstructed principal does not carry the same reference", nil)
	}
	if aerr := s.authz.PrincipalAuthorityAvailable(resolved, tenant); aerr != nil {
		return undecided("the reconstructed authority is not usable for this tenant", aerr)
	}

	if h := actorHolderFrom(r.Context()); h != nil {
		h.actor = resolved.Actor()
	}
	return r.WithContext(withPrincipal(r.Context(), resolved)), true
}

// A request carrying a native protocol credential, or none, can reach core
// admission without an engine principal. Keep its edition refusal until
// admission has run: anonymous callers of protected routes receive their usual
// 401, and a public route answers the refusal once admitted.
type pendingRouteRefusal struct{}

func refusedAtAdmission(w http.ResponseWriter, r *http.Request) bool {
	err, _ := r.Context().Value(pendingRouteRefusal{}).(error)
	if err == nil {
		return false
	}
	writeEditionRouteRefusal(w, err)
	return true
}

// GuardRegisteredRoutes asks gate about every request that routes matches,
// before next serves it, and answers the refusal in its place: the same answer
// the engine router gives (unclassified_route, edition_required, and the license
// refusals). It is for the routes a listener serves beside the engine router,
// which the engine's own chain never sees; a request routes does not match goes
// to next unasked. routes is matched with chi's own matcher over the method and
// path chi will dispatch on, as editionRoutes does.
func GuardRegisteredRoutes(routes chi.Routes, gate func(method, pattern string) error, next http.Handler) http.Handler {
	if routes == nil || gate == nil {
		panic("api: a route guard needs its routes and its gate")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, routePath := effectiveChiRouteRequest(r)
		rctx := chi.NewRouteContext()
		if routes.Match(rctx, method, routePath) {
			if err := gate(method, canonicalRoutePattern(rctx.RoutePattern())); err != nil {
				writeEditionRouteRefusal(w, err)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// editionRoutes asks the configured gate about the route a request will
// reach. The route is resolved with chi's own matcher over the method and path chi will
// dispatch on (effectiveChiRouteRequest), so an escaped or dot-segment spelling meets the
// gate of the route it is served by.
//
// A path that matches no route is asked by itself: a build that does not carry a placed
// capability registers none of its routes, and the gate's table of names
// still answers it with the edition refusal (the capability, its edition and its title)
// instead of the router's 404. A path that no row places is left to the router.
func (s *Server) editionRoutes(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, routePath := effectiveChiRouteRequest(r)
		_, authenticated := principalFrom(r.Context())
		// The registered gate answers for every matched route, read or write, whoever
		// calls it: an unlisted route is refused. Without it only an authenticated
		// request meets the edition placement.
		gate := s.registeredRouteGate
		if gate == nil && authenticated {
			gate = s.editionRouteGate
		}
		if gate != nil && s.mux != nil {
			rctx := chi.NewRouteContext()
			matched := s.mux.Match(rctx, method, routePath)
			pattern := ""
			if matched {
				pattern = canonicalRoutePattern(rctx.RoutePattern())
				if !s.isLeafRoute(method, pattern) && s.isSubrouterMountStub(pattern) {
					matched = false
				}
			}
			if matched {
				if err := gate(method, pattern); err != nil {
					if !authenticated {
						next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), pendingRouteRefusal{}, err)))
						return
					}
					// A route whose refusal depends on the shape asked names the edition of
					// that shape (edition_shapes.go).
					writeEditionRouteRefusal(w, s.editionShapeRefusal(r, method, pattern, err))
					return
				}
			} else if authenticated && s.editionRouteGate != nil {
				// An unmatched path is asked of the edition placement only: the registered
				// gate refuses every unlisted route, which would answer a 404 as a refusal.
				// A placed path whose refusal depends on the shape asked keeps that answer
				// when this build registers none of its routes (edition_shapes.go). The path is
				// asked in its canonical spelling, as a matched route's pattern is: a trailing
				// slash names the same route and meets the same refusal.
				pattern := canonicalRoutePattern(routePath)
				if err := s.editionRouteGate(method, pattern); err != nil {
					writeEditionRouteRefusal(w, s.editionShapeRefusal(r, method, pattern, err))
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// editionNamespace answers, for a module that mounts no route of its own, the edition gate's
// question about its namespace before next (its NotFound): a namespace placed above the running
// edition refuses a signed-in caller with that placement, as a mounted route of it would, and
// not with 404 by absence. The session cockpit's placeholder is such a module in a build
// without the cockpit's Business module, and so is the placeholder of a module
// the Community export withholds. A namespace without routes serves nothing stored,
// so reads_below opens no verb there: every verb meets the namespace's placement, asked as a
// write. A route the gate places under a namespace the gate holds (placedRoutes) keeps its own
// placement there: a request it covers meets that placement, as the route the withheld module
// mounted did. A caller who is not signed in, a gate that holds the namespace and the request,
// and a build with no gate reach next.
func (s *Server) editionNamespace(ns string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := principalFrom(r.Context()); ok && s.editionRouteGate != nil {
			method, path := http.MethodPost, "/v1/m/"+ns
			if ns == "sourcescope" && sourceAccessRequestWrite(r.Method, r.URL.Path) {
				method, path = r.Method, r.URL.Path
			}
			if err := s.editionRouteGate(method, path); err != nil {
				// The placeholder dispatches no handler, but these exact POST
				// paths still describe the same denied grant or binding.
				pattern := canonicalRoutePattern(r.URL.Path)
				if strings.HasPrefix(pattern, "/v1/m/"+ns+"/") {
					err = s.editionShapeRefusal(r, r.Method, pattern, err)
				}
				writeEditionRouteRefusal(w, err)
				return
			}
			if err := s.editionRouteGate(r.Method, r.URL.Path); err != nil {
				writeEditionRouteRefusal(w, err)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func collectLeafRoutes(r chi.Routes) (map[string]bool, map[string]bool) {
	routes := map[string]bool{}
	prefixes := map[string]bool{}
	_ = chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = canonicalRoutePattern(strings.ReplaceAll(route, "/*/", "/"))
		routes[method+" "+route] = true
		for p := path.Dir(route); p != "/" && p != "." && p != ""; p = path.Dir(p) {
			prefixes[p] = true
		}
		return nil
	})
	return routes, prefixes
}

func (s *Server) isLeafRoute(method, pattern string) bool {
	if len(s.leafRoutes) == 0 {
		return true
	}
	return s.leafRoutes[method+" "+pattern]
}

// isSubrouterMountStub reports whether pattern is a strict parent prefix of at least one
// walked chi leaf route (a v1.Route("/prefix", sub) mount stub). Non-leaf matches outside
// mountPrefixes stay matched so a plain http.Handler mounted via r.Mount cannot fail open.
func (s *Server) isSubrouterMountStub(pattern string) bool {
	return s.mountPrefixes[pattern]
}

func (s *Server) requestMatchesOpenRoute(method, routePath string) bool {
	if s.mux != nil {
		rctx := chi.NewRouteContext()
		if s.mux.Match(rctx, method, routePath) && isOpenRoute(method, canonicalRoutePattern(rctx.RoutePattern())) {
			return true
		}
	}
	return isOpenRoute(method, path.Clean(routePath))
}

// refuseDisabledPlacedModule checks whether an authenticated request to a disabled module
// belongs to an edition above the running one, and answers 403 edition_required before
// 404 module_not_enabled so callers are never sent to enable a module their edition does
// not hold. Routes in openRoutes stay exempt.
func (s *Server) refuseDisabledPlacedModule(ns string, w http.ResponseWriter, r *http.Request) bool {
	if _, ok := principalFrom(r.Context()); !ok || s.editionRouteGate == nil {
		return false
	}
	// Inside v1.Mount("/m/"+ns, sub), chi strips the mount prefix from rctx.RoutePath;
	// restore the full /v1/m/<ns>/... path before matching openRoutes or sourcescope writes.
	reqMethod, subPath := effectiveChiRouteRequest(r)
	routePath := subPath
	prefix := "/v1/m/" + ns
	if routePath != prefix && !strings.HasPrefix(routePath, prefix+"/") {
		if !strings.HasPrefix(routePath, "/") {
			routePath = "/" + routePath
		}
		routePath = prefix + routePath
	}
	if s.requestMatchesOpenRoute(reqMethod, routePath) {
		return false
	}
	method, gatePath := http.MethodPost, prefix
	if ns == "sourcescope" && sourceAccessRequestWrite(reqMethod, path.Clean(routePath)) {
		method, gatePath = reqMethod, path.Clean(routePath)
	}
	if err := s.editionRouteGate(method, gatePath); err != nil {
		writeEditionRouteRefusal(w, err)
		return true
	}
	running := s.edition
	if running == "" {
		running = license.EditionCommunity
	}
	if err := DisabledModuleEditionRefusal(running, ns); err != nil {
		writeEditionRouteRefusal(w, err)
		return true
	}
	return false
}

// NamespaceRefuser is a module that may answer every call under its namespace with one
// refusal of its own when it mounts no route: the registry placeholder of a module this
// build does not carry, whose row keeps the refusal that module answered (modules.json
// refusal). ok is false when it keeps none.
type NamespaceRefuser interface {
	NamespaceRefusal() (status int, code, message string, ok bool)
}

// FlatNamespaceRefuser is a NamespaceRefuser whose module answered its refusal in the flat
// shape {"error": code, "message": message}, before the error envelope; the namespace keeps
// that shape for the clients that read it (modules.json refusal.flat).
type FlatNamespaceRefuser interface {
	NamespaceRefusalFlat() bool
}

// namespaceRefusal answers a signed-in caller with the module's refusal, in the documented
// error envelope or the flat shape the module kept, and a caller who is not signed in as
// the module's own routes did: 401.
func (s *Server) namespaceRefusal(m NamespaceRefuser) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := principalFrom(r.Context()); !ok {
			s.writeError(w, r, auth.ErrUnauthenticated)
			return
		}
		status, code, message, _ := m.NamespaceRefusal()
		if flat, ok := m.(FlatNamespaceRefuser); ok && flat.NamespaceRefusalFlat() {
			WriteJSON(w, status, map[string]string{"error": code, "message": message})
			return
		}
		WriteJSON(w, status, ErrorBody(code, message))
	})
}

// WriteEditionRefusal writes an edition or license-state refusal (403 edition_required,
// license_not_activated, license_not_renewed or license_renewal_refused) and reports
// whether err carried one. Handlers outside the router middleware use it so a wrapped
// license activation refusal is never flattened into edition_required.
func WriteEditionRefusal(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	var placed *EditionRequiredError
	if errors.Is(err, license.ErrNotActivated) ||
		errors.Is(err, license.ErrNotRenewed) ||
		errors.Is(err, license.ErrRenewalRefused) ||
		errors.As(err, &placed) {
		writeEditionRouteRefusal(w, err)
		return true
	}
	return false
}

// writeEditionRouteRefusal is the answer of the edition route gate: 403 edition_required naming
// the edition, or license_not_activated, or license_not_renewed, or license_renewal_refused, or
// the add-on refusal a module route gives.
func writeEditionRouteRefusal(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrUnclassifiedRoute) {
		WriteJSON(w, http.StatusForbidden, ErrorBody("unclassified_route", ErrUnclassifiedRoute.Error()))
		return
	}
	var placed *EditionRequiredError
	code, msg := "", ""
	switch {
	case errors.Is(err, errForbidden):
		code, msg = "forbidden", humanisedCode("forbidden")
	case errors.Is(err, license.ErrNotActivated):
		// The license holds the edition but this server has not activated it:
		// the edition line, then the one action that activates it.
		code, msg = "license_not_activated", license.NotActivatedSentence
		if errors.As(err, &placed) {
			msg = placed.Error() + " " + msg
		}
	case errors.Is(err, license.ErrNotRenewed):
		// The license holds the edition and this server is activated, but its lease ended
		// unrenewed: the sentence alone. The edition line reads as "this needs Business", and
		// this server has it; the edition and capability fields still name what was refused.
		code, msg = "license_not_renewed", license.NotRenewedSentence
	case errors.Is(err, license.ErrRenewalRefused):
		// Activated here, and the license service refused the lease renewal: its sentence alone,
		// for the same reason, and it does not tell the operator to connect the server.
		code, msg = "license_renewal_refused", license.RenewalRefusedSentence
	}
	if code != "" {
		WriteJSON(w, http.StatusForbidden, licenseStateRefusalBody(code, msg, err))
		return
	}
	if errors.As(err, &placed) {
		WriteJSON(w, http.StatusForbidden, EditionRefusalBody(placed))
		return
	}
	// The same body a module route gives its add-on refusal.
	status, body, _ := StoreErrorBodyForRequest(RequestContext(w), err)
	WriteJSON(w, status, body)
}

func (s *Server) leaderGate(next http.Handler) http.Handler {
	exempt := make(map[string]bool, len(RootEnginePaths))
	for _, p := range RootEnginePaths {
		exempt[p] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if exempt[r.URL.Path] || s.st.Leader().IsLeader() {
			next.ServeHTTP(w, r)
			return
		}
		s.writeError(w, r, store.ErrNotLeader)
	})
}

// setupGate blocks every non-exempt route with 409 setup_required until the first
// superadmin exists. The check is transactional (HasAnyUser) until setup is first
// observed complete, then cached — so a crash mid-setup safely re-enters setup
// mode, while steady state costs no extra query.
func (s *Server) setupGate(next http.Handler) http.Handler {
	// The exempt set is the shared root endpoints PLUS the two unauthenticated /v1
	// leaves needed to bootstrap (server-info and first-run setup).
	exempt := map[string]bool{"/v1/server-info": true, "/v1/setup": true}
	// The CA download comes before setup too: the person trusts the server, then sets it up.
	exempt["/v1"+serverCAPath] = true
	for _, p := range RootEnginePaths {
		exempt[p] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if exempt[r.URL.Path] || s.setupCompleteNow(r) {
			next.ServeHTTP(w, r)
			return
		}
		s.writeError(w, r, errSetupRequired)
	})
}

// setupCompleteNow reports whether setup is complete, caching the first true.
func (s *Server) setupCompleteNow(r *http.Request) bool {
	return s.isSetupComplete(r.Context())
}

// isSetupComplete uses the shared setup-state observation and fails closed on error.
// The REST setup gate and gRPC path retain their boolean authorization contract.
func (s *Server) isSetupComplete(ctx context.Context) bool {
	complete, err := s.setupState(ctx)
	if err != nil {
		auth.DecisionNotMade(ctx)
		if !auth.CallerLeft(ctx) {
			s.log.Error("api: setup-gate check failed", "err", err)
		}
		return false // fail closed: stay in setup mode on error
	}
	return complete
}

// setupState queries the global authentication authority and caches the first true.
// Errors and negative observations are not cached. Readiness uses the error to
// distinguish an unknown state from an installation with no users.
func (s *Server) setupState(ctx context.Context) (bool, error) {
	if s.setupComplete.Load() {
		return true, nil
	}
	has, err := s.authr.HasAnyUser(ctx)
	if err != nil {
		return false, err
	}
	if has {
		s.setupComplete.Store(true)
	}
	return has, nil
}

// authzTenant authenticates, resolves the single canonical tenant, and authorizes
// perm at COLLECTION level (no specific entity). On any failure it writes the response
// and returns ok=false. The returned tenant is the ONLY tenant a handler may use (never
// re-derive from the request).
func (s *Server) authzTenant(w http.ResponseWriter, r *http.Request, perm auth.Permission) (auth.Principal, model.TenantID, bool) {
	return s.authzTenantResource(w, r, perm, auth.ResourceFor(perm))
}

// authzTenantEntity authorizes perm for a SPECIFIC entity: it seeds Resource.ID
// so the scoped-grant engine resolves the entity's TRUE scope (its workspace,
// folder ancestors and agent-group membership) from the stored row — which the caller
// cannot forge — and may GRANT a workspace-scoped principal access the flat RBAC layer
// would deny, or a forbid may narrow it. When no scoped grants are active the engine
// abstains and this is exactly authzTenant. An empty id degrades safely to collection
// level. Same failure/return contract as authzTenant.
func (s *Server) authzTenantEntity(w http.ResponseWriter, r *http.Request, perm auth.Permission, id model.ID) (auth.Principal, model.TenantID, bool) {
	res := auth.ResourceFor(perm)
	res.ID = id.String()
	return s.authzTenantResource(w, r, perm, res)
}

// authzTenantEntityKind authorizes an entity action whose entity KIND differs from the
// permission's resource segment — e.g. an agent-group read gated by "agent:read" but whose
// entity is an "agent_group". The kind drives the scoped engine's workspace resolution
// (readScope, F3), so it MUST name the STORED entity, not the permission's resource;
// otherwise the engine cannot derive the group's workspace and a workspace-confined operator
// reads a cross-workspace group.
func (s *Server) authzTenantEntityKind(w http.ResponseWriter, r *http.Request, perm auth.Permission, kind string, id model.ID) (auth.Principal, model.TenantID, bool) {
	return s.authzTenantResource(w, r, perm, auth.ResourceAttrs{Kind: kind, ID: id.String()})
}

// authzTenantResource is the shared core of authzTenant/authzTenantEntity: it
// authenticates, resolves the single canonical tenant, and authorizes perm against the
// given resource attributes.
func (s *Server) authzTenantResource(w http.ResponseWriter, r *http.Request, perm auth.Permission, res auth.ResourceAttrs) (auth.Principal, model.TenantID, bool) {
	return s.authzTenantResourceWithDenial(w, r, perm, res, errForbidden)
}

// authzTenantResourceWithDenial keeps authentication, tenant resolution and the
// authorization decision in the one shared flow while allowing an exact point
// route to conceal only its final denial. Callers must pass a curated API error;
// authentication and tenant failures are always written before it is considered.
func (s *Server) authzTenantResourceWithDenial(
	w http.ResponseWriter,
	r *http.Request,
	perm auth.Permission,
	res auth.ResourceAttrs,
	denial error,
) (auth.Principal, model.TenantID, bool) {
	// Las puertas no gobernadas descartan el testigo: su metadata es cero, asi que no hay
	// pregunta sellada que conservar. El campo queda a cero en su ModuleContext.
	p, tenant, _, ok := s.authzTenantResourcePolicy(
		w, r, perm, res, auth.RouteMetadata{}, denial, ungovernedRoute,
	)
	return p, tenant, ok
}

// routeGovernance says WHICH DOOR a request arrived through. It is a named type and not a bare
// bool so a call site cannot pass the wrong one by position and still compile, and it is a
// PARAMETER and not a property of the metadata so that emptying the metadata cannot downgrade a
// governed route to the boolean path in silence.
type routeGovernance bool

const (
	// ungovernedRoute declared no policy: RBAC and the tenant are the whole question, and the
	// witness stays zero, which authorizes nothing by construction.
	ungovernedRoute routeGovernance = false
	// governedRoute was registered through HandlePolicy, HandleSealed or HandleSealedEntity and must produce a witness
	// before any HTTP effect (invariant V).
	governedRoute routeGovernance = true
)

// authzTenantResourcePolicy is the same flow with the route's SEALED metadata carried into
// the decision (V269 / architecture §7.1). It is the REST adapter of admit: it answers 401
// without an authenticated principal, resolves the tenant from the request, asks admit and
// writes the refusal. An undecided answer carries Retry-After: 5, so a client can tell it from
// a refusal.
func (s *Server) authzTenantResourcePolicy(
	w http.ResponseWriter,
	r *http.Request,
	perm auth.Permission,
	res auth.ResourceAttrs,
	meta auth.RouteMetadata,
	denial error,
	governed routeGovernance,
) (auth.Principal, model.TenantID, auth.RouteAuthorizationWitness, bool) {
	var none auth.RouteAuthorizationWitness
	p, ok := principalFrom(r.Context())
	if !ok {
		s.writeError(w, r, auth.ErrUnauthenticated)
		return auth.Principal{}, "", none, false
	}
	tenant, err := s.resolveTenant(r, p)
	if err != nil {
		s.writeError(w, r, err)
		return auth.Principal{}, "", none, false
	}
	witness, err := s.admit(r.Context(), auth.Request{
		Principal: p, Permission: perm, Tenant: tenant, Resource: res, Route: meta,
	}, denial, governed)
	if err != nil {
		if errors.Is(err, auth.ErrRouteUndecided) {
			w.Header().Set("Retry-After", "5")
		}
		s.writeError(w, r, err)
		return auth.Principal{}, "", none, false
	}
	return p, tenant, witness, true
}

// requireStepUp is the administrative step-up gate for privileged CONFIGURE
// actions: SSO config, connectors, secrets, account lifecycle, workspace
// create/archive. The changes of authority have their own gate, with an unsaved
// default (requireAdminChangeStepUp). It is ORTHOGONAL to RBAC, so a handler
// calls it as a SECOND, explicit gate AFTER the RBAC check (authn → RBAC →
// step-up). What it demands is the deployment's admin_step_up policy
// (auth.StepUpSatisfied): by default nothing beyond the sign-in; "totp" a TOTP
// sign-in; "passkey" a fresh WebAuthn/PIV step-up (AAL3). A caller who falls
// short gets 403 step_up_required. A token principal (AAL=0) never passes it, so
// a gated route stays human-session-only by construction under every policy.
// For writes that change AUTHORITY (grants/roles) the service method re-checks
// inside its transaction (TOCTOU); this edge gate is sufficient for config CRUD.
func (s *Server) requireStepUp(w http.ResponseWriter, r *http.Request, p auth.Principal) bool {
	if !auth.StepUpSatisfied(r.Context(), p) {
		s.writeError(w, r, auth.StepUpRefusal(r.Context(), p))
		return false
	}
	return true
}

// requireAdminChangeStepUp is requireStepUp for the administrative actions of
// release gate J2 («Marta changes Ivan's role in the portal (step-up asked)»):
// a role change, a person's own or through a group; a member's removal; an
// invitation's creation, regeneration or revocation; and giving out an API token
// that administers. With a saved policy it asks exactly what requireStepUp asks.
// While none is saved, it asks an administrator who holds a passkey usable at the
// address this request came to for a passkey step-up, and nothing more of anyone
// else (auth.AdminChangeStepUp); every other gate keeps the deployment's answer.
// The actions that API tokens may also do ask it of people only (KindUser): a token
// has no sign-in to strengthen, and the person who obtained one that administers met
// this step-up then (requireTokenStepUp).
func (s *Server) requireAdminChangeStepUp(w http.ResponseWriter, r *http.Request, p auth.Principal) bool {
	if err := s.adminChangeStepUp(r, p); err != nil {
		s.writeError(w, r, err)
		return false
	}
	return true
}

// adminChangeStepUp is requireAdminChangeStepUp's question without its answer: nil when p
// meets the step-up, else the refusal, for a surface that answers in its own envelope.
func (s *Server) adminChangeStepUp(r *http.Request, p auth.Principal) error {
	return s.authr.AdminChangeRefusal(r.Context(), p, s.requestRPID(r))
}

// requestRPID is the relying-party id of the address this request came to, ""
// when that address cannot be one: no passkey can be used there.
// hostWithinRPID reports whether the host this request came to is the relying party's
// name or one under it, which is where a browser runs a ceremony for that relying party.
func hostWithinRPID(r *http.Request, rpID string) bool {
	addr, err := webaddr.Parse("the request origin", schemeHost(r))
	if err != nil {
		return false
	}
	host, id := strings.TrimSuffix(addr.Host, "."), strings.TrimSuffix(strings.ToLower(rpID), ".")
	return host == id || strings.HasSuffix(host, "."+id)
}

func (s *Server) requestRPID(r *http.Request) string {
	rp, err := s.webauthnRP(r)
	if err != nil {
		return ""
	}
	return rp.ID
}

// withStepUpPolicy attaches the deployment's administrative step-up policy to a
// request context and resolves it HERE, before any handler opens a store
// transaction: a gate evaluated inside a module's transaction must not read the
// store again (on SQLite that read waits behind the open writer). A request that
// outlives the cache TTL re-reads it with a bounded wait (auth.WithStepUpSource).
// An unreadable policy is the strict answer at every gate.
func (s *Server) withStepUpPolicy(ctx context.Context) context.Context {
	ctx = auth.WithStepUpSource(ctx, s.authr.CurrentStepUp)
	auth.StepUpPolicyFrom(ctx) // resolve now, before any handler opens a transaction
	return ctx
}

// authzSystem requires a superadmin (the system/cross-tenant role) for a route.
func (s *Server) authzSystem(w http.ResponseWriter, r *http.Request, perm auth.Permission) (auth.Principal, bool) {
	p, ok := principalFrom(r.Context())
	if !ok {
		s.writeError(w, r, auth.ErrUnauthenticated)
		return auth.Principal{}, false
	}
	if dec := s.authz.Authorize(r.Context(), auth.Request{Principal: p, Permission: perm, Tenant: model.SystemTenantID, Resource: auth.ResourceFor(perm)}); !dec.Allow {
		s.writeError(w, r, forbiddenFor(perm, true))
		return auth.Principal{}, false
	}
	return p, true
}

// resolveTenant determines the single canonical tenant for an HTTP request from
// the X-Olivares-Tenant header (delegating to the shared resolver).
func (s *Server) resolveTenant(r *http.Request, p auth.Principal) (model.TenantID, error) {
	return s.resolveTenantValue(p, r.Header.Get("X-Olivares-Tenant"))
}

// resolveTenantValue is the single tenant-resolution rule shared by REST (header)
// and gRPC (request field). It rejects any disagreement between a bound token and
// the supplied tenant, and never resolves the reserved system tenant. A tenant
// that suspended the principal is refused as unauthenticated.
func (s *Server) resolveTenantValue(p auth.Principal, raw string) (model.TenantID, error) {
	tenant, err := resolveTenantChoice(p, raw)
	if err == nil && p.SuspendedFrom(tenant) {
		return "", auth.ErrUnauthenticated
	}
	return tenant, err
}

// resolveTenantChoice picks the request's tenant for resolveTenantValue.
func resolveTenantChoice(p auth.Principal, raw string) (model.TenantID, error) {
	raw = strings.TrimSpace(raw)
	var hdr model.TenantID
	if raw != "" {
		t, err := model.ParseTenantID(raw)
		if err != nil || t.IsSystem() {
			return "", errBadRequest
		}
		hdr = t
	}
	// A bound (non-superadmin) token's tenant is authoritative; a header must match.
	if p.Kind == auth.KindToken && !p.Superadmin {
		if ts := p.Tenants(); len(ts) == 1 {
			if hdr != "" && hdr != ts[0] {
				return "", errForbidden
			}
			return ts[0], nil
		}
	}
	if hdr != "" {
		return hdr, nil
	}
	// No tenant given: a single membership defaults; otherwise it must be named.
	if !p.Superadmin {
		if ts := p.Tenants(); len(ts) == 1 {
			return ts[0], nil
		}
	}
	return "", errTenantRequired
}

// authzScopedCollectionPolicy is the ordinary collection flow with ONE step inserted
// where the ratified contract puts it: between the authentication/step-up preconditions
// and the authorization decision, the DECLARED workspace selector is corroborated
// against the stored row, and the corroborated workspace becomes the resource the
// decision is made against.
//
// ⛔ THE ORDER IS THE CONTRACT, NOT A CONVENIENCE. Form first (decided from the request
// alone, no row read), then 401, then step-up, then the lookup, then the decision. A
// caller who must re-authenticate learns nothing about what waited behind it, and an
// infrastructure UNKNOWN cannot appear only after a hidden row has been probed.
//
// ⛔ AND EVERY NON-ADMISSIBLE SCOPE SHARES THE COLLECTION'S OWN GENERIC REFUSAL. Before
// this seam the handler answered 503 for an absent workspace and 403 for an inactive
// one, both AFTER the PEP; moving the resolver in front of the decision would have let
// an authenticated caller with no permission on this collection tell those two apart
// from each other and from a plain denial — by status — before ever being authorized.
// So a known absence, a known non-active status, a crossed confinement and a known outer
// denial are written as the SAME generic 403, with no field that distinguishes them.
//
// ⛔ WHAT DOES NOT COLLAPSE INTO THAT 403: a real store failure and an id/tenant
// integrity mismatch stay 503 UNKNOWN. "I could not look" is not "you may not", they
// have different remedies, and recoding one as the other would fabricate a denial the
// engine never established — the exact substitution the whole projection refuses.
func (s *Server) authzScopedCollectionPolicy(
	w http.ResponseWriter,
	r *http.Request,
	perm auth.Permission,
	meta auth.RouteMetadata,
	scope CollectionScopeRef,
	governed routeGovernance,
) (auth.Principal, model.TenantID, auth.ResourceAttrs, auth.RouteAuthorizationWitness, bool) {
	var (
		none     auth.RouteAuthorizationWitness
		resource = auth.ResourceFor(perm)
	)
	raw, wellFormed := collectionScopeSelector(r, scope)
	p, ok := principalFrom(r.Context())
	if !ok {
		s.writeError(w, r, auth.ErrUnauthenticated)
		return auth.Principal{}, "", resource, none, false
	}
	tenant, err := s.resolveTenant(r, p)
	if err != nil {
		s.writeError(w, r, err)
		return auth.Principal{}, "", resource, none, false
	}
	if meta.RequiresStepUp(r.Context(), p) {
		s.authz.RecordStepUpRefusal(r.Context(), auth.Request{
			Principal: p, Permission: perm, Tenant: tenant, Resource: resource, Route: meta,
		})
		s.writeError(w, r, auth.StepUpRefusal(r.Context(), p))
		return auth.Principal{}, "", resource, none, false
	}
	// Only a licensed member list opts in. A selector on an unconfined request
	// keeps its ordinary scoped permission. Membership opens the unqualified
	// read or a confined person's corroborated workspace, never a foreign selector.
	memberRead := scope.memberClosedBy != "" && governed == ungovernedRoute && s.memberReadAvailable(p, tenant)
	admitRead := func(res auth.ResourceAttrs) (auth.Principal, model.TenantID, auth.RouteAuthorizationWitness, bool) {
		confined, hasConfinement := p.ConfinedWorkspaceIn(tenant)
		if memberRead && (res.WorkspaceID.IsZero() || hasConfinement && confined == res.WorkspaceID) {
			actor, org, ok := s.authzTenantMemberResource(w, r, perm, scope.memberClosedBy, res)
			return actor, org, none, ok
		}
		return s.authzTenantResourcePolicy(w, r, perm, res, meta, errForbidden, governed)
	}
	if !wellFormed {
		s.writeError(w, r, errBadRequest)
		return auth.Principal{}, "", resource, none, false
	}
	if scope.PrincipalWorkspace {
		if workspace, confined := p.ConfinedWorkspaceIn(tenant); confined {
			raw = workspace.String()
		} else {
			p, tenant, witness, ok := s.authzTenantResourcePolicy(w, r, perm, resource, meta, errForbidden, governed)
			return p, tenant, resource, witness, ok
		}
	}
	if scope.AllowTenantFallback && scope.WorkspaceBodyField == "" {
		if _, present := r.URL.Query()[scope.WorkspaceQueryParam]; !present {
			if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
				s.writeError(w, r, errForbidden)
				return auth.Principal{}, "", resource, none, false
			}
			p, tenant, witness, ok := admitRead(resource)
			return p, tenant, resource, witness, ok
		}
	}
	if scope.WorkspaceBodyField != "" {
		// Keep tenant-authorized callers' defaults and historical inactive-target
		// behavior. Scoped authority still needs a corroborated active workspace.
		_, query := r.URL.Query()[scope.WorkspaceQueryParam]
		_, confined := p.ConfinedWorkspaceIn(tenant)
		if raw == "" {
			p, tenant, witness, ok := s.authzTenantResourcePolicy(w, r, perm, resource, meta, errForbidden, governed)
			return p, tenant, resource, witness, ok
		}
		var tenantWitness auth.RouteAuthorizationWitness
		tenantAuthority := false
		if !confined {
			var err error
			tenantWitness, err = s.admit(r.Context(), auth.Request{
				Principal: p, Permission: perm, Tenant: tenant, Resource: resource, Route: meta,
			}, errForbidden, governed)
			tenantAuthority = err == nil
			// Preserve the original tenant-policy refusal for built-in authority.
			// A principal with only scoped grants may instead seek workspace admission.
			role, member := p.RoleIn(tenant)
			if err != nil && (!errors.Is(err, errForbidden) || p.Superadmin || (member && auth.RoleGrants(role, perm))) {
				if errors.Is(err, auth.ErrRouteUndecided) {
					w.Header().Set("Retry-After", "5")
				}
				s.writeError(w, r, err)
				return auth.Principal{}, "", resource, none, false
			}
		}
		if tenantAuthority && (!query || !scope.WorkspaceBySlug) {
			return p, tenant, resource, tenantWitness, true
		}
		if scope.WorkspaceBySlug {
			// Slug form constrains scoped admission, not legacy tenant-authorized
			// references (which may name an external provider workspace).
			if !SlugPattern.MatchString(raw) {
				s.writeError(w, r, errBadRequest)
				return auth.Principal{}, "", resource, none, false
			}
			var matches []model.Workspace
			err := s.st.View(r.Context(), tenant, func(sc store.Scope) error {
				var err error
				matches, _, err = sc.Workspaces().List(r.Context(), model.Query{
					Filters: []model.Filter{{Column: "slug", Op: model.OpEq, Value: raw}}, Limit: 2,
				})
				return err
			})
			if err != nil || len(matches) > 1 {
				if err != nil {
					auth.DecisionNotMade(r.Context())
				}
				s.writeError(w, r, errEntityAuthorizationUnavailable)
				return auth.Principal{}, "", resource, none, false
			}
			if len(matches) == 0 {
				s.writeError(w, r, forbiddenFor(perm, false))
				return auth.Principal{}, "", resource, none, false
			}
			if matches[0].TenantID != tenant {
				s.writeError(w, r, errEntityAuthorizationUnavailable)
				return auth.Principal{}, "", resource, none, false
			}
			raw = matches[0].ID.String()
			if tenantAuthority {
				if values, query := r.URL.Query()[scope.WorkspaceQueryParam]; query && values[0] != raw {
					s.writeError(w, r, errBadRequest)
					return auth.Principal{}, "", resource, none, false
				}
				return p, tenant, resource, tenantWitness, true
			}
		}
	}
	workspace, admission := s.corroborateActiveWorkspace(r.Context(), p, tenant, raw)
	switch admission {
	case workspaceAdmissionOK:
	case workspaceAdmissionInvalid:
		s.writeError(w, r, errBadRequest)
		return auth.Principal{}, "", resource, none, false
	case workspaceAdmissionNotAdmissible:
		// The same bytes admit writes for a denial of perm, or the
		// sentence would tell which workspaces exist.
		s.writeError(w, r, forbiddenFor(perm, false))
		return auth.Principal{}, "", resource, none, false
	default:
		// The workspace could not be read, or what was read is not what was asked for.
		auth.DecisionNotMade(r.Context())
		s.writeError(w, r, errEntityAuthorizationUnavailable)
		return auth.Principal{}, "", resource, none, false
	}
	// ⛔ NEVER A FABRICATED OR ZERO WORKSPACE. If corroboration did not succeed the
	// request does not continue with a blank scope "for uniformity": a blank scope is a
	// DIFFERENT authorization question, and answering it would be authorizing to make
	// two refusals look alike.
	resource.WorkspaceID = workspace
	p, tenant, witness, decided := admitRead(resource)
	// A slug requires stored resolution before it can be compared to a query ID.
	// Compare only after admission, so a mismatch cannot reveal an unreadable row.
	if decided && scope.WorkspaceBodyField != "" && scope.WorkspaceBySlug {
		if values, query := r.URL.Query()[scope.WorkspaceQueryParam]; query && values[0] != workspace.String() {
			s.writeError(w, r, errBadRequest)
			return auth.Principal{}, "", resource, none, false
		}
	}
	return p, tenant, resource, witness, decided
}

// SessionPreviewPathPrefix is where the engine serves a session's browser preview.
// The next path segment is the preview's only credential.
const SessionPreviewPathPrefix = "/session/preview/"

// isSessionPreviewRequest reports a preview request. Its token authorizes it, so
// engine authentication must not consume the previewed app's own headers.
func (s *Server) isSessionPreviewRequest(r *http.Request) bool {
	return s.sessionPreview != nil && strings.HasPrefix(r.URL.Path, SessionPreviewPathPrefix)
}

// logPath is a request path as logs may hold it: without a preview token.
func logPath(p string) string {
	if strings.HasPrefix(p, SessionPreviewPathPrefix) {
		return SessionPreviewPathPrefix + "…"
	}
	return p
}
