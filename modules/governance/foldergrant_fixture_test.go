// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// folderGrantFixture boots the module at edition ("" is the Community build), with an
// organization, a person of it and one folder, and returns the harness, the tenant and a
// grant poster whose default body gives the person read (viewer) on the folder.
func folderGrantFixture(t *testing.T, edition string, policies ...model.Policy) (*harness, model.TenantID, func(map[string]any) resp) {
	t.Helper()
	opts := harnessOpts{}
	if edition != "" {
		opts.grantEdition = func() string { return edition }
	}
	return folderGrantFixtureWith(t, opts, policies...)
}

// folderGrantFixtureWith is folderGrantFixture booted with opts.
func folderGrantFixtureWith(t *testing.T, opts harnessOpts, policies ...model.Policy) (*harness, model.TenantID, func(map[string]any) resp) {
	t.Helper()
	h := newHarnessWith(t, opts)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "folder-grants")
	uid, _ := h.roleUser(admin, tenant, "ana@folder-grants.test", auth.RoleViewer)
	var folder model.Resource
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		var err error
		if folder, err = sc.Resources().Create(context.Background(), model.Resource{Name: "finance", Kind: "folder", URI: "file:///finance"}); err != nil {
			return err
		}
		for _, p := range policies {
			if _, err := sc.Policies().Create(context.Background(), p); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return h, tenant, func(fields map[string]any) resp {
		t.Helper()
		body := map[string]any{"subject_kind": "user", "subject_ref": uid, "role": auth.RoleViewer, "scope_tree": "folder", "scope_ref": folder.ID.String()}
		for k, v := range fields {
			body[k] = v
		}
		return h.do("POST", govPath+"/rbac/grants", admin, body, tenantHdr(tenant))
	}
}

// wantEditionRequired fails unless r is the gate's edition refusal: 403 edition_required. It
// is asked in both builds (the Community refusal and an enterprise gate below its edition).
func wantEditionRequired(t *testing.T, what string, r resp) {
	t.Helper()
	if e, _ := r.body["error"].(map[string]any); r.code != http.StatusForbidden || e["code"] != "edition_required" {
		t.Fatalf("%s = %d %s; want 403 edition_required", what, r.code, r.raw)
	}
}
