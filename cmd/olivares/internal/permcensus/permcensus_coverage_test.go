// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package permcensus

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

type allDoorsModule struct {
	namespace string
}

func (m allDoorsModule) APINamespace() string { return m.namespace }

func (m allDoorsModule) Permissions() []auth.Permission {
	return []auth.Permission{
		auth.Permission(m.namespace + ":z:write"),
		auth.Permission(m.namespace + ":a:read"),
		auth.Permission(m.namespace + ":a:read"), // duplicate to verify form dedup
	}
}

func (m allDoorsModule) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("post", "/items", auth.Permission(m.namespace+":z:write"), nil)
	reg.Handle("get", "/items", auth.Permission(m.namespace+":a:read"), nil)
	reg.HandleEntity("get", "/items/{id}", auth.Permission(m.namespace+":a:read"), api.EntityRef{}, nil)
	if pr, ok := reg.(interface {
		HandlePolicy(string, string, auth.Permission, api.RouteMetadata, api.ModuleHandler)
	}); ok {
		pr.HandlePolicy("delete", "/items/{id}", auth.Permission(m.namespace+":z:write"), api.RouteMetadata{}, nil)
	}
	if sr, ok := reg.(interface {
		HandleSealed(string, string, auth.Permission, api.SealedRoute, api.ModuleHandler)
	}); ok {
		sr.HandleSealed("put", "/items/{id}", auth.Permission(m.namespace+":z:write"), api.SealedRoute{}, nil)
	}

	if ns, ok := reg.(api.NoStoreRouteRegistrar); ok {
		ns.HandleNoStore("get", "/secrets", auth.Permission(m.namespace+":a:read"), nil)
		ns.HandleEntityNoStore("get", "/secrets/{id}", auth.Permission(m.namespace+":a:read"), api.EntityRef{}, nil)
	}
	if cs, ok := reg.(api.CollectionScopeRouteRegistrar); ok {
		scoped := cs.WithCollectionScope(api.CollectionScopeRef{})
		scoped.Handle("get", "/scoped", auth.Permission(m.namespace+":a:read"), nil)
	}
	if sys, ok := reg.(api.SystemRouteRegistrar); ok {
		sys.HandleSystem("post", "/internal/sync", nil)
	}
}

func TestBuildEmptyModulesIncludesCorePrivilegedAndSystem(t *testing.T) {
	inv := Build(nil)
	if inv.Schema != "olivares.permissions.inventory/1" {
		t.Fatalf("Schema = %q, want olivares.permissions.inventory/1", inv.Schema)
	}
	if !slices.Equal(inv.Roles, roles) {
		t.Fatalf("Roles = %v, want %v", inv.Roles, roles)
	}
	if len(inv.Modules) != 0 {
		t.Fatalf("len(Modules) = %d, want 0", len(inv.Modules))
	}

	sysDecl, ok := inv.Declared[string(auth.PermSystemAdmin)]
	if !ok {
		t.Fatalf("Declared missing %q", auth.PermSystemAdmin)
	}
	if !slices.Contains(sysDecl.Forms, "core") {
		t.Errorf("system admin forms = %v, want core", sysDecl.Forms)
	}
	for _, r := range roles {
		if sysDecl.Grants[r] {
			t.Errorf("system admin must not be granted to tenant role %q", r)
		}
	}

	for perm, decl := range inv.Declared {
		if !slices.IsSorted(decl.Forms) {
			t.Errorf("permission %q forms %v are not sorted", perm, decl.Forms)
		}
		if len(decl.Grants) != len(roles) {
			t.Errorf("permission %q has %d role grants, want %d", perm, len(decl.Grants), len(roles))
		}
	}
}

