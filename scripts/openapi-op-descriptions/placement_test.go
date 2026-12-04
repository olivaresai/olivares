// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixtureEditionRoutes is core/api/edition_routes.go in miniature: one placed stable verb,
// one placed module route, the exact shared-provider route and one open route.
const fixtureEditionRoutes = `package api

var placedRoutes = []struct {
	prefix, methods, edition, capability, title string
}{
	{"/v1/agents", "PUT", license.EditionBusiness, "agents", "Agent management"},
	{"/v1/m/demo/things/{id}", "GET HEAD", license.EditionEngineer, "thing", "One thing"},
}

var sharedProviderCreate = struct {
	method, pattern, edition, capability, title string
}{http.MethodPost, "/v1/m/demo/accounts", license.EditionEngineer, "shared", "Shared"}

var openRoutes = []struct{ prefix, methods string }{
	{"/v1/m/paid/attestation", "GET HEAD"},
	{"/v1/m/demo/things/{id}/rotate", "POST"},
}

var communityUndescribed = []struct{ prefix, methods string }{
	{"/v1/m/demo/things/{id}/rotate", "POST"},
}
`

func TestPlacementReadsTheRouteGateTables(t *testing.T) {
	root := t.TempDir()
	if err := writeFiles(root, map[string]string{
		editionRoutesRel: fixtureEditionRoutes,
		moduleSpecsRel:   `[{"namespace":"demo","edition":"community"},{"namespace":"paid","edition":"business"}]`,
	}); err != nil {
		t.Fatal(err)
	}
	p, err := readPlacement(root)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]bool{
		"GET /v1/agents":                true,
		"PUT /v1/agents":                false,
		"GET /v1/m/demo/things":         true,
		"GET /v1/m/demo/things/{id}":    false,
		"DELETE /v1/m/demo/things/{id}": true,
		"POST /v1/m/demo/accounts":      false,
		"GET /v1/m/demo/accounts":       true,
		"GET /v1/m/paid/reports":        false,
		"GET /v1/m/paid/attestation":    true,
		// Open in the gate, served in Community only by its 501 stub.
		"POST /v1/m/demo/things/{id}/rotate": false,
	} {
		if got := p.community(key); got != want {
			t.Errorf("community(%s) = %v, want %v", key, got, want)
		}
	}

	// A table that is there but unreadable is CANNOT LOOK, never "nothing is placed".
	if err := writeFiles(root, map[string]string{editionRoutesRel: strings.Replace(fixtureEditionRoutes, "var openRoutes", "var renamed", 1)}); err != nil {
		t.Fatal(err)
	}
	if _, err := readPlacement(root); err == nil || !strings.Contains(err.Error(), "openRoutes") {
		t.Errorf("readPlacement without openRoutes = %v, want a refusal naming it", err)
	}
	if err := writeFiles(root, map[string]string{editionRoutesRel: strings.Replace(fixtureEditionRoutes, "var communityUndescribed", "var renamed", 1)}); err != nil {
		t.Fatal(err)
	}
	if _, err := readPlacement(root); err == nil || !strings.Contains(err.Error(), "communityUndescribed") {
		t.Errorf("readPlacement without communityUndescribed = %v, want a refusal naming it", err)
	}
}

// writePlacedFixture is the self-test tree plus placement: GET /v1/m/demo/things/{id} and
// PUT /v1/agents are placed above Community, so the Community documents leave them out.
func writePlacedFixture(t *testing.T, root string) {
	t.Helper()
	if err := writeFixture(root); err != nil {
		t.Fatal(err)
	}
	if err := writeFiles(root, map[string]string{
		editionRoutesRel: fixtureEditionRoutes,
		moduleSpecsRel:   `[{"namespace":"demo","edition":"community"}]`,
		catalogRel:       fixtureCatalog + "PUT\t/v1/agents\tReplaces the agents of the resolved tenant.\n",
	}); err != nil {
		t.Fatal(err)
	}
}

// dropOperation removes one operation from a committed document, as the Community build's
// dump leaves it out.
func dropOperation(t *testing.T, root, rel, method, path string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	paths := doc["paths"].(map[string]any)
	item := paths[path].(map[string]any)
	delete(item, method)
	if len(item) == 0 {
		delete(paths, path)
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, rel), out, 0o644); err != nil {
		t.Fatal(err)
	}
}

// The committed documents leave the placed operations out, and the gate writes the same
// tables whether it runs before the documents are dumped (they still carry them) or after.
func TestThePlacedOperationsStayDescribedOutsideTheCommunityDocuments(t *testing.T) {
	root := t.TempDir()
	writePlacedFixture(t, root)
	if rc, errw := runGate(root, true); rc != exitClean {
		t.Fatalf("-write over the documents that still carry the placed route = %d, want 0:\n%s", rc, errw)
	}
	before, _ := readTable(t, root, generatedRel)

	dropOperation(t, root, betaSpecRel, "get", "/v1/m/demo/things/{id}")
	if rc, errw := runGate(root, false); rc != exitClean {
		t.Fatalf("check over the Community documents = %d, want 0:\n%s", rc, errw)
	}
	if rc, errw := runGate(root, true); rc != exitClean {
		t.Fatalf("-write over the Community documents = %d, want 0:\n%s", rc, errw)
	}
	after, table := readTable(t, root, generatedRel)
	if after != before {
		t.Errorf("%s depends on whether the documents were dumped first", generatedRel)
	}
	for _, key := range []string{"GET /v1/m/demo/things/{id}", "PUT /v1/agents"} {
		if table[key] == "" {
			t.Errorf("%s lost the description of the placed %s", generatedRel, key)
		}
	}
}

// A Community operation missing from the document is still a stale document.
func TestACommunityOperationMissingFromTheDocumentCannotLook(t *testing.T) {
	root := t.TempDir()
	writePlacedFixture(t, root)
	if rc, errw := runGate(root, true); rc != exitClean {
		t.Fatalf("-write = %d, want 0:\n%s", rc, errw)
	}
	dropOperation(t, root, betaSpecRel, "get", "/v1/m/demo/things")
	rc, errw := runGate(root, false)
	if rc != exitCannotSee || !strings.Contains(errw, "GET /v1/m/demo/things") {
		t.Errorf("check = %d, want %d naming GET /v1/m/demo/things:\n%s", rc, exitCannotSee, errw)
	}
}
