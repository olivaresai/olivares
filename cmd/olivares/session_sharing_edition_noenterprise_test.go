// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Sharing a session with named guests, and a folder by link, is Olivares AI Business (EDITIONS
// K4, key `ent:session-sharing`). In the Community build every route the Business build serves
// for it answers 403 edition_required naming Business with that key, never the router's 404, and
// nothing is read or shared.
func TestCommunityRefusesSessionSharing(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	const session, folder = "Session sharing is part of Olivares AI Business.", "Sharing a folder by link is part of Olivares AI Business."
	for _, c := range []struct{ method, path, message string }{
		{"POST", "/v1/m/sessions/runs/r1/shares", session},
		{"GET", "/v1/m/sessions/runs/r1/shares", session},
		{"POST", "/v1/m/sessions/runs/r1/shares/s1/revoke", session},
		{"POST", "/v1/m/sessions/runs/r1/shares/s1/proposals/p1/decision", session},
		{"GET", "/v1/m/sessions/shares/s1", session},
		{"POST", "/v1/m/sessions/shares/s1/proposals", session},
		{"POST", "/v1/m/sessions/workspaces/w1/shares", folder},
		{"GET", "/v1/m/sessions/workspaces/w1/shares", folder},
		{"DELETE", "/v1/m/sessions/workspaces/w1/shares/x1", folder},
		{"GET", "/v1/m/sessions/share-links/policy", folder},
		{"PUT", "/v1/m/sessions/share-links/policy", folder},
	} {
		var body any
		if c.method == "POST" || c.method == "PUT" {
			body = map[string]any{}
		}
		code, raw := h.req(c.method, c.path, h.adminToken, h.tenantA, body)
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "business" ||
			refusal.Error.Capability != "session-sharing" || refusal.Error.Message != c.message {
			t.Errorf("%s %s in Community = %d %s; want 403 edition_required, edition business, capability session-sharing, %q", c.method, c.path, code, raw, c.message)
		}
	}
}

// A share link is opened by people who hold no account. In the Community build GET and HEAD of a
// link, with or without a path inside it, answer 403 edition_required naming Business before any
// sign-in, and every other request reaches the engine's router.
func TestCommunityRefusesAShareLink(t *testing.T) {
	reached := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { reached++; w.WriteHeader(http.StatusTeapot) })
	// The build's own HTTP surface in front of the engine's router, as `olivares serve` mounts it.
	handler := thisEdition.routes(next, nil, discardLog())
	for _, c := range []struct{ method, path string }{
		{"GET", "/v1/shares/abc"}, {"HEAD", "/v1/shares/abc"}, {"GET", "/v1/shares/abc/notes/today.md"},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s in Community = %d; want 403", c.method, c.path, rec.Code)
		}
		if c.method == "GET" {
			var refusal routeRefusal
			if err := json.Unmarshal(rec.Body.Bytes(), &refusal); err != nil || refusal.Error.Code != "edition_required" ||
				refusal.Error.Edition != "business" || refusal.Error.Capability != "session-sharing" ||
				refusal.Error.Message != "Sharing a folder by link is part of Olivares AI Business." {
				t.Fatalf("%s %s in Community answered %s; want edition_required naming Business", c.method, c.path, rec.Body.String())
			}
		}
	}
	if reached != 0 {
		t.Fatalf("a share link reached the router %d times; want none", reached)
	}
	for _, c := range []struct{ method, path string }{{"POST", "/v1/shares/abc"}, {"GET", "/v1/sharesx"}, {"GET", "/v1/health"}} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != http.StatusTeapot {
			t.Errorf("%s %s = %d; want it to reach the router", c.method, c.path, rec.Code)
		}
	}
}
