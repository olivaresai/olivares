// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"net/http"
	"sort"
	"strings"
	"testing"
)

func TestStableModulePathPrefixesAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, prefix := range StableModulePathPrefixes() {
		if !strings.HasPrefix(prefix, "/v1/m/") || strings.HasSuffix(prefix, "/") || strings.Contains(prefix, "{") {
			t.Errorf("prefix %q must be a /v1/m/ path without a trailing slash or a parameter", prefix)
		}
		if seen[prefix] {
			t.Errorf("prefix %q is listed twice", prefix)
		}
		seen[prefix] = true
	}
	if len(seen) == 0 {
		t.Fatal("no prefix is promoted")
	}
	// The returned slice is a copy: editing it must not edit the table.
	first := StableModulePathPrefixes()
	first[0] = "/v1/m/changed"
	if StableModulePathPrefixes()[0] == "/v1/m/changed" {
		t.Error("StableModulePathPrefixes returned the table itself")
	}
}

func TestIsStableModulePathMatchesOnASegmentBoundary(t *testing.T) {
	for path, want := range map[string]bool{
		"/v1/m/sessions/runs":                                     true,
		"/v1/m/sessions/runs/{ref}":                               true,
		"/v1/m/sessions/runs/{ref}/cleanup":                       true,
		"/v1/m/sessions/providers":                                true,
		"/v1/m/sessions/providers/{ref}/revoke":                   true,
		"/v1/m/sessions/provider-accounts/{ref}/sign-in/{id}":     true,
		"/v1/m/sessions/provider-profiles/readiness":              true,
		"/v1/m/sessions/usage":                                    true,
		"/v1/m/agenttools/installs":                               true,
		"/v1/m/agenttools/sign-in/{id}/code":                      true,
		"/v1/m/governance/approvals/{id}":                         true,
		"/v1/m/gitpublish":                                        true,
		"/v1/m/gitpublish/targets/{id}":                           true,
		"/v1/m/sessions/runsx":                                    false, // continues the prefix inside a segment
		"/v1/m/sessions/provider":                                 false,
		"/v1/m/sessions/channels":                                 false,
		"/v1/m/sessions":                                          false,
		"/v1/m/agenttools/detect":                                 false,
		"/v1/m/governance/policies":                               false,
		"/v1/m/gitpublishing":                                     false,
		"/v1/agents":                                              false,
		"/v1/m/sessions/workspaces/{ref}/files/raw":               true,
		"/v1/m/sessions/runs/":                                    true, // a trailing slash still sits under the prefix
		"/v1/m/finops/spend":                                      false,
		"/v1/m/sessions/provider-profiles":                        true,
		"/v1/m/sessions/provider-accounts":                        true,
		"/v1/m/agenttools/sign-in":                                true,
		"/v1/m/governance/approvals":                              true,
		"/v1/m/sessions/workspaces":                               true,
		"/v1/m/sessions/runs/{ref}/peers":                         true,
		"/v1/m/agenttools/model-servers/{kind}/start":             false,
		"/v1/m/agenttools/installs/{id}":                          true,
		"/v1/m/governance/approvals-archive":                      false,
		"/v1/m/sessions/usage/summary":                            true,
		"/v1/m/sessions/providers-and-profiles":                   false,
		"/v1/m/sessions/provider-accountsx/{ref}":                 false,
		"/v1/m/gitpublish/targets":                                true,
		"/v1/m/sessions/workspaces/{ref}/setup-command":           true,
		"/v1/m/sessions/provider-profiles/{ref}/launch-readiness": true,
	} {
		if got := IsStableModulePath(path); got != want {
			t.Errorf("IsStableModulePath(%q) = %v, want %v", path, got, want)
		}
	}
}

// stableModuleRoutes is a small module surface with both tiers, in the shape the registrar records.
func stableModuleRoutes() []moduleRoute {
	return []moduleRoute{
		{ns: "sessions", method: http.MethodGet, pattern: "/runs"},
		{ns: "sessions", method: http.MethodPost, pattern: "/runs"},
		{ns: "sessions", method: http.MethodGet, pattern: "/runs/{ref}"},
		{ns: "sessions", method: http.MethodGet, pattern: "/channels"},
		{ns: "gitpublish", method: http.MethodGet, pattern: "/"},
		{ns: "finops", method: http.MethodGet, pattern: "/spend"},
	}
}

func operationKeys(paths map[string]any) []string {
	var keys []string
	for path, item := range paths {
		for method := range item.(map[string]any) {
			keys = append(keys, strings.ToUpper(method)+" "+path)
		}
	}
	sort.Strings(keys)
	return keys
}

func TestPartitionModuleRoutesSplitsByTier(t *testing.T) {
	stable, beta := partitionModuleRoutes(stableModuleRoutes())
	if len(stable) != 4 || len(beta) != 2 {
		t.Fatalf("partition = %d stable, %d beta; want 4 and 2", len(stable), len(beta))
	}
	for _, r := range stable {
		if !IsStableModulePath(moduleSpecPath(r)) {
			t.Errorf("%s %s is in the stable half and its path is not promoted", r.method, moduleSpecPath(r))
		}
	}
	for _, r := range beta {
		if IsStableModulePath(moduleSpecPath(r)) {
			t.Errorf("%s %s is in the beta half and its path is promoted", r.method, moduleSpecPath(r))
		}
	}
}

