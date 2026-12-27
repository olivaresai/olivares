// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// demoModule is a minimal Module used to prove the route/permission/data seam:
// it mounts one route that requires a namespaced permission and reads tenant-scoped
// data through the least-privilege ModuleData handle.
type demoModule struct{}

func (demoModule) APINamespace() string { return "demo" }

func (demoModule) Permissions() []auth.Permission { return []auth.Permission{"demo:thing:read"} }

func (demoModule) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/things", "demo:thing:read", func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		// Prove the data seam works (and is tenant-scoped) by counting agents.
		count := 0
		err := mc.Data.View(r.Context(), func(sc store.Scope) error {
			agents, _, e := sc.Agents().List(r.Context(), model.Query{})
			count = len(agents)
			return e
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tenant": mc.Tenant.String(), "actor": mc.Principal.Actor(), "agent_count": count,
		})
	})
}

func TestModuleSeam(t *testing.T) {
	h := newHarness(t, demoModule{})
	admin := h.adminLogin()
	tenantA := h.createOrg(admin, "acme")
	tenantB := h.createOrg(admin, "globex")

	// A viewer of A gets the module's read permission by verb tier.
	if r := h.do("POST", "/v1/users", admin, map[string]any{"email": "v@acme.com", "password": "viewerpass1", "tenant": tenantA.String(), "role": auth.RoleViewer}, nil); r.code != http.StatusCreated {
		t.Fatalf("create user = %d %s", r.code, r.raw)
	}
	lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "v@acme.com", "password": "viewerpass1"}, nil)
	viewer := lr.body["token"].(string)

	// The module route is mounted under /v1/m/demo/ and is reachable with authz.
	if r := h.do("GET", "/v1/m/demo/things", viewer, nil, tenantHdr(tenantA)); r.code != http.StatusOK {
		t.Fatalf("module route = %d %s", r.code, r.raw)
	} else if r.body["tenant"] != tenantA.String() {
		t.Fatalf("module ctx tenant = %v", r.body["tenant"])
	}

	// The viewer cannot reach the module route in a tenant it is not a member of.
	if r := h.do("GET", "/v1/m/demo/things", viewer, nil, tenantHdr(tenantB)); r.code != http.StatusForbidden {
		t.Fatalf("module route in B = %d, want 403", r.code)
	}

	// Unauthenticated access is rejected by the wrapping middleware.
	if r := h.do("GET", "/v1/m/demo/things", "", nil, tenantHdr(tenantA)); r.code != http.StatusUnauthorized {
		t.Fatalf("module route no-auth = %d, want 401", r.code)
	}
}

// A module the node can turn on without a restart: the routes stay mounted and
// every request asks the live answer, so enabling it needs no rebuild of the server.
func TestModuleAvailabilityFollowsTheLiveAnswer(t *testing.T) {
	var enabled atomic.Bool
	h := newHarnessOpts(t, func(opts *api.Options) {
		opts.ModuleEnabled = func(namespace string) bool { return namespace != "demo" || enabled.Load() }
	}, demoModule{})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "live-module")
	status := func() int { return h.do("GET", "/v1/m/demo/things", admin, nil, tenantHdr(tenant)).code }
	notEnabled := func() []any {
		list, _ := h.do("GET", "/v1/server-info", "", nil, nil).body["modules_not_enabled"].([]any)
		return list
	}

	if got := status(); got != http.StatusNotFound {
		t.Fatalf("disabled module = %d, want 404 module_not_enabled", got)
	}
	if got := notEnabled(); len(got) != 1 || got[0] != "demo" {
		t.Fatalf("server-info modules_not_enabled = %v, want [demo]", got)
	}
	enabled.Store(true)
	if got := status(); got != http.StatusOK {
		t.Fatalf("enabled module = %d, want 200", got)
	}
	if got := notEnabled(); len(got) != 0 {
		t.Fatalf("server-info modules_not_enabled = %v, want none", got)
	}
	if got := h.do("GET", "/v1/m/demo/things", "", nil, tenantHdr(tenant)).code; got != http.StatusUnauthorized {
		t.Fatalf("enabled module without authentication = %d, want 401", got)
	}
	enabled.Store(false)
	if got := status(); got != http.StatusNotFound {
		t.Fatalf("disabled again = %d, want 404", got)
	}
}

