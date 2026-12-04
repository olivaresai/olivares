// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
)

// authOutageStore fails the auth partition's reads the way the first request
// after a pool reset does: with the store's own unavailable sentinel and the
// driver's cause.
type authOutageStore struct{ store.Store }

func (authOutageStore) AuthView(context.Context, func(store.AuthScope) error) error {
	return fmt.Errorf("%w: %w", store.ErrStoreUnavailable, errors.New("conn closed"))
}

// the regression: the session tools endpoint and the apps gateway read a bearer
// through the authenticator like the REST API does, and told a client with a
// valid token that it was unauthenticated when the store could not be read. A
// store outage is a retryable 503; a token the store answered for as unknown is
// still a 401. The driver's text never reaches the client. The apps gateway is the
// inference proxy's (Olivares AI Engineer): its endpoints are pinned with it
// (appsgateway_test.go).
func TestBearerEndpointsAnswerAStoreOutageAs503NotAs401(t *testing.T) {
	assertBearerStoreOutage(t, []bearerOutageEndpoint{
		{"session tools", func(a *auth.Authenticator) http.Handler {
			return &sessionMCPHandler{authr: a, issuedSessionOnly: true}
		}, http.MethodPost},
	})
}

// bearerOutageEndpoint is one bearer-reading endpoint under a store outage.
type bearerOutageEndpoint struct {
	name   string
	handle func(authr *auth.Authenticator) http.Handler
	method string
}

// assertBearerStoreOutage calls each endpoint with a well-formed unknown token: a store
// that cannot be read answers 503 without the driver's cause, and a healthy store 401.
func assertBearerStoreOutage(t *testing.T, endpoints []bearerOutageEndpoint) {
	t.Helper()
	healthy, _, _, _, _, _ := workSessionEdgePrincipals(t)
	down := auth.NewAuthenticator(authOutageStore{}, nil)
	// Well formed, so it reaches the store; no such token exists.
	token := auth.PrefixToken + "_selector_secret"
	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			call := func(a *auth.Authenticator) *httptest.ResponseRecorder {
				r := httptest.NewRequest(ep.method, "/", nil)
				r.Header.Set("Authorization", "Bearer "+token)
				w := httptest.NewRecorder()
				ep.handle(a).ServeHTTP(w, r)
				return w
			}
			w := call(down)
			if w.Code != http.StatusServiceUnavailable {
				t.Fatalf("store outage: status = %d, want 503 (body %q)", w.Code, w.Body.String())
			}
			if body := w.Body.String(); strings.Contains(body, "conn closed") || strings.Contains(body, "unavailable:") {
				t.Fatalf("store outage: body %q leaks the driver's cause", body)
			}
			if w := call(healthy); w.Code != http.StatusUnauthorized {
				t.Fatalf("unknown token on a healthy store: status = %d, want 401 (body %q)", w.Code, w.Body.String())
			}
		})
	}
}
