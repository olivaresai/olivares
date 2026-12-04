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
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// departmentReaderModule stands in for the Business governance module: it answers which
// departments a caller may read (api.DepartmentReader) and mounts no route.
type departmentReaderModule struct{ visible map[model.ID]bool }

func (departmentReaderModule) APINamespace() string           { return "deptreader" }
func (departmentReaderModule) APIRoutes(api.RouteRegistrar)   {}
func (departmentReaderModule) Permissions() []auth.Permission { return nil }
func (m *departmentReaderModule) ReadableDepartments(context.Context, store.Scope, api.ModuleContext) (map[model.ID]bool, error) {
	return m.visible, nil
}

// A member reads the departments they are in, and only those (row 3, second
// half): the department list answers the departments the build's department reader
// names for them, a department outside it does not exist for them (404), and the list
// and the read of a department are refused (403 tenant:read) where no reader is wired,
// as in Olivares AI Community. A person with an organization-wide role reads every
// department, as before.
func TestAMemberReadsOnlyTheDepartmentsTheyAreIn(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reader bool
	}{{"with the Business department reader", true}, {"with no department reader", false}} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &departmentReaderModule{}
			var modules []api.Module
			if tc.reader {
				modules = append(modules, reader)
			}
			h := newHarnessOpts(t, func(o *api.Options) {
				o.PrincipalEvidenceProducer = o.Authenticator
				o.Authenticator.SetMemberRoleGate(func() error { return nil })
			}, modules...)
			owner := h.adminLogin()
			tenant := h.createOrg(owner, "arnela")
			h.elevate(owner)
			hdr := tenantHdr(tenant)
			department := func(slug string) string {
				t.Helper()
				ws := h.do("POST", "/v1/workspaces", owner, map[string]any{"name": slug, "slug": slug}, hdr)
				if ws.code != http.StatusCreated {
					t.Fatalf("department %s = %d", slug, ws.code)
				}
				return ws.body["id"].(string)
			}
			sales, support := department("sales"), department("support")
			reader.visible = map[model.ID]bool{model.ID(sales): true}
			person := func(email, role string) string {
				t.Helper()
				if u := h.do("POST", "/v1/users", owner, map[string]any{"email": email, "password": "memberpass1", "tenant": tenant.String(), "role": role}, hdr); u.code != http.StatusCreated {
					t.Fatalf("%s as %s = %d", email, role, u.code)
				}
				login := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "memberpass1"}, nil)
				token, _ := login.body["token"].(string)
				if login.code != http.StatusOK || token == "" {
					t.Fatalf("%s signs in = %d", email, login.code)
				}
				return token
			}
			ana := person("ana@arnela.test", auth.RoleMember)
			vera := person("vera@arnela.test", auth.RoleViewer)

			list := h.do("GET", "/v1/workspaces", ana, nil, hdr)
			own := h.do("GET", "/v1/workspaces/"+sales, ana, nil, hdr)
			other := h.do("GET", "/v1/workspaces/"+support, ana, nil, hdr)
			if tc.reader {
				if list.code != http.StatusOK || !listsWorkspace(list, sales) || listsWorkspace(list, support) {
					t.Errorf("Ana, a member of Sales, lists the departments = %d %v, want Sales only", list.code, list.body["items"])
				}
				if own.code != http.StatusOK {
					t.Errorf("Ana reads Sales = %d, want 200", own.code)
				}
				if other.code != http.StatusNotFound {
					t.Errorf("Ana reads Support = %d, want 404", other.code)
				}
			} else {
				for name, r := range map[string]resp{"the list": list, "Sales": own, "Support": other} {
					if r.code != http.StatusForbidden {
						t.Errorf("Ana, a member, reads %s with no department reader = %d, want 403", name, r.code)
					}
				}
			}
			// An organization-wide role reads every department, reader or not.
			if r := h.do("GET", "/v1/workspaces", vera, nil, hdr); r.code != http.StatusOK || !listsWorkspace(r, sales) || !listsWorkspace(r, support) {
				t.Errorf("Vera, a viewer of the organization, lists the departments = %d %v, want both", r.code, r.body["items"])
			}
		})
	}
}

func listsWorkspace(r resp, id string) bool {
	items, _ := r.body["items"].([]any)
	for _, item := range items {
		if row, _ := item.(map[string]any); row["id"] == id {
			return true
		}
	}
	return false
}
