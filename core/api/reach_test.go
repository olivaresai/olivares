// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// The rule of who reads what in GET /v1/console/reach (reach.go), with readers that answer
// fixed rows: the lists a viewer is answered depend on the viewer alone, whatever a reader
// returns. The read on the engine as boot wires it is tested in cmd/olivares.

const reachTestRoute = "/v1/console/reach"

// fixedReach answers one row in every list it declares, and in two it does not declare: a
// reader that returns more than it was asked must not widen an answer.
type fixedReach struct {
	lists []api.ReachList
	asked [][]string
}

func (f *fixedReach) Lists() []api.ReachList { return f.lists }

func (f *fixedReach) PersonReach(_ context.Context, _ model.TenantID, _ auth.Principal, lists []string) (map[string][]api.ReachRow, error) {
	f.asked = append(f.asked, lists)
	out := map[string][]api.ReachRow{}
	for _, name := range []string{api.ReachFolders, api.ReachProviders, api.ReachSecrets, api.ReachMCPServers, api.ReachConnections, api.ReachVaults} {
		out[name] = []api.ReachRow{{ID: name + "-1", Name: "a row of " + name, InEffect: true, Through: []api.ReachThrough{{Kind: api.ReachThroughDirect}}}}
	}
	return out, nil
}

// fixedBusiness is the Business half: it knows one department and one group, and says what
// lies within the department an administrator is confined to.
type fixedBusiness struct {
	fixedReach
	licensed bool
	known    map[string]bool // "kind ref" of the subjects the organization has
	within   map[string]bool // "kind ref" of the subjects within the confined department
}

func (f *fixedBusiness) Licensed() bool { return f.licensed }

func (f *fixedBusiness) Within(_ context.Context, _ model.TenantID, _ model.ID, subject api.ReachSubject) (bool, error) {
	return f.within[subject.Kind+" "+subject.Ref], nil
}

func (f *fixedBusiness) SubjectReach(_ context.Context, _ model.TenantID, subject api.ReachSubject, lists []string) (api.ReachAnswer, bool, error) {
	if !f.known[subject.Kind+" "+subject.Ref] {
		return api.ReachAnswer{}, false, nil
	}
	people := true
	answer := api.ReachAnswer{Subject: api.ReachSubjectInfo{Name: "Accounting", HasPeople: &people}}
	row := []api.ReachRow{{ID: "x", Name: "a row", InEffect: true, Through: []api.ReachThrough{{Kind: api.ReachThroughDepartmentSessions, Name: "Accounting"}}}}
	// Every list, asked or not.
	answer.Folders, answer.Providers, answer.Secrets, answer.MCPServers, answer.Connections, answer.Vaults = row, row, row, row, row, row
	return answer, true, nil
}

func reachURL(kind, ref string) string {
	return reachTestRoute + "?" + url.Values{"subject_kind": {kind}, "subject_ref": {ref}}.Encode()
}

// listsOf names the lists an answer carries.
func listsOf(t *testing.T, r resp) []string {
	t.Helper()
	if r.code != http.StatusOK {
		t.Fatalf("the read = %d %s, want 200", r.code, r.raw)
	}
	var lists []string
	for key, value := range r.body {
		if _, isList := value.([]any); isList && key != "closed" {
			lists = append(lists, key)
		}
	}
	sort.Strings(lists)
	return lists
}

