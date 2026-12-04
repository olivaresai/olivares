// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

// walkRegistrar records the routes a module registers, as the engine mounts them under
// /v1/m/<namespace>, without mounting or running anything.
type walkRegistrar struct {
	ns     string
	routes [][2]string
}

func (w *walkRegistrar) Handle(method, pattern string, _ auth.Permission, _ api.ModuleHandler) {
	w.routes = append(w.routes, [2]string{method, "/v1/m/" + w.ns + pattern})
}

func (w *walkRegistrar) HandleEntity(method, pattern string, _ auth.Permission, _ api.EntityRef, _ api.ModuleHandler) {
	w.routes = append(w.routes, [2]string{method, "/v1/m/" + w.ns + pattern})
}

// The optional registrars a module may ask for (api.SystemRouteRegistrar, api.MemberRouteRegistrar,
// api.NoStoreRouteRegistrar, api.CollectionScopeRouteRegistrar): the engine's registrar is all of them, and a
// module that asserts one and does not find it refuses to register (agenttools panics). Each records the route
// as Handle does.

func (w *walkRegistrar) HandleSystem(method, pattern string, _ api.ModuleHandler) {
	w.routes = append(w.routes, [2]string{method, "/v1/m/" + w.ns + pattern})
}

func (w *walkRegistrar) HandleMember(method, pattern string, _, _ auth.Permission, _ api.ModuleHandler) {
	w.routes = append(w.routes, [2]string{method, "/v1/m/" + w.ns + pattern})
}

func (w *walkRegistrar) HandleNoStore(method, pattern string, _ auth.Permission, _ api.ModuleHandler) {
	w.routes = append(w.routes, [2]string{method, "/v1/m/" + w.ns + pattern})
}

func (w *walkRegistrar) HandleEntityNoStore(method, pattern string, _ auth.Permission, _ api.EntityRef, _ api.ModuleHandler) {
	w.routes = append(w.routes, [2]string{method, "/v1/m/" + w.ns + pattern})
}

func (w *walkRegistrar) WithCollectionScope(api.CollectionScopeRef) api.RouteRegistrar { return w }

var (
	_ api.SystemRouteRegistrar          = (*walkRegistrar)(nil)
	_ api.MemberRouteRegistrar          = (*walkRegistrar)(nil)
	_ api.NoStoreRouteRegistrar         = (*walkRegistrar)(nil)
	_ api.CollectionScopeRouteRegistrar = (*walkRegistrar)(nil)
)

var walkParam = regexp.MustCompile(`\{[^}]*\}`)

// TestEveryRoutePlacedAboveCommunityIsRefusedInAFullBoot walks, in a FULL Community engine
// boot behind the route gate this build ships (not a harness with a gate of its own), every
// route the boot's modules register and every row of the gate's own placement table
// (core/api/edition_routes.go). Each route the gate places above Community must answer 403
// edition_required naming the edition that holds it, whatever module mounted it and however.
// A route that answers anything else is served above its edition, and the failure names it.
//
// The package's other tests run without the gate (beforeTests); this one installs the gate
// the Community binary ships before boot. The Business build's walk of its own placement
// (Engineer below Business) belongs to the Business distribution, which builds that edition.
func TestEveryRoutePlacedAboveCommunityIsRefusedInAFullBoot(t *testing.T) {
	saved := thisEdition.routeGate
	t.Cleanup(func() { thisEdition.routeGate = saved })
	thisEdition.routeGate = editionPortsForBuild().routeGate
	if thisEdition.routeGate == nil {
		t.Fatal("the Community build has no route gate: every capability placed above Community is served")
	}
	dir := t.TempDir()
	eng, err := boot(t.Context(), bootConfig{
		Engine: "sqlite", DSN: filepath.Join(dir, "walk.db"), DataDir: dir,
		Version: "edition-walk", Logger: discardLog(), ServeMode: true, ApplyModuleProfile: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.authr.BootstrapSuperadmin(t.Context(), "walk@example.invalid", "walk-fixture-1234"); err != nil {
		t.Fatal(err)
	}
	token, _, err := eng.authr.Login(t.Context(), "walk@example.invalid", "walk-fixture-1234", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, h: eng.api.Handler(), adminToken: token,
		tenantA: createOrganizationFixture(t, eng.store, "Walk", "walk").TenantID.String()}

	// Every route the boot's modules register, and every row of the placement table.
	seen := map[[2]string]bool{}
	registered := map[[2]string]bool{}
	var routes [][2]string
	add := func(method, pattern string) [2]string {
		key := [2]string{strings.ToUpper(method), strings.TrimSuffix(pattern, "/")}
		if !seen[key] {
			seen[key] = true
			routes = append(routes, key)
		}
		return key
	}
	for _, m := range eng.editionModules {
		rec := &walkRegistrar{ns: m.APINamespace()}
		m.APIRoutes(rec)
		for _, r := range rec.routes {
			registered[add(r[0], r[1])] = true
		}
	}
	for _, row := range api.EditionPlacedRoutes() {
		for _, method := range row.Methods {
			add(method, row.Prefix)
		}
	}
	slices.SortFunc(routes, func(a, b [2]string) int { return strings.Compare(a[1]+" "+a[0], b[1]+" "+b[0]) })

	walked, unregistered := 0, 0
	var served []string
	for _, r := range routes {
		method, pattern := r[0], r[1]
		var want *api.EditionRequiredError
		if !errors.As(api.EditionRouteRefusal(license.EditionCommunity, method, pattern), &want) {
			continue // Community holds it.
		}
		walked++
		path := strings.TrimSuffix(walkParam.ReplaceAllString(pattern, "walk"), "/*")
		var body any
		if method != http.MethodGet && method != http.MethodHead && method != http.MethodDelete {
			body = map[string]any{}
		}
		code, raw := h.req(method, path, token, h.tenantA, body)
		var got routeRefusal
		_ = json.Unmarshal(raw, &got)
		// A placement row's verb that no module of this boot registers at that path serves nothing: the router's
		// 404 or 405 answers it, as the binary check reads a gate row the binary does not document. A route a
		// module registers must meet the refusal.
		if !registered[r] && (code == http.StatusNotFound || code == http.StatusMethodNotAllowed) &&
			(got.Error.Code == "not_found" || got.Error.Code == "method_not_allowed") {
			unregistered++
			continue
		}
		if code != http.StatusForbidden || got.Error.Code != "edition_required" || got.Error.Edition != want.Edition {
			text := string(raw)
			if len(text) > 160 {
				text = text[:160] + "…"
			}
			served = append(served, fmt.Sprintf("%s %s (placed in %s) answered %d %s", method, path, want.Edition, code, text))
		}
	}
	if walked == 0 {
		t.Fatal("the walk found no route placed above Community: it proves nothing")
	}
	t.Logf("walked %d routes placed above Community, of %d registered or placed; %d placement rows name a verb no module registers (the router's 404 or 405)",
		walked, len(routes), unregistered)
	if walked-unregistered == 0 {
		t.Fatal("no registered route placed above Community was asked: the walk proves nothing")
	}
	if len(served) > 0 {
		t.Errorf("%d of %d routes placed above Community are served past the edition gate in a full Community boot:\n%s",
			len(served), walked, strings.Join(served, "\n"))
	}
}
