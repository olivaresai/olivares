// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package api_test

import (
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"
)

// The server's handler marks a request from a trusted proxy and still
// exposes the routes it registered: the route censuses of cmd/olivares walk
// Handler() as chi.Routes, and a plain wrapper hid every route from them.
func TestHandlerKeepsItsRegisteredRoutes(t *testing.T) {
	h := newHarness(t)
	routes, ok := h.srv.Handler().(chi.Routes)
	if !ok {
		t.Fatalf("Handler() is %T, which does not expose its registered routes", h.srv.Handler())
	}
	n := 0
	if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		n++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("Handler() walks no routes")
	}
}
