// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// adminDepartments stands for the Business service on the organization-structure
// routes that create and remove a group, edit its roster and suspend a person: it
// records what the routes asked, so the test tells a refusal before the service
// from one by it.
type adminDepartments struct {
	storeDepartments
	calls *[]string
}

func (d adminDepartments) CreateGroup(_ context.Context, _ auth.Principal, _ model.TenantID, displayName string) (model.UserGroup, error) {
	*d.calls = append(*d.calls, "create:"+displayName)
	if displayName == "taken" {
		return model.UserGroup{}, store.ErrConflict
	}
	return model.UserGroup{BaseFields: model.BaseFields{ID: "g1"}, DisplayName: displayName, ProvisionedBy: auth.GroupProvisionerOperator}, nil
}

func (d adminDepartments) DeleteGroup(_ context.Context, _ auth.Principal, _ model.TenantID, id model.ID) error {
	*d.calls = append(*d.calls, "delete:"+id.String())
	return nil
}

func (d adminDepartments) SetGroupMember(_ context.Context, _ auth.Principal, _ model.TenantID, group, user model.ID, member bool) error {
	verb := "remove"
	if member {
		verb = "add"
	}
	*d.calls = append(*d.calls, verb+":"+group.String()+":"+user.String())
	return nil
}

func (d adminDepartments) SetMemberSuspended(_ context.Context, _ auth.Principal, _ model.TenantID, user model.ID, suspended bool) error {
	verb := "reactivate"
	if suspended {
		verb = "suspend"
	}
	*d.calls = append(*d.calls, verb+":"+user.String())
	return nil
}

// The Community build wires no department service: creating and deleting a group,
// editing its roster and suspending a person answer 501 departments_unavailable.
func TestGroupAdministrationIsBusinessOnly(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "group-admin-community")
	h.elevate(admin)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/v1/groups", map[string]any{"display_name": "Platform"}},
		{http.MethodPost, "/v1/groups", map[string]any{"display_name": "Platform", "origin": "identity_provider", "external_id": "/platform"}},
		{http.MethodDelete, "/v1/groups/g1", nil},
		{http.MethodPut, "/v1/groups/g1/members/u1", nil},
		{http.MethodDelete, "/v1/groups/g1/members/u1", nil},
		{http.MethodPost, "/v1/members/u1/suspend", nil},
		{http.MethodPost, "/v1/members/u1/reactivate", nil},
	} {
		r := h.do(c.method, c.path, admin, c.body, tenantHdr(tenant))
		if r.code != http.StatusNotImplemented || errorCodeOf(r) != "departments_unavailable" {
			t.Errorf("%s %s = %d %s, want 501 departments_unavailable", c.method, c.path, r.code, r.raw)
		}
	}
}

// With the department service wired, each route decodes its request, reaches the
// service once and maps its answer: 201 with the new group, 204 for the rest, 400
// for a nameless group and 409 for a name already taken.
func TestGroupAdministrationReachesTheDepartmentService(t *testing.T) {
	var calls []string
	h := newHarnessOpts(t, func(o *api.Options) { o.Departments = adminDepartments{storeDepartments{o.Store}, &calls} })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "group-admin-business")
	h.elevate(admin)
	do := func(method, path string, body any) resp {
		return h.do(method, path, admin, body, tenantHdr(tenant))
	}
	if r := do(http.MethodPost, "/v1/groups", map[string]any{"display_name": "Platform"}); r.code != http.StatusCreated ||
		r.body["id"] != "g1" || r.body["display_name"] != "Platform" || r.body["provisioned_by"] != auth.GroupProvisionerOperator {
		t.Errorf("create group = %d %s, want 201 with the operator group", r.code, r.raw)
	}
	if r := do(http.MethodPost, "/v1/groups", map[string]any{"display_name": " "}); r.code != http.StatusBadRequest {
		t.Errorf("create nameless group = %d %s, want 400", r.code, r.raw)
	}
	if r := do(http.MethodPost, "/v1/groups", map[string]any{"display_name": "taken"}); r.code != http.StatusConflict {
		t.Errorf("create taken group = %d %s, want 409", r.code, r.raw)
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodPut, "/v1/groups/g1/members/u1"},
		{http.MethodDelete, "/v1/groups/g1/members/u1"},
		{http.MethodDelete, "/v1/groups/g1"},
		{http.MethodPost, "/v1/members/u1/suspend"},
		{http.MethodPost, "/v1/members/u1/reactivate"},
	} {
		if r := do(c.method, c.path, nil); r.code != http.StatusNoContent {
			t.Errorf("%s %s = %d %s, want 204", c.method, c.path, r.code, r.raw)
		}
	}
	want := []string{"create:Platform", "create:taken", "add:g1:u1", "remove:g1:u1", "delete:g1", "suspend:u1", "reactivate:u1"}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("service calls = %v, want %v", calls, want)
	}
}