// A module this node does not run is not reachable, listed or published, whoever asks and
// however the module was named: through the live answer or through the fixed list.
func TestDisabledModuleIsHiddenFromEveryone(t *testing.T) {
	for _, tc := range []struct {
		name      string
		configure func(*api.Options)
	}{
		{"live answer", func(o *api.Options) { o.ModuleEnabled = func(ns string) bool { return ns != "demo" } }},
		{"fixed list", func(o *api.Options) { o.NotEnabledModules = []string{"demo"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessOpts(t, tc.configure, demoModule{})
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "hidden-module")
			// Before authentication: the gate runs first, so a caller learns nothing more
			// than the module is off.
			if r := h.do("GET", "/v1/m/demo/things", "", nil, tenantHdr(tenant)); r.code != http.StatusNotFound {
				t.Fatalf("unauthenticated request to a disabled module = %d, want 404", r.code)
			}
			if r := h.do("GET", "/v1/m/demo/things", admin, nil, tenantHdr(tenant)); r.code != http.StatusNotFound {
				t.Fatalf("authenticated request to a disabled module = %d, want 404", r.code)
			}
			doc := h.do("GET", "/openapi.beta.json", "", nil, nil)
			if paths, _ := doc.body["paths"].(map[string]any); len(paths) != 0 {
				t.Fatalf("the beta document publishes the routes of a module this node does not run: %v", paths)
			}
			info := h.do("GET", "/v1/server-info", "", nil, nil)
			if list, _ := info.body["modules_not_enabled"].([]any); len(list) != 1 || list[0] != "demo" {
				t.Fatalf("server-info modules_not_enabled = %v, want [demo]", list)
			}
		})
	}
}

// With every module running the document publishes the module's routes.
func TestRunningModuleIsPublished(t *testing.T) {
	h := newHarnessOpts(t, func(o *api.Options) { o.ModuleEnabled = func(string) bool { return true } }, demoModule{})
	doc := h.do("GET", "/openapi.beta.json", "", nil, nil)
	paths, _ := doc.body["paths"].(map[string]any)
	if _, ok := paths["/v1/m/demo/things"]; !ok {
		t.Fatalf("the document does not publish /v1/m/demo/things: %v", paths)
	}
}

// eventModule has no routes of its own, like a module that only consumes events.
type eventModule struct{}

func (eventModule) APINamespace() string           { return "eventdemo" }
func (eventModule) Permissions() []auth.Permission { return nil }
func (eventModule) APIRoutes(api.RouteRegistrar)   {}