func TestModuleDocumentCarriesEachOperationsOwnTier(t *testing.T) {
	doc := buildModuleOpenAPI(stableModuleRoutes())
	paths := doc["paths"].(map[string]any)
	for path, want := range map[string]string{
		"/v1/m/sessions/runs":       "stable",
		"/v1/m/sessions/runs/{ref}": "stable",
		"/v1/m/gitpublish":          "stable",
		"/v1/m/sessions/channels":   "beta",
		"/v1/m/finops/spend":        "beta",
	} {
		item, ok := paths[path].(map[string]any)
		if !ok {
			t.Fatalf("%s is not in the module document", path)
		}
		for method, raw := range item {
			if got := raw.(map[string]any)["x-stability"]; got != want {
				t.Errorf("%s %s x-stability = %v, want %s", method, path, got, want)
			}
		}
	}
}

func TestMergeStableModuleOperationsAddsOnlyThePromotedOnes(t *testing.T) {
	core := buildOpenAPI()
	corePaths := core["paths"].(map[string]any)
	before := len(corePaths)

	merged := mergeStableModuleOperations(core, stableModuleRoutes())
	paths := merged["paths"].(map[string]any)

	if len(corePaths) != before {
		t.Fatalf("the core document gained %d paths; the merge must copy, not edit", len(corePaths)-before)
	}
	for _, path := range []string{"/v1/m/sessions/runs", "/v1/m/sessions/runs/{ref}", "/v1/m/gitpublish"} {
		item, ok := paths[path].(map[string]any)
		if !ok {
			t.Fatalf("%s is not in the stable document", path)
		}
		for method, raw := range item {
			if got := raw.(map[string]any)["x-stability"]; got != "stable" {
				t.Errorf("%s %s x-stability = %v, want stable", method, path, got)
			}
		}
	}
	for _, path := range []string{"/v1/m/sessions/channels", "/v1/m/finops/spend"} {
		if _, ok := paths[path]; ok {
			t.Errorf("%s is beta and must not be in the stable document", path)
		}
	}
	if len(paths) != before+3 {
		t.Errorf("stable document has %d paths, want the core %d plus 3 promoted", len(paths), before)
	}
	// Everything the core held is still there, untouched.
	for path := range corePaths {
		if _, ok := paths[path]; !ok {
			t.Errorf("core path %s disappeared from the merged document", path)
		}
	}
	// No promoted route: the merge returns the core document itself.
	if same := mergeStableModuleOperations(core, []moduleRoute{{ns: "finops", method: http.MethodGet, pattern: "/spend"}}); len(same["paths"].(map[string]any)) != before {
		t.Error("a module with no promoted route changed the stable document")
	}
}

func TestBetaDocumentHoldsNoPromotedOperation(t *testing.T) {
	_, beta := partitionModuleRoutes(stableModuleRoutes())
	doc := buildModuleOpenAPI(beta)
	keys := operationKeys(doc["paths"].(map[string]any))
	want := []string{"GET /v1/m/finops/spend", "GET /v1/m/sessions/channels"}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Errorf("beta operations = %v, want %v", keys, want)
	}
}

// A promoted operation must not be published twice: the two documents together hold each module
// operation exactly once.
func TestStableAndBetaDocumentsPartitionTheModuleOperations(t *testing.T) {
	routes := stableModuleRoutes()
	all := operationKeys(buildModuleOpenAPI(routes)["paths"].(map[string]any))
	stable, beta := partitionModuleRoutes(routes)
	stableKeys := operationKeys(moduleOperationPaths(stable, StabilityStable))
	betaKeys := operationKeys(buildModuleOpenAPI(beta)["paths"].(map[string]any))
	union := append(append([]string{}, stableKeys...), betaKeys...)
	sort.Strings(union)
	if strings.Join(union, ",") != strings.Join(all, ",") {
		t.Errorf("stable %v + beta %v != all %v", stableKeys, betaKeys, all)
	}
	seen := map[string]bool{}
	for _, key := range union {
		if seen[key] {
			t.Errorf("%s is published in both documents", key)
		}
		seen[key] = true
	}
}

// The tier a document gives is the tier its operations carry (a deprecation entry still overrides it,
// held to the window of its own tier: stability.go).
func TestModuleOperationPathsStampTheTierTheyAreGiven(t *testing.T) {
	routes := []moduleRoute{{ns: "sessions", method: http.MethodGet, pattern: "/usage"}}
	paths := moduleOperationPaths(routes, StabilityStable)
	op := paths["/v1/m/sessions/usage"].(map[string]any)["get"].(map[string]any)
	if op["x-stability"] != "stable" {
		t.Fatalf("x-stability = %v, want stable", op["x-stability"])
	}
	if _, deprecated := op["deprecated"]; deprecated {
		t.Error("nothing is deprecated, and the operation says it is")
	}
}
