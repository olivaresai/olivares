// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// reservedKey is the settings key the fake department service reserves for its integration.
const reservedKey = "integration_link"

const reservedRefusalText = "settings keys reserved for the directory integration cannot be set through the department API"

// reservingDepartments is creatingDepartments for an edition whose integration owns a
// settings key: the service names it, and the API holds the rule.
type reservingDepartments struct{ creatingDepartments }

func (*reservingDepartments) ReservedWorkspaceSettings() []string { return []string{reservedKey} }

func unitLink(subject string) map[string]any {
	return map[string]any{"directory_id": "d1", "subject": subject}
}

func (h *harness) storedSettings(tenant model.TenantID, id model.ID) map[string]any {
	h.t.Helper()
	var settings map[string]any
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Get(context.Background(), id)
		settings = ws.Settings
		return err
	}); err != nil {
		h.t.Fatalf("read workspace %s: %v", id, err)
	}
	return settings
}

func (h *harness) workspacesWithSlug(tenant model.TenantID, slug string) int {
	h.t.Helper()
	var n int
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		rows, _, err := sc.Workspaces().List(context.Background(), model.Query{
			Filters: []model.Filter{{Column: "slug", Op: model.OpEq, Value: slug}},
		})
		n = len(rows)
		return err
	}); err != nil {
		h.t.Fatalf("list workspaces: %v", err)
	}
	return n
}

func wantReservedRefusal(t *testing.T, what string, r resp) {
	t.Helper()
	if r.code != http.StatusForbidden {
		t.Errorf("%s = %d %s, want 403", what, r.code, r.raw)
		return
	}
	if e, _ := r.body["error"].(map[string]any); e["message"] != reservedRefusalText {
		t.Errorf("%s answered %s, want the reserved-settings refusal", what, r.raw)
	}
}

// A department administrator creates sub-departments of its department, but a settings key
// the integration reserves is not its to set: the create is refused before the department
// service runs and stores nothing, for a delegated administrator and for one the directory
// confined to the department. Its other settings are kept. A tenant administrator is no
// more the integration than a department's: only the owner may set the key by hand.
func TestSubDepartmentCreateRefusesAReservedSettingsKeyUnlessOwner(t *testing.T) {
	departments := &reservingDepartments{}
	h := newHarnessWith(t, harnessOpts{departments: func(*auth.Authenticator) api.DepartmentService { return departments }})
	departments.st = h.st
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)
	engineering := h.createWorkspace(tenant, "engineering")

	delegatedID, delegated := h.roleUser(admin, tenant, "bob@acme.io", auth.RoleViewer)
	r := h.do("POST", "/v1/users", admin, map[string]any{"email": "carol@acme.io", "password": "memberpass1", "tenant": tenant.String(), "role": auth.RoleViewer, "workspace_id": engineering.String()}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("create confined member = %d %s", r.code, r.raw)
	}
	confinedID := r.body["id"].(string)
	login := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "carol@acme.io", "password": "memberpass1"}, nil)
	if login.code != http.StatusOK {
		t.Fatalf("confined member login = %d %s", login.code, login.raw)
	}
	confined := login.body["token"].(string)
	h.stepUp(confined)
	_, tenantAdmin := h.roleUser(admin, tenant, "it@acme.io", auth.RoleAdmin)
	_, owner := h.roleUser(admin, tenant, "owner@acme.io", auth.RoleOwner)
	for _, user := range []string{delegatedID, confinedID} {
		createGrant(t, h, admin, tenant, map[string]any{
			"subject_kind": "user", "subject_ref": user, "role": auth.RoleAdmin,
			"scope_tree": "workspace", "scope_ref": "engineering",
		})
	}
	create := func(token, slug string, settings map[string]any) resp {
		body := map[string]any{"name": slug, "slug": slug, "parent_id": engineering.String()}
		if settings != nil {
			body["settings"] = settings
		}
		return h.do("POST", "/v1/workspaces", token, body, hdr)
	}

	for _, caller := range []struct{ name, tag, token string }{
		{"a delegated department administrator", "delegated", delegated},
		{"an administrator confined to the department", "confined", confined},
	} {
		name, token := caller.name, caller.token
		if r := create(token, "plain-"+caller.tag, map[string]any{"note": "kept"}); r.code != http.StatusCreated {
			t.Fatalf("%s creates a sub-department with ordinary settings = %d %s, want 201", name, r.code, r.raw)
		}
		calls := departments.calls
		slug := "linked-" + caller.tag
		wantReservedRefusal(t, name+" creates a sub-department with the reserved key", create(token, slug, map[string]any{reservedKey: unitLink("ou-1")}))
		wantReservedRefusal(t, name+" creates a sub-department with the reserved key empty", create(token, slug, map[string]any{reservedKey: nil}))
		if departments.calls != calls {
			t.Errorf("%s: a refused create reached the department service", name)
		}
		if n := h.workspacesWithSlug(tenant, slug); n != 0 {
			t.Errorf("%s: a refused create left %d department(s)", name, n)
		}
	}

	wantReservedRefusal(t, "tenant administrator creates a sub-department with the reserved key", create(tenantAdmin, "linked-admin", map[string]any{reservedKey: unitLink("ou-2")}))
	if n := h.workspacesWithSlug(tenant, "linked-admin"); n != 0 {
		t.Errorf("a refused create left %d department(s)", n)
	}

	// The owner links a unit by hand: the key reaches the stored department.
	r = create(owner, "linked-owner", map[string]any{reservedKey: unitLink("ou-3")})
	if r.code != http.StatusCreated {
		t.Fatalf("owner creates a sub-department with the reserved key = %d %s, want 201", r.code, r.raw)
	}
	if got := h.storedSettings(tenant, model.ID(r.body["id"].(string))); !reflect.DeepEqual(got[reservedKey], unitLink("ou-3")) {
		t.Errorf("stored settings = %v, want the owner's %s", got, reservedKey)
	}
}

