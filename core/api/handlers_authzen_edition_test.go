// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

func TestAuthZenSearchEditions(t *testing.T) {
	newAuthZenEditionHarness := func(t *testing.T, edition string) (*harness, string, string, string) {
		t.Helper()
		h := newHarnessOpts(t, func(o *api.Options) {
			o.EditionRouteGate = func(method, pattern string) error {
				return api.EditionRouteRefusal(edition, method, pattern)
			}
			o.GrantEdition = func() string { return edition }
		})
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "acme")
		userID, _ := h.authzMember(admin, "ed@acme.io", "editorpass1", auth.RoleEditor, tenant)
		return h, admin, tenant.String(), userID
	}

	assertEditionRefusal := func(t *testing.T, label string, r resp, wantEdition, wantCapability string) {
		t.Helper()
		if r.code != http.StatusForbidden {
			t.Fatalf("%s: status = %d %s, want 403", label, r.code, r.raw)
		}
		errObj, _ := r.body["error"].(map[string]any)
		if errObj["code"] != "edition_required" || errObj["edition"] != wantEdition {
			t.Fatalf("%s: error = %v, want edition_required naming %s", label, errObj, wantEdition)
		}
		if wantCapability != "" && errObj["capability"] != wantCapability {
			t.Fatalf("%s: capability = %v, want %s", label, errObj["capability"], wantCapability)
		}
	}

	for _, edition := range []string{license.EditionCommunity, license.EditionEngineer, license.EditionBusiness} {
		t.Run(edition, func(t *testing.T) {
			h, admin, tenant, userID := newAuthZenEditionHarness(t, edition)
			hdr := map[string]string{"X-Olivares-Tenant": tenant}

			// Single and batch evaluations stay open in every edition (R1, R3, V10).
			evalBody := map[string]any{
				"subject":  map[string]any{"type": "user", "id": userID},
				"action":   map[string]any{"name": "agent:read"},
				"resource": map[string]any{"type": "agent"},
			}
			if r := h.do("POST", "/access/v1/evaluation", admin, evalBody, hdr); r.code != http.StatusOK {
				t.Fatalf("evaluation at %s = %d %s, want 200", edition, r.code, r.raw)
			}
			if r := h.do("POST", "/access/v1/evaluations", admin, map[string]any{"evaluations": []any{evalBody}}, hdr); r.code != http.StatusOK {
				t.Fatalf("evaluations at %s = %d %s, want 200", edition, r.code, r.raw)
			}

			// Subject reverse search is Business (R23, M6, M5).
			subjBody := map[string]any{
				"action":   map[string]any{"name": "agent:read"},
				"resource": map[string]any{"type": "agent"},
			}
			rSubj := h.do("POST", "/access/v1/search/subject", admin, subjBody, hdr)
			if license.EditionCovers(edition, license.EditionBusiness) {
				if rSubj.code != http.StatusOK {
					t.Fatalf("search/subject at %s = %d %s, want 200", edition, rSubj.code, rSubj.raw)
				}
			} else {
				assertEditionRefusal(t, "search/subject", rSubj, license.EditionBusiness, "")
			}

			// Resource and action reverse search: Engineer for user (M6), Business for non-human (M5).
			for _, tc := range []struct {
				name, path, subjType, minEdition string
				body                             map[string]any
			}{
				{
					name: "search/resource user", path: "/access/v1/search/resource",
					subjType: "user", minEdition: license.EditionEngineer,
					body: map[string]any{
						"subject":  map[string]any{"type": "user", "id": userID},
						"action":   map[string]any{"name": "agent:read"},
						"resource": map[string]any{"type": "agent"},
					},
				},
				{
					name: "search/action user", path: "/access/v1/search/action",
					subjType: "user", minEdition: license.EditionEngineer,
					body: map[string]any{
						"subject":  map[string]any{"type": "user", "id": userID},
						"resource": map[string]any{"type": "agent"},
					},
				},
				{
					name: "search/resource token", path: "/access/v1/search/resource",
					subjType: "token", minEdition: license.EditionBusiness,
					body: map[string]any{
						"subject":  map[string]any{"type": "token", "id": "tok-1"},
						"action":   map[string]any{"name": "agent:read"},
						"resource": map[string]any{"type": "agent"},
					},
				},
				{
					name: "search/action token", path: "/access/v1/search/action",
					subjType: "token", minEdition: license.EditionBusiness,
					body: map[string]any{
						"subject":  map[string]any{"type": "token", "id": "tok-1"},
						"resource": map[string]any{"type": "agent"},
					},
				},
			} {
				r := h.do("POST", tc.path, admin, tc.body, hdr)
				if license.EditionCovers(edition, tc.minEdition) {
					if r.code != http.StatusOK {
						t.Fatalf("%s at %s = %d %s, want 200", tc.name, edition, r.code, r.raw)
					}
				} else {
					assertEditionRefusal(t, tc.name, r, tc.minEdition, "reach-read")
				}
			}
		})
	}

	t.Run("preserves license_not_activated state", func(t *testing.T) {
		h := newHarnessOpts(t, func(o *api.Options) {
			o.EditionRouteGate = func(method, pattern string) error {
				if err := api.EditionRouteRefusal(license.EditionCommunity, method, pattern); err != nil {
					return fmt.Errorf("%w: %w", license.ErrNotActivated, err)
				}
				return nil
			}
		})
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "acme")
		r := h.do("POST", "/access/v1/search/subject", admin, map[string]any{
			"action":   map[string]any{"name": "agent:read"},
			"resource": map[string]any{"type": "agent"},
		}, tenantHdr(tenant))
		errObj, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || errObj["code"] != "license_not_activated" || errObj["edition"] != license.EditionBusiness {
			t.Fatalf("unactivated search/subject = %d %s, want 403 license_not_activated naming business", r.code, r.raw)
		}
	})
}