// engineLocalGroups is a department service whose group administration is the
// engine's own local-group mechanism, as an edition that offers it wires it.
type engineLocalGroups struct {
	storeDepartments
	authr *auth.Authenticator
}

func (d engineLocalGroups) CreateGroup(ctx context.Context, p auth.Principal, tenant model.TenantID, name string) (model.UserGroup, error) {
	return d.authr.CreateLocalGroup(ctx, p, tenant, name)
}

func (d engineLocalGroups) CreateIdentityProviderGroup(ctx context.Context, p auth.Principal, tenant model.TenantID, name, externalID string) (model.UserGroup, error) {
	return d.authr.CreateIdentityProviderGroup(ctx, p, tenant, name, externalID)
}

func (d engineLocalGroups) DeleteGroup(ctx context.Context, p auth.Principal, tenant model.TenantID, id model.ID) error {
	return d.authr.DeleteLocalGroup(ctx, p, tenant, id)
}

func (d engineLocalGroups) SetGroupMember(ctx context.Context, p auth.Principal, tenant model.TenantID, group, user model.ID, member bool) error {
	return d.authr.SetLocalGroupMember(ctx, p, tenant, group, user, member, nil)
}

// Through the engine's local groups an administrator creates a group, fills and
// empties its roster and removes it: a name in use is 409, a person outside the
// tenant is 404, and a group a directory provisioned, or another tenant's, is not
// theirs to change.
func TestLocalGroupsCreateRosterAndDelete(t *testing.T) {
	onEachEngine(t, func(o *api.Options) {
		o.Departments = engineLocalGroups{storeDepartments{o.Store}, o.Authenticator}
	}, testLocalGroups)
}