// Of another person's reach, a viewer is answered only the lists whose kind they administer:
// each list declares the permission of the page where its kind is administered, and the
// answer carries a list only for a viewer who holds it. A reader that returns a list it was
// not asked for does not widen the answer, and is not asked for one the viewer may not read.
func TestReachAnswersEachListOnlyToAViewerWhoAdministersIt(t *testing.T) {
	reader := &fixedReach{lists: []api.ReachList{
		{Name: api.ReachFolders, Permission: "user:read"},                       // an administrator's and an owner's
		{Name: api.ReachSecrets, Permission: "agent:admin", Organization: true}, // an owner's only
	}}
	h := newHarnessOpts(t, func(o *api.Options) { o.Reach = reader })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	subject, subjectTok := h.authzMember(admin, "ivan@acme.io", "memberpass1", auth.RoleViewer, tenant)
	_, ownerTok := h.authzMember(admin, "owner@acme.io", "ownerpass12", auth.RoleOwner, tenant)
	_, adminTok := h.authzMember(admin, "admin@acme.io", "adminpass12", auth.RoleAdmin, tenant)
	_, editorTok := h.authzMember(admin, "editor@acme.io", "editorpass1", auth.RoleEditor, tenant)

	if got := listsOf(t, h.do("GET", reachURL("user", subject), ownerTok, nil, tenantHdr(tenant))); !slices.Equal(got, []string{"folders", "secrets"}) {
		t.Errorf("an owner reads the lists %v, want folders and secrets", got)
	}
	reader.asked = nil
	if got := listsOf(t, h.do("GET", reachURL("user", subject), adminTok, nil, tenantHdr(tenant))); !slices.Equal(got, []string{"folders"}) {
		t.Errorf("an administrator who does not hold the secrets' permission reads the lists %v, want folders alone", got)
	}
	if len(reader.asked) != 1 || !slices.Equal(reader.asked[0], []string{"folders"}) {
		t.Errorf("the reader was asked for %v, want folders alone: a list the viewer may not read is not computed", reader.asked)
	}
	// The viewer cannot read even their own administrative inventory.
	if r := h.do("GET", reachURL("user", subject), subjectTok, nil, tenantHdr(tenant)); r.code != http.StatusNotFound || r.body["subject"] != nil {
		t.Errorf("self reach without user:read = %d %s, want concealed refusal", r.code, r.raw)
	}
	absent := h.do("GET", reachURL("user", model.NewID().String()), ownerTok, nil, tenantHdr(tenant))
	refused := h.do("GET", reachURL("user", subject), editorTok, nil, tenantHdr(tenant))
	if absent.code != http.StatusNotFound || refused.code != http.StatusNotFound || refused.raw != absent.raw {
		t.Errorf("an editor asks for the person = %d %s; an owner for nobody = %d %s; want the same 404", refused.code, refused.raw, absent.code, absent.raw)
	}
	// Nobody reads it without signing in.
	if r := h.do("GET", reachURL("user", subject), "", nil, tenantHdr(tenant)); r.code != http.StatusUnauthorized {
		t.Errorf("an anonymous read = %d %s, want 401", r.code, r.raw)
	}
}

// Authorization comes before the shape of the question. A person may ask only about
// themselves without user:read, and a question that names nobody, or names no one by id, is
// not about them: a member who asks it is refused 403, never told how to shape a question
// for a read their role does not hold. An administrator of people is answered the 400.
func TestReachRefusesAMalformedQuestionFromAPersonWhoMayNotReadOthers(t *testing.T) {
	reader := &fixedReach{lists: []api.ReachList{{Name: api.ReachFolders, Permission: "user:read"}}}
	h := newHarnessOpts(t, func(o *api.Options) { o.Reach = reader })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	// An editor holds no user:read (TestReachAnswersEachListOnlyToAViewerWhoAdministersIt);
	// the member role, which the walk of cmd/olivares asks, is the same case.
	member, memberTok := h.authzMember(admin, "ana@acme.io", "editorpass1", auth.RoleEditor, tenant)
	_, adminTok := h.authzMember(admin, "admin@acme.io", "adminpass12", auth.RoleAdmin, tenant)

	for _, question := range []string{reachTestRoute, reachURL("user", "ana@acme.io"), reachURL("person", member)} {
		if r := h.do("GET", question, memberTok, nil, tenantHdr(tenant)); r.code != http.StatusForbidden {
			t.Errorf("a person without user:read asks %s = %d %s, want 403", question, r.code, r.raw)
		}
		if r := h.do("GET", question, adminTok, nil, tenantHdr(tenant)); r.code != http.StatusBadRequest {
			t.Errorf("an administrator asks %s = %d %s, want 400", question, r.code, r.raw)
		}
	}
	// A well-formed self question also conceals the inventory.
	if r := h.do("GET", reachURL("user", member), memberTok, nil, tenantHdr(tenant)); r.code != http.StatusNotFound || r.body["subject"] != nil {
		t.Errorf("self reach without user:read = %d %s, want concealed refusal", r.code, r.raw)
	}
	// Nobody is told the shape without signing in.
	if r := h.do("GET", reachTestRoute, "", nil, tenantHdr(tenant)); r.code != http.StatusUnauthorized {
		t.Errorf("an anonymous malformed question = %d %s, want 401", r.code, r.raw)
	}
}

