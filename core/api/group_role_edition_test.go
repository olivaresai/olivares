// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Mapping a group to a role is Business. A server without a
// GroupRoleMapper (the Community build, and a department service that does not
// offer it) answers PUT /v1/groups/{id}/role in two halves (docs/editions.md):
//   - a non-empty role is refused with 403 edition_required naming Business, and the
//     group stays as it was;
//   - an empty role clears a stored mapping, which gives nobody access, exactly as the
//     licensed build clears it: membership:write on the route, a role at least as high as
//     the one it clears (group_role_ceiling_test.go), the group's stored tenant, the
//     scim.group.role.map audit, and the members' effective role falls back to their
//     direct one.
//
// The mapping already stored stays readable in the group list (I9 reads below).
var withoutTheGroupRoleMapper = map[string]func(*api.Options){
	"no department service":                 nil,
	"department service without the mapper": groupDepartments,
}

func TestGroupRoleMappingRefusedWithoutTheBusinessMapper(t *testing.T) {
	for name, configure := range withoutTheGroupRoleMapper {
		t.Run(name, func(t *testing.T) {
			h := newHarnessOpts(t, configure)
			superToken := h.adminLogin()
			tenant := h.createOrg(superToken, "group-role-edition")
			stored := authtest.Group(t, h.st, tenant, "Engineering", "grp-eng")
			stored.Group = authtest.Edit(t, h.st, stored.Group.ID, func(g *model.UserGroup) { g.MappedRole = auth.RoleViewer })

			// Every non-empty role is the Business mapping, a known one or not: the refusal
			// comes before the role is judged, and nothing is written or audited.
			for _, role := range []string{auth.RoleEditor, auth.RoleViewer, auth.RoleOwner, "captain"} {
				res := h.do(http.MethodPut, "/v1/groups/"+stored.Group.ID.String()+"/role", superToken,
					map[string]any{"role": role}, tenantHdr(tenant))
				if res.code != http.StatusForbidden {
					t.Fatalf("PUT role %q = %d %s, want 403", role, res.code, res.raw)
				}
				body, _ := res.body["error"].(map[string]any)
				if body["code"] != "edition_required" || body["edition"] != license.EditionBusiness || body["capability"] != "group-role-mapping" {
					t.Fatalf("refusal of %q = %s, want edition_required naming business and group-role-mapping", role, res.raw)
				}
			}
			assertGroupUnchanged(t, h, tenant, stored.Group)

			list := h.do(http.MethodGet, "/v1/groups", superToken, nil, tenantHdr(tenant))
			if list.code != http.StatusOK {
				t.Fatalf("GET groups = %d %s", list.code, list.raw)
			}
			groups, _ := list.body["groups"].([]any)
			if len(groups) != 1 {
				t.Fatalf("GET groups = %s, want the one stored group", list.raw)
			}
			if g, _ := groups[0].(map[string]any); g["id"] != stored.Group.ID.String() || g["mapped_role"] != auth.RoleViewer {
				t.Fatalf("listed group = %v, want %s mapped to viewer", groups[0], stored.Group.ID)
			}
		})
	}
}