func testLocalGroups(t *testing.T, h *harness) {
	ctx := context.Background()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "local-groups")
	other := h.createOrg(admin, "local-groups-other")
	h.elevate(admin)
	do := func(method, path string, body any) resp {
		return h.do(method, path, admin, body, tenantHdr(tenant))
	}
	member := h.onboardPassword(admin, tenant, "ana@local.test", auth.RoleEditor, "password-123")
	outsider := h.createDeploymentUser(admin, "out@local.test", "password-123")

	r := do(http.MethodPost, "/v1/groups", map[string]any{"display_name": "Accounting"})
	if r.code != http.StatusCreated || r.body["provisioned_by"] != auth.GroupProvisionerOperator {
		t.Fatalf("create = %d %s, want 201 operator group", r.code, r.raw)
	}
	group, _ := r.body["id"].(string)
	if r := do(http.MethodPost, "/v1/groups", map[string]any{"display_name": "Accounting"}); r.code != http.StatusConflict {
		t.Errorf("create a name in use = %d %s, want 409", r.code, r.raw)
	}
	roster := func() int {
		t.Helper()
		var n int
		if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
			rows, _, err := as.GroupMembers().List(ctx, model.Query{Filters: []model.Filter{
				{Column: "group_id", Op: model.OpEq, Value: group},
			}, Limit: 10})
			n = len(rows)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for i := 0; i < 2; i++ {
		if r := do(http.MethodPut, "/v1/groups/"+group+"/members/"+member.String(), nil); r.code != http.StatusNoContent {
			t.Fatalf("add member (%d) = %d %s, want 204", i, r.code, r.raw)
		}
	}
	if n := roster(); n != 1 {
		t.Fatalf("roster after two adds = %d, want 1", n)
	}
	if r := do(http.MethodPut, "/v1/groups/"+group+"/members/"+outsider.String(), nil); r.code != http.StatusNotFound {
		t.Errorf("add a person outside the tenant = %d %s, want 404", r.code, r.raw)
	}
	for i := 0; i < 2; i++ {
		if r := do(http.MethodDelete, "/v1/groups/"+group+"/members/"+member.String(), nil); r.code != http.StatusNoContent {
			t.Fatalf("remove member (%d) = %d %s, want 204", i, r.code, r.raw)
		}
	}
	if n := roster(); n != 0 {
		t.Fatalf("roster after remove = %d, want 0", n)
	}

	var directory, foreign model.UserGroup
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		var err error
		if directory, err = as.Groups().Create(ctx, model.UserGroup{TargetTenantID: tenant, DisplayName: "From the directory"}); err != nil {
			return err
		}
		foreign, err = as.Groups().Create(ctx, model.UserGroup{TargetTenantID: other, DisplayName: "Elsewhere", ProvisionedBy: auth.GroupProvisionerOperator})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodDelete, "/v1/groups/" + directory.ID.String()},
		{http.MethodPut, "/v1/groups/" + directory.ID.String() + "/members/" + member.String()},
	} {
		if r := do(c.method, c.path, nil); r.code != http.StatusForbidden || errorCodeOf(r) != "group_origin_read_only" {
			t.Errorf("%s %s = %d %s, want 403 group_origin_read_only", c.method, c.path, r.code, r.raw)
		}
	}
	if r := do(http.MethodDelete, "/v1/groups/"+foreign.ID.String(), nil); r.code != http.StatusNotFound {
		t.Errorf("delete another tenant's group = %d %s, want 404", r.code, r.raw)
	}

	if r := do(http.MethodPut, "/v1/groups/"+group+"/members/"+member.String(), nil); r.code != http.StatusNoContent {
		t.Fatalf("re-add member = %d %s", r.code, r.raw)
	}
	if r := do(http.MethodDelete, "/v1/groups/"+group, nil); r.code != http.StatusNoContent {
		t.Fatalf("delete = %d %s, want 204", r.code, r.raw)
	}
	if n := roster(); n != 0 {
		t.Errorf("roster rows left after delete = %d, want 0", n)
	}
	if r := do(http.MethodDelete, "/v1/groups/"+group, nil); r.code != http.StatusNotFound {
		t.Errorf("delete again = %d %s, want 404", r.code, r.raw)
	}
}

// A group other groups nest under (a nesting stored by a directory or by Business
// before) is not removed: its children would point at a group that is gone, so a
// forbid on it would stop reaching their members and their members' principal
// evidence would dangle. DELETE answers 409 and both rows stay as they were; once
// nothing nests under it, the group is removed.
func TestLocalGroupWithNestedGroupsIsNotRemoved(t *testing.T) {
	onEachEngine(t, func(o *api.Options) {
		o.Departments = engineLocalGroups{storeDepartments{o.Store}, o.Authenticator}
	}, func(t *testing.T, h *harness) {
		ctx := context.Background()
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "local-groups-nested")
		h.elevate(admin)
		r := h.do(http.MethodPost, "/v1/groups", admin, map[string]any{"display_name": "Engineering"}, tenantHdr(tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("create = %d %s", r.code, r.raw)
		}
		parent := model.ID(r.body["id"].(string))
		var child model.UserGroup
		if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
			var err error
			child, err = as.Groups().Create(ctx, model.UserGroup{TargetTenantID: tenant, DisplayName: "Platform", ExternalID: "ext-platform"})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		authtest.Nest(t, h.st, child.ID, parent)

		if r := h.do(http.MethodDelete, "/v1/groups/"+parent.String(), admin, nil, tenantHdr(tenant)); r.code != http.StatusConflict {
			t.Fatalf("delete a group another nests under = %d %s, want 409", r.code, r.raw)
		}
		if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
			if _, err := as.Groups().Get(ctx, parent); err != nil {
				return err
			}
			got, err := as.Groups().Get(ctx, child.ID)
			if err == nil && got.ParentGroupID != parent {
				t.Errorf("child parent = %q, want %q", got.ParentGroupID, parent)
			}
			return err
		}); err != nil {
			t.Fatalf("after the refused delete: %v", err)
		}

		authtest.Nest(t, h.st, child.ID, "")
		if r := h.do(http.MethodDelete, "/v1/groups/"+parent.String(), admin, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
			t.Fatalf("delete once nothing nests under it = %d %s, want 204", r.code, r.raw)
		}
	})
}

