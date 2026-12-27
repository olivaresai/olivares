// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// What an administrator placed in a department reads of the organization: only what has a
// department's part. Each test asks as that person and as an administrator of the
// organization, who reads everything as before.

// The audit record and the security posture hold the acts of every department, and the
// record is one chain that verifies only as a whole: no department has a part of them to
// read, so every route refuses them.
func TestDepartmentAdministratorReadsNoOrganizationRecord(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)
	_, organization := h.roleUser(admin, tenant, "org@acme.io", auth.RoleAdmin)
	_, department := h.confinedUser(admin, tenant, "dept@acme.io", auth.RoleAdmin, h.createWorkspace(tenant, "payments"))

	for _, path := range []string{
		"/v1/audit", "/v1/audit/recent", "/v1/audit/blocks", "/v1/audit/verify",
		"/v1/audit/export", "/v1/audit/pubkey", "/v1/security/posture",
	} {
		if r := h.do("GET", path, department, nil, hdr); r.code != http.StatusForbidden || errCode(r) != "forbidden" {
			t.Errorf("department administrator GET %s = %d %s, want 403 forbidden", path, r.code, r.raw)
		}
		r := h.do("GET", path, organization, nil, hdr)
		// Without the export of the Business edition, a reader the route admits is answered 501.
		noExport := path == "/v1/audit/export" && r.code == http.StatusNotImplemented
		if r.code != http.StatusOK && !noExport {
			t.Errorf("organization administrator GET %s = %d %s, want 200", path, r.code, r.raw)
		}
	}

	// The questions asked inside the server get the routes' answer: a handler's own branch,
	// which asks inside the person's department (Admits), and the event log's reader (Allowed).
	ctx := context.Background()
	authorizer := auth.NewAuthorizer(h.gov.RequestEvaluator(), auth.WithScopedGrants(h.gov.ScopedGrants()))
	for _, reader := range []struct {
		name, token string
		reads       bool
	}{
		{"organization administrator", organization, true},
		{"department administrator", department, false},
	} {
		p, err := h.authr.Authenticate(ctx, reader.token)
		if err != nil {
			t.Fatalf("authenticate the %s: %v", reader.name, err)
		}
		if got := h.srv.Admits(ctx, auth.Request{Principal: p, Tenant: tenant, Permission: "audit:read", Resource: auth.ResourceFor("audit:read")}); got != reader.reads {
			t.Errorf("Admits(audit:read) of the %s = %t, want %t", reader.name, got, reader.reads)
		}
		if got := authorizer.Allowed(ctx, p, "audit:read", tenant); got != reader.reads {
			t.Errorf("Allowed(audit:read) of the %s = %t, want %t", reader.name, got, reader.reads)
		}
	}
}

// An invitation names no department and a person placed in one cannot invite, so the list
// is empty for them, as the roster and the groups leave out what is not of their department.
func TestDepartmentAdministratorListsNoInvitation(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)
	_, organization := h.roleUser(admin, tenant, "org@acme.io", auth.RoleAdmin)
	_, department := h.confinedUser(admin, tenant, "dept@acme.io", auth.RoleAdmin, h.createWorkspace(tenant, "payments"))

	if r := h.do("POST", "/v1/onboard", admin, map[string]any{
		"email": "invited@acme.io", "role": auth.RoleViewer, "mode": "invite", "delivery": "link",
	}, hdr); r.code != http.StatusCreated {
		t.Fatalf("invite = %d %s, want 201", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/invites", organization, nil, hdr); r.code != http.StatusOK || len(items(r)) != 1 {
		t.Fatalf("organization administrator GET /v1/invites = %d %s, want the one invitation", r.code, r.raw)
	}
	r := h.do("GET", "/v1/invites", department, nil, hdr)
	if list, ok := r.body["items"].([]any); r.code != http.StatusOK || !ok || len(list) != 0 {
		t.Errorf("department administrator GET /v1/invites = %d %s, want 200 with an empty list", r.code, r.raw)
	}
}

