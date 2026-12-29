// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

var routeParam = regexp.MustCompile(`\{[a-z_]+\}`)

// TestEveryRouteOnOneSessionRefusesAColleague is the census of the routes that name one
// session in their path, whatever their method and whichever file registers them: every
// route on one run (a run entity) and every route on one observed row. Luis, an Editor who
// holds the permission of each, asks every one of them for Ana's session and gets the 404
// of a session that does not exist, before the handler reads a body. A route added later
// that names a run or an observed row and does not ask the session owner rule fails here,
// and so does a route under /runs/{ref} that is not registered as a run entity (the owner
// gate, ownedRunRoutes, would not see it). The doors that name a session in a body, a query or
// another module's operation are classified from the published operations in
// cmd/olivares (TestEveryPublishedOperationThatNamesASessionIsClassified).
func TestEveryRouteOnOneSessionRefusesAColleague(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "census")
	hdr := tenantHdr(tenant)
	luis := h.userToken(admin, tenant, "luis@census.test", auth.RoleEditor)
	ana := model.NewID().String()
	seedUsageRuns(t, h, tenant, []model.Record{{colRunLauncherUserID: ana, colRunName: "ana-quarterly-close"}})
	const anaRun, anaSession = "run-usage-0000", "ana-census-session"
	anaLive := seedLiveRow(t, h.st, tenant, anaSession, anaRun)

	census := sessionRouteCensus{}
	m.APIRoutes(census)
	refusals := sharingRefusals(m)
	var routes []string
	for route, r := range census {
		_, pattern, _ := strings.Cut(route, " ")
		switch {
		case refusals[route] && strings.HasPrefix(pattern, "/runs/"):
			// The Community build's sharing routes on one session read no session: each answers
			// Luis, before any owner rule, the edition refusal, and nothing of Ana's session.
			expectSharingRefusal(t, h, luis, hdr, route, anaRun, "ana-quarterly-close")
		case r.run, strings.HasPrefix(pattern, "/live/"):
			routes = append(routes, route)
		case strings.HasPrefix(pattern, "/runs/"):
			t.Errorf("%s is under /runs/ and is not registered as a run entity: the owner gate does not see it", route)
		}
	}
	sort.Strings(routes)
	if len(routes) < 50 {
		t.Fatalf("the census found %d routes on one session, want the module's run and live routes: %v", len(routes), routes)
	}

	const noRun, noSession = "run-usage-9999", "nobodys-census-session"
	noLive := model.NewID().String()
	absent := h.do("GET", "/v1/m/sessions/runs/"+anaRun, luis, hdr)
	if absent.code != http.StatusNotFound {
		t.Fatalf("Luis reads Ana's session = %d %s, want 404", absent.code, absent.raw)
	}
	for _, route := range routes {
		method, pattern, _ := strings.Cut(route, " ")
		if method == http.MethodGet && (strings.HasSuffix(pattern, "/attach") || strings.HasSuffix(pattern, "/events")) {
			// Streams when admitted: TestEditorCannotReadColleagueRunOutput asks them with a deadline.
			continue
		}
		ask := func(run, session, live string) resp {
			path := routeParam.ReplaceAllStringFunc(pattern, func(param string) string {
				switch {
				case param == "{live_ref}":
					return live
				case param == "{ref}" && strings.HasPrefix(pattern, "/live/"):
					return session
				case param == "{ref}":
					return run
				case param == "{seq}":
					return "1"
				}
				return "x1"
			})
			return h.doJSON(method, "/v1/m/sessions"+path, luis, map[string]any{}, hdr)
		}
		got := ask(anaRun, anaSession, anaLive)
		if got.code != http.StatusNotFound {
			t.Errorf("Luis %s on Ana's session = %d %s, want 404", route, got.code, got.raw)
		}
		// Any difference would tell Luis that Ana's session exists.
		if none := ask(noRun, noSession, noLive); none.code != got.code || none.raw != got.raw {
			t.Errorf("Luis %s on Ana's session = %d %s, and on one that does not exist = %d %s", route, got.code, got.raw, none.code, none.raw)
		}
		if strings.Contains(got.raw, "ana-quarterly-close") {
			t.Errorf("Luis %s answered with Ana's session: %s", route, got.raw)
		}
	}
	if d, err := m.getRun(t.Context(), tenant, anaRun); err != nil || d.State != stateStopped || d.Name != "ana-quarterly-close" || d.ArchivedAt != "" {
		t.Errorf("Ana's session after the census = %+v, %v; want it as it was", d, err)
	}
}