// Updating a department's settings follows the same rule: the key the integration reserves
// is not set, changed or removed except by the owner, and a write that leaves it as it is,
// as a console that sends the whole settings object back does, still passes.
func TestDepartmentUpdateRefusesAReservedSettingsChangeUnlessOwner(t *testing.T) {
	departments := &reservingDepartments{}
	h := newHarnessWith(t, harnessOpts{departments: func(*auth.Authenticator) api.DepartmentService { return departments }})
	departments.st = h.st
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)
	_, tenantAdmin := h.roleUser(admin, tenant, "it@acme.io", auth.RoleAdmin)
	_, owner := h.roleUser(admin, tenant, "owner@acme.io", auth.RoleOwner)

	seed := func(slug string, settings map[string]any) model.ID {
		var id model.ID
		if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
			ws, err := sc.Workspaces().Create(context.Background(), model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive, Settings: settings})
			id = ws.ID
			return err
		}); err != nil {
			t.Fatalf("seed %s: %v", slug, err)
		}
		return id
	}
	linked := seed("linked", map[string]any{reservedKey: unitLink("ou-1")})
	plain := seed("plain", nil)
	patch := func(token string, id model.ID, body map[string]any) resp {
		return h.do("PATCH", "/v1/workspaces/"+id.String(), token, body, hdr)
	}

	wantReservedRefusal(t, "tenant administrator sets the key on a department", patch(tenantAdmin, plain, map[string]any{"settings": map[string]any{reservedKey: unitLink("ou-9")}}))
	wantReservedRefusal(t, "tenant administrator moves the key to another unit", patch(tenantAdmin, linked, map[string]any{"settings": map[string]any{reservedKey: unitLink("ou-9")}}))
	wantReservedRefusal(t, "tenant administrator removes the key", patch(tenantAdmin, linked, map[string]any{"settings": map[string]any{"note": "x"}}))
	if got := h.storedSettings(tenant, plain); got[reservedKey] != nil {
		t.Errorf("a refused update stored %v on the unlinked department", got)
	}
	if got := h.storedSettings(tenant, linked); !reflect.DeepEqual(got, map[string]any{reservedKey: unitLink("ou-1")}) {
		t.Errorf("a refused update changed the linked department's settings to %v", got)
	}

	// Ordinary edits are not the integration's: a rename, other settings, and the whole
	// settings object sent back with the key as it is.
	if r := patch(tenantAdmin, linked, map[string]any{"name": "Linked unit"}); r.code != http.StatusOK {
		t.Errorf("tenant administrator renames the linked department = %d %s, want 200", r.code, r.raw)
	}
	if r := patch(tenantAdmin, linked, map[string]any{"settings": map[string]any{reservedKey: unitLink("ou-1"), "note": "kept"}}); r.code != http.StatusOK {
		t.Errorf("tenant administrator edits other settings and sends the key back unchanged = %d %s, want 200", r.code, r.raw)
	}
	if r := patch(tenantAdmin, plain, map[string]any{"settings": map[string]any{"note": "kept"}}); r.code != http.StatusOK {
		t.Errorf("tenant administrator edits the settings of an unlinked department = %d %s, want 200", r.code, r.raw)
	}

	// The owner links, moves and unlinks a unit by hand.
	if r := patch(owner, plain, map[string]any{"settings": map[string]any{reservedKey: unitLink("ou-2")}}); r.code != http.StatusOK {
		t.Fatalf("owner links a unit = %d %s, want 200", r.code, r.raw)
	}
	if got := h.storedSettings(tenant, plain); !reflect.DeepEqual(got[reservedKey], unitLink("ou-2")) {
		t.Errorf("stored settings = %v, want the owner's %s", got, reservedKey)
	}
	if r := patch(owner, plain, map[string]any{"settings": map[string]any{}}); r.code != http.StatusOK {
		t.Fatalf("owner unlinks the unit = %d %s, want 200", r.code, r.raw)
	}
	if got := h.storedSettings(tenant, plain); len(got) != 0 {
		t.Errorf("stored settings after the owner unlinked = %v, want none", got)
	}
}