// The Business half. Without it, or without a license that covers it, a group and a
// department answer the edition refusal, the same for one that exists and one that does
// not, and a person's answer names connections and vaults as closed. With it, they are
// answered through the same rule: an administrator of people reads them, a subject the
// organization does not have answers 404, an administrator confined to one department
// reads only what lies within it, and what lies outside answers that same 404.
func TestReachOfAGroupOrADepartmentIsTheBusinessHalf(t *testing.T) {
	department, group, elsewhere := model.NewID().String(), model.NewID().String(), model.NewID().String()
	business := &fixedBusiness{
		fixedReach: fixedReach{lists: []api.ReachList{
			{Name: api.ReachConnections, Permission: "user:read"},
			{Name: api.ReachVaults, Permission: "user:read", Organization: true},
		}},
		known:  map[string]bool{"department " + department: true, "group " + group: true, "department " + elsewhere: true},
		within: map[string]bool{"department " + department: true, "group " + group: true},
	}
	reader := &fixedReach{lists: []api.ReachList{{Name: api.ReachFolders, Permission: "user:read"}}}
	h := newHarnessOpts(t, func(o *api.Options) { o.Reach, o.ReachBusiness = reader, business })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	subject, _ := h.authzMember(admin, "ivan@acme.io", "memberpass1", auth.RoleViewer, tenant)
	_, ownerTok := h.authzMember(admin, "owner@acme.io", "ownerpass12", auth.RoleOwner, tenant)
	_, editorTok := h.authzMember(admin, "editor@acme.io", "editorpass1", auth.RoleEditor, tenant)
	var defaultID string
	for _, it := range h.do("GET", "/v1/workspaces", admin, nil, tenantHdr(tenant)).body["items"].([]any) {
		if ws := it.(map[string]any); ws["slug"] == model.DefaultWorkspaceSlug {
			defaultID = ws["id"].(string)
		}
	}
	if r := h.do("POST", "/v1/users", admin, map[string]any{
		"email": "confined@acme.io", "password": "confinedpass1", "tenant": tenant.String(), "role": auth.RoleAdmin, "workspace_id": defaultID,
	}, nil); r.code != http.StatusCreated {
		t.Fatalf("create the confined administrator = %d %s", r.code, r.raw)
	}
	confinedTok := h.login("confined@acme.io", "confinedpass1")

	// Not licensed: the refusal that names Business, before anything about the subject is read.
	for _, ref := range []string{department, model.NewID().String()} {
		r := h.do("GET", reachURL("department", ref), ownerTok, nil, tenantHdr(tenant))
		e, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != license.EditionBusiness ||
			e["capability"] != "reach-read-departments" || e["message"] != "Seeing what a group or a department can reach is part of Olivares AI Business." {
			t.Errorf("a department without the Business half = %d %s; want 403 edition_required naming Business", r.code, r.raw)
		}
	}
	person := h.do("GET", reachURL("user", subject), ownerTok, nil, tenantHdr(tenant))
	if got := listsOf(t, person); !slices.Equal(got, []string{"folders"}) {
		t.Errorf("a person's reach without the Business half lists %v, want folders alone", got)
	}
	closed, _ := json.Marshal(person.body["closed"])
	if string(closed) != `[{"edition":"business","list":"connections"},{"edition":"business","list":"vaults"},{"edition":"business","list":"departments"}]` {
		t.Errorf("closed = %s, want connections, vaults and departments naming business", closed)
	}

	business.licensed = true
	person = h.do("GET", reachURL("user", subject), ownerTok, nil, tenantHdr(tenant))
	if got := listsOf(t, person); !slices.Equal(got, []string{"connections", "folders", "vaults"}) {
		t.Errorf("a person's reach with the Business half lists %v, want folders, connections and vaults", got)
	}
	if closed, _ := json.Marshal(person.body["closed"]); string(closed) != "[]" {
		t.Errorf("closed = %s with the Business half, want none", closed)
	}
	// A department: the lists the viewer reads, and no list the Business reader adds unasked.
	answer := h.do("GET", reachURL("department", department), ownerTok, nil, tenantHdr(tenant))
	if got := listsOf(t, answer); !slices.Equal(got, []string{"connections", "folders", "vaults"}) {
		t.Errorf("a department's reach lists %v, want the three lists the readers declare", got)
	}
	if subjectOf, _ := answer.body["subject"].(map[string]any); subjectOf["kind"] != "department" || subjectOf["ref"] != department || subjectOf["has_people"] != true {
		t.Errorf("the subject = %v, want the department %s with people", answer.body["subject"], department)
	}

	absent := h.do("GET", reachURL("department", model.NewID().String()), ownerTok, nil, tenantHdr(tenant))
	if absent.code != http.StatusNotFound {
		t.Fatalf("a department the organization does not have = %d %s, want 404", absent.code, absent.raw)
	}
	same := func(who string, r resp) {
		t.Helper()
		if r.code != http.StatusNotFound || r.raw != absent.raw {
			t.Errorf("%s = %d %s; want the 404 of a department that does not exist: %s", who, r.code, r.raw, absent.raw)
		}
	}
	same("an editor asking for the department", h.do("GET", reachURL("department", department), editorTok, nil, tenantHdr(tenant)))
	same("an owner asking for a group that does not exist", h.do("GET", reachURL("group", model.NewID().String()), ownerTok, nil, tenantHdr(tenant)))
	// An administrator confined to one department: what lies within it, without the
	// organization's own lists; what lies outside is the same 404, a person included.
	if got := listsOf(t, h.do("GET", reachURL("department", department), confinedTok, nil, tenantHdr(tenant))); !slices.Equal(got, []string{"connections", "folders"}) {
		t.Errorf("a confined administrator reads the lists %v of their department, want folders and connections and not the organization's vaults", got)
	}
	same("a confined administrator asking for another department", h.do("GET", reachURL("department", elsewhere), confinedTok, nil, tenantHdr(tenant)))
	same("a confined administrator asking for a person outside their department", h.do("GET", reachURL("user", subject), confinedTok, nil, tenantHdr(tenant)))
}

