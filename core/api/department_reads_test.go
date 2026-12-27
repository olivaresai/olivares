// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// What the routes of this package that decide by themselves show an administrator placed in a
// department. The reads the scoped engine refuses are tested where that engine is composed
// (modules/governance/organization_reads_confinement_test.go).

// departmentToken creates a person with this role, placed in a department of the tenant, and
// signs them in.
func departmentToken(t *testing.T, h *harness, admin, email, role string, tenant model.TenantID) string {
	t.Helper()
	ctx := context.Background()
	var department model.ID
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Payments", Slug: "payments", Status: model.StatusActive})
		department = ws.ID
		return err
	}); err != nil {
		t.Fatalf("make the department: %v", err)
	}
	r := h.do("POST", "/v1/users", admin, map[string]any{
		"email": email, "password": "rolepass12", "tenant": tenant.String(), "role": role, "workspace_id": department.String(),
	}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("create %s in the department = %d %s", email, r.code, r.raw)
	}
	return h.login(email, "rolepass12")
}

// SCIM answers the directory of the whole organization (everyone's address, name and manager,
// and every group) and has no department's part, so a person placed in a department is refused
// its reads. The identity provider's token is placed in no department and reads as before.
// This holds in every edition: past the admission, a Community server answers 501 and a
// Business one answers the directory.
func TestDepartmentAdministratorReadsNoSCIMDirectory(t *testing.T) {
	h := newHarness(t)
	admin := h.elevatedAdmin()
	tenant := h.createOrg(admin, "scim-department")
	const colleague = "colleague@scim-department.test"
	member := h.onboardPassword(admin, tenant, colleague, auth.RoleViewer, fixtureSecret)
	provider := h.scimToken(h.principalOf(admin), tenant)
	department := departmentToken(t, h, admin, "department@scim-department.test", auth.RoleAdmin, tenant)

	for _, path := range []string{
		"/v1/scim/v2/Users",
		"/v1/scim/v2/Users?filter=" + url.QueryEscape(`userName eq "`+colleague+`"`),
		"/v1/scim/v2/Users/" + member.String(),
		"/v1/scim/v2/Groups",
		"/v1/scim/v2/Groups/" + model.NewID().String(),
	} {
		r := h.scim("GET", path, department, "")
		detail, _ := r.body["detail"].(string)
		if r.code != http.StatusForbidden || r.body["status"] != "403" || !strings.HasPrefix(detail, "workspace_confined:") {
			t.Errorf("department administrator GET %s = %d %s, want a SCIM 403 workspace_confined", path, r.code, r.raw)
		}
		if strings.Contains(r.raw, colleague) {
			t.Errorf("department administrator GET %s names a person of the organization: %s", path, r.raw)
		}
		if r := h.scim("GET", path, provider, ""); r.code == http.StatusUnauthorized || r.code == http.StatusForbidden {
			t.Errorf("the identity provider's token GET %s = %d %s, want it admitted", path, r.code, r.raw)
		}
	}
	// Only the reads are refused here: an event receiver answers in its own error shape (RFC 8935).
	if r := h.scim("POST", "/v1/scim/v2/Events", department, "not-a-jws"); r.code == http.StatusForbidden {
		t.Errorf("department administrator POST /Events = %d %s, want the receiver's own answer", r.code, r.raw)
	}
}

// An MCP server of the registry is the organization's and names no department, so the
// supply-chain read shows a person placed in one every other component and none of them.
func TestDepartmentAdministratorReadsNoMCPServerOfTheOrganization(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "supply-department")
	hdr := tenantHdr(tenant)
	h.srv.SetComponentEvidence(api.ComponentEvidence{Components: func(context.Context) []api.EvidenceComponent {
		return []api.EvidenceComponent{{ID: "claude", Kind: api.ComponentTool, Name: "Claude Code"}}
	}})
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		_, err := sc.MCPServers().Create(context.Background(), model.MCPServer{Name: "payroll", Transport: "stdio", Endpoint: "npx server-payroll", Version: "0.6.2", Status: model.StatusActive})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	for _, reader := range []struct {
		name, token string
		want        []string
	}{
		{"organization administrator", roleToken(t, h, admin, "organization@supply.example", auth.RoleAdmin, tenant), []string{"Claude Code", "payroll"}},
		{"department administrator", departmentToken(t, h, admin, "department@supply.example", auth.RoleAdmin, tenant), []string{"Claude Code"}},
	} {
		r := h.do("GET", "/v1/attestation/components", reader.token, nil, hdr)
		rows, _ := r.body["components"].([]any)
		var names []string
		for _, row := range rows {
			name, _ := row.(map[string]any)["name"].(string)
			names = append(names, name)
		}
		if r.code != http.StatusOK || !slices.Equal(names, reader.want) {
			t.Errorf("%s reads the components = %d %v, want 200 %v", reader.name, r.code, names, reader.want)
		}
	}
}
