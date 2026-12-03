// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// Community has no organization keys (EDITIONS P1, P5), on the real engine and through the
// routes: adding one answers 403 edition_required naming Olivares AI Engineer and stores
// nothing, every key a person adds is their own, and sharing a key is refused the same way.
func TestCommunityRefusesAnOrganizationKey(t *testing.T) {
	// This test binary runs without an edition gate (edition_minimum_noenterprise_test.go):
	// the Community build's own gate answers here, as the engine binds it.
	saved := thisEdition.routeGate
	thisEdition.routeGate = editionPortsForBuild().routeGate
	t.Cleanup(func() { thisEdition.routeGate = saved })
	if thisEdition.routeGate == nil {
		t.Fatal("the Community build has no route gate")
	}
	d := newDepartmentEngine(t)
	refused := d.s.do("POST", "/v1/m/sessions/providers", map[string]any{
		"kind": "anthropic", "display_name": "Org key", "api_key": "sk-ant-fixture-0123456789", "organization": true,
	}, http.StatusForbidden)
	if body, _ := refused["error"].(map[string]any); body["code"] != "edition_required" || body["edition"] != license.EditionEngineer {
		t.Fatalf("an organization key on Community = %v, want edition_required naming Engineer", refused)
	}
	listed := d.s.do("GET", "/v1/m/sessions/providers", nil, http.StatusOK)
	if items, _ := listed["items"].([]any); len(items) != 0 {
		t.Fatalf("the refused organization key was stored: %v", listed)
	}
	own := d.s.do("POST", "/v1/m/sessions/providers", map[string]any{
		"kind": "anthropic", "display_name": "Administrator's own", "api_key": "sk-ant-fixture-0123456789",
	}, http.StatusCreated)
	if own["own"] != true {
		t.Fatalf("a key added on Community = %v, want its adder's own", own)
	}
	shared := d.s.do("PATCH", "/v1/m/sessions/providers/"+own["provider_ref"].(string), map[string]any{"shared": true}, http.StatusForbidden)
	if body, _ := shared["error"].(map[string]any); body["code"] != "edition_required" || !strings.Contains(body["edition"].(string), license.EditionEngineer) {
		t.Fatalf("sharing a key on Community = %v, want edition_required naming Engineer", shared)
	}
}