// A server with no reader answers 501, never an empty answer.
func TestReachWithoutAReaderIsNotImplemented(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	r := h.do("GET", reachURL("user", model.NewID().String()), admin, nil, tenantHdr(tenant))
	if e, _ := r.body["error"].(map[string]any); r.code != http.StatusNotImplemented || e["code"] != "reach_unavailable" {
		t.Errorf("the read without a reader = %d %s, want 501 reach_unavailable", r.code, r.raw)
	}
}

// The read has an edition. Which one is a decision of the editions table (a person's reach
// is drawn at Olivares AI Engineer by journey 9; the table's row for the access map says
// Business), and it is made in one line: the route's row in placedRoutes. This test fails
// if a route under the prefix is mounted with no placement at all, so the decision cannot
// be dropped by removing the row; changing the row's edition keeps it green.
func TestReachIsPlacedInAnEdition(t *testing.T) {
	h := newHarness(t)
	router, ok := h.srv.Handler().(chi.Routes)
	if !ok {
		t.Fatal("handler is not a chi router")
	}
	walked := 0
	if err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		pattern := strings.TrimSuffix(route, "/")
		if pattern != reachTestRoute && !strings.HasPrefix(pattern, reachTestRoute+"/") {
			return nil
		}
		walked++
		var refusal *api.EditionRequiredError
		if err := api.EditionRouteRefusal(license.EditionCommunity, method, pattern); !errors.As(err, &refusal) {
			t.Errorf("%s %s is open in Olivares AI Community: every route of the reach read is placed in an edition (placedRoutes, core/api/edition_routes.go)", method, pattern)
		} else if !slices.Contains([]string{license.EditionEngineer, license.EditionBusiness}, refusal.Edition) {
			t.Errorf("%s %s is placed at %q, want Engineer or Business", method, pattern, refusal.Edition)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if walked == 0 {
		t.Fatalf("no route is mounted under %s: nothing was checked", reachTestRoute)
	}
}

// Only the system administrator can read a deployment-wide list, even when the
// organization owner holds the permission of its page.
func TestReachAnswersADeploymentListOnlyToTheSystemAdministrator(t *testing.T) {
	reader := &fixedReach{lists: []api.ReachList{
		{Name: api.ReachFolders, Permission: "user:read"},
		{Name: api.ReachConnections, Permission: "user:read", Organization: true, Deployment: true},
	}}
	h := newHarnessOpts(t, func(o *api.Options) { o.Reach = reader })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	subject, subjectTok := h.authzMember(admin, "ivan@acme.io", "memberpass1", auth.RoleViewer, tenant)
	_, ownerTok := h.authzMember(admin, "owner@acme.io", "ownerpass12", auth.RoleOwner, tenant)

	if got := listsOf(t, h.do("GET", reachURL("user", subject), admin, nil, tenantHdr(tenant))); !slices.Equal(got, []string{"connections", "folders"}) {
		t.Errorf("the system administrator reads the lists %v, want connections and folders", got)
	}
	reader.asked = nil
	if got := listsOf(t, h.do("GET", reachURL("user", subject), ownerTok, nil, tenantHdr(tenant))); !slices.Equal(got, []string{"folders"}) {
		t.Errorf("the organization's owner reads the lists %v, want folders alone", got)
	}
	if len(reader.asked) != 1 || !slices.Equal(reader.asked[0], []string{"folders"}) {
		t.Errorf("for the owner the reader was asked for %v, want folders alone", reader.asked)
	}
	if r := h.do("GET", reachURL("user", subject), subjectTok, nil, tenantHdr(tenant)); r.code != http.StatusNotFound || r.body["subject"] != nil {
		t.Errorf("self reach without user:read = %d %s, want concealed refusal", r.code, r.raw)
	}
}
