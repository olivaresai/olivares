// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import "testing"

// A wildcard route is called when the console calls a path below it with the same method,
// and only then (the Business distribution: GET /v1/m/mcp-registry/servers/* is
// read at /servers/{}/versions/{}, which the census counted as no call).
func TestCensusCountsACallBelowAWildcardRoute(t *testing.T) {
	called := consoleCalledRoutes([]clientCall{
		{method: "GET", path: "/v1/m/mcp-registry/servers/{}/versions/{}"},
		{method: "GET", path: "/v1/m/skills/packs"},
	})
	for key, want := range map[string]bool{
		"GET /v1/m/mcp-registry/servers/*":    true,
		"GET /v1/m/skills/packs":              true,
		"DELETE /v1/m/mcp-registry/servers/*": false, // another method
		"GET /v1/m/mcp-registry/serversx/*":   false, // a prefix of the name, not of the path
		"GET /v1/m/mcp-registry/servers":      false, // not a wildcard, not called
		"GET /v1/m/skills/*":                  true,
		"GET /v1/m/skills/packs/*":            false, // nothing called below it
	} {
		if got := called.has(key); got != want {
			t.Errorf("has(%q) = %v, want %v", key, got, want)
		}
	}
}

// A console call below a registered wildcard route reaches that route with the same method,
// so the census does not report it as a call to an unregistered route
// (the Business distribution: the approved MCP servers panel reads
// /servers/{}/versions, which GET /v1/m/mcp-registry/servers/* serves).
func TestACallBelowAWildcardRouteIsARegisteredCall(t *testing.T) {
	routed := map[string]bool{
		"GET /v1/m/mcp-registry/servers":   true,
		"GET /v1/m/mcp-registry/servers/*": true,
		"GET /v1/m/skills/packs":           true,
	}
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"GET", "/v1/m/mcp-registry/servers/{}/versions", true},
		{"GET", "/v1/m/mcp-registry/servers/{}/versions/{}", true},
		{"GET", "/v1/m/mcp-registry/servers", true},
		{"DELETE", "/v1/m/mcp-registry/servers/{}", false},
		{"GET", "/v1/m/mcp-registry/serversx/{}", false},
		{"GET", "/v1/m/skills/packs/{}", false},
		{"GET", "/v1/m/mcp-registry/servers/*", true},
	} {
		if got := routeServesCall(routed, c.method, c.path); got != c.want {
			t.Errorf("routeServesCall(%s %s) = %v, want %v", c.method, c.path, got, c.want)
		}
	}
}

// A call that writes a literal where a registered route has a parameter reaches that route,
// as the router serves it: the Inventory sheet's PUT /entities/resource/{id}/owner is served by
// PUT /entities/{kind}/{id}/owner. A literal route the
// router prefers keeps its own calls, and another method, another depth or a literal that
// differs reaches nothing.
func TestACallWithALiteralWhereARouteHasAParameterReachesIt(t *testing.T) {
	routed := map[string]bool{
		"PUT /v1/m/inventory/entities/{}/{}/owner": true,
		"GET /v1/m/things/items/{}":                true,
		"GET /v1/m/things/items/special":           true,
	}
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"PUT", "/v1/m/inventory/entities/resource/{}/owner", true},
		{"DELETE", "/v1/m/inventory/entities/resource/{}/owner", false},
		{"PUT", "/v1/m/inventory/entities/resource/owner", false},
		{"PUT", "/v1/m/inventory/assets/resource/{}/owner", false},
		{"GET", "/v1/m/things/items/other", true},
		// A call to a route that does not exist still reaches nothing: matching a literal to
		// a parameter never invents a route.
		{"GET", "/v1/m/absent/route", false},
		{"PUT", "/v1/m/inventory/entities/{}/{}/owner/extra", false},
		{"GET", "/v1/m/things/{}", false},
	} {
		if got := routeServesCall(routed, c.method, c.path); got != c.want {
			t.Errorf("routeServesCall(%s %s) = %v, want %v", c.method, c.path, got, c.want)
		}
	}
	called := consoleCalledRoutes([]clientCall{
		{method: "PUT", path: "/v1/m/inventory/entities/resource/{}/owner"},
		{method: "GET", path: "/v1/m/things/items/special"},
		{method: "GET", path: "/v1/m/absent/route"},
	}).servedBy(routed)
	if len(called) != 4 {
		t.Errorf("the called set = %v, want the three calls and the one parameter route that serves a call; a call to no route adds no route", called)
	}
	for key, want := range map[string]bool{
		"PUT /v1/m/inventory/entities/{}/{}/owner": true,
		"GET /v1/m/things/items/special":           true,
		"GET /v1/m/things/items/{}":                false,
	} {
		if got := called.has(key); got != want {
			t.Errorf("has(%q) = %v, want %v", key, got, want)
		}
	}
}
