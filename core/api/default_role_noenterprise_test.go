// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

// GET /v1/members/default-role answers the organization's default role to its
// administrators (viewer until one is chosen) and refuses everyone else. Choosing it
// is Business, as the organization's identity provider and directory it applies to
// are: the write answers edition_required naming sso, and nothing changes.
func TestDefaultRoleReadsForAdministratorsAndItsWriteIsBusiness(t *testing.T) {
	h := newHarness(t)
	root := h.elevatedAdmin()
	tenant := h.createOrg(root, "acme")
	h.onboardPassword(root, tenant, "boss@acme.test", auth.RoleAdmin, "bosspass1234")
	h.onboardPassword(root, tenant, "vic@acme.test", auth.RoleViewer, "vicpass12345")
	admin := h.login("boss@acme.test", "bosspass1234")
	viewer := h.login("vic@acme.test", "vicpass12345")

	r := h.do("GET", "/v1/members/default-role", admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK || r.body["role"] != auth.RoleViewer {
		t.Fatalf("admin GET default-role = %d %s, want 200 viewer", r.code, r.raw)
	}
	choices, _ := r.body["choices"].([]any)
	if len(choices) == 0 {
		t.Fatalf("GET default-role lists no choices: %s", r.raw)
	}
	for _, c := range choices {
		if c == auth.RoleOwner {
			t.Fatalf("owner offered as a default role: %s", r.raw)
		}
	}
	if r := h.do("GET", "/v1/members/default-role", viewer, nil, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("viewer GET default-role = %d %s, want 403", r.code, r.raw)
	}
	w := h.do("PUT", "/v1/members/default-role", admin, map[string]any{"role": auth.RoleEditor}, tenantHdr(tenant))
	body, _ := w.body["error"].(map[string]any)
	if w.code != http.StatusForbidden || body["code"] != "edition_required" || body["edition"] != license.EditionBusiness || body["capability"] != "sso" {
		t.Fatalf("PUT default-role = %d %s, want 403 edition_required naming business and sso", w.code, w.raw)
	}
	if r := h.do("GET", "/v1/members/default-role", admin, nil, tenantHdr(tenant)); r.body["role"] != auth.RoleViewer {
		t.Fatalf("the refused write changed the default role: %s", r.raw)
	}
}
