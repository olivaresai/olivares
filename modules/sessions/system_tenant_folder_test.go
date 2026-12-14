// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// No folder is registered under the system tenant, where the server keeps the folder-access
// adoption marker of its own (modules/governance access_adoption.go): the request names a
// tenant, and the reserved system tenant is never resolved, not even for the system
// administrator. So the marker guards no folder there, in any license state.
func TestNoFolderIsRegisteredUnderTheSystemTenant(t *testing.T) {
	m := New()
	h := newHarness(t, m)
	root := h.adminLogin()
	r := h.doJSON("POST", "/v1/m/sessions/workspaces", root, map[string]any{"root_path": t.TempDir(), "name": "system-folder"}, tenantHdr(model.SystemTenantID))
	if r.code == http.StatusCreated || r.code < 400 {
		t.Fatalf("registering a folder under the system tenant = %d %s; want it refused", r.code, r.raw)
	}
	if r := h.doJSON("GET", "/v1/m/sessions/workspaces", root, nil, tenantHdr(model.SystemTenantID)); r.code < 400 {
		t.Fatalf("listing folders under the system tenant = %d %s; want it refused", r.code, r.raw)
	}
	var stored int
	if err := h.st.View(t.Context(), model.SystemTenantID, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		recs, _, err := repo.List(t.Context(), model.Query{Limit: 10})
		stored = len(recs)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if stored != 0 {
		t.Fatalf("the system tenant holds %d folders; want none", stored)
	}
}
