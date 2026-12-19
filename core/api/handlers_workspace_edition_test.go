// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestDepartmentsAndConfinedMembershipsEditionGate(t *testing.T) {
	edition := license.EditionCommunity
	h := newHarnessOpts(t, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(edition, method, pattern)
		}
	})
	admin := h.adminLogin()
	h.elevate(admin)
	tenant := h.createOrg(admin, "dept-edition")
	hdr := tenantHdr(tenant)

	wantBusinessDepartments := func(step string, r resp) {
		t.Helper()
		errObj, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || errObj["code"] != "edition_required" ||
			errObj["edition"] != license.EditionBusiness || errObj["capability"] != "departments" {
			t.Fatalf("%s = %d %s; want 403 edition_required naming business/departments", step, r.code, r.raw)
		}
	}

	// Default workspace stays editable in Community (V6).
	wsList := h.do(http.MethodGet, "/v1/workspaces", admin, nil, hdr)
	if wsList.code != http.StatusOK {
		t.Fatalf("list workspaces = %d %s", wsList.code, wsList.raw)
	}
	items, _ := wsList.body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("want 1 default workspace, got %v", items)
	}
	defaultWS := items[0].(map[string]any)["id"].(string)
	if r := h.do(http.MethodPatch, "/v1/workspaces/"+defaultWS, admin, map[string]any{"name": "Default Renamed"}, hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH default workspace in Community = %d %s; want 200", r.code, r.raw)
	}

	// POST /v1/workspaces (root department) is refused below Business.
	for _, ed := range []string{license.EditionCommunity, license.EditionEngineer} {
		edition = ed
		r := h.do(http.MethodPost, "/v1/workspaces", admin, map[string]any{"name": "Finance", "slug": "finance"}, hdr)
		wantBusinessDepartments("POST /v1/workspaces at "+ed, r)
	}

	// Active Business permits creating a department.
	edition = license.EditionBusiness
	created := h.do(http.MethodPost, "/v1/workspaces", admin, map[string]any{"name": "Finance", "slug": "finance"}, hdr)
	if created.code != http.StatusCreated {
		t.Fatalf("POST /v1/workspaces at business = %d %s; want 201", created.code, created.raw)
	}
	deptID, _ := created.body["id"].(string)

	// Below Business, mutating or reactivating a non-default department is refused;
	// pure archiving (status: inactive) stays open under Rule 2.5.
	for _, ed := range []string{license.EditionCommunity, license.EditionEngineer} {
		edition = ed
		wantBusinessDepartments("PATCH dept name at "+ed, h.do(http.MethodPatch, "/v1/workspaces/"+deptID, admin, map[string]any{"name": "Renamed"}, hdr))
		wantBusinessDepartments("PATCH dept settings at "+ed, h.do(http.MethodPatch, "/v1/workspaces/"+deptID, admin, map[string]any{"settings": map[string]any{"note": "x"}}, hdr))
		wantBusinessDepartments("PATCH dept status active at "+ed, h.do(http.MethodPatch, "/v1/workspaces/"+deptID, admin, map[string]any{"status": "active"}, hdr))
	}
	edition = license.EditionCommunity
	if r := h.do(http.MethodPatch, "/v1/workspaces/"+deptID, admin, map[string]any{"status": "inactive"}, hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH dept pure archive in Community = %d %s; want 200 (Rule 2.5)", r.code, r.raw)
	}
	wantBusinessDepartments("PATCH archived dept reactivate in Community", h.do(http.MethodPatch, "/v1/workspaces/"+deptID, admin, map[string]any{"status": "active"}, hdr))

	// Reactivate under Business so membership confinement tests can target it.
	edition = license.EditionBusiness
	if r := h.do(http.MethodPatch, "/v1/workspaces/"+deptID, admin, map[string]any{"status": "active"}, hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH dept reactivate at business = %d %s; want 200", r.code, r.raw)
	}

	// POST /v1/memberships: tenant-wide membership stays Community; department-confined membership requires Business.
	edition = license.EditionCommunity
	createdUser := h.do(http.MethodPost, "/v1/users", admin, map[string]any{
		"email": "member-ed@dept.example", "password": "member-pass-12345", "tenant": tenant.String(), "role": auth.RoleViewer,
	}, nil)
	if createdUser.code != http.StatusCreated {
		t.Fatalf("POST /v1/users tenant-wide in Community = %d %s; want 201", createdUser.code, createdUser.raw)
	}
	userID, _ := createdUser.body["id"].(string)
	if r := h.do(http.MethodPost, "/v1/memberships", admin, map[string]any{
		"user_id": userID, "tenant": tenant.String(), "role": auth.RoleEditor,
	}, nil); r.code != http.StatusCreated {
		t.Fatalf("POST /v1/memberships tenant-wide in Community = %d %s; want 201", r.code, r.raw)
	}
	for _, ed := range []string{license.EditionCommunity, license.EditionEngineer} {
		edition = ed
		r := h.do(http.MethodPost, "/v1/memberships", admin, map[string]any{
			"user_id": userID, "tenant": tenant.String(), "role": auth.RoleAdmin, "workspace_id": deptID,
		}, nil)
		wantBusinessDepartments("POST /v1/memberships confined at "+ed, r)
		ur := h.do(http.MethodPost, "/v1/users", admin, map[string]any{
			"email": "confined-" + ed + "@dept.example", "password": "member-pass-12345",
			"tenant": tenant.String(), "role": auth.RoleAdmin, "workspace_id": deptID,
		}, nil)
		wantBusinessDepartments("POST /v1/users confined at "+ed, ur)
	}
	edition = license.EditionBusiness
	if r := h.do(http.MethodPost, "/v1/memberships", admin, map[string]any{
		"user_id": userID, "tenant": tenant.String(), "role": auth.RoleAdmin, "workspace_id": deptID,
	}, nil); r.code != http.StatusCreated {
		t.Fatalf("POST /v1/memberships confined at business = %d %s; want 201", r.code, r.raw)
	}

	// Verify only expected workspaces exist in the store.
	var wsCount int
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		list, _, err := sc.Workspaces().List(context.Background(), model.Query{Limit: 20})
		wsCount = len(list)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if wsCount != 2 {
		t.Fatalf("workspace count = %d, want 2 (default + Finance)", wsCount)
	}
}
