// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

func TestGrantShape_Coverage(t *testing.T) {
	cases := []struct {
		name           string
		shape          assignmentShape
		wantForbidden  bool
		wantEdition    string
		wantCapability string
		wantTitleSub   string
	}{
		{
			name:           "folder to user with viewer role is Engineer folder-grants",
			shape:          assignmentShape{SubjectKind: "user", ScopeTree: "folder", Role: auth.RoleViewer},
			wantEdition:    license.EditionEngineer,
			wantCapability: "folder-grants",
			wantTitleSub:   "Granting a folder to a person",
		},
		{
			name:           "folder to user with editor role is Engineer folder-grants",
			shape:          assignmentShape{SubjectKind: "user", ScopeTree: "folder", Role: auth.RoleEditor},
			wantEdition:    license.EditionEngineer,
			wantCapability: "folder-grants",
			wantTitleSub:   "Granting a folder to a person",
		},
		{
			name:           "folder to user with expiry elevates to Business scoped-grants",
			shape:          assignmentShape{SubjectKind: "user", ScopeTree: "folder", Role: auth.RoleViewer, ExpiresAt: "2027-01-01T00:00:00Z"},
			wantEdition:    license.EditionBusiness,
			wantCapability: "scoped-grants",
			wantTitleSub:   "with an end date",
		},
		{
			name:           "workspace to department with class filter is Business",
			shape:          assignmentShape{SubjectKind: "department", ScopeTree: "workspace", Role: auth.RoleViewer, ScopeClass: "prod"},
			wantEdition:    license.EditionBusiness,
			wantCapability: "scoped-grants",
			wantTitleSub:   "Granting a workspace to a department with a class filter",
		},
		{
			name:           "helpdesk to user over the organization is Engineer shared providers",
			shape:          assignmentShape{SubjectKind: "user", ScopeTree: "tenant", Role: "helpdesk", RoleCustom: true},
			wantEdition:    license.EditionEngineer,
			wantCapability: "shared_providers",
			wantTitleSub:   "Giving a person the helpdesk role",
		},
		{
			name:           "helpdesk on a workspace is a custom role",
			shape:          assignmentShape{SubjectKind: "user", ScopeTree: "workspace", Role: "helpdesk", RoleCustom: true},
			wantEdition:    license.EditionBusiness,
			wantCapability: "scoped-grants",
			wantTitleSub:   "Granting a workspace to a person with a custom role",
		},
		{
			name:           "tenant to group with custom role is Business",
			shape:          assignmentShape{SubjectKind: "group", ScopeTree: "tenant", RoleCustom: true},
			wantEdition:    license.EditionBusiness,
			wantCapability: "scoped-grants",
			wantTitleSub:   "with a custom role",
		},
		{
			name:           "agent_group to member role names the member role",
			shape:          assignmentShape{SubjectKind: "role", SubjectRef: auth.RoleMember, ScopeTree: "agent_group", Role: auth.RoleAdmin},
			wantEdition:    license.EditionBusiness,
			wantCapability: "scoped-grants",
			wantTitleSub:   "Granting an agent group to the member role with the admin role",
		},
		{
			name:          "unknown subject_kind is forbidden",
			shape:         assignmentShape{SubjectKind: "unknown", ScopeTree: "folder", Role: auth.RoleViewer},
			wantForbidden: true,
		},
		{
			name:          "unknown scope_tree is forbidden",
			shape:         assignmentShape{SubjectKind: "user", ScopeTree: "cluster", Role: auth.RoleViewer},
			wantForbidden: true,
		},
		{
			name:          "unknown role without custom flag is forbidden",
			shape:         assignmentShape{SubjectKind: "user", ScopeTree: "folder", Role: "not-a-role"},
			wantForbidden: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := grantShape(tc.shape)
			if tc.wantForbidden {
				if !errors.Is(err, errForbidden) {
					t.Fatalf("err = %v, want errForbidden", err)
				}
				return
			}
			var placed *EditionRequiredError
			if !errors.As(err, &placed) {
				t.Fatalf("err = %v, want *EditionRequiredError", err)
			}
			if placed.Edition != tc.wantEdition {
				t.Fatalf("Edition = %q, want %q", placed.Edition, tc.wantEdition)
			}
			if placed.Capability != tc.wantCapability {
				t.Fatalf("Capability = %q, want %q", placed.Capability, tc.wantCapability)
			}
			if !strings.Contains(placed.Error(), tc.wantTitleSub) {
				t.Fatalf("Error() = %q, want substring %q", placed.Error(), tc.wantTitleSub)
			}
		})
	}
}