// A module without routes of its own answers its namespace with module_not_enabled while
// it is off, as every other module does; running, it has no route to answer.
func TestRoutelessModuleAnswersNotEnabled(t *testing.T) {
	answer := func(h *harness, path string) (int, any, any) {
		r := h.do("GET", path, "", nil, nil)
		errBody, _ := r.body["error"].(map[string]any)
		return r.code, errBody["code"], errBody["module"]
	}
	for _, tc := range []struct {
		name      string
		configure func(*api.Options)
	}{
		{"live answer", func(o *api.Options) { o.ModuleEnabled = func(ns string) bool { return ns != "eventdemo" } }},
		{"fixed list", func(o *api.Options) { o.NotEnabledModules = []string{"eventdemo"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessOpts(t, tc.configure, eventModule{})
			h.adminLogin() // past setup, which answers every route until it is done
			for _, path := range []string{"/v1/m/eventdemo", "/v1/m/eventdemo/anything"} {
				if code, errCode, module := answer(h, path); code != http.StatusNotFound || errCode != "module_not_enabled" || module != "eventdemo" {
					t.Errorf("GET %s = %d %v %v, want 404 module_not_enabled eventdemo", path, code, errCode, module)
				}
			}
		})
	}
	h := newHarnessOpts(t, func(o *api.Options) { o.ModuleEnabled = func(string) bool { return true } }, eventModule{})
	h.adminLogin()
	if code, errCode, _ := answer(h, "/v1/m/eventdemo"); code != http.StatusNotFound || errCode != "not_found" {
		t.Errorf("GET /v1/m/eventdemo while it runs = %d %v, want 404 not_found", code, errCode)
	}
}

// badModule claims a reserved API segment; building a server with it must fail.
type badModule struct{}

func (badModule) APINamespace() string             { return "auth" } // reserved
func (badModule) Permissions() []auth.Permission   { return nil }
func (badModule) APIRoutes(reg api.RouteRegistrar) {}

func TestModuleReservedNamespaceRejected(t *testing.T) {
	st, err := sqlstore.Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_, priv, _ := ed25519.GenerateKey(nil)
	signer, _ := audit.NewSigner(priv)
	tok := secure.NewSetupToken(filepath.Join(t.TempDir(), "setup.token"))
	_, err = api.New(api.Options{
		Store: st, Authenticator: auth.NewAuthenticator(st, nil), Authorizer: auth.NewAuthorizer(nil),
		Signer: signer, SetupToken: tok, Modules: []api.Module{badModule{}},
	})
	if err == nil {
		t.Fatal("a module claiming the reserved 'auth' namespace must be rejected")
	}
}

type withheldSourceScope struct{ eventModule }

func (withheldSourceScope) APINamespace() string { return "sourcescope" }

func TestWithheldSourceScopeNamesBusinessForAccessRequests(t *testing.T) {
	h := newHarnessOpts(t, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionCommunity, method, pattern)
		}
	}, withheldSourceScope{})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "withheld-source-requests")
	for path, edition := range map[string]string{
		"/v1/m/sourcescope/access-requests":              license.EditionBusiness,
		"/v1/m/sourcescope/access-requests/item/approve": license.EditionBusiness,
		"/v1/m/sourcescope/bindings":                     license.EditionEngineer,
		"/v1/m/sourcescope/access-requests/item/unknown": license.EditionEngineer,
	} {
		r := h.do("POST", path, admin, nil, tenantHdr(tenant))
		e, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != edition {
			t.Errorf("POST %s = %d %v, want %s edition refusal", path, r.code, e, edition)
		}
	}
	// An empty JSON object asks no shape either and keeps the route's own edition refusal.
	emptyObj := h.do("POST", "/v1/m/sourcescope/bindings", admin, map[string]any{}, tenantHdr(tenant))
	ee, _ := emptyObj.body["error"].(map[string]any)
	if emptyObj.code != http.StatusForbidden || ee["code"] != "edition_required" || ee["edition"] != license.EditionEngineer {
		t.Errorf("POST /v1/m/sourcescope/bindings {} = %d %v, want engineer edition refusal", emptyObj.code, ee)
	}
	// Non-empty malformed/unknown JSON body stays a generic 403 forbidden without naming an edition.
	for _, payload := range []any{
		map[string]string{"source_type": "mcp", "scope_tree": "unknown"},
		map[string]any{"unknown_field": true},
	} {
		bad := h.do("POST", "/v1/m/sourcescope/bindings", admin, payload, tenantHdr(tenant))
		be, _ := bad.body["error"].(map[string]any)
		if bad.code != http.StatusForbidden || be["code"] != "forbidden" || be["edition"] != nil {
			t.Errorf("POST /v1/m/sourcescope/bindings unknown shape (%v) = %d %v, want generic 403 forbidden without edition", payload, bad.code, be)
		}
	}
}

type withheldPolicyConsole struct{ eventModule }

func (withheldPolicyConsole) APINamespace() string { return "claude-policy" }

