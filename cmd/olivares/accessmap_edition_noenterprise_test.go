// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The access map is Olivares AI Engineer (EDITIONS.md M1, M2) and the Community export
// withholds its package. The Community build holds its
// namespace only, so a signed-in request under /v1/m/accessmap answers 403
// edition_required naming Engineer on every verb and path, never a graph, 404 or 405.
func TestCommunityRefusesTheAccessMapOnEveryVerb(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, path := range []string{"/v1/m/accessmap/graph", "/v1/m/accessmap/attack-paths/summary", "/v1/m/accessmap/no-such-read"} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			code, raw := h.req(method, path, h.adminToken, h.tenantA, nil)
			if code != http.StatusForbidden {
				t.Errorf("%s %s in Community = %d %s; want 403 edition_required", method, path, code, raw)
				continue
			}
			if method == http.MethodHead {
				continue
			}
			var refusal routeRefusal
			_ = json.Unmarshal(raw, &refusal)
			if refusal.Error.Code != "edition_required" || refusal.Error.Edition != "engineer" ||
				refusal.Error.Capability != "accessmap" || refusal.Error.Message != "The access map is part of Olivares AI Engineer." {
				t.Errorf("%s %s in Community = %s; want edition_required, edition engineer, capability accessmap", method, path, raw)
			}
		}
	}
}

// The Community document publishes no operation of the access map: the build holds its
// namespace only, and the descriptions of its operations are in the licensed table. The
// licensed build publishes them and explains each answer
// (accessmap_openapi_licensed_test.go).
func TestCommunityDocumentHoldsNoAccessMapOperation(t *testing.T) {
	doc, err := moduleOpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var published struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(encoded, &published); err != nil {
		t.Fatal(err)
	}
	sessions := 0
	for path := range published.Paths {
		if strings.HasPrefix(path, "/v1/m/sessions/") {
			sessions++
		}
		if path == "/v1/m/accessmap" || strings.HasPrefix(path, "/v1/m/accessmap/") {
			t.Errorf("the Community document publishes %s, an operation of the access map, which this build does not serve", path)
		}
	}
	if sessions == 0 {
		t.Fatalf("the Community document publishes no sessions operation (%d paths in all), so its lack of access map operations proves nothing", len(published.Paths))
	}
}