// An API token acts in the whole organization and belongs to no department, so the list of
// them (their names, roles, expiry and last use) is refused to a person placed in one. The
// refusal does not send them to ask for the role they hold, and whoami leaves the permission
// out, so the console does not offer them the list.
func TestDepartmentAdministratorListsNoToken(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)
	_, organization := h.roleUser(admin, tenant, "org@acme.io", auth.RoleAdmin)
	_, department := h.confinedUser(admin, tenant, "dept@acme.io", auth.RoleAdmin, h.createWorkspace(tenant, "payments"))
	issued := h.do("POST", "/v1/tokens", admin, map[string]any{
		"name": "release-pipeline", "tenant": tenant.String(), "role": auth.RoleAdmin,
	}, hdr)
	if issued.code != http.StatusCreated {
		t.Fatalf("issue a token = %d %s, want 201", issued.code, issued.raw)
	}
	pipeline, _ := issued.body["token"].(string)

	for _, path := range []string{"/v1/tokens", "/v1/tokens?include_revoked=true"} {
		for _, reader := range []struct{ name, token string }{
			{"organization administrator", organization}, {"administrator's API token", pipeline},
		} {
			if r := h.do("GET", path, reader.token, nil, hdr); r.code != http.StatusOK || !strings.Contains(r.raw, "release-pipeline") {
				t.Errorf("%s GET %s = %d %s, want 200 with the token", reader.name, path, r.code, r.raw)
			}
		}
		r := h.do("GET", path, department, nil, hdr)
		if r.code != http.StatusForbidden || errCode(r) != "forbidden" || strings.Contains(r.raw, "release-pipeline") {
			t.Errorf("department administrator GET %s = %d %s, want 403 forbidden", path, r.code, r.raw)
		}
		if !strings.Contains(errMessage(r), "Your role (admin) includes it") {
			t.Errorf("department administrator GET %s is told %q, want it to say their role is not what is missing", path, errMessage(r))
		}
	}
	if !permSet(t, whoamiGrant(t, h, organization, tenant.String()))["token:read"] {
		t.Error("whoami leaves token:read out of the organization administrator's permissions")
	}
	if permSet(t, whoamiGrant(t, h, department, tenant.String()))["token:read"] {
		t.Error("whoami gives token:read to the department administrator, whom the list refuses")
	}
}

// Whether a person has a second factor is read by who sees that person in the roster: an
// administrator placed in a department reads it of the people of that department. Every
// other account answers as one that does not exist, so the answer does not tell that it does.
func TestDepartmentAdministratorReadsTheSecondFactorOfTheirDepartment(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)
	payments, operations := h.createWorkspace(tenant, "payments"), h.createWorkspace(tenant, "operations")
	organizationID, organization := h.roleUser(admin, tenant, "org@acme.io", auth.RoleAdmin)
	departmentID, department := h.confinedUser(admin, tenant, "dept@acme.io", auth.RoleAdmin, payments)
	colleagueID, _ := h.confinedUser(admin, tenant, "colleague@acme.io", auth.RoleEditor, payments)
	elsewhereID, _ := h.confinedUser(admin, tenant, "elsewhere@acme.io", auth.RoleEditor, operations)

	status := func(token, id string) resp { return h.do("GET", "/v1/users/"+id+"/totp", token, nil, hdr) }
	unknown := status(department, model.NewID().String())
	if unknown.code != http.StatusNotFound {
		t.Fatalf("an account that does not exist = %d %s, want 404", unknown.code, unknown.raw)
	}
	for _, person := range []struct {
		name, id string
		reads    bool
	}{
		{"themselves", departmentID, true},
		{"a person of their department", colleagueID, true},
		{"a person of another department", elsewhereID, false},
		{"a member of the whole organization", organizationID, false},
	} {
		if r := status(organization, person.id); r.code != http.StatusOK {
			t.Errorf("organization administrator reads the factor of %s = %d %s, want 200", person.name, r.code, r.raw)
		}
		r := status(department, person.id)
		switch {
		case person.reads && r.code != http.StatusOK:
			t.Errorf("department administrator reads the factor of %s = %d %s, want 200", person.name, r.code, r.raw)
		case !person.reads && (r.code != unknown.code || errCode(r) != errCode(unknown) || errMessage(r) != errMessage(unknown)):
			t.Errorf("department administrator reads the factor of %s = %d %s, want the answer of an account that does not exist: %d %s",
				person.name, r.code, r.raw, unknown.code, unknown.raw)
		}
	}
}
