//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
)

// shareLinkRefusal is the refusal of a share link: sharing a folder by link is part of Olivares
// AI Business (EDITIONS K4, key session-sharing).
var shareLinkRefusal = api.SessionSharingEditionRequired("Sharing a folder by link")

// withShareLinkRefusal answers a share link (GET or HEAD /v1/shares/{token}[/{path}]) with 403
// edition_required naming Olivares AI Business, before any sign-in, where the licensed build
// serves the link: a link is opened by people who hold no account. The Community build does not
// carry sharing, and the refusal says nothing about whether the link exists.
func withShareLinkRefusal(next http.Handler, _ *engine, _ *slog.Logger) http.Handler {
	if routes, ok := next.(chi.Routes); ok {
		return shareLinkRefusalRoutes{routes: routes, next: next}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serveShareLinkRefusal(w, r, next) })
}

// serveShareLinkRefusal answers a share link and hands every other request to next.
func serveShareLinkRefusal(w http.ResponseWriter, r *http.Request, next http.Handler) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.HasPrefix(r.URL.Path, "/v1/shares/") {
		api.WriteJSON(w, http.StatusForbidden, api.EditionRefusalBody(shareLinkRefusal))
		return
	}
	next.ServeHTTP(w, r)
}

// shareLinkRefusalRoutes answers a share link before the engine router's own authentication
// and answers chi.Routes with the router it wraps, so the route censuses still walk it. The
// router is a named field, as core/api's trustedForwarderRoutes keeps it: an embedded
// chi.Routes field is itself named Routes and hides the method Routes().
type shareLinkRefusalRoutes struct {
	routes chi.Routes
	next   http.Handler
}

var _ chi.Routes = shareLinkRefusalRoutes{}

func (s shareLinkRefusalRoutes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	serveShareLinkRefusal(w, r, s.next)
}
func (s shareLinkRefusalRoutes) Routes() []chi.Route          { return s.routes.Routes() }
func (s shareLinkRefusalRoutes) Middlewares() chi.Middlewares { return s.routes.Middlewares() }
func (s shareLinkRefusalRoutes) Match(rctx *chi.Context, method, path string) bool {
	return s.routes.Match(rctx, method, path)
}
func (s shareLinkRefusalRoutes) Find(rctx *chi.Context, method, path string) string {
	return s.routes.Find(rctx, method, path)
}
