// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// GET /v1/console/reach, on the engine as boot wires it and
// through its real routes. What the read says a person reaches, who may read it, what it
// answers in each edition and what it never carries.

// Every route of the read asks who may read. The routes are read off the live router, so a
// route added under the prefix later is walked too: called by a person who may not read the
// subject, each answers the 404 of a subject that does not exist.
func TestEveryReachRouteRefusesAViewerWhoMayNotRead(t *testing.T) {
	secretGrantEdition(t, license.EditionEngineer)
	thisEdition.memberRole = func() error { return nil }
	d := newDepartmentEngine(t)
	ivanID, _ := d.personWithRole("ivan", auth.RoleMember)
	_, ana := d.personWithRole("ana", auth.RoleMember)

	router, ok := d.s.eng.api.Handler().(chi.Routes)
	if !ok {
		t.Fatal("the engine's handler is not a chi router")
	}
	var routes [][2]string
	if err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if pattern := strings.TrimSuffix(route, "/"); pattern == reachRoute || strings.HasPrefix(pattern, reachRoute+"/") {
			routes = append(routes, [2]string{method, pattern})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(routes) == 0 {
		t.Fatalf("the router mounts no route under %s: nothing was walked", reachRoute)
	}
	unknown := model.NewID().String()
	for _, route := range routes {
		method, pattern := route[0], route[1]
		// A route that names its subject in the path takes the same id.
		path := func(ref string) string {
			filled := pattern
			for _, segment := range strings.Split(pattern, "/") {
				if strings.HasPrefix(segment, "{") {
					filled = strings.Replace(filled, segment, ref, 1)
				}
			}
			return filled + "?" + url.Values{"subject_kind": {"user"}, "subject_ref": {ref}}.Encode()
		}
		hiddenCode, _, hidden := d.as(ana, method, path(ivanID.String()), nil)
		absentCode, _, absent := d.as(ana, method, path(unknown), nil)
		if hiddenCode != http.StatusNotFound || absentCode != http.StatusNotFound || hidden != absent {
			t.Errorf("%s %s as a person who may not read Ivan = %d %s; for a person who does not exist = %d %s; want the same 404",
				method, pattern, hiddenCode, hidden, absentCode, absent)
		}
	}
	t.Logf("walked %d route(s) under %s: %v", len(routes), reachRoute, routes)
}

// The edition of the read. Olivares AI Community: the edition refusal that names Engineer,
// for every subject, and never an error page. Engineer: a person's reach; a group's and a
// department's answer the refusal that names Business, the same for one that exists and one
// that does not. The read stores nothing: the record has no entry for it.
func TestReachByEdition(t *testing.T) {
	refused := func(t *testing.T, code int, raw, edition, capability, message string) {
		t.Helper()
		var refusal routeRefusal
		_ = json.Unmarshal([]byte(raw), &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != edition ||
			refusal.Error.Capability != capability || refusal.Error.Message != message {
			t.Errorf("= %d %s; want 403 edition_required naming %s, capability %s, %q", code, raw, edition, capability, message)
		}
	}
	const (
		engineerLine = "Seeing what a person can reach is part of Olivares AI Engineer."
		businessLine = "Seeing what a group or a department can reach is part of Olivares AI Business."
	)

	t.Run("community", func(t *testing.T) {
		// The Community build's own gate: the tests of this package run without it unless
		// one arms it.
		secretGrantEdition(t, license.EditionCommunity)
		d := newDepartmentEngine(t)
		admin := d.login("dormant@olivares.ai")
		code, who, raw := d.as(admin, "GET", "/v1/auth/whoami", nil)
		self, _ := who["user_id"].(string)
		if code != http.StatusOK || self == "" {
			t.Fatalf("whoami = %d %s", code, raw)
		}
		for _, subject := range [][2]string{{"user", self}, {"user", model.NewID().String()}, {"group", model.NewID().String()}, {"department", model.NewID().String()}} {
			code, _, raw := d.reach(admin, subject[0], subject[1])
			refused(t, code, raw, "engineer", "reach-read", engineerLine)
		}
	})

	// The placement the console reads: one row, at Engineer, on the read.
	if refusal := api.EditionRouteRefusal(license.EditionEngineer, "GET", reachRoute); refusal != nil {
		t.Errorf("an Engineer server refuses the read: %v", refusal)
	}
	if refusal := api.EditionRouteRefusal(license.EditionCommunity, "GET", reachRoute); refusal == nil || refusal.Error() != engineerLine {
		t.Errorf("a Community server answers the read with %v, want %q", refusal, engineerLine)
	}
}