func TestBindingShape_Coverage(t *testing.T) {
	srv := &Server{}
	req := httptest.NewRequest(http.MethodPost, "/v1/m/sourcescope/bindings", nil)

	cases := []struct {
		name           string
		shape          assignmentShape
		wantForbidden  bool
		wantEdition    string
		wantCapability string
		wantTitleSub   string
	}{
		{
			name:           "mcp to user stays Engineer sourcescope",
			shape:          assignmentShape{SourceType: "mcp", ScopeTree: "user"},
			wantEdition:    license.EditionEngineer,
			wantCapability: "sourcescope",
			wantTitleSub:   "Assigning an MCP server to a person",
		},
		{
			name:           "mcp to user_group elevates to Business",
			shape:          assignmentShape{SourceType: "MCP", ScopeTree: "user_group"},
			wantEdition:    license.EditionBusiness,
			wantCapability: "sourcescope",
			wantTitleSub:   "Assigning an MCP server to a directory group",
		},
		{
			name:           "profile to workspace uses assigned-providers and department",
			shape:          assignmentShape{SourceType: "profile", ScopeTree: "workspace"},
			wantEdition:    license.EditionBusiness,
			wantCapability: "assigned-providers",
			wantTitleSub:   "Assigning a provider account to a department",
		},
		{
			name:           "model to workspace without placement service reports unclassified workspace",
			shape:          assignmentShape{SourceType: "model", ScopeTree: "workspace"},
			wantEdition:    license.EditionBusiness,
			wantCapability: "sourcescope",
			wantTitleSub:   "a workspace whose department status is unknown",
		},
		{
			name:           "model to member role elevates to Business",
			shape:          assignmentShape{SourceType: "model", ScopeTree: "role", ScopeRef: auth.RoleMember},
			wantEdition:    license.EditionBusiness,
			wantCapability: "sourcescope",
			wantTitleSub:   "Assigning a model to the member role",
		},
		{
			name:           "model to user with expiry elevates to Business",
			shape:          assignmentShape{SourceType: "model", ScopeTree: "user", ExpiresAt: "2027-01-01T00:00:00Z"},
			wantEdition:    license.EditionBusiness,
			wantCapability: "sourcescope",
			wantTitleSub:   "with an end date",
		},
		{
			name:          "unknown source_type is forbidden",
			shape:         assignmentShape{SourceType: "unknown", ScopeTree: "user"},
			wantForbidden: true,
		},
		{
			name:          "unknown scope_tree is forbidden",
			shape:         assignmentShape{SourceType: "mcp", ScopeTree: "planet"},
			wantForbidden: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := srv.bindingShape(req, tc.shape)
			if tc.wantForbidden {
				if !errors.Is(err, errForbidden) {
					t.Fatalf("err = %v, want errForbidden", err)
				}
				return
			}
			var placed *EditionRequiredError
			if !errors.As(err, &placed) {
				t.Fatalf("err = %v, want *EditionRequiredError", err)
			}
			if placed.Edition != tc.wantEdition || placed.Capability != tc.wantCapability {
				t.Fatalf("got (%q, %q), want (%q, %q)", placed.Edition, placed.Capability, tc.wantEdition, tc.wantCapability)
			}
			if !strings.Contains(placed.Error(), tc.wantTitleSub) {
				t.Fatalf("Error() = %q, want substring %q", placed.Error(), tc.wantTitleSub)
			}
		})
	}
}

