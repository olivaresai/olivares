// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package permcensus

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// wildcardModule serves reads below a wildcard mount and documents them, as a module does
// whose identifiers may hold a slash. Its write below the same kind of mount is undocumented.
type wildcardModule struct{}

func (wildcardModule) APINamespace() string { return "ext" }
func (wildcardModule) Permissions() []auth.Permission {
	return []auth.Permission{"ext:item:read", "ext:item:write"}
}
func (wildcardModule) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/items", "ext:item:read", nil)
	reg.Handle("GET", "/items/*", "ext:item:read", nil)
	reg.Handle("POST", "/items/*", "ext:item:write", nil)
}
func (wildcardModule) OpenAPIWildcardSuffixes(method, pattern string) []string {
	if method == "GET" && pattern == "/items/*" {
		return []string{"{name}/history", "{name}/history/{version}"}
	}
	return nil
}

// plainWildcardModule mounts a wildcard and documents nothing below it.
type plainWildcardModule struct{}

func (plainWildcardModule) APINamespace() string { return "files" }
func (plainWildcardModule) Permissions() []auth.Permission {
	return []auth.Permission{"files:file:read"}
}
func (plainWildcardModule) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/objects/*", "files:file:read", nil)
}

// A wildcard mount whose module documents the operations below it is censused as those
// operations, each with the mount's permission and surface, as the published document
// lists them; a mount nobody documents stays the wildcard it is. The census and the
// document then name the same operations.
func TestADocumentedWildcardIsCensusedAsTheOperationsItServes(t *testing.T) {
	modules := []api.Module{wildcardModule{}, plainWildcardModule{}}
	inv := Build(modules)
	census := map[string]string{}
	for _, m := range inv.Modules {
		for _, rt := range m.Routes {
			census[rt.Method+" /v1/m/"+m.Namespace+rt.Pattern] = rt.Perm + " " + rt.Surface
		}
	}
	want := map[string]string{
		"GET /v1/m/ext/items":                          "ext:item:read console",
		"GET /v1/m/ext/items/{name}/history":           "ext:item:read console",
		"GET /v1/m/ext/items/{name}/history/{version}": "ext:item:read console",
		"POST /v1/m/ext/items/*":                       "ext:item:write console",
		"GET /v1/m/files/objects/*":                    "files:file:read console",
	}
	if !maps.Equal(census, want) {
		t.Errorf("census = %v\nwant     %v", census, want)
	}

	published := map[string]bool{}
	for path, item := range api.ModuleOpenAPIDocument(modules)["paths"].(map[string]any) {
		for method := range item.(map[string]any) {
			published[strings.ToUpper(method)+" "+path] = true
		}
	}
	if got, want := slices.Sorted(maps.Keys(census)), slices.Sorted(maps.Keys(published)); !slices.Equal(got, want) {
		t.Errorf("census names %v, the published document %v", got, want)
	}
}

// WildcardOperations answers only for a wildcard mount its module documents.
func TestWildcardOperationsAnswersOnlyForADocumentedWildcard(t *testing.T) {
	for _, tc := range []struct {
		module          api.Module
		method, pattern string
		want            []string
	}{
		{wildcardModule{}, "GET", "/items/*", []string{"/items/{name}/history", "/items/{name}/history/{version}"}},
		{wildcardModule{}, "POST", "/items/*", nil},
		{wildcardModule{}, "GET", "/items", nil},
		{plainWildcardModule{}, "GET", "/objects/*", nil},
		{nil, "GET", "/items/*", nil},
	} {
		if got := WildcardOperations(tc.module, tc.method, tc.pattern); !slices.Equal(got, tc.want) {
			t.Errorf("WildcardOperations(%T, %s %s) = %v, want %v", tc.module, tc.method, tc.pattern, got, tc.want)
		}
	}
}
