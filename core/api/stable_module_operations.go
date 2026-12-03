// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"strings"
)

// Stable module operations.
//
// The module routes under /v1/m/<namespace>/ were published only in the beta document. Now
// the operations the product's core journeys use are STABLE: they are held to the same contract
// as the core engine paths (breaking-change-free within /v1, the 24-month deprecation window,
// the Error envelope) and they are published in the stable document, web/openapi/openapi.json,
// and in no other. This table is the one place that says which module operations those are. It
// is a list of path prefixes, so a module that adds a route under a promoted prefix publishes it
// as stable, and the stable contract grows with the module and is not copied by hand:
//
//   - the stable document (StableOpenAPIDocument) is the core document plus the module routes
//     under these prefixes, each reflected exactly as the beta document reflects it and stamped
//     x-stability: stable;
//   - the beta document (BetaOpenAPIDocument) holds every other module route and none of these;
//   - ModuleOpenAPIDocument holds all of them, each with its own tier, for the tools that have to
//     see every module operation (the permission census, the route census).
//
// A promotion is a one-way door. Taking a prefix off this table moves its operations back to the
// beta document, which the stability policy treats as a breaking change for the integrators who
// were promised stable ones; do it only through a deprecation entry (routeDeprecations).
//
// Matching is on a path-segment boundary: "/v1/m/sessions/providers" covers
// "/v1/m/sessions/providers" and "/v1/m/sessions/providers/{ref}" and does not cover
// "/v1/m/sessions/provider-accounts".
var stableModulePathPrefixes = []string{
	"/v1/m/sessions/runs",
	"/v1/m/sessions/workspaces",
	"/v1/m/sessions/provider-profiles",
	"/v1/m/sessions/provider-accounts",
	"/v1/m/sessions/providers",
	"/v1/m/sessions/provider-presets",
	"/v1/m/sessions/usage",
	"/v1/m/agenttools/installs",
	"/v1/m/agenttools/sign-in",
	"/v1/m/governance/approvals",
	"/v1/m/gitpublish",
}

// StableModulePathPrefixes returns the path prefixes whose module operations are stable, in
// table order. It is a copy: the table is not for callers to edit.
func StableModulePathPrefixes() []string {
	return append([]string(nil), stableModulePathPrefixes...)
}

// IsStableModulePath reports whether a spec path ("/v1/m/<ns>/...", no trailing slash) is a
// module operation published as stable.
func IsStableModulePath(path string) bool {
	for _, prefix := range stableModulePathPrefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// moduleRouteTier is the tier a module route is published at.
func moduleRouteTier(r moduleRoute) StabilityTier {
	if IsStableModulePath(moduleSpecPath(r)) {
		return StabilityStable
	}
	return StabilityBeta
}

// partitionModuleRoutes splits routes by the tier they are published at, keeping their order.
func partitionModuleRoutes(routes []moduleRoute) (stable, beta []moduleRoute) {
	for _, r := range routes {
		if moduleRouteTier(r) == StabilityStable {
			stable = append(stable, r)
		} else {
			beta = append(beta, r)
		}
	}
	return stable, beta
}

// StableOpenAPIDocument returns the STABLE OpenAPI 3.1 document: the core contract
// (OpenAPIDocument) plus the module operations published as stable (see
// stableModulePathPrefixes), reflected from the routes the given modules register. It is the
// document `olivares openapi` dumps for web/openapi/openapi.json and the one the engine serves at
// GET /openapi.json. With no module registered it is the core document.
func StableOpenAPIDocument(modules []Module) map[string]any {
	return mergeStableModuleOperations(buildOpenAPI(), collectModuleRoutes(modules))
}

// mergeStableModuleOperations returns doc with the stable module operations among routes added
// to its paths. It copies the two maps it changes, so a document that is already served is never
// modified under its readers.
func mergeStableModuleOperations(doc map[string]any, routes []moduleRoute) map[string]any {
	stable, _ := partitionModuleRoutes(routes)
	if len(stable) == 0 {
		return doc
	}
	corePaths, _ := doc["paths"].(map[string]any)
	paths := make(map[string]any, len(corePaths)+len(stable))
	for path, item := range corePaths {
		paths[path] = item
	}
	for path, item := range moduleOperationPaths(stable, StabilityStable) {
		paths[path] = item
	}
	out := make(map[string]any, len(doc))
	for k, v := range doc {
		out[k] = v
	}
	out["paths"] = paths
	return out
}

// BetaOpenAPIDocument returns the BETA OpenAPI 3.1 document: every module route that is not
// stable. It is the document `olivares openapi --beta` dumps for web/openapi/openapi.beta.json and
// the one the engine serves at GET /openapi.beta.json.
func BetaOpenAPIDocument(modules []Module) map[string]any {
	_, beta := partitionModuleRoutes(collectModuleRoutes(modules))
	return buildModuleOpenAPI(beta)
}
