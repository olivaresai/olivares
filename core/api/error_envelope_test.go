// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"testing"
)

// TestStableOpenAPIMatchesUnchangedSnapshot holds the core half of web/openapi/openapi.json to the
// Community projection of the document this package builds. The snapshot also carries the module operations published as
// stable (stable_module_operations.go); they come from the modules, which this package cannot
// import, so they are set aside here and held by cmd/olivares's
// TestStableOpenAPIMatchesCommittedSnapshot.
func TestStableOpenAPIMatchesUnchangedSnapshot(t *testing.T) {
	raw, err := os.ReadFile("../../web/openapi/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	paths, _ := want["paths"].(map[string]any)
	for path := range paths {
		if IsStableModulePath(path) {
			delete(paths, path)
		}
	}
	// The committed snapshot is the Community document, as `olivares openapi` prints it, so its
	// core half is the Community projection of the core document. Both sides go through the
	// same decoder, so the comparison is of the documents and not of how a number or a key is
	// spelled.
	built, err := json.Marshal(CommunityOpenAPI(OpenAPIDocument()))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(built, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("the core half of the stable OpenAPI differs from the published snapshot")
	}
}

func TestBetaErrorSchemaMatchesStableEnvelope(t *testing.T) {
	stable := OpenAPIDocument()["components"].(map[string]any)["schemas"].(map[string]any)["Error"]
	beta := buildModuleOpenAPI([]moduleRoute{{ns: "demo", method: http.MethodGet, pattern: "/things"}})
	got := beta["components"].(map[string]any)["schemas"].(map[string]any)["Error"]
	if !reflect.DeepEqual(got, stable) {
		t.Errorf("beta error schema = %#v; want stable schema %#v", got, stable)
	}
}