// Without a license, the server answers a policy published to workstations with the edition that
// has it, Business, whether the build leaves the policy module out or the server does not run it.
// Applying a policy on this server keeps the module's own edition, Engineer.
func TestPublishingToWorkstationsWithoutALicenseNamesBusiness(t *testing.T) {
	for name, enabled := range map[string]func(string) bool{
		"the build leaves the module out":    nil,
		"the server does not run the module": func(string) bool { return false },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarnessOpts(t, func(o *api.Options) {
				o.ModuleEnabled = enabled
				o.EditionRouteGate = func(method, pattern string) error {
					return api.EditionRouteRefusal(license.EditionCommunity, method, pattern)
				}
			}, withheldPolicyConsole{})
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "workstation-policy")
			for path, edition := range map[string]string{
				"/v1/m/claude-policy/managed-settings/publish":  license.EditionBusiness,
				"/v1/m/claude-policy/managed-settings/publish/": license.EditionBusiness,
				"/v1/m/claude-policy/managed-settings/checkin":  license.EditionBusiness,
				"/v1/m/claude-policy/managed-settings/apply":    license.EditionEngineer,
			} {
				r := h.do("POST", path, admin, nil, tenantHdr(tenant))
				e, _ := r.body["error"].(map[string]any)
				if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != edition {
					t.Errorf("POST %s = %d %v, want %s edition refusal", path, r.code, e, edition)
				}
			}
		})
	}
}

type withheldFinOps struct{ eventModule }

func (withheldFinOps) APINamespace() string { return "finops" }

// A module the build withholds mounts no route, and the routes the gate places under its
// namespace keep their placement there: each verb a row places answers 403 edition_required
// naming that row, as the route the module mounted did, HEAD included; a path or a verb no
// row places answers as the namespace does.
func TestAWithheldNamespaceKeepsThePlacementOfItsRoutes(t *testing.T) {
	h := newHarnessOpts(t, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionCommunity, method, pattern)
		}
	}, withheldFinOps{})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "withheld-finops")
	for _, tc := range []struct{ method, path, capability string }{
		{"GET", "/v1/m/finops/spend", "finops"},
		{"GET", "/v1/m/finops/analytics", "finops"},
		{"PUT", "/v1/m/finops/budgets", "budgets"},
		{"PUT", "/v1/m/finops/cost-centers/item", "finops"},
		{"POST", "/v1/m/finops/statements", "finops"},
		{"GET", "/v1/m/finops/spend/export", "spend-export"},
	} {
		r := h.do(tc.method, tc.path, admin, nil, tenantHdr(tenant))
		e, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != license.EditionBusiness || e["capability"] != tc.capability {
			t.Errorf("%s %s = %d %s, want 403 edition_required (business, %s)", tc.method, tc.path, r.code, r.raw, tc.capability)
		}
	}
	if r := h.do("HEAD", "/v1/m/finops/seats", admin, nil, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Errorf("HEAD /v1/m/finops/seats = %d, want 403", r.code)
	}
	for _, tc := range [][2]string{{"POST", "/v1/m/finops/cost"}, {"GET", "/v1/m/finops/budgets"}} {
		r := h.do(tc[0], tc[1], admin, nil, tenantHdr(tenant))
		if e, _ := r.body["error"].(map[string]any); r.code == http.StatusForbidden || e["code"] == "edition_required" {
			t.Errorf("%s %s = %d %s: no row places it, want the namespace's own answer", tc[0], tc[1], r.code, r.raw)
		}
	}
}

// What a person stored with FinOps stays theirs in the build that carries it: under a lower or
// lapsed license the definitions and records are read, exported and removed, while authoring
// them and the views computed from the ledger stay Business.
func TestStoredFinOpsDefinitionsStayReadableBelowBusiness(t *testing.T) {
	for _, edition := range []string{license.EditionCommunity, license.EditionEngineer} {
		for _, tc := range []struct {
			method, path string
			open         bool
		}{
			{"GET", "cost-centers", true}, {"GET", "cost-centers/{id}", true}, {"DELETE", "cost-centers/{id}", true},
			{"GET", "cost-centers/{id}/mappings", true}, {"DELETE", "cost-centers/{id}/mappings/{mid}", true},
			{"GET", "model-rates", true}, {"GET", "model-rates/{id}", true}, {"DELETE", "model-rates/{id}", true},
			{"GET", "statements", true}, {"GET", "statements/{id}", true}, {"GET", "statements/{id}/export", true},
			{"GET", "outcomes", true},
			{"POST", "cost-centers", false}, {"PUT", "cost-centers/{id}", false}, {"POST", "cost-centers/{id}/mappings", false},
			{"POST", "model-rates", false}, {"PUT", "model-rates/{id}", false},
			{"POST", "statements/generate", false}, {"POST", "outcomes", false},
			{"GET", "spend", false}, {"GET", "spend/changes", false}, {"GET", "forecast", false}, {"GET", "recommendations", false},
			{"GET", "analytics/team-summary", false}, {"GET", "seats/utilization", false}, {"GET", "value", false}, {"GET", "comparison", false},
		} {
			pattern := "/v1/m/finops/" + tc.path
			if err := api.EditionRouteRefusal(edition, tc.method, pattern); (err == nil) != tc.open {
				t.Errorf("%s %s under %s = %v, want open %v", tc.method, pattern, edition, err, tc.open)
			}
			if api.CommunityPublishes(tc.method, pattern) {
				t.Errorf("the Community documents describe %s %s", tc.method, pattern)
			}
		}
		if err := api.EditionRouteRefusal(license.EditionBusiness, "POST", "/v1/m/finops/cost-centers"); err != nil {
			t.Errorf("Business creating a cost center = %v", err)
		}
	}
}