// An administrator clears a mapping stored before 1.0 (or by a Business engine): the
// answer is the licensed one, the mapping is gone, the clear is audited, and the member
// the group elevated is back to the direct role at the next sign-in.
func TestGroupRoleClearOpenWithoutTheBusinessMapper(t *testing.T) {
	for name, configure := range withoutTheGroupRoleMapper {
		t.Run(name, func(t *testing.T) {
			onEachEngine(t, configure, func(t *testing.T, h *harness) {
				ctx := context.Background()
				superToken := h.adminLogin()
				tenant := h.createOrg(superToken, "group-role-clear")
				super, err := h.authr.Authenticate(ctx, superToken)
				if err != nil {
					t.Fatal(err)
				}
				adminID, adminToken := groupRoleEditionUser(t, h, super, tenant, "admin@clear.test", auth.RoleAdmin)
				memberID, _ := groupRoleEditionUser(t, h, super, tenant, "member@clear.test", auth.RoleViewer)
				stored := authtest.Group(t, h.st, tenant, "Engineering", "grp-eng", memberID)
				authtest.Edit(t, h.st, stored.Group.ID, func(g *model.UserGroup) { g.MappedRole = auth.RoleEditor })
				if role := groupRoleEditionRoleAt(t, h, "member@clear.test", tenant); role != auth.RoleEditor {
					t.Fatalf("member role with the stored mapping = %q, want editor", role)
				}

				res := h.do(http.MethodPut, "/v1/groups/"+stored.Group.ID.String()+"/role", adminToken,
					map[string]any{"role": ""}, tenantHdr(tenant))
				if res.code != http.StatusOK || res.body["mapped_role"] != "" || res.body["id"] != stored.Group.ID.String() ||
					res.body["display_name"] != "Engineering" {
					t.Fatalf("PUT role \"\" = %d %s, want 200 with the cleared group", res.code, res.raw)
				}
				current := authtest.Read(t, h.authr, tenant, stored.Group.ID)
				if current.Group.MappedRole != "" || current.Group.DisplayName != stored.Group.DisplayName ||
					current.Group.ExternalID != stored.Group.ExternalID || current.Group.ProvisionedBy != stored.Group.ProvisionedBy ||
					len(current.Members) != 1 || current.Members[0].ID != memberID {
					t.Fatalf("after the clear the group is %+v, want the same group and roster with no mapping", current)
				}
				audits := groupRoleEditionAudits(t, h, stored.Group.ID)
				if len(audits) != 1 || audits[0].actor != "user:"+adminID.String() || audits[0].role != "" {
					t.Fatalf("scim.group.role.map audits = %+v, want one by the admin with role \"\"", audits)
				}
				if role := groupRoleEditionRoleAt(t, h, "member@clear.test", tenant); role != auth.RoleViewer {
					t.Fatalf("member role after the clear = %q, want the direct viewer", role)
				}
			})
		})
	}
}

// The clear is refused where the licensed build refuses it: a caller without
// membership:write, a group of another tenant named through the caller's own tenant
// (404, no cross-tenant oracle), and the other tenant named in the header by a caller
// with no authority there. Each refusal writes and audits nothing.
func TestGroupRoleClearRefusedLikeTheLicensedBuild(t *testing.T) {
	for name, configure := range withoutTheGroupRoleMapper {
		t.Run(name, func(t *testing.T) {
			onEachEngine(t, configure, func(t *testing.T, h *harness) {
				ctx := context.Background()
				superToken := h.adminLogin()
				tenant := h.createOrg(superToken, "group-role-clear-guards")
				other := h.createOrg(superToken, "group-role-clear-other")
				super, err := h.authr.Authenticate(ctx, superToken)
				if err != nil {
					t.Fatal(err)
				}
				_, adminToken := groupRoleEditionUser(t, h, super, tenant, "admin@guards-clear.test", auth.RoleAdmin)
				_, editorToken := groupRoleEditionUser(t, h, super, tenant, "editor@guards-clear.test", auth.RoleEditor)
				_, viewerToken := groupRoleEditionUser(t, h, super, tenant, "viewer@guards-clear.test", auth.RoleViewer)
				local := authtest.Group(t, h.st, tenant, "Local", "grp-local")
				local.Group = authtest.Edit(t, h.st, local.Group.ID, func(g *model.UserGroup) { g.MappedRole = auth.RoleEditor })
				foreign := authtest.Group(t, h.st, other, "Foreign", "grp-foreign")
				foreign.Group = authtest.Edit(t, h.st, foreign.Group.ID, func(g *model.UserGroup) { g.MappedRole = auth.RoleEditor })

				for _, tc := range []struct {
					name, token string
					group       model.ID
					header      model.TenantID
					status      int
				}{
					{"editor has no membership:write", editorToken, local.Group.ID, tenant, http.StatusForbidden},
					{"viewer has no membership:write", viewerToken, local.Group.ID, tenant, http.StatusForbidden},
					{"another tenant's group through the caller's tenant", adminToken, foreign.Group.ID, tenant, http.StatusNotFound},
					{"another tenant's group through that tenant", adminToken, foreign.Group.ID, other, http.StatusForbidden},
				} {
					t.Run(tc.name, func(t *testing.T) {
						res := h.do(http.MethodPut, "/v1/groups/"+tc.group.String()+"/role", tc.token,
							map[string]any{"role": ""}, tenantHdr(tc.header))
						if res.code != tc.status {
							t.Fatalf("PUT role \"\" = %d %s, want %d", res.code, res.raw, tc.status)
						}
						if body, _ := res.body["error"].(map[string]any); body["code"] == "edition_required" {
							t.Fatalf("refusal = %s, want the licensed build's refusal, not the edition's", res.raw)
						}
					})
				}
				assertGroupUnchanged(t, h, tenant, local.Group)
				assertGroupUnchanged(t, h, other, foreign.Group)
			})
		})
	}
}

