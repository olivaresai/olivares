// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// A listener's own routes meet the same table as the engine's: a refused route
// answers the refusal and never reaches the handler; an admitted one and a path
// the routes do not hold reach it unasked.
func TestGuardRegisteredRoutesRefusesBeforeDispatch(t *testing.T) {
	routes := chi.NewRouter()
	noop := func(http.ResponseWriter, *http.Request) {}
	routes.Get("/listener/{id}", noop)
	routes.Post("/listener/sign-in", noop)
	routes.Post("/listener/paid", noop)
	var asked []string
	gate := func(method, pattern string) error {
		asked = append(asked, method+" "+pattern)
		switch pattern {
		case "/listener/{id}":
			return api.ErrUnclassifiedRoute
		case "/listener/paid":
			return api.NewEditionRequired(license.EditionBusiness, "ldap", "Directory sign-in")
		}
		return nil
	}
	served := 0
	h := api.GuardRegisteredRoutes(routes, gate, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		served++
		w.WriteHeader(http.StatusTeapot)
	}))
	for _, tc := range []struct {
		method, path string
		status       int
		code, asked  string
	}{
		{http.MethodGet, "/listener/7", http.StatusForbidden, "unclassified_route", "GET /listener/{id}"},
		{http.MethodPost, "/listener/paid", http.StatusForbidden, "edition_required", "POST /listener/paid"},
		{http.MethodPost, "/listener/sign-in", http.StatusTeapot, "", "POST /listener/sign-in"},
		{http.MethodGet, "/not-a-listener-route", http.StatusTeapot, "", ""},
	} {
		asked, served = nil, 0
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.status {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body)
		}
		if want := 0; tc.status == http.StatusTeapot {
			want = 1
			if served != want {
				t.Fatalf("%s %s: served %d times", tc.method, tc.path, served)
			}
		} else if served != want {
			t.Fatalf("%s %s: a refused route reached its handler", tc.method, tc.path)
		}
		if tc.asked == "" && len(asked) != 0 || tc.asked != "" && (len(asked) != 1 || asked[0] != tc.asked) {
			t.Fatalf("%s %s: gate asked %v, want %q", tc.method, tc.path, asked, tc.asked)
		}
		if tc.code != "" {
			var body struct {
				Error struct{ Code string } `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != tc.code {
				t.Fatalf("%s %s: body %s, want code %s", tc.method, tc.path, rec.Body, tc.code)
			}
		}
	}
}