func TestEditionShapeRefusal_Coverage(t *testing.T) {
	srv := &Server{}
	baseRefusal := NewEditionRequired(license.EditionEngineer, "folder-grants", "Granting a folder to a person")

	t.Run("non-EditionRequiredError passes through unchanged", func(t *testing.T) {
		other := errors.New("other")
		req := httptest.NewRequest(http.MethodPost, "/v1/m/governance/rbac/grants", strings.NewReader(`{}`))
		if got := srv.editionShapeRefusal(req, http.MethodPost, "/v1/m/governance/rbac/grants", other); got != other {
			t.Fatalf("got %v, want other", got)
		}
	})

	t.Run("non-POST or unrelated pattern passes through unchanged", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/m/governance/rbac/grants", nil)
		if got := srv.editionShapeRefusal(req, http.MethodGet, "/v1/m/governance/rbac/grants", baseRefusal); got != baseRefusal {
			t.Fatalf("GET should pass through, got %v", got)
		}
		reqOther := httptest.NewRequest(http.MethodPost, "/v1/agents", strings.NewReader(`{"a":1}`))
		if got := srv.editionShapeRefusal(reqOther, http.MethodPost, "/v1/agents", baseRefusal); got != baseRefusal {
			t.Fatalf("other pattern should pass through, got %v", got)
		}
	})

	t.Run("empty body or empty JSON object keeps base refusal", func(t *testing.T) {
		reqEmpty := httptest.NewRequest(http.MethodPost, "/v1/m/governance/rbac/grants", strings.NewReader("   "))
		if got := srv.editionShapeRefusal(reqEmpty, http.MethodPost, "/v1/m/governance/rbac/grants", baseRefusal); got != baseRefusal {
			t.Fatalf("blank body got %v, want baseRefusal", got)
		}
		reqObj := httptest.NewRequest(http.MethodPost, "/v1/m/governance/rbac/grants", strings.NewReader(`{}`))
		if got := srv.editionShapeRefusal(reqObj, http.MethodPost, "/v1/m/governance/rbac/grants", baseRefusal); got != baseRefusal {
			t.Fatalf("empty object got %v, want baseRefusal", got)
		}
	})

	t.Run("oversized or invalid JSON returns errForbidden", func(t *testing.T) {
		oversized := bytes.Repeat([]byte("a"), editionShapeBodyLimit+1)
		reqBig := httptest.NewRequest(http.MethodPost, "/v1/m/governance/rbac/grants", bytes.NewReader(oversized))
		if got := srv.editionShapeRefusal(reqBig, http.MethodPost, "/v1/m/governance/rbac/grants", baseRefusal); !errors.Is(got, errForbidden) {
			t.Fatalf("oversized got %v, want errForbidden", got)
		}
		reqBad := httptest.NewRequest(http.MethodPost, "/v1/m/governance/rbac/grants", strings.NewReader(`not-json`))
		if got := srv.editionShapeRefusal(reqBad, http.MethodPost, "/v1/m/governance/rbac/grants", baseRefusal); !errors.Is(got, errForbidden) {
			t.Fatalf("invalid json got %v, want errForbidden", got)
		}
	})

	t.Run("valid grant and binding bodies classify into specific EditionRequiredError", func(t *testing.T) {
		reqGrant := httptest.NewRequest(http.MethodPost, "/v1/m/governance/rbac/grants",
			strings.NewReader(`{"subject_kind":"department","scope_tree":"workspace","role":"viewer"}`))
		gotGrant := srv.editionShapeRefusal(reqGrant, http.MethodPost, "/v1/m/governance/rbac/grants", baseRefusal)
		var placed *EditionRequiredError
		if !errors.As(gotGrant, &placed) || placed.Edition != license.EditionBusiness {
			t.Fatalf("grant refusal = %v, want Business EditionRequiredError", gotGrant)
		}

		reqBind := httptest.NewRequest(http.MethodPost, "/v1/m/sourcescope/bindings",
			strings.NewReader(`{"source_type":"profile","scope_tree":"workspace"}`))
		gotBind := srv.editionShapeRefusal(reqBind, http.MethodPost, "/v1/m/sourcescope/bindings", baseRefusal)
		if !errors.As(gotBind, &placed) || placed.Capability != "assigned-providers" {
			t.Fatalf("binding refusal = %v, want assigned-providers EditionRequiredError", gotBind)
		}
	})
}

func TestDepartmentConstantsAndEditionError_Coverage(t *testing.T) {
	if PlacementUnknown == PlacementPlain || PlacementPlain == PlacementDepartment || PlacementUnknown == PlacementDepartment {
		t.Fatal("WorkspacePlacement constants must be distinct")
	}
	if ErrDepartmentsUnavailable == nil || ErrDepartmentsUnavailable.Error() == "" {
		t.Fatal("ErrDepartmentsUnavailable must be non-nil with message")
	}

	edErr := NewEditionRequired(license.EditionBusiness, "departments", "Department structure")
	if edErr.ClientMessage() != edErr.Error() {
		t.Fatalf("ClientMessage() = %q, want %q", edErr.ClientMessage(), edErr.Error())
	}
	if !strings.Contains(edErr.Error(), "Olivares AI Business") {
		t.Fatalf("Error() = %q, want edition name", edErr.Error())
	}
}
