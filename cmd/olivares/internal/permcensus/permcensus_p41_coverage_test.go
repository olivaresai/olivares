// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package permcensus

import (
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

type p41DoorModule struct {
	ns     string
	perms  []auth.Permission
	mount  func(api.RouteRegistrar)
	suffix func(method, pattern string) []string
}

func (m p41DoorModule) APINamespace() string           { return m.ns }
func (m p41DoorModule) Permissions() []auth.Permission { return m.perms }
func (m p41DoorModule) APIRoutes(r api.RouteRegistrar) {
	if m.mount != nil {
		m.mount(r)
	}
}
func (m p41DoorModule) OpenAPIWildcardSuffixes(method, pattern string) []string {
	if m.suffix != nil {
		return m.suffix(method, pattern)
	}
	return nil
}

func TestRecordingRegistrarOptionalDoorsP41(t *testing.T) {
	var mounted []Route
	reg := recordingRegistrar{out: &mounted, namespace: "alpha"}

	reg.Handle("get", "/items", "alpha:item:read", nil)
	reg.HandlePolicy("post", "/items", "alpha:item:write", api.RouteMetadata{}, nil)
	reg.HandleNoStore("delete", "/items/{id}", "alpha:item:delete", nil)
	reg.HandleEntity("put", "/items/{id}", "alpha:item:write", api.EntityRef{}, nil)
	reg.HandleEntityNoStore("patch", "/items/{id}", "alpha:item:write", api.EntityRef{}, nil)
	reg.HandleSystem("post", "/system/rebuild", nil)
	scoped := reg.WithCollectionScope(api.CollectionScopeRef{})
	scoped.Handle("get", "/scoped", "alpha:item:read", nil)

	if len(mounted) != 7 {
		t.Fatalf("recorded %d routes, want 7", len(mounted))
	}
	wantMethods := []string{"GET", "POST", "DELETE", "PUT", "PATCH", "POST", "GET"}
	for i, want := range wantMethods {
		if mounted[i].Method != want {
			t.Errorf("route[%d].Method = %q, want %q", i, mounted[i].Method, want)
		}
		if mounted[i].Surface != "console" {
			t.Errorf("route[%d].Surface = %q, want console", i, mounted[i].Surface)
		}
	}
	if mounted[5].Perm != string(auth.PermSystemAdmin) {
		t.Errorf("HandleSystem permission = %q, want %q", mounted[5].Perm, auth.PermSystemAdmin)
	}
}

func TestBuildCoreAndPrivilegedDeclarationsSortedP41(t *testing.T) {
	inv := Build(nil)
	if inv.Schema != "olivares.permissions.inventory/1" {
		t.Fatalf("Schema = %q, want olivares.permissions.inventory/1", inv.Schema)
	}
	wantRoles := []string{auth.RoleViewer, auth.RoleEditor, auth.RoleAdmin, auth.RoleOwner}
	if !slices.Equal(inv.Roles, wantRoles) {
		t.Fatalf("Roles = %v, want %v", inv.Roles, wantRoles)
	}

	sysDecl, ok := inv.Declared[string(auth.PermSystemAdmin)]
	if !ok {
		t.Fatalf("Declared missing %q", auth.PermSystemAdmin)
	}
	if !slices.Contains(sysDecl.Forms, "core") {
		t.Errorf("system admin forms = %v, want core", sysDecl.Forms)
	}
	for _, r := range wantRoles {
		if sysDecl.Grants[r] {
			t.Errorf("system admin must not be granted to tenant role %q", r)
		}
	}

	for perm, decl := range inv.Declared {
		if !slices.IsSorted(decl.Forms) {
			t.Errorf("Declared[%q].Forms not sorted: %v", perm, decl.Forms)
		}
	}
}

func TestBuildMultipleModulesSortingAndDeduplicationP41(t *testing.T) {
	modZ := p41DoorModule{
		ns:    "zeta",
		perms: []auth.Permission{"zeta:b:write", "zeta:a:read"},
		mount: func(r api.RouteRegistrar) {
			r.Handle("POST", "/z", "zeta:b:write", nil)
			r.Handle("GET", "/a", "zeta:a:read", nil)
			r.Handle("DELETE", "/a", "zeta:b:write", nil)
		},
	}
	modA := p41DoorModule{
		ns:    "alpha",
		perms: []auth.Permission{"alpha:x:read", "alpha:x:read"},
		mount: func(r api.RouteRegistrar) {
			r.Handle("GET", "/x", "alpha:x:read", nil)
			r.Handle("POST", "/x", "alpha:x:read", nil)
		},
	}

	inv := Build([]api.Module{modZ, modA})
	if len(inv.Modules) != 2 {
		t.Fatalf("Modules len = %d, want 2", len(inv.Modules))
	}
	if inv.Modules[0].Namespace != "alpha" || inv.Modules[1].Namespace != "zeta" {
		t.Fatalf("Modules not sorted by namespace: %q, %q", inv.Modules[0].Namespace, inv.Modules[1].Namespace)
	}
	if !slices.Equal(inv.Modules[1].Permissions, []string{"zeta:a:read", "zeta:b:write"}) {
		t.Errorf("zeta permissions = %v, want sorted", inv.Modules[1].Permissions)
	}
	if len(inv.Modules[1].Routes) != 3 ||
		inv.Modules[1].Routes[0].Pattern != "/a" || inv.Modules[1].Routes[0].Method != "DELETE" ||
		inv.Modules[1].Routes[1].Pattern != "/a" || inv.Modules[1].Routes[1].Method != "GET" ||
		inv.Modules[1].Routes[2].Pattern != "/z" {
		t.Errorf("zeta routes not sorted by (Pattern, Method): %+v", inv.Modules[1].Routes)
	}

	alphaDecl := inv.Declared["alpha:x:read"]
	if alphaDecl == nil || !slices.Equal(alphaDecl.Forms, []string{"module:alpha", "route:alpha"}) {
		t.Errorf("alpha:x:read forms = %v, want deduplicated sorted [module:alpha route:alpha]", alphaDecl)
	}
}

func TestRouteSurfaceClassificationP41(t *testing.T) {
	if got := routeSurface("finops", "POST", "/cost", nil); got != "api-only" {
		t.Errorf("routeSurface(finops POST /cost) = %q, want api-only", got)
	}
	if got := routeSurface("finops", "GET", "/cost", nil); got != "console" {
		t.Errorf("routeSurface(finops GET /cost) = %q, want console", got)
	}
	if got := routeSurface("custom", "POST", "/items", nil); got != "console" {
		t.Errorf("routeSurface(custom POST /items) = %q, want console", got)
	}
	if Business {
		if got := routeSurface("finops", "POST", "/seats", nil); got != "api-only" {
			t.Errorf("Business routeSurface(finops POST /seats) = %q, want api-only", got)
		}
	}
}

func TestWildcardOperationsEdgeCasesP41(t *testing.T) {
	mod := p41DoorModule{
		ns: "docs",
		suffix: func(method, pattern string) []string {
			if method == "GET" && pattern == "/tree/*" {
				return []string{"{path}/raw", "{path}/meta"}
			}
			if method == "DELETE" && pattern == "/tree/*" {
				return []string{}
			}
			return nil
		},
	}

	got := WildcardOperations(mod, "GET", "/tree/*")
	want := []string{"/tree/{path}/raw", "/tree/{path}/meta"}
	if !slices.Equal(got, want) {
		t.Errorf("WildcardOperations(GET /tree/*) = %v, want %v", got, want)
	}
	if got := WildcardOperations(mod, "DELETE", "/tree/*"); got != nil {
		t.Errorf("WildcardOperations with empty suffix slice = %v, want nil", got)
	}
	if got := WildcardOperations(mod, "GET", "/tree/*/sub"); got != nil {
		t.Errorf("WildcardOperations with non-trailing wildcard = %v, want nil", got)
	}
	if got := WildcardOperations(mod, "POST", "/tree/*"); got != nil {
		t.Errorf("WildcardOperations for undocumented method = %v, want nil", got)
	}
}