func TestBuildRecordsAllRegistrarDoorsAndSortsDeterministically(t *testing.T) {
	inv := Build([]api.Module{
		allDoorsModule{namespace: "zeta"},
		allDoorsModule{namespace: "alpha"},
	})

	if len(inv.Modules) != 2 {
		t.Fatalf("len(Modules) = %d, want 2", len(inv.Modules))
	}
	if inv.Modules[0].Namespace != "alpha" || inv.Modules[1].Namespace != "zeta" {
		t.Fatalf("module order = [%s, %s], want [alpha, zeta]", inv.Modules[0].Namespace, inv.Modules[1].Namespace)
	}

	alpha := inv.Modules[0]
	if !slices.IsSorted(alpha.Permissions) {
		t.Errorf("alpha permissions %v are not sorted", alpha.Permissions)
	}

	wantRoutes := []Route{
		{Method: "POST", Pattern: "/internal/sync", Perm: string(auth.PermSystemAdmin), Surface: "console"},
		{Method: "GET", Pattern: "/items", Perm: "alpha:a:read", Surface: "console"},
		{Method: "POST", Pattern: "/items", Perm: "alpha:z:write", Surface: "console"},
		{Method: "DELETE", Pattern: "/items/{id}", Perm: "alpha:z:write", Surface: "console"},
		{Method: "GET", Pattern: "/items/{id}", Perm: "alpha:a:read", Surface: "console"},
		{Method: "PUT", Pattern: "/items/{id}", Perm: "alpha:z:write", Surface: "console"},
		{Method: "GET", Pattern: "/scoped", Perm: "alpha:a:read", Surface: "console"},
		{Method: "GET", Pattern: "/secrets", Perm: "alpha:a:read", Surface: "console"},
		{Method: "GET", Pattern: "/secrets/{id}", Perm: "alpha:a:read", Surface: "console"},
	}
	if !slices.Equal(alpha.Routes, wantRoutes) {
		t.Errorf("alpha routes =\n%#v\nwant\n%#v", alpha.Routes, wantRoutes)
	}

	readDecl := inv.Declared["alpha:a:read"]
	if readDecl == nil {
		t.Fatal("missing declaration for alpha:a:read")
	}
	wantForms := []string{"module:alpha", "route:alpha"}
	if !slices.Equal(readDecl.Forms, wantForms) {
		t.Errorf("alpha:a:read forms = %v, want %v", readDecl.Forms, wantForms)
	}

	sysDecl := inv.Declared[string(auth.PermSystemAdmin)]
	if !slices.Contains(sysDecl.Forms, "route:alpha") || !slices.Contains(sysDecl.Forms, "route:zeta") {
		t.Errorf("system admin forms = %v, want route:alpha and route:zeta", sysDecl.Forms)
	}
}

func TestRouteSurfaceClassificationAndEditionRefusal(t *testing.T) {
	if got := routeSurface("finops", "POST", "/cost", nil); got != "api-only" {
		t.Errorf("finops POST /cost surface = %q, want api-only", got)
	}
	if got := routeSurface("custom", "GET", "/items", nil); got != "console" {
		t.Errorf("unknown route surface = %q, want console", got)
	}

	const key = "testcov GET /edition-gated"
	prev, hadPrev := editionRouteSurfaces[key]
	editionRouteSurfaces[key] = "edition-refusal"
	defer func() {
		if hadPrev {
			editionRouteSurfaces[key] = prev
		} else {
			delete(editionRouteSurfaces, key)
		}
	}()

	acceptCases := []struct {
		name    string
		handler api.ModuleHandler
	}{
		{
			name: "501 not implemented",
			handler: func(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
				w.WriteHeader(http.StatusNotImplemented)
			},
		},
		{
			name: "403 edition_required",
			handler: func(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":"edition_required"}}`))
			},
		},
	}

	for _, tc := range acceptCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := routeSurface("testcov", "GET", "/edition-gated", tc.handler); got != "edition-refusal" {
				t.Errorf("routeSurface = %q, want edition-refusal", got)
			}
		})
	}

	panicCases := []struct {
		name    string
		handler api.ModuleHandler
	}{
		{
			name: "200 OK panics",
			handler: func(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
				w.WriteHeader(http.StatusOK)
			},
		},
		{
			name: "403 without edition_required panics",
			handler: func(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":"forbidden"}}`))
			},
		},
	}

	for _, tc := range panicCases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatal("expected panic for non-refusal handler, got nil")
				}
				if msg, ok := r.(string); !ok || !strings.Contains(msg, "edition refusal returned") {
					t.Errorf("unexpected panic value: %v", r)
				}
			}()
			_ = routeSurface("testcov", "GET", "/edition-gated", tc.handler)
		})
	}
}
