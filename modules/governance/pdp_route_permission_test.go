// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// pdpRouteRecorder keeps the permission each route of APIRoutes declares.
type pdpRouteRecorder map[string]auth.Permission

func (r pdpRouteRecorder) Handle(method, pattern string, perm auth.Permission, _ api.ModuleHandler) {
	r[method+" "+pattern] = perm
}

func (r pdpRouteRecorder) HandleEntity(method, pattern string, perm auth.Permission, _ api.EntityRef, _ api.ModuleHandler) {
	r[method+" "+pattern] = perm
}

// TestPdpDryRunAndExplainDeclarePolicyAdministration: a dry-run or an explain that
// names a person discloses that person's standing, and the handler keeps that to a
// policy administrator. The route declares the same permission, so the published
// contract (x-required-permission) says what the handler enforces.
func TestPdpDryRunAndExplainDeclarePolicyAdministration(t *testing.T) {
	routes := pdpRouteRecorder{}
	New().APIRoutes(routes)
	for _, route := range []string{"POST /pdp/dry-run", "POST /pdp/explain"} {
		got, mounted := routes[route]
		if !mounted {
			t.Fatalf("%s is not mounted", route)
		}
		if got != permPolicyAdmin {
			t.Fatalf("%s declares %q, want %q (the permission its handler enforces)", route, got, permPolicyAdmin)
		}
	}
}

// TestPdpActiveGivesAReaderNoPersonOfAPolicyTest: GET /pdp/active is a read-tier
// route and returns the stored policy tests. A test may name a person; only a caller
// who may test as a named person (an unconfined policy administrator) sees who.
func TestPdpActiveGivesAReaderNoPersonOfAPolicyTest(t *testing.T) {
	f := newManagedEpochFixture(t)
	f.seedSelectedCedarSurface(t, surfaceCedar, `forbid(principal in Role::"viewer", action, resource);`)
	const person = "0e3c2b1a-7f6d-4c5b-9a8e-1d2c3b4a5f6e"
	f.seedSelectedCedarSurface(t, surfaceCedarTests, `[{"name":"a viewer is denied",`+
		`"request":{"principal":{"kind":"user","person":"`+person+`"},`+
		`"permission":"agent:read","resource":{"kind":"agent"}},"expect":"deny"}]`)

	read := func(mc api.ModuleContext) []pdpPolicyTest {
		t.Helper()
		rec := httptest.NewRecorder()
		f.m.handlePdpActive(rec, managedEpochRequest(t, http.MethodGet, "/pdp/active?engine=cedar", nil, "", ""), mc)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /pdp/active = %d %s", rec.Code, rec.Body.String())
		}
		var out pdpActivePolicy
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Tests) != 1 || out.Tests[0].Name != "a viewer is denied" || out.Tests[0].Expect != "deny" {
			t.Fatalf("tests = %+v, want the stored test", out.Tests)
		}
		return out.Tests
	}

	// No admission door: the caller holds no policy administration.
	reader := f.moduleContext(api.NewScopedData(f.st, f.tenant))
	if got := read(reader)[0].Request.Principal.Person; got != "" {
		t.Fatalf("a reader sees the person %q of a policy test, want none", got)
	}

	admin := reader
	admin.Admission = func(_ context.Context, req auth.Request) bool { return req.Permission == permPolicyAdmin }
	if got := read(admin)[0].Request.Principal.Person; got != person {
		t.Fatalf("a policy administrator sees person %q, want %q", got, person)
	}
}