type routedPlacedModule struct {
	ns     string
	routes [][2]string
}

func (m routedPlacedModule) APINamespace() string { return m.ns }
func (m routedPlacedModule) Permissions() []auth.Permission {
	return []auth.Permission{auth.Permission(m.ns + ":item:read"), auth.Permission(m.ns + ":item:write")}
}
func (m routedPlacedModule) APIRoutes(reg api.RouteRegistrar) {
	for _, r := range m.routes {
		perm := auth.Permission(m.ns + ":item:read")
		if r[0] != http.MethodGet {
			perm = auth.Permission(m.ns + ":item:write")
		}
		reg.Handle(r[0], r[1], perm, func(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		})
	}
}

// A disabled module placed above the running edition answers 403 edition_required naming
// that edition before any 404 module_not_enabled check, on both registered and unmatched
// paths under its namespace, while openRoutes keep their module_not_enabled answer and
// enabled modules keep reads_below working.
func TestDisabledPlacedModuleAnswersEditionRequiredBeforeModuleNotEnabled(t *testing.T) {
	mods := []api.Module{
		routedPlacedModule{ns: "knowledge", routes: [][2]string{{"GET", "/kbs"}, {"POST", "/kbs"}}},
		routedPlacedModule{ns: "models", routes: [][2]string{{"GET", "/catalog"}, {"GET", "/keys"}}},
	}

	t.Run("community disabled placed modules answer 403 edition_required", func(t *testing.T) {
		h := newHarnessOpts(t, func(o *api.Options) {
			o.Edition = license.EditionCommunity
			o.ModuleEnabled = func(string) bool { return false }
			o.EditionRouteGate = func(method, pattern string) error {
				return api.EditionRouteRefusal(license.EditionCommunity, method, pattern)
			}
		}, mods...)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "disabled-placed")

		for _, tc := range []struct {
			method, path, capability, message string
		}{
			{"GET", "/v1/m/knowledge/bases", "knowledge", "Knowledge is part of Olivares AI Engineer."},
			{"POST", "/v1/m/knowledge/bases", "knowledge", "Knowledge is part of Olivares AI Engineer."},
			{"GET", "/v1/m/knowledge/kbs", "knowledge", "Knowledge is part of Olivares AI Engineer."},
			{"POST", "/v1/m/knowledge/kbs", "knowledge", "Knowledge is part of Olivares AI Engineer."},
			{"GET", "/v1/m/models/models", "models", "Model management is part of Olivares AI Engineer."},
			{"GET", "/v1/m/models/catalog", "models", "Model management is part of Olivares AI Engineer."},
		} {
			r := h.do(tc.method, tc.path, admin, nil, tenantHdr(tenant))
			e, _ := r.body["error"].(map[string]any)
			if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != license.EditionEngineer ||
				e["capability"] != tc.capability || e["message"] != tc.message {
				t.Errorf("%s %s = %d %s, want 403 edition_required (engineer, %s, %q)", tc.method, tc.path, r.code, r.raw, tc.capability, tc.message)
			}
		}

		// openRoutes stay open to every edition, so turning on their module is allowed.
		r := h.do("GET", "/v1/m/models/keys", admin, nil, tenantHdr(tenant))
		if e, _ := r.body["error"].(map[string]any); r.code != http.StatusNotFound || e["code"] != "module_not_enabled" {
			t.Errorf("GET /v1/m/models/keys = %d %s, want 404 module_not_enabled for open route", r.code, r.raw)
		}

		// Unauthenticated callers do not get edition details from a disabled module.
		anon := h.do("GET", "/v1/m/knowledge/bases", "", nil, tenantHdr(tenant))
		if e, _ := anon.body["error"].(map[string]any); anon.code != http.StatusNotFound || e["code"] != "module_not_enabled" {
			t.Errorf("unauthenticated GET /v1/m/knowledge/bases = %d %s, want 404 module_not_enabled", anon.code, anon.raw)
		}
	})

	t.Run("engineer disabled engineer modules still answer 404 module_not_enabled", func(t *testing.T) {
		h := newHarnessOpts(t, func(o *api.Options) {
			o.Edition = license.EditionEngineer
			o.ModuleEnabled = func(string) bool { return false }
			o.EditionRouteGate = func(method, pattern string) error {
				return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
			}
		}, mods...)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "disabled-engineer")

		for _, path := range []string{"/v1/m/knowledge/bases", "/v1/m/knowledge/kbs", "/v1/m/models/models"} {
			r := h.do("GET", path, admin, nil, tenantHdr(tenant))
			if e, _ := r.body["error"].(map[string]any); r.code != http.StatusNotFound || e["code"] != "module_not_enabled" {
				t.Errorf("GET %s on Engineer = %d %s, want 404 module_not_enabled", path, r.code, r.raw)
			}
		}
	})

	t.Run("community enabled placed module keeps reads_below open while refusing writes", func(t *testing.T) {
		h := newHarnessOpts(t, func(o *api.Options) {
			o.Edition = license.EditionCommunity
			o.ModuleEnabled = func(string) bool { return true }
			o.EditionRouteGate = func(method, pattern string) error {
				return api.EditionRouteRefusal(license.EditionCommunity, method, pattern)
			}
		}, mods...)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "enabled-reads-below")

		if r := h.do("GET", "/v1/m/knowledge/kbs", admin, nil, tenantHdr(tenant)); r.code != http.StatusOK {
			t.Errorf("GET /v1/m/knowledge/kbs (enabled, reads_below) = %d %s, want 200", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/m/knowledge/kbs", admin, nil, tenantHdr(tenant)); r.code != http.StatusForbidden {
			t.Errorf("POST /v1/m/knowledge/kbs (enabled) = %d %s, want 403 edition_required", r.code, r.raw)
		}
	})

	t.Run("disabled business modules without placedModules title answer 403 edition_required on community and engineer, 404 on business", func(t *testing.T) {
		bizMods := []api.Module{
			routedPlacedModule{ns: "reporting", routes: [][2]string{{"GET", "/reports"}}},
			routedPlacedModule{ns: "compliance", routes: [][2]string{{"GET", "/holds"}}},
			routedPlacedModule{ns: "orchestration", routes: [][2]string{{"GET", "/workflows"}}},
			routedPlacedModule{ns: "redteam", routes: [][2]string{{"GET", "/campaigns"}}},
			routedPlacedModule{ns: "recording", routes: [][2]string{{"GET", "/sessions"}}},
		}
		for _, ed := range []string{license.EditionCommunity, license.EditionEngineer} {
			h := newHarnessOpts(t, func(o *api.Options) {
				o.Edition = ed
				o.ModuleEnabled = func(string) bool { return false }
				o.EditionRouteGate = func(method, pattern string) error {
					return api.EditionRouteRefusal(ed, method, pattern)
				}
			}, bizMods...)
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "disabled-biz-"+ed)
			for _, tc := range []struct {
				path, capability, title string
			}{
				{"/v1/m/reporting/reports", "reporting", "Reporting"},
				{"/v1/m/compliance/holds", "compliance", "Compliance evidence"},
				{"/v1/m/orchestration/workflows", "orchestration", "Orchestration"},
				{"/v1/m/redteam/campaigns", "redteam", "Red team"},
				{"/v1/m/recording/sessions", "recording", "Session recording"},
			} {
				r := h.do("GET", tc.path, admin, nil, tenantHdr(tenant))
				e, _ := r.body["error"].(map[string]any)
				wantMsg := tc.title + " is part of Olivares AI Business."
				if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != license.EditionBusiness ||
					e["capability"] != tc.capability || e["message"] != wantMsg {
					t.Errorf("%s GET %s = %d %s, want 403 edition_required (business, %s, %q)", ed, tc.path, r.code, r.raw, tc.capability, wantMsg)
				}
			}
		}

		// On Business, a disabled Business module still answers 404 module_not_enabled so the admin can enable it.
		hBiz := newHarnessOpts(t, func(o *api.Options) {
			o.Edition = license.EditionBusiness
			o.ModuleEnabled = func(string) bool { return false }
			o.EditionRouteGate = func(method, pattern string) error {
				return api.EditionRouteRefusal(license.EditionBusiness, method, pattern)
			}
		}, bizMods...)
		adminBiz := hBiz.adminLogin()
		tenantBiz := hBiz.createOrg(adminBiz, "disabled-biz-business")
		if r := hBiz.do("GET", "/v1/m/reporting/reports", adminBiz, nil, tenantHdr(tenantBiz)); r.code != http.StatusNotFound || r.body["error"].(map[string]any)["code"] != "module_not_enabled" {
			t.Errorf("business disabled reporting = %d %s, want 404 module_not_enabled", r.code, r.raw)
		}

		// When a licensed build holds an unactivated Business license, EditionRouteGate answers 403 license_not_activated.
		hUnact := newHarnessOpts(t, func(o *api.Options) {
			o.Edition = license.EditionCommunity
			o.ModuleEnabled = func(string) bool { return false }
			o.EditionRouteGate = func(method, pattern string) error {
				if err := api.EditionRouteRefusal(license.EditionCommunity, method, pattern); err != nil {
					return err
				}
				if ns, ok := strings.CutPrefix(pattern, "/v1/m/"); ok && !strings.Contains(ns, "/") {
					if err := api.DisabledModuleEditionRefusal(license.EditionCommunity, ns); err != nil {
						return fmt.Errorf("%w: %w", license.ErrNotActivated, err)
					}
				}
				return nil
			}
		}, bizMods...)
		adminUnact := hUnact.adminLogin()
		tenantUnact := hUnact.createOrg(adminUnact, "disabled-biz-unactivated")
		rUnact := hUnact.do("GET", "/v1/m/reporting/reports", adminUnact, nil, tenantHdr(tenantUnact))
		eUnact, _ := rUnact.body["error"].(map[string]any)
		if rUnact.code != http.StatusForbidden || eUnact["code"] != "license_not_activated" || eUnact["edition"] != license.EditionBusiness {
			t.Errorf("unactivated business disabled reporting = %d %s, want 403 license_not_activated (business)", rUnact.code, rUnact.raw)
		}
	})

	t.Run("unmounted method on subrouter mount point does not answer 403 unclassified_route", func(t *testing.T) {
		h := newHarnessOpts(t, func(o *api.Options) {
			o.Edition = license.EditionCommunity
			o.RegisteredRouteGate = func(method, pattern string) error {
				if strings.HasPrefix(pattern, "/v1/console/mcp-gateway") && method != http.MethodGet {
					return api.ErrUnclassifiedRoute
				}
				return nil
			}
			o.EditionRouteGate = func(method, pattern string) error {
				if err := api.EditionRouteRefusal(license.EditionCommunity, method, pattern); err != nil {
					return fmt.Errorf("%w: %w", license.ErrNotActivated, err)
				}
				return nil
			}
		})
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "mcp-gateway-stub")
		r := h.do(http.MethodPut, "/v1/console/mcp-gateway", admin, nil, tenantHdr(tenant))
		e, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || e["code"] != "license_not_activated" || e["edition"] != license.EditionEngineer {
			t.Fatalf("PUT /v1/console/mcp-gateway = %d %s, want 403 license_not_activated (engineer)", r.code, r.raw)
		}
	})
}