// assertGroupUnchanged fails when the stored group differs from want or a
// scim.group.role.map event names it.
func assertGroupUnchanged(t *testing.T, h *harness, tenant model.TenantID, want model.UserGroup) {
	t.Helper()
	current := authtest.Read(t, h.authr, tenant, want.ID)
	if current.Group.MappedRole != want.MappedRole || current.Group.Version != want.Version {
		t.Fatalf("a refused write changed the group: mapped %q version %d, want %q version %d",
			current.Group.MappedRole, current.Group.Version, want.MappedRole, want.Version)
	}
	if audits := groupRoleEditionAudits(t, h, want.ID); len(audits) != 0 {
		t.Fatalf("a refused write was audited: %+v", audits)
	}
}

func groupRoleEditionUser(t *testing.T, h *harness, actor auth.Principal, tenant model.TenantID, email, role string) (model.ID, string) {
	t.Helper()
	u, err := h.authr.CreateUser(context.Background(), actor, auth.NewUser{
		Email: email, Password: "password-123", Tenant: tenant, Role: role,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.mutateUser(u.ID, func(u *model.User) { u.PasswordChangeRequired = false })
	return u.ID, groupRoleEditionLogin(t, h, email)
}

func groupRoleEditionLogin(t *testing.T, h *harness, email string) string {
	t.Helper()
	login := h.do(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": email, "password": "password-123"}, nil)
	if login.code != http.StatusOK {
		t.Fatalf("login %s = %d %s", email, login.code, login.raw)
	}
	return login.body["token"].(string)
}

// groupRoleEditionRoleAt signs email in anew and returns its effective role in tenant.
func groupRoleEditionRoleAt(t *testing.T, h *harness, email string, tenant model.TenantID) string {
	t.Helper()
	p, err := h.authr.Authenticate(context.Background(), groupRoleEditionLogin(t, h, email))
	if err != nil {
		t.Fatal(err)
	}
	role, _ := p.RoleIn(tenant)
	return role
}

type groupRoleEditionAudit struct{ actor, role string }

func groupRoleEditionAudits(t *testing.T, h *harness, group model.ID) []groupRoleEditionAudit {
	t.Helper()
	ctx := context.Background()
	var out []groupRoleEditionAudit
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		return as.Audit().(store.CanonicalWalker).WalkCanonical(ctx, 1, func(event model.AuditEvent, raw string, _ []byte) error {
			if event.Action != "scim.group.role.map" || event.TargetID != group {
				return nil
			}
			var meta map[string]any
			if err := json.Unmarshal([]byte(raw), &meta); err != nil {
				return err
			}
			role, _ := meta["role"].(string)
			out = append(out, groupRoleEditionAudit{actor: event.Actor, role: role})
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}
