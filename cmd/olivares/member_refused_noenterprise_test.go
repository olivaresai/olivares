// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

// pathParam is one {name} segment of a documented path.
var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// routeNotRegistered is the engine's answer at a path no route is registered at
// (core/api routeNotFound).
const routeNotRegistered = "No route is registered at that path."

// A member asks every route of the engine whose permission the member role lacks, and is
// refused (the member-role work, and the row it added). The console hides those pages from a member
// (web/src/features/navigation/member-places.test.tsx) and its route gate refuses their
// addresses (member-refused.test.tsx); neither is the boundary. The engine is: each route
// the engine documents with a permission (the core document and every module's), asked by a
// signed-in member of the organization, answers 403. A route that names one entity may
// conceal its refusal as 404, the way the engine answers an id that does not exist.
// The engine runs at Business, where the member role is given and every route is served.
func TestAMemberIsRefusedEveryRouteTheirRoleDoesNotHold(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	thisEdition.memberRole = func() error { return nil }
	// Hundreds of requests from one person in a moment: the limiter would answer 429 for
	// what this test asks about.
	limits := filepath.Join(t.TempDir(), "ratelimit.json")
	if err := os.WriteFile(limits, []byte(`{"mode":"off"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_RATELIMIT_CONFIG", limits)
	h, _ := sessionSecretEngine(t, license.EditionBusiness)

	if code, raw := h.req("POST", "/v1/users", h.adminToken, "", map[string]any{
		"email": "ana@example.invalid", "password": departmentPassword, "tenant": h.tenantA, "role": auth.RoleMember,
	}); code != http.StatusCreated {
		t.Fatalf("creating the member = %d %s", code, raw)
	}
	var login map[string]any
	if code := h.reqInto("POST", "/v1/auth/login", "", "", map[string]any{"email": "ana@example.invalid", "password": departmentPassword}, &login); code != http.StatusOK {
		t.Fatalf("the member signs in = %d %v", code, login)
	}
	ana, _ := login["token"].(string)
	// The member is signed in and holds their own work: whoami answers and a route of their
	// role admits them, so every refusal below is the route's, not a broken session.
	if code, raw := h.req("GET", "/v1/auth/whoami", ana, h.tenantA, nil); code != http.StatusOK ||
		!strings.Contains(string(raw), `"sessions:run:write"`) || strings.Contains(string(raw), `"tenant:read"`) {
		t.Fatalf("the member's whoami = %d %s", code, raw)
	}
	if code, raw := h.req("GET", "/v1/m/sessions/runs", ana, h.tenantA, nil); code != http.StatusOK {
		t.Fatalf("the member lists their own sessions = %d %s", code, raw)
	}

	modules, err := moduleOpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	type route struct{ method, path, permission string }
	var routes []route
	// The member door (ruling (c) of the member-role decision, modules/governance approval routes): the approval asks a
	// member answers about their own sessions admit them by design, whatever the permission says.
	// The document marks them x-olivares-scope: member; they are not walked, and they are exactly
	// these three (TestMemberDoorServesOnlyTheApprovalAsks pins the door itself).
	var memberDoor []string
	for _, doc := range []map[string]any{api.OpenAPIDocument(), modules} {
		raw, _ := json.Marshal(doc)
		var parsed struct {
			Paths map[string]map[string]json.RawMessage `json:"paths"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatal(err)
		}
		for path, item := range parsed.Paths {
			for method, op := range item {
				var o struct {
					Permission string `json:"x-required-permission"`
					Scope      string `json:"x-olivares-scope"`
				}
				if method == "parameters" || json.Unmarshal(op, &o) != nil || o.Permission == "" {
					continue
				}
				if o.Scope == "member" {
					memberDoor = append(memberDoor, strings.ToUpper(method)+" "+path)
					continue
				}
				if auth.RoleGrants(auth.RoleMember, auth.Permission(o.Permission)) {
					continue
				}
				routes = append(routes, route{strings.ToUpper(method), path, o.Permission})
			}
		}
	}
	sort.Strings(memberDoor)
	if want := []string{
		"GET /v1/m/governance/approvals",
		"GET /v1/m/governance/approvals/{id}",
		"POST /v1/m/governance/approvals/{id}/decisions",
	}; !slices.Equal(memberDoor, want) {
		t.Fatalf("the member door is %v, want exactly %v", memberDoor, want)
	}
	sort.Slice(routes, func(i, j int) bool {
		return routes[i].path+" "+routes[i].method < routes[j].path+" "+routes[j].method
	})
	// The walk covers the administration of the core and of the modules, not a sample.
	if len(routes) < 150 {
		t.Fatalf("walked only %d routes a member does not hold: the documents changed under this test", len(routes))
	}

	const someID = "0192f2c0-aaaa-7000-8000-000000000001"
	// A write whose permission is judged in the tenant or the scope its BODY names answers an
	// empty body 400 before it judges anyone: core/api handleGrantMembership and
	// handleIssueToken read the tenant first, and finops' budget collection reads its scope from
	// the body (CollectionScopeRef.WorkspaceScopeField). Each is asked the way a caller who
	// holds the permission asks it, naming the member's own tenant, so the answer is the
	// engine's judgment of the member. The skills assignment names its target in its body and
	// conceals a refusal as 404 (modules/skills catalog.go, ConcealDeniedAsNotFound), the way a
	// path that names one entity does.
	type namedInBody struct {
		body      map[string]any
		concealed bool
	}
	inBody := map[string]namedInBody{
		"POST /v1/memberships":          {body: map[string]any{"tenant": h.tenantA, "user_id": someID, "role": auth.RoleViewer}},
		"POST /v1/tokens":               {body: map[string]any{"tenant": h.tenantA, "name": "member-probe", "role": auth.RoleViewer}},
		"POST /v1/m/finops/budgets":     {body: map[string]any{"dimension": "tenant"}},
		"POST /v1/m/skills/assignments": {body: map[string]any{"target_kind": "workspace", "target_id": someID, "pack_revision_id": someID}, concealed: true},
	}
	walked := map[string]bool{}
	for _, r := range routes {
		target := pathParam.ReplaceAllString(r.path, someID)
		key := r.method + " " + r.path
		walked[key] = true
		var body []byte
		if r.method != http.MethodGet && r.method != http.MethodDelete && r.method != http.MethodHead {
			body = []byte("{}")
		}
		named, isNamed := inBody[key]
		if isNamed {
			body, _ = json.Marshal(named.body)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		req := httptest.NewRequest(r.method, target, bytes.NewReader(body)).WithContext(ctx)
		req.RemoteAddr = "10.0.0.1:4321"
		req.Header.Set("Authorization", "Bearer "+ana)
		req.Header.Set("X-Olivares-Tenant", h.tenantA)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		cancel()
		reply := rec.Body.String()
		if len(reply) > 200 {
			reply = reply[:200]
		}
		var refusal struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &refusal)
		// A 404 is a refusal only where the route conceals one entity it names. A module this
		// node does not run (module_not_enabled, answered before authentication) and a path no
		// route is registered at refuse nothing: the route was never asked.
		concealed := rec.Code == http.StatusNotFound && (pathParam.MatchString(r.path) || named.concealed) &&
			refusal.Error.Code == "not_found" && refusal.Error.Message != routeNotRegistered
		if rec.Code != http.StatusForbidden && !concealed {
			t.Errorf("%s %s (%s): a member is answered %d, want 403: %s", r.method, r.path, r.permission, rec.Code, reply)
		}
	}
	// A route named above that the walk no longer asks would hide nothing, but its body would
	// stand for a judgment nobody makes: the list follows the documents. FinOps is Business
	// (modules/finops/ in ci/edition-paths.tsv): a build without the module documents none of
	// its routes, so its row names nothing to walk there. The skills catalog is Engineer's
	// (EDITIONS R8) and the same holds for its assignment.
	financeDocumented := slices.ContainsFunc(routes, func(r route) bool { return strings.HasPrefix(r.path, "/v1/m/finops/") })
	skillsDocumented := slices.ContainsFunc(routes, func(r route) bool { return strings.HasPrefix(r.path, "/v1/m/skills/") })
	for key := range inBody {
		if strings.HasPrefix(key, "POST /v1/m/finops/") && !financeDocumented {
			continue
		}
		if strings.HasPrefix(key, "POST /v1/m/skills/") && !skillsDocumented {
			continue
		}
		if !walked[key] {
			t.Errorf("%s has a body above but is not a route the member's role lacks", key)
		}
	}
}
