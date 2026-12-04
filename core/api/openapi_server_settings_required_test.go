// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"reflect"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas"
)

// The server address (GET and PUT /v1/server/address, PUT /v1/server/port) and the security
// posture (GET /v1/security/posture) are published as their handlers write them: at every level,
// each field the Go type always sends is required, so the console's generated types read it with
// no guard, and a field the type stops sending fails here.
func TestOpenAPIServerAddressAndPostureRequireWhatTheHandlersAlwaysWrite(t *testing.T) {
	doc := OpenAPIDocument()
	schemas := docAt(doc, "components", "schemas")
	posture := docAt(doc, "paths", "/v1/security/posture", "get", "responses", "200", "content", "application/json", "schema")
	for _, c := range []struct {
		name      string
		published any
		derived   map[string]any
	}{
		{"ServerAddress", docAt(schemas, "ServerAddress"), oas.SchemaFor[ServerAddress]()},
		{"the security posture", posture, oas.SchemaFor[securityPosture]()},
	} {
		got, want := schemaRequiredAt(c.published, ""), schemaRequiredAt(c.derived, "")
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s requires %v; the handler always writes %v", c.name, got, want)
		}
	}
}

// docAt walks a decoded document by keys; a missing key gives nil.
func docAt(v any, keys ...string) any {
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

// schemaRequiredAt maps each object of a schema (by its path of properties, list rows and nullable
// alternatives) to its sorted required names.
func schemaRequiredAt(v any, path string) map[string][]string {
	out := map[string][]string{}
	s, _ := v.(map[string]any)
	if s == nil {
		return out
	}
	if names := schemaRequiredNames(s["required"]); len(names) > 0 {
		out[path] = names
	}
	if props, ok := s["properties"].(map[string]any); ok {
		for name, p := range props {
			for k, r := range schemaRequiredAt(p, path+"."+name) {
				out[k] = r
			}
		}
	}
	if alts, ok := s["anyOf"].([]any); ok {
		for _, a := range alts {
			for k, r := range schemaRequiredAt(a, path) {
				out[k] = r
			}
		}
	}
	for k, r := range schemaRequiredAt(s["items"], path+"[]") {
		out[k] = r
	}
	return out
}

func schemaRequiredNames(list any) []string {
	var names []string
	switch list := list.(type) {
	case []string:
		names = append(names, list...)
	case []any:
		for _, n := range list {
			if s, ok := n.(string); ok {
				names = append(names, s)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