// A build with no department service has no integration that owns a key, so nothing is reserved.
func TestDepartmentSettingsReserveNothingWithoutADepartmentService(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	_, tenantAdmin := h.roleUser(admin, tenant, "it@acme.io", auth.RoleAdmin)
	id := h.createWorkspace(tenant, "engineering")
	r := h.do("PATCH", "/v1/workspaces/"+id.String(), tenantAdmin, map[string]any{"settings": map[string]any{reservedKey: unitLink("ou-1")}}, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("tenant administrator sets a settings key on a Community server = %d %s, want 200", r.code, r.raw)
	}
}

// A slug has the text of no ID: a budget key or a grant scope names a department by either,
// and an ID-shaped slug would be taken for the ID. The create is refused, for a root and for
// a sub-department, before the department service runs; an ordinary slug passes.
func TestDepartmentSlugInIDFormIsRefused(t *testing.T) {
	departments := &reservingDepartments{}
	h := newHarnessWith(t, harnessOpts{departments: func(*auth.Authenticator) api.DepartmentService { return departments }})
	departments.st = h.st
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)
	_, owner := h.roleUser(admin, tenant, "owner@acme.io", auth.RoleOwner)
	engineering := h.createWorkspace(tenant, "engineering")
	id := model.NewID().String()

	// Every text model.ParseID reads as an ID that fits the slug alphabet: the canonical
	// form, 32 hex digits, and the canonical form with one character on each side.
	for _, idSlug := range []string{id, strings.ReplaceAll(id, "-", ""), "x" + id + "x"} {
		if r := h.do("POST", "/v1/workspaces", owner, map[string]any{"name": "Payroll", "slug": idSlug}, hdr); r.code != http.StatusBadRequest {
			t.Errorf("owner creates a root department with slug %q = %d %s, want 400", idSlug, r.code, r.raw)
		}
		calls := departments.calls
		if r := h.do("POST", "/v1/workspaces", owner, map[string]any{"name": "Payroll", "slug": idSlug, "parent_id": engineering.String()}, hdr); r.code != http.StatusBadRequest {
			t.Errorf("owner creates a sub-department with slug %q = %d %s, want 400", idSlug, r.code, r.raw)
		}
		if departments.calls != calls {
			t.Errorf("a refused create with slug %q reached the department service", idSlug)
		}
		if n := h.workspacesWithSlug(tenant, idSlug); n != 0 {
			t.Errorf("a refused create left %d department(s) with slug %q", n, idSlug)
		}
	}
	if r := h.do("POST", "/v1/workspaces", owner, map[string]any{"name": "Payroll", "slug": "payroll", "parent_id": engineering.String()}, hdr); r.code != http.StatusCreated {
		t.Errorf("owner creates a sub-department with an ordinary slug = %d %s, want 201", r.code, r.raw)
	}
}
