// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// --- local helpers ---------------------------------------------------------------

func (h *harness) authzMember(admin, email, pass, role string, tenant model.TenantID) (string, string) {
	h.t.Helper()
	r := h.do("POST", "/v1/users", admin, map[string]any{"email": email, "password": pass, "tenant": tenant.String(), "role": role}, nil)
	if r.code != http.StatusCreated {
		h.t.Fatalf("create user %s = %d %s", email, r.code, r.raw)
	}
	uid := r.body["id"].(string)
	lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": pass}, nil)
	if lr.code != http.StatusOK {
		h.t.Fatalf("login %s = %d %s", email, lr.code, lr.raw)
	}
	return uid, lr.body["token"].(string)
}

func (h *harness) mkAgent(token string, tenant model.TenantID, name string) string {
	h.t.Helper()
	r := h.do("POST", "/v1/agents", token, map[string]any{"name": name, "kind": "claude-code"}, tenantHdr(tenant))
	if r.code != http.StatusCreated {
		h.t.Fatalf("create agent %s = %d %s", name, r.code, r.raw)
	}
	return r.body["id"].(string)
}

func resultIDs(r resp) []string {
	var ids []string
	rs, _ := r.body["results"].([]any)
	for _, it := range rs {
		if m, ok := it.(map[string]any); ok {
			if id, ok := m["id"].(string); ok {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func resultNames(r resp) []string {
	var names []string
	rs, _ := r.body["results"].([]any)
	for _, it := range rs {
		if m, ok := it.(map[string]any); ok {
			if n, ok := m["name"].(string); ok {
				names = append(names, n)
			}
		}
	}
	return names
}

func has(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// --- discovery -------------------------------------------------------------------

// The PDP metadata document is public and works before setup (RootEnginePaths).
func TestAuthZenDiscovery(t *testing.T) {
	h := newHarness(t)
	r := h.do("GET", "/.well-known/authzen-configuration", "", nil, nil)
	if r.code != http.StatusOK {
		t.Fatalf("discovery (pre-setup, no auth) = %d %s", r.code, r.raw)
	}
	ev, _ := r.body["access_evaluation_endpoint"].(string)
	if !strings.HasSuffix(ev, "/access/v1/evaluation") {
		t.Errorf("access_evaluation_endpoint = %q", ev)
	}
	if pdp, _ := r.body["policy_decision_point"].(string); pdp == "" {
		t.Error("policy_decision_point is required and must be non-empty")
	}
	if ss, _ := r.body["search_subject_endpoint"].(string); !strings.HasSuffix(ss, "/access/v1/search/subject") {
		t.Errorf("search_subject_endpoint = %q", ss)
	}
}

// --- evaluation ------------------------------------------------------------------

func TestAuthZenEvaluation(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	editorID, _ := h.authzMember(admin, "ed@acme.io", "editorpass1", auth.RoleEditor, tenant)
	viewerID, _ := h.authzMember(admin, "vw@acme.io", "viewerpass1", auth.RoleViewer, tenant)

	eval := func(subjID, action string, props map[string]any) resp {
		subj := map[string]any{"type": "user", "id": subjID}
		if props != nil {
			subj["properties"] = props
		}
		return h.do("POST", "/access/v1/evaluation", admin, map[string]any{
			"subject": subj, "action": map[string]any{"name": action}, "resource": map[string]any{"type": "agent"},
		}, tenantHdr(tenant))
	}

	if r := eval(editorID, "agent:write", nil); r.code != http.StatusOK || r.body["decision"] != true {
		t.Errorf("editor agent:write = %d decision=%v, want 200/true", r.code, r.body["decision"])
	}
	if r := eval(viewerID, "agent:write", nil); r.code != http.StatusOK || r.body["decision"] != false {
		t.Errorf("viewer agent:write = %d decision=%v, want 200/false", r.code, r.body["decision"])
	}
	if r := eval(viewerID, "agent:read", nil); r.body["decision"] != true {
		t.Errorf("viewer agent:read decision = %v, want true", r.body["decision"])
	}

	// HONESTY: caller-asserted subject properties (a forged role) are IGNORED — the
	// decision is computed from the stored identity, so the viewer still cannot write.
	if r := eval(viewerID, "agent:write", map[string]any{"role": "owner"}); r.body["decision"] != false {
		t.Errorf("forged subject.role must be ignored; decision = %v, want false", r.body["decision"])
	}

	// An unknown subject denies (deny-closed), not 500.
	if r := eval(model.NewID().String(), "agent:read", nil); r.code != http.StatusOK || r.body["decision"] != false {
		t.Errorf("unknown subject = %d decision=%v, want 200/false", r.code, r.body["decision"])
	}
}

// The evaluation/search surface is gated on authz:read (editor and up, never viewer)
// and requires authentication.
func TestAuthZenEvaluationGating(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	_, viewerTok := h.authzMember(admin, "vw@acme.io", "viewerpass1", auth.RoleViewer, tenant)
	_, editorTok := h.authzMember(admin, "ed@acme.io", "editorpass1", auth.RoleEditor, tenant)

	body := map[string]any{"subject": map[string]any{"type": "user", "id": "x"}, "action": map[string]any{"name": "agent:read"}, "resource": map[string]any{"type": "agent"}}

	if r := h.do("POST", "/access/v1/evaluation", viewerTok, body, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Errorf("viewer caller = %d, want 403 (authz:read is editor+)", r.code)
	}
	if r := h.do("POST", "/access/v1/evaluation", editorTok, body, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Errorf("editor caller = %d, want 200 (holds authz:read)", r.code)
	}
	if r := h.do("POST", "/access/v1/evaluation", "", body, tenantHdr(tenant)); r.code != http.StatusUnauthorized {
		t.Errorf("anonymous caller = %d, want 401", r.code)
	}
}

// --- batch -----------------------------------------------------------------------

func TestAuthZenEvaluationsBatch(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	editorID, _ := h.authzMember(admin, "ed@acme.io", "editorpass1", auth.RoleEditor, tenant)
	viewerID, _ := h.authzMember(admin, "vw@acme.io", "viewerpass1", auth.RoleViewer, tenant)

	// execute_all: defaults (action+resource) shared, per-item subject overrides;
	// results are in request order [editor=allow, viewer=deny].
	r := h.do("POST", "/access/v1/evaluations", admin, map[string]any{
		"action": map[string]any{"name": "agent:write"}, "resource": map[string]any{"type": "agent"},
		"evaluations": []any{
			map[string]any{"subject": map[string]any{"type": "user", "id": editorID}},
			map[string]any{"subject": map[string]any{"type": "user", "id": viewerID}},
		},
	}, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("batch = %d %s", r.code, r.raw)
	}
	evs, _ := r.body["evaluations"].([]any)
	if len(evs) != 2 {
		t.Fatalf("execute_all returned %d evaluations, want 2", len(evs))
	}
	if d0 := evs[0].(map[string]any)["decision"]; d0 != true {
		t.Errorf("[0] editor decision = %v, want true", d0)
	}
	if d1 := evs[1].(map[string]any)["decision"]; d1 != false {
		t.Errorf("[1] viewer decision = %v, want false", d1)
	}

	// deny_on_first_deny short-circuits: [viewer(deny), editor] → 1 result.
	r = h.do("POST", "/access/v1/evaluations", admin, map[string]any{
		"action": map[string]any{"name": "agent:write"}, "resource": map[string]any{"type": "agent"},
		"options": map[string]any{"evaluations_semantic": "deny_on_first_deny"},
		"evaluations": []any{
			map[string]any{"subject": map[string]any{"type": "user", "id": viewerID}},
			map[string]any{"subject": map[string]any{"type": "user", "id": editorID}},
		},
	}, tenantHdr(tenant))
	evs, _ = r.body["evaluations"].([]any)
	if len(evs) != 1 || evs[0].(map[string]any)["decision"] != false {
		t.Errorf("deny_on_first_deny = %v, want a single false", evs)
	}

	// An empty evaluations array is a 400.
	if r := h.do("POST", "/access/v1/evaluations", admin, map[string]any{"evaluations": []any{}}, tenantHdr(tenant)); r.code != http.StatusBadRequest {
		t.Errorf("empty batch = %d, want 400", r.code)
	}
}

// --- search: subject ("who can do A on R?") --------------------------------------

func TestAuthZenSearchSubject(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	editorID, _ := h.authzMember(admin, "ed@acme.io", "editorpass1", auth.RoleEditor, tenant)
	viewerID, _ := h.authzMember(admin, "vw@acme.io", "viewerpass1", auth.RoleViewer, tenant)

	r := h.do("POST", "/access/v1/search/subject", admin, map[string]any{
		"subject":  map[string]any{"type": "user"},
		"action":   map[string]any{"name": "agent:write"},
		"resource": map[string]any{"type": "agent"},
	}, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("search subject = %d %s", r.code, r.raw)
	}
	ids := resultIDs(r)
	if !has(ids, editorID) {
		t.Errorf("editor (can agent:write) missing from results %v", ids)
	}
	if has(ids, viewerID) {
		t.Errorf("viewer (cannot agent:write) must NOT be in results %v", ids)
	}
	// The population is surfaced (no implicit completeness claim).
	if ctx, _ := r.body["context"].(map[string]any); ctx["population"] == nil {
		t.Error("response context must surface the enumerated population")
	}
}

// --- search: resource ("what can S do A on?") ------------------------------------

func TestAuthZenSearchResource(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	editorID, _ := h.authzMember(admin, "ed@acme.io", "editorpass1", auth.RoleEditor, tenant)
	viewerID, _ := h.authzMember(admin, "vw@acme.io", "viewerpass1", auth.RoleViewer, tenant)
	a1 := h.mkAgent(admin, tenant, "bot-1")
	a2 := h.mkAgent(admin, tenant, "bot-2")

	// Editor can agent:write both agents (tenant-wide RBAC).
	r := h.do("POST", "/access/v1/search/resource", admin, map[string]any{
		"subject":  map[string]any{"type": "user", "id": editorID},
		"action":   map[string]any{"name": "agent:write"},
		"resource": map[string]any{"type": "agent"},
	}, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("search resource = %d %s", r.code, r.raw)
	}
	ids := resultIDs(r)
	if !has(ids, a1) || !has(ids, a2) {
		t.Errorf("editor should reach both agents; results %v (want %s,%s)", ids, a1, a2)
	}

	// Viewer can write none.
	r = h.do("POST", "/access/v1/search/resource", admin, map[string]any{
		"subject":  map[string]any{"type": "user", "id": viewerID},
		"action":   map[string]any{"name": "agent:write"},
		"resource": map[string]any{"type": "agent"},
	}, tenantHdr(tenant))
	if ids := resultIDs(r); len(ids) != 0 {
		t.Errorf("viewer agent:write resource search = %v, want empty", ids)
	}
}

// --- search: action ("what can S do on R?") --------------------------------------

func TestAuthZenSearchAction(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	editorID, _ := h.authzMember(admin, "ed@acme.io", "editorpass1", auth.RoleEditor, tenant)
	a1 := h.mkAgent(admin, tenant, "bot-1")

	r := h.do("POST", "/access/v1/search/action", admin, map[string]any{
		"subject":  map[string]any{"type": "user", "id": editorID},
		"resource": map[string]any{"type": "agent", "id": a1},
	}, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("search action = %d %s", r.code, r.raw)
	}
	names := resultNames(r)
	if !has(names, "agent:read") || !has(names, "agent:write") {
		t.Errorf("editor should have agent:read+write on the agent; got %v", names)
	}
	if has(names, "agent:admin") {
		t.Errorf("editor should NOT have agent:admin; got %v", names)
	}
}

// --- exposure configuration ------------------------------------------------------

func evalBody(subjID, action string) map[string]any {
	return map[string]any{
		"subject": map[string]any{"type": "user", "id": subjID}, "action": map[string]any{"name": action},
		"resource": map[string]any{"type": "agent"},
	}
}

// The whole surface can be disabled (routes + discovery answer 404, as if unmounted).
func TestAuthZenExposureDisabled(t *testing.T) {
	h := newHarnessOpts(t, func(o *api.Options) { o.AuthZen = &api.AuthZenConfig{Disabled: true} })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	if r := h.do("POST", "/access/v1/evaluation", admin, evalBody("x", "agent:read"), tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Errorf("disabled evaluation = %d, want 404", r.code)
	}
	if r := h.do("GET", "/.well-known/authzen-configuration", "", nil, nil); r.code != http.StatusNotFound {
		t.Errorf("disabled discovery = %d, want 404", r.code)
	}
}

// Only the searches can be disabled; evaluation stays on and discovery stops
// advertising the search endpoints.
func TestAuthZenExposureSearchDisabled(t *testing.T) {
	h := newHarnessOpts(t, func(o *api.Options) { o.AuthZen = &api.AuthZenConfig{SearchDisabled: true} })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	editorID, _ := h.authzMember(admin, "ed@acme.io", "editorpass1", auth.RoleEditor, tenant)

	if r := h.do("POST", "/access/v1/evaluation", admin, evalBody(editorID, "agent:read"), tenantHdr(tenant)); r.code != http.StatusOK {
		t.Errorf("evaluation with searches disabled = %d, want 200", r.code)
	}
	if r := h.do("POST", "/access/v1/search/subject", admin, map[string]any{
		"subject": map[string]any{"type": "user"}, "action": map[string]any{"name": "agent:read"}, "resource": map[string]any{"type": "agent"},
	}, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Errorf("disabled search = %d, want 404", r.code)
	}
	r := h.do("GET", "/.well-known/authzen-configuration", "", nil, nil)
	if _, ok := r.body["search_subject_endpoint"]; ok {
		t.Error("discovery must NOT advertise search endpoints when searches are disabled")
	}
	if _, ok := r.body["access_evaluation_endpoint"]; !ok {
		t.Error("discovery must still advertise the evaluation endpoint")
	}
}

// The surface can be confined to an intra-cluster network (the harness peer is
// 10.0.0.1): an out-of-network CIDR blocks it (403), an in-network one allows it.
func TestAuthZenExposureNetwork(t *testing.T) {
	blocked := newHarnessOpts(t, func(o *api.Options) { o.AuthZen = &api.AuthZenConfig{AllowedCIDRs: []string{"192.168.0.0/16"}} })
	admin := blocked.adminLogin()
	tenant := blocked.createOrg(admin, "acme")
	if r := blocked.do("POST", "/access/v1/evaluation", admin, evalBody("x", "agent:read"), tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Errorf("out-of-network evaluation = %d, want 403", r.code)
	}

	allowed := newHarnessOpts(t, func(o *api.Options) { o.AuthZen = &api.AuthZenConfig{AllowedCIDRs: []string{"10.0.0.0/8"}} })
	admin2 := allowed.adminLogin()
	tenant2 := allowed.createOrg(admin2, "acme")
	editorID, _ := allowed.authzMember(admin2, "ed@acme.io", "editorpass1", auth.RoleEditor, tenant2)
	if r := allowed.do("POST", "/access/v1/evaluation", admin2, evalBody(editorID, "agent:read"), tenantHdr(tenant2)); r.code != http.StatusOK {
		t.Errorf("in-network evaluation = %d, want 200", r.code)
	}
}

// --- pagination ------------------------------------------------------------------

// page.limit bounds candidates scanned; next_token continues until empty.
func TestAuthZenSearchPagination(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	// Several agents so the candidate set exceeds a tiny page.
	for i := 0; i < 5; i++ {
		h.mkAgent(admin, tenant, "bot")
	}
	_, editorTok := h.authzMember(admin, "ed@acme.io", "editorpass1", auth.RoleEditor, tenant)
	_ = editorTok

	seen := map[string]bool{}
	token := ""
	for pages := 0; pages < 20; pages++ {
		page := map[string]any{"limit": 2}
		if token != "" {
			page["token"] = token
		}
		r := h.do("POST", "/access/v1/search/resource", admin, map[string]any{
			"subject":  map[string]any{"type": "user", "id": "root@x.io"}, // superadmin by email reaches all
			"action":   map[string]any{"name": "agent:read"},
			"resource": map[string]any{"type": "agent"},
			"page":     page,
		}, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("page = %d %s", r.code, r.raw)
		}
		for _, id := range resultIDs(r) {
			seen[id] = true
		}
		pg, _ := r.body["page"].(map[string]any)
		token, _ = pg["next_token"].(string)
		if token == "" {
			break
		}
	}
	if len(seen) != 5 {
		t.Errorf("paged through %d distinct agents, want 5", len(seen))
	}
}

func TestAuthZenTenantSubjectResolution(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			source := harnessStoreSource{open: defaultHarnessStore}
			if backend == "postgres" {
				source = harnessStoreSource{borrowed: openFirstBootPostgres(t, true)}
			}
			h := newHarnessOptsFromStoreSource(t, source, nil)
			admin := h.adminLogin()
			home := h.createOrg(admin, "authzen-home")
			away := h.createOrg(admin, "authzen-away")
			localID, caller := h.authzMember(admin, "editor@home.test", "editorsecret1", auth.RoleEditor, home)
			foreignID, _ := h.authzMember(admin, "reader@away.test", "readersecret1", auth.RoleViewer, away)
			h.mkAgent(admin, home, "local-agent")
			h.mutateUser(model.ID(localID), func(u *model.User) { u.ExternalID = "directory-home" })
			h.mutateUser(model.ID(foreignID), func(u *model.User) { u.ExternalID = "directory-away" })
			principal := func(credential string) auth.Principal {
				p, err := h.authr.Authenticate(context.Background(), credential)
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			tokenID := func(tenant model.TenantID) string {
				reply := h.do("POST", "/v1/tokens", admin, map[string]any{"name": "pipeline", "tenant": tenant.String(), "role": auth.RoleEditor}, nil)
				if reply.code != http.StatusCreated {
					t.Fatalf("issue scoped credential: status %d", reply.code)
				}
				return principal(reply.body["token"].(string)).CredID.String()
			}
			localToken, foreignToken := tokenID(home), tokenID(away)
			trace := &subjectLookupStore{Store: h.st}
			resolver := auth.NewAuthenticator(trace, nil)
			requester := principal(caller)
			for _, tt := range []struct {
				kind, local, foreign, missing string
				lookup                        auth.PrincipalKind
				path                          []string
			}{
				{"user", localID, foreignID, model.NewID().String(), auth.KindUser, []string{"id"}},
				{"user", "editor@home.test", "reader@away.test", "absent@away.test", auth.KindUser, []string{"email"}},
				{"mcp_client", "directory-home", "directory-away", "directory-absent", auth.KindUser, []string{"external_id", "email"}},
				{"token", localToken, foreignToken, model.NewID().String(), auth.KindToken, []string{"tenant token IDs"}},
				{"service_account", localToken, foreignToken, model.NewID().String(), auth.KindToken, []string{"tenant token IDs"}},
			} {
				for _, ref := range []string{tt.foreign, tt.missing} {
					trace.columns = nil
					_, found, err := resolver.TenantEvaluationPrincipal(context.Background(), home, requester, tt.lookup, ref, tt.kind == "mcp_client", auth.AAL1)
					if err != nil || found || !reflect.DeepEqual(trace.columns, tt.path) {
						t.Fatalf("%s tenant miss lookup path %v, found=%v err=%v", tt.kind, trace.columns, found, err)
					}
				}
				for _, path := range []string{"/access/v1/evaluation", "/access/v1/evaluations", "/access/v1/search/action", "/access/v1/search/resource"} {
					ask := func(ref string) resp {
						body := evalBody(ref, "agent:read")
						body["subject"] = map[string]any{"type": tt.kind, "id": ref}
						if path == "/access/v1/evaluations" {
							body = map[string]any{"evaluations": []any{body}}
						}
						return h.do("POST", path, caller, body, tenantHdr(home))
					}
					foreign, missing, local := ask(tt.foreign), ask(tt.missing), ask(tt.local)
					if missing.code != http.StatusOK || foreign.code != missing.code || foreign.raw != missing.raw {
						t.Fatalf("%s %s subject misses differed: %d %s / %d %s", path, tt.kind, foreign.code, foreign.raw, missing.code, missing.raw)
					}
					if local.code != http.StatusOK || local.raw == missing.raw {
						t.Fatalf("%s did not resolve local %s: %d %s", path, tt.kind, local.code, local.raw)
					}
				}
			}
		})
	}
}

// A scoped miss must end before any global user or standing is fetched. Trace
// the real store calls instead of comparing elapsed time on two database engines.
type subjectLookupStore struct {
	store.Store
	columns []string
}
type subjectLookupScope struct {
	store.AuthScope
	trace *subjectLookupStore
}

func (s *subjectLookupStore) AuthView(ctx context.Context, f func(store.AuthScope) error) error {
	return s.Store.AuthView(ctx, func(as store.AuthScope) error { return f(subjectLookupScope{as, s}) })
}
func (s subjectLookupScope) EvaluationUserID(ctx context.Context, tenant model.TenantID, self model.ID, column, value string) (model.ID, bool, error) {
	s.trace.columns = append(s.trace.columns, column)
	return s.AuthScope.(interface {
		EvaluationUserID(context.Context, model.TenantID, model.ID, string, string) (model.ID, bool, error)
	}).EvaluationUserID(ctx, tenant, self, column, value)
}
func (s subjectLookupScope) Users() store.MutableRepository[model.User] {
	s.trace.columns = append(s.trace.columns, "users")
	return s.AuthScope.Users()
}

func (s subjectLookupScope) EvaluationTokenID(ctx context.Context, tenant model.TenantID, id model.ID) (bool, error) {
	s.trace.columns = append(s.trace.columns, "tenant token IDs")
	return s.AuthScope.(interface {
		EvaluationTokenID(context.Context, model.TenantID, model.ID) (bool, error)
	}).EvaluationTokenID(ctx, tenant, id)
}
func (s subjectLookupScope) Tokens() store.Repository[model.APIToken] {
	s.trace.columns = append(s.trace.columns, "tokens")
	return s.AuthScope.Tokens()
}

// An account-wide principal is resolvable inside a tenant it is not a member of
// only when it is the caller itself, with its account-wide role intact. Every other
// account-wide administrator, an excluded or session-scoped caller asking about
// itself, and a member suspended or deactivated in this tenant answer exactly as a
// subject that does not exist.
func TestAuthZenAccountWideSubjectResolution(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			source := harnessStoreSource{open: defaultHarnessStore}
			if backend == "postgres" {
				source = harnessStoreSource{borrowed: openFirstBootPostgres(t, true)}
			}
			h := newHarnessOptsFromStoreSource(t, source, nil)
			admin := h.adminLogin()
			home := h.createOrg(admin, "authzen-wide-home")
			away := h.createOrg(admin, "authzen-wide-away")
			principal := func(credential string) auth.Principal {
				t.Helper()
				p, err := h.authr.Authenticate(ctx, credential)
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			root := principal(admin)
			if !root.Superadmin || !root.SessionScope().IsZero() {
				t.Fatalf("fixture: the deployment administrator's sign-in is not an account-wide superadmin")
			}
			issue := func(name string) (string, auth.Principal) {
				t.Helper()
				secret, _, err := h.authr.IssueToken(ctx, root, auth.TokenSpec{Name: name, Superadmin: true})
				if err != nil {
					t.Fatal(err)
				}
				return secret, principal(secret)
			}
			rootToken, rootTokenP := issue("ops")
			_, otherTokenP := issue("ops-other")
			otherSuperID, _ := h.authzMember(admin, "other-root@away.test", "otherrootpass1", auth.RoleViewer, away)
			h.mutateUser(model.ID(otherSuperID), func(u *model.User) { u.IsSuperadmin = true })
			excludedID, excludedSession := h.authzMember(admin, "excluded-root@away.test", "excludedroot1", auth.RoleViewer, away)
			h.mutateUser(model.ID(excludedID), func(u *model.User) { u.IsSuperadmin = true })
			if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
				_, err := as.TenantExclusions().Create(ctx, model.TenantExclusion{UserID: model.ID(excludedID), TargetTenantID: home, Kind: model.ExclusionOffboard})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			excluded := principal(excludedSession)
			if !excluded.Superadmin || !excluded.ExcludedFrom(home) || !excluded.SessionScope().IsZero() {
				t.Fatalf("fixture: the excluded caller is not an account-wide superadmin excluded from home")
			}
			scopedCredential, err := auth.NewCredential(auth.PrefixScopedSession)
			if err != nil {
				t.Fatal(err)
			}
			if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
				_, err := as.Sessions().Create(ctx, model.AuthSession{
					UserID: root.UserID, Selector: scopedCredential.Selector, SecretHash: scopedCredential.SecretHash,
					ExpiresAt: model.NewTimestamp(time.Now().Add(time.Hour)), TenantScope: home,
				})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			scoped := principal(scopedCredential.Token)
			if scoped.UserID != root.UserID || scoped.SessionScope() != home {
				t.Fatalf("fixture: the scoped session is not the deployment administrator confined to home")
			}
			_, caller := h.authzMember(admin, "editor@wide-home.test", "editorsecret1", auth.RoleEditor, home)
			suspendedID, _ := h.authzMember(admin, "suspended@wide-home.test", "suspendedpass1", auth.RoleViewer, home)
			suspendIn(t, h, model.ID(suspendedID), home)
			inactiveID, _ := h.authzMember(admin, "inactive@wide-home.test", "inactivepass1", auth.RoleViewer, home)
			h.mutateUser(model.ID(inactiveID), func(u *model.User) { u.Status = model.StatusInactive })
			h.mkAgent(admin, home, "wide-agent")

			trace := &subjectLookupStore{Store: h.st}
			resolver := auth.NewAuthenticator(trace, nil)
			resolve := func(who auth.Principal, kind auth.PrincipalKind, ref string) (auth.Principal, bool, []string) {
				t.Helper()
				trace.columns = nil
				out, found, err := resolver.TenantEvaluationPrincipal(ctx, home, who, kind, ref, false, auth.AAL1)
				if err != nil {
					t.Fatalf("resolve %s: %v", ref, err)
				}
				return out, found, trace.columns
			}
			routes := []string{"/access/v1/evaluation", "/access/v1/evaluations", "/access/v1/search/action", "/access/v1/search/resource"}
			ask := func(path, credential, kind, ref string) resp {
				body := evalBody(ref, "agent:read")
				body["subject"] = map[string]any{"type": kind, "id": ref}
				if path == "/access/v1/evaluations" {
					body = map[string]any{"evaluations": []any{body}}
				}
				return h.do("POST", path, credential, body, tenantHdr(home))
			}
			missingRef := func(kind string) string {
				if kind == "user" {
					return "absent@wide-home.test"
				}
				return model.NewID().String()
			}
			answersAsMissing := func(what, credential, kind, ref string) {
				t.Helper()
				for _, path := range routes {
					got, missing := ask(path, credential, kind, ref), ask(path, credential, kind, missingRef(kind))
					if got.code != missing.code || got.raw != missing.raw {
						t.Fatalf("%s on %s: %d %s, want the missing subject's %d %s", what, path, got.code, got.raw, missing.code, missing.raw)
					}
				}
			}
			resolvesForItself := func(what, credential, kind, ref string) {
				t.Helper()
				for _, path := range routes {
					got, missing := ask(path, credential, kind, ref), ask(path, credential, kind, missingRef(kind))
					if got.code != http.StatusOK || missing.code != http.StatusOK || got.raw == missing.raw {
						t.Fatalf("%s on %s was not resolved: %d %s / missing %d %s", what, path, got.code, got.raw, missing.code, missing.raw)
					}
				}
			}

			// (a) The account-wide caller evaluates itself in a tenant it does not belong to.
			for _, ref := range []string{root.UserID.String(), "root@x.io"} {
				if out, found, _ := resolve(root, auth.KindUser, ref); !found || out.UserID != root.UserID {
					t.Fatalf("superadmin self %s: found=%v user=%s", ref, found, out.UserID)
				}
				resolvesForItself("superadmin self "+ref, admin, "user", ref)
			}
			if out, found, _ := resolve(rootTokenP, auth.KindToken, rootTokenP.CredID.String()); !found || out.CredID != rootTokenP.CredID {
				t.Fatalf("superadmin token self: found=%v cred=%s", found, out.CredID)
			}
			for _, kind := range []string{"token", "service_account"} {
				resolvesForItself("superadmin token self as "+kind, rootToken, kind, rootTokenP.CredID.String())
			}

			// (b) Another account-wide administrator with no membership is a miss,
			// ended by the scoped lookup before any user or credential is loaded.
			for _, tt := range []struct {
				who        auth.Principal
				credential string
				kind       string
				lookup     auth.PrincipalKind
				ref        string
				path       []string
			}{
				{root, admin, "user", auth.KindUser, otherSuperID, []string{"id"}},
				{root, admin, "user", auth.KindUser, "other-root@away.test", []string{"email"}},
				{root, admin, "token", auth.KindToken, otherTokenP.CredID.String(), []string{"tenant token IDs"}},
				{root, admin, "token", auth.KindToken, rootTokenP.CredID.String(), []string{"tenant token IDs"}},
				{rootTokenP, rootToken, "service_account", auth.KindToken, otherTokenP.CredID.String(), []string{"tenant token IDs"}},
				{rootTokenP, rootToken, "user", auth.KindUser, otherSuperID, []string{"id"}},
			} {
				if _, found, path := resolve(tt.who, tt.lookup, tt.ref); found || !reflect.DeepEqual(path, tt.path) {
					t.Fatalf("other account-wide %s %s: found=%v lookup path %v, want %v", tt.kind, tt.ref, found, path, tt.path)
				}
				answersAsMissing("other account-wide "+tt.kind+" "+tt.ref, tt.credential, tt.kind, tt.ref)
			}

			// (c) A superadmin excluded from this tenant, and (d) a session confined to
			// it, do not get the account-wide self branch: they miss on themselves.
			for _, tt := range []struct {
				what       string
				who        auth.Principal
				credential string
				ref        string
			}{
				{"excluded superadmin", excluded, excludedSession, excludedID},
				{"session-scoped superadmin", scoped, scopedCredential.Token, root.UserID.String()},
			} {
				if _, found, path := resolve(tt.who, auth.KindUser, tt.ref); found || !reflect.DeepEqual(path, []string{"id"}) {
					t.Fatalf("%s self: found=%v lookup path %v, want [id]", tt.what, found, path)
				}
				answersAsMissing(tt.what+" self", tt.credential, "user", tt.ref)
			}

			// A member suspended in this tenant and a deactivated member answer as missing.
			if _, found, _ := resolve(principal(caller), auth.KindUser, suspendedID); found {
				t.Fatalf("suspended member resolved")
			}
			if _, found, path := resolve(principal(caller), auth.KindUser, inactiveID); found || !reflect.DeepEqual(path, []string{"id"}) {
				t.Fatalf("inactive member: found=%v lookup path %v, want [id]", found, path)
			}
			for _, tt := range []struct{ what, ref string }{
				{"suspended member", suspendedID}, {"suspended member by email", "suspended@wide-home.test"},
				{"inactive member", inactiveID}, {"inactive member by email", "inactive@wide-home.test"},
			} {
				answersAsMissing(tt.what, caller, "user", tt.ref)
			}
		})
	}
}
