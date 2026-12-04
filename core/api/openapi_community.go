// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"maps"
	"strings"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/modulespec"
)

// THE COMMUNITY DOCUMENTS. The published Community API documents (web/openapi), the web
// client and the SDKs generated from them describe only what Olivares AI Community serves.
// The two documents this package builds reflect every route the binary registers, and a
// Community binary still registers routes whose capability is placed in a higher edition:
// the route gate refuses them (403 edition_required, EDITIONS 3.15), or the Community build
// has nothing behind them and answers 501 (communityUndescribed). CommunityOpenAPI is
// the projection the Community build publishes; the licensed build publishes the documents
// whole.

// CommunityUndescribedRow returns the prefix of the communityUndescribed row that covers the
// operation method pattern (pattern as the router registers it): a route the gate lets through
// that the Community build answers only with its refusal stub (501, or 403 edition_required).
// The console's paid-caller census reads it, so a shipped caller of one is counted. An
// operation in communityKept is reported as not covered even when a row's prefix spans it: a
// Community build still serves and describes it, so «We do not break users» holds.
func CommunityUndescribedRow(method, pattern string) (prefix string, ok bool) {
	method = strings.ToUpper(method)
	if communityKept[communityRoute{method, pattern}] {
		return "", false
	}
	for _, r := range communityUndescribed {
		if routeRowCovers(r.prefix, r.methods, method, pattern) {
			return r.prefix, true
		}
	}
	return "", false
}

// communityRoute names one operation by its method and router pattern.
type communityRoute struct{ method, pattern string }

// communityKept names the operations the Community document still describes even though a
// communityUndescribed row's prefix covers them. The releaseRequireSSO operation (DELETE
// /v1/console/sso/require-sso) stays described in Community: on a build that once ran SSO,
// turning deployment-wide require-SSO off is the one way out, and «We do not break users»
// keeps that way open after the SSO configuration surface is dropped in Community.
var communityKept = map[communityRoute]bool{
	{"DELETE", "/v1/console/sso/require-sso"}: true,
}

// CommunityPublishes reports whether the Community documents describe the operation
// method pattern (pattern as the router registers it, /v1 included). It reads the tables
// the route gate reads, never a copy of them:
//   - communityUndescribed are not described: the Community build answers them only with
//     its 501 stub;
//   - openRoutes are described: every edition serves them;
//   - the exact shared-provider route and a placedRoutes row place the verbs they name;
//   - a module placed above Community in modules.json is not described at all. The reads it
//     keeps open below its edition (reads_below) exist so that what a person stored there
//     stays readable after a downgrade; they are not a Community capability.
func CommunityPublishes(method, pattern string) bool {
	method = strings.ToUpper(method)
	if _, undescribed := CommunityUndescribedRow(method, pattern); undescribed {
		return false
	}
	for _, r := range openRoutes {
		if routeRowCovers(r.prefix, r.methods, method, pattern) {
			return true
		}
	}
	if method == sharedProviderCreate.method && pattern == sharedProviderCreate.pattern {
		return sharedProviderCreate.edition == license.EditionCommunity
	}
	for _, r := range placedRoutes {
		if routeRowCovers(r.prefix, r.methods, method, pattern) {
			return r.edition == license.EditionCommunity
		}
	}
	if rest, ok := strings.CutPrefix(pattern, "/v1/m/"); ok {
		namespace, _, _ := strings.Cut(rest, "/")
		if edition, placed := moduleEditions[namespace]; placed && edition != license.EditionCommunity {
			return false
		}
	}
	return true
}

// moduleEditions is the edition modules.json places each module namespace in.
var moduleEditions = func() map[string]string {
	editions := map[string]string{}
	for _, spec := range modulespec.All() {
		editions[spec.Namespace] = spec.Edition
	}
	return editions
}()

// CommunityOpenAPI returns doc without the operations CommunityPublishes refuses, without a
// path left with no operation, and without a component schema that only those operations
// reached. doc itself is not changed: the result shares the kept operations with it.
func CommunityOpenAPI(doc map[string]any) map[string]any {
	paths, _ := doc["paths"].(map[string]any)
	kept := make(map[string]any, len(paths))
	for path, raw := range paths {
		item, ok := raw.(map[string]any)
		if !ok {
			kept[path] = raw
			continue
		}
		out := make(map[string]any, len(item))
		operations := 0
		for key, value := range item {
			if operationMethods[strings.ToUpper(key)] {
				if !CommunityPublishes(key, path) {
					continue
				}
				// A licensed view can extend a shared response. Publish the base
				// response in Community without changing the whole document.
				if op, ok := value.(map[string]any); ok {
					if base, ok := op["x-olivares-community-responses"].(map[string]any); ok {
						clone := maps.Clone(op)
						delete(clone, "x-olivares-community-responses")
						full, _ := op["responses"].(map[string]any)
						responses := make(map[string]any, len(full))
						maps.Copy(responses, full)
						maps.Copy(responses, base)
						clone["responses"] = responses
						value = clone
					}
				}
				operations++
			}
			out[key] = value
		}
		if operations > 0 {
			kept[path] = out
		}
	}
	result := make(map[string]any, len(doc))
	for key, value := range doc {
		result[key] = value
	}
	result["paths"] = kept
	if components, ok := doc["components"].(map[string]any); ok {
		if schemas, ok := components["schemas"].(map[string]any); ok {
			before, after := reachableSchemas(paths, schemas), reachableSchemas(kept, schemas)
			pruned := make(map[string]any, len(schemas))
			for name, schema := range schemas {
				if !before[name] || after[name] {
					pruned[name] = schema
				}
			}
			copied := make(map[string]any, len(components))
			for key, value := range components {
				copied[key] = value
			}
			copied["schemas"] = pruned
			result["components"] = copied
		}
	}
	return result
}

// reachableSchemas names the component schemas paths reach through $ref, transitively. It
// walks the JSON form, so a builder's typed slice or map hides no reference.
func reachableSchemas(paths map[string]any, schemas map[string]any) map[string]bool {
	const prefix = "#/components/schemas/"
	seen := map[string]bool{}
	var root, defs any
	if err := roundTrip(paths, &root); err != nil {
		return everySchema(schemas)
	}
	if err := roundTrip(schemas, &defs); err != nil {
		return everySchema(schemas)
	}
	named, _ := defs.(map[string]any)
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			for key, value := range t {
				if ref, ok := value.(string); ok && key == "$ref" && strings.HasPrefix(ref, prefix) {
					name := strings.TrimPrefix(ref, prefix)
					if !seen[name] {
						seen[name] = true
						walk(named[name])
					}
					continue
				}
				walk(value)
			}
		case []any:
			for _, value := range t {
				walk(value)
			}
		}
	}
	walk(root)
	return seen
}

// everySchema counts every schema as reached: a document that cannot be read as JSON loses
// none.
func everySchema(schemas map[string]any) map[string]bool {
	all := make(map[string]bool, len(schemas))
	for name := range schemas {
		all[name] = true
	}
	return all
}

func roundTrip(in, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
