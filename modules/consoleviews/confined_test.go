// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package consoleviews_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// confinedToken makes a person placed in workspace (a department) with role and signs
// them in, as the directory's OU sync and an administrator place people.
func (h *harness) confinedToken(admin string, tenant model.TenantID, workspace model.ID, email, role string) string {
	h.t.Helper()
	r := h.do("POST", "/v1/users", admin, map[string]any{
		"email": email, "password": "memberpass1", "tenant": tenant.String(), "role": role, "workspace_id": workspace.String(),
	}, "")
	if r.code != http.StatusCreated {
		h.t.Fatalf("create confined user = %d %s", r.code, r.raw)
	}
	r = h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "memberpass1"}, "")
	if r.code != http.StatusOK {
		h.t.Fatalf("login = %d %s", r.code, r.raw)
	}
	return r.body["token"].(string)
}

// A person placed in a department keeps their own console: their interface state,
// their favorites and their saved views. They read nobody
// else's, a shared view of a colleague in the same department and a shared view of a
// tenant-wide person included: a department is not a license to the tenant's views.
func TestConfinedPersonKeepsTheirOwnConsoleState(t *testing.T) {
	h := newHarnessForEdition(t, func() string { return license.EditionBusiness })
	root := h.rootLogin()
	ten := h.createOrg(root, "acme")
	ctx := context.Background()
	var dept model.ID
	if err := h.st.Mutate(ctx, ten, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Sales", Slug: "sales", Status: model.StatusActive})
		dept = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	editor := h.confinedToken(root, ten, dept, "dept-editor@acme.io", "editor")
	viewer := h.confinedToken(root, ten, dept, "dept-viewer@acme.io", "viewer")
	peer := h.confinedToken(root, ten, dept, "dept-peer@acme.io", "editor")
	wide := h.roleToken(root, ten, "wide@acme.io", "editor")

	if r := h.do("POST", "/v1/m/consoleviews/views", wide, view("audit", "tenant-wide shared", true), ten); r.code != http.StatusCreated {
		t.Fatalf("tenant-wide shared view = %d %s", r.code, r.raw)
	}
	if r := h.do("POST", "/v1/m/consoleviews/views", peer, view("audit", "peer shared", true), ten); r.code != http.StatusCreated {
		t.Fatalf("peer's shared view = %d %s, want 201", r.code, r.raw)
	}

	for name, token := range map[string]string{"editor": editor, "viewer": viewer} {
		t.Run(name, func(t *testing.T) {
			r := h.do("GET", "/v1/m/consoleviews/ui-state", token, nil, ten)
			if r.code != http.StatusOK || r.body["stored"] != false {
				t.Fatalf("first ui-state = %d %s, want 200 with nothing stored", r.code, r.raw)
			}
			if r := h.do("PUT", "/v1/m/consoleviews/ui-state", token, map[string]any{"sidebar": "rail"}, ten); r.code != http.StatusOK {
				t.Fatalf("save ui-state = %d %s, want 200", r.code, r.raw)
			}
			if r := h.do("GET", "/v1/m/consoleviews/ui-state", token, nil, ten); r.code != http.StatusOK || r.body["sidebar"] != "rail" {
				t.Fatalf("read back ui-state = %d %s, want the rail", r.code, r.raw)
			}
			r = h.do("GET", "/v1/m/consoleviews/favorites", token, nil, ten)
			if r.code != http.StatusOK || len(favoriteIDs(r)) != 0 {
				t.Fatalf("first favorites = %d %s, want 200 with none", r.code, r.raw)
			}
			put := map[string]any{"favorites": []map[string]any{{"kind": "feature", "id": "audit"}}}
			if r := h.do("PUT", "/v1/m/consoleviews/favorites", token, put, ten); r.code != http.StatusOK {
				t.Fatalf("save favorites = %d %s, want 200", r.code, r.raw)
			}
			if got := favoriteIDs(h.do("GET", "/v1/m/consoleviews/favorites", token, nil, ten)); len(got) != 1 || got[0] != "audit" {
				t.Fatalf("read back favorites = %v, want [audit]", got)
			}
		})
	}

	if r := h.do("POST", "/v1/m/consoleviews/views", editor, view("audit", "mine", false), ten); r.code != http.StatusCreated {
		t.Fatalf("confined editor saves a view = %d %s, want 201", r.code, r.raw)
	}
	r := h.do("GET", "/v1/m/consoleviews/views", editor, nil, ten)
	if r.code != http.StatusOK {
		t.Fatalf("confined views list = %d %s, want 200", r.code, r.raw)
	}
	got := items(r)
	if len(got) != 1 || got[0]["name"] != "mine" {
		t.Fatalf("confined views list = %s, want only the caller's own view", r.raw)
	}
	// The tenant-wide person's state is untouched by the confined people's writes.
	if r := h.do("GET", "/v1/m/consoleviews/ui-state", wide, nil, ten); r.body["stored"] != false {
		t.Fatalf("tenant-wide person's ui-state = %s, want nothing stored", r.raw)
	}
}