// Through the engine's groups an administrator makes a group the organization's identity
// provider fills: no provisioner, its external id kept,
// one per provider group (409 on its external id or name), its roster the provider's (403
// group_origin_read_only on a hand edit) and its role the organization's, mapped through the
// Business mapper (403 edition_required without it). Any other origin, or an external id on a
// group of the operator's own, is 400.
func TestIdentityProviderGroupIsTheProvidersToFill(t *testing.T) {
	onEachEngine(t, func(o *api.Options) {
		o.Departments = engineLocalGroups{storeDepartments{o.Store}, o.Authenticator}
	}, testIdentityProviderGroup)
}

func testIdentityProviderGroup(t *testing.T, h *harness) {
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "identity-provider-groups")
	h.elevate(admin)
	do := func(method, path string, body any) resp {
		return h.do(method, path, admin, body, tenantHdr(tenant))
	}
	member := h.onboardPassword(admin, tenant, "ana@idp.test", auth.RoleEditor, "password-123")

	r := do(http.MethodPost, "/v1/groups", map[string]any{"display_name": "Contabilidad", "origin": "identity_provider", "external_id": "/contabilidad"})
	if r.code != http.StatusCreated || r.body["provisioned_by"] != auth.GroupProvisionerSignIn || r.body["external_id"] != "/contabilidad" {
		t.Fatalf("create an identity provider group = %d %s, want 201, the sign-in's, with its external id", r.code, r.raw)
	}
	group, _ := r.body["id"].(string)
	for _, body := range []map[string]any{
		{"display_name": "Accounting", "origin": "identity_provider", "external_id": "/contabilidad"},
		{"display_name": "Contabilidad", "origin": "identity_provider"},
	} {
		if r := do(http.MethodPost, "/v1/groups", body); r.code != http.StatusConflict {
			t.Errorf("create %v = %d %s, want 409", body, r.code, r.raw)
		}
	}
	if r := do(http.MethodPut, "/v1/groups/"+group+"/members/"+member.String(), nil); r.code != http.StatusForbidden || errorCodeOf(r) != "group_origin_read_only" {
		t.Errorf("a hand edit of its roster = %d %s, want 403 group_origin_read_only", r.code, r.raw)
	}
	// Mapping a role on it is Business (EDITIONS I9): this service offers no GroupRoleMapper,
	// so the step is refused naming Business and the group keeps no role. The licensed
	// continuation is TestIdentityProviderGroupTakesTheRoleAnAdministratorMaps.
	r = do(http.MethodPut, "/v1/groups/"+group+"/role", map[string]any{"role": auth.RoleEditor})
	if refusal, _ := r.body["error"].(map[string]any); r.code != http.StatusForbidden || refusal["code"] != "edition_required" ||
		refusal["edition"] != license.EditionBusiness || refusal["capability"] != "group-role-mapping" {
		t.Errorf("map a role on it = %d %s, want 403 edition_required naming business and group-role-mapping", r.code, r.raw)
	}
	if current := authtest.Read(t, h.authr, tenant, model.ID(group)); current.Group.MappedRole != "" {
		t.Errorf("the refused mapping left the group mapped to %q", current.Group.MappedRole)
	}
	// An administrator removes it like a group of their own, so a mistaken group, or one SCIM
	// should own, has a way out.
	if r := do(http.MethodDelete, "/v1/groups/"+group, nil); r.code != http.StatusNoContent {
		t.Errorf("remove the identity provider group = %d %s, want 204", r.code, r.raw)
	}
	for _, body := range []map[string]any{
		{"display_name": "Legal", "origin": "directory"},
		{"display_name": "Legal", "external_id": "/legal"},
		{"display_name": "Legal", "origin": "identity_provider", "external_id": strings.Repeat("g", 257)},
	} {
		if r := do(http.MethodPost, "/v1/groups", body); r.code != http.StatusBadRequest {
			t.Errorf("create %v = %d %s, want 400", body, r.code, r.raw)
		}
	}
}
