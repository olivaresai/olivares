// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/modules/governance"
	schemasourcescope "github.com/olivaresai/olivares/modules/schema/sourcescope"
)

// The Community answers to creating a department, to granting a folder and to assigning providers,
// as an internal design note (not shipped) places them: local groups and departments are Business (I8), a folder
// granted to a person is Engineer (T8), every other grant shape is Business (T9), and providers
// and AI tools assigned to people, groups or departments are Business (P12).
// A Community build refuses each, naming the edition that has it; the shapes that build them are
// tested in the licensed builds.

// wantCommunityRefusal asserts a 403 edition_required naming edition.
func wantCommunityRefusal(t *testing.T, what string, code int, raw []byte, edition string) {
	t.Helper()
	var refusal routeRefusal
	_ = json.Unmarshal(raw, &refusal)
	if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != edition {
		t.Errorf("%s in Community = %d %s; want 403 edition_required naming %s", what, code, raw, edition)
	}
}

// Step 1: a department is a local group (I8: Business). The Community build wires no department
// port, so creating one, and filling it, answers 501 departments_unavailable naming Business,
// as every department write does there (core/api/departments.go).
func TestCommunityCreatesLocalGroupAndRoster(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for what, call := range map[string][2]string{
		"POST /v1/groups (a department)":                  {http.MethodPost, "/v1/groups"},
		"PUT /v1/groups/{id}/members/{user} (its roster)": {http.MethodPut, "/v1/groups/00000000-0000-0000-0000-000000000001/members/00000000-0000-0000-0000-000000000002"},
	} {
		code, raw := h.req(call[0], call[1], h.adminToken, h.tenantA, map[string]any{"name": "Contabilidad"})
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusNotImplemented || refusal.Error.Code != "departments_unavailable" || !strings.Contains(refusal.Error.Message, "Business edition") {
			t.Errorf("%s in Community = %d %s; want 501 departments_unavailable naming the Business edition", what, code, raw)
		}
	}
}

// Step 2: a folder granted to a person, to work or to read, is Engineer (T8). The Community build
// refuses both with 403 edition_required naming Engineer, the route family's code. The Business
// shapes of the same body (a group or a department, an end date: T9) are not asserted here.
func TestCommunityFolderGrantShapes(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for name, role := range map[string]string{"to work": "editor", "to read": "viewer"} {
		body := map[string]any{"subject_kind": "user", "subject_ref": "00000000-0000-0000-0000-000000000002", "scope_tree": "folder", "scope_ref": "ws-1", "role": role}
		code, raw := h.req(http.MethodPost, "/v1/m/governance/rbac/grants", h.adminToken, h.tenantA, body)
		wantCommunityRefusal(t, "POST /v1/m/governance/rbac/grants (a folder to a person, "+name+")", code, raw, "engineer")
	}
}

// Every other shape of a folder grant is Business (T9: a folder granted to a group or a
// department, an end date, every other grant shape). A Community build refuses each naming
// Business, the edition that has it, with the code of the route family (403 edition_required,
// capability scoped-grants), never Engineer, which does not have it either.
func TestCommunityFolderGrantBusinessShapes(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	person := map[string]any{"subject_kind": "user", "subject_ref": "00000000-0000-0000-0000-000000000002", "scope_tree": "folder", "scope_ref": "ws-1", "role": "editor"}
	shape := func(change map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range person {
			out[k] = v
		}
		for k, v := range change {
			out[k] = v
		}
		return out
	}
	for name, body := range map[string]map[string]any{
		"case-insensitive group field": {"SUBJECT_KIND": "group", "subject_ref": "00000000-0000-0000-0000-000000000003", "scope_tree": "folder", "scope_ref": "ws-1", "role": "editor"},
		"a folder to a group":          shape(map[string]any{"subject_kind": "group", "subject_ref": "00000000-0000-0000-0000-000000000003"}),
		"a folder to a department":     shape(map[string]any{"subject_kind": "department", "subject_ref": "00000000-0000-0000-0000-000000000003"}),
		"a folder with an end date":    shape(map[string]any{"expires_at": "2030-01-01T00:00:00Z"}),
		"a workspace scope":            shape(map[string]any{"scope_tree": "workspace"}),
		"the admin role on a folder":   shape(map[string]any{"role": "admin"}),
		"a folder with a class filter": shape(map[string]any{"scope_class": "confidential"}),
	} {
		code, raw := h.req(http.MethodPost, "/v1/m/governance/rbac/grants", h.adminToken, h.tenantA, body)
		wantCommunityShapeRefusal(t, "POST /v1/m/governance/rbac/grants ("+name+")", code, raw, "business", "scoped-grants")
	}
}

// Providers and AI tools assigned to people, groups or departments are Business (P12). A
// Community build refuses such a binding naming Business (403 edition_required, capability
// assigned-providers); P6 places the source bindings themselves at Engineer, and a binding that
// assigns no provider or tool to people keeps that answer.
func TestCommunityProfileBindingShapes(t *testing.T) {
	h, arm := communityGateHarness(t)
	registerShapeWorkspace(t, h, "ws-1", "")
	arm()
	for name, body := range map[string]map[string]any{
		"a profile to a person":            {"source_type": "profile", "source_ref": "ppf_00000000-0000-0000-0000-000000000004", "scope_tree": "user", "scope_ref": "00000000-0000-0000-0000-000000000002", "effect": "allow"},
		"a profile to a department":        {"source_type": "profile", "source_ref": "ppf_00000000-0000-0000-0000-000000000004", "scope_tree": "user_group", "scope_ref": "00000000-0000-0000-0000-000000000003", "effect": "allow"},
		"a tool on a department workspace": {"source_type": "tool", "source_ref": "claude", "scope_tree": "workspace", "scope_ref": "sales", "effect": "allow"},
		"a normalized profile binding":     {"source_type": " PROFILE ", "source_ref": "ppf_00000000-0000-0000-0000-000000000004", "scope_tree": " USER ", "scope_ref": "00000000-0000-0000-0000-000000000002", "effect": "allow"},
		"case-insensitive tool field":      {"SOURCE_TYPE": "tool", "source_ref": "claude", "scope_tree": "user", "scope_ref": "00000000-0000-0000-0000-000000000002", "effect": "allow"},
		"a tool assigned by role":          {"source_type": "tool", "source_ref": "claude", "scope_tree": "role", "scope_ref": "editor", "effect": "allow"},
		"a tool to a person":               {"source_type": "tool", "source_ref": "claude", "scope_tree": "user", "scope_ref": "00000000-0000-0000-0000-000000000002", "effect": "allow"},
		"a tool to a department":           {"source_type": "tool", "source_ref": "claude", "scope_tree": "user_group", "scope_ref": "00000000-0000-0000-0000-000000000003", "effect": "allow"},
	} {
		code, raw := h.req(http.MethodPost, "/v1/m/sourcescope/bindings", h.adminToken, h.tenantA, body)
		wantCommunityShapeRefusal(t, "POST /v1/m/sourcescope/bindings ("+name+")", code, raw, "business", "assigned-providers")
	}
	// P6 needs Engineer for a known T7 workspace. Without a department reader,
	// its status is unknown and the refusal names the higher edition (P6 + T7/I8).
	code, raw := h.req(http.MethodPost, "/v1/m/sourcescope/bindings", h.adminToken, h.tenantA,
		map[string]any{"source_type": "mcp", "source_ref": "service-1", "scope_tree": "workspace", "scope_ref": "ws-1", "effect": "allow"})
	wantCommunityShapeRefusal(t, "POST /v1/m/sourcescope/bindings (an MCP source on a workspace)", code, raw, "business", "")
}

// wantCommunityShapeRefusal asserts a 403 edition_required naming edition and, when given, the
// capability.
func wantCommunityShapeRefusal(t *testing.T, what string, code int, raw []byte, edition, capability string) {
	t.Helper()
	var refusal routeRefusal
	_ = json.Unmarshal(raw, &refusal)
	if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != edition ||
		(capability != "" && refusal.Error.Capability != capability) {
		t.Errorf("%s in Community = %d %s; want 403 edition_required naming %s (capability %q)", what, code, raw, edition, capability)
	}
}

type expectedShapeKind struct{ name, row, edition string }

func wantShape(t *testing.T, h *harness, route string, body any, edition, title, rows string) {
	t.Helper()
	code, raw := h.req("POST", route, h.adminToken, h.tenantA, body)
	var got routeRefusal
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := title + " is part of Olivares AI " + map[string]string{"engineer": "Engineer", "business": "Business"}[edition] + "."
	if code != http.StatusForbidden || got.Error.Code != "edition_required" || got.Error.Edition != edition || got.Error.Message != want {
		t.Errorf("EDITIONS %s: got %d %s, want 403 edition_required %s %q", rows, code, raw, edition, want)
	}
}

// The admission catalog and these independently specified EDITIONS rows must
// agree before another source or recipient can ship.
func TestCommunityBindingRefusalReasons(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	sources := map[string]expectedShapeKind{
		"mcp": {"an MCP server", "P6", "engineer"}, "model": {"a model", "P6", "engineer"},
		"provider": {"a model provider", "P6", "engineer"}, "knowledge": {"a knowledge source", "P6", "engineer"},
		"data": {"a data source", "P6", "engineer"}, "profile": {"a provider account", "P12", "business"},
		"tool": {"an AI tool", "P12", "business"}, "template": {"a session template", "R25", "business"},
		"instructions": {"instructions", "R25", "business"}, "approval-policy": {"an approval policy", "R22", "business"},
		"dlp-ruleset": {"a DLP ruleset", "R4", "engineer"},
	}
	recipients := map[string]expectedShapeKind{
		"user": {"a person", "I1", "community"}, "user_group": {"a directory group", "I8", "business"},
		"workspace": {"a workspace whose department status is unknown", "T7/I8", "business"}, "role": {"a built-in role", "R1", "community"},
		"agent_group": {"an agent group", "I9", "business"}, "agent": {"an agent", "M3", "engineer"},
		"session": {"a session", "S2", "community"}, "folder": {"a registered folder", "T7", "community"},
	}
	src, rcpt := schemasourcescope.BindingKinds()
	if !slices.Equal(src, slices.Sorted(maps.Keys(sources))) || !slices.Equal(rcpt, slices.Sorted(maps.Keys(recipients))) {
		t.Fatalf("every admitted shape needs an EDITIONS row: sources %v, recipients %v", src, rcpt)
	}
	const route = "/v1/m/sourcescope/bindings"
	for source, thing := range sources {
		for tree, recipient := range recipients {
			departmental := thing.row == "R25" || thing.row == "R22" || thing.row == "R4"
			if departmental && tree != "workspace" && tree != "user_group" && !(thing.row == "R4" && tree == "user") { //nolint:staticcheck // QF1001: the positive pair names the one exception, R4 granted to a person
				continue
			}
			ref := "00000000-0000-0000-0000-000000000002"
			if tree == "workspace" {
				ref = "plain"
				if departmental || thing.row == "P12" {
					recipient = expectedShapeKind{"a department", "I8", "business"}
				}
			}
			if tree == "role" {
				ref = "viewer"
			}
			sourceRef := "00000000-0000-0000-0000-000000000001"
			switch source {
			case "profile":
				sourceRef = "ppf_" + sourceRef
			case "tool":
				sourceRef = "claude"
			}
			t.Run(source+"/"+tree, func(t *testing.T) {
				edition := thing.edition
				if recipient.edition == "business" {
					edition = "business"
				}
				wantShape(t, h, route, map[string]string{"source_type": source, "source_ref": sourceRef, "scope_tree": tree, "scope_ref": ref}, edition, "Assigning "+thing.name+" to "+recipient.name, thing.row+" + "+recipient.row)
			})
		}
	}
	wantShape(t, h, route, map[string]string{"source_type": "mcp", "source_ref": "server", "scope_tree": "role", "scope_ref": "member"}, "business", "Assigning an MCP server to the member role", "P6 + I10")
	wantShape(t, h, route, map[string]string{"source_type": "mcp", "source_ref": "server", "scope_tree": "user", "scope_ref": "person", "expires_at": "2030-01-01T00:00:00Z"}, "business", "Assigning an MCP server to a person with an end date", "P6 + I1 + R23")
}

func TestCommunityGrantRefusalReasons(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	covered := map[string]map[string]bool{"subject_kind": {}, "scope_tree": {}, "role": {}}
	for _, c := range []struct {
		subject, ref, scope, role, expiry, class string
		custom                                   bool
		edition, reason, rows                    string
	}{
		{"user", "person", "folder", "viewer", "", "", false, "engineer", "Granting a folder to a person", "T8 + I1"},
		{"user", "person", "folder", "editor", "", "", false, "engineer", "Granting a folder to a person", "T8 + I1"},
		{"role", "viewer", "folder", "viewer", "", "", false, "business", "Granting a folder to a built-in role", "T9 + R1"},
		{"role", "member", "folder", "viewer", "", "", false, "business", "Granting a folder to the member role", "T9 + I10"},
		{"group", "group", "folder", "viewer", "", "", false, "business", "Granting a folder to a directory group", "T9 + I8"},
		{"department", "dept", "folder", "editor", "", "", false, "business", "Granting a folder to a department", "T9 + I8"},
		{"user", "person", "folder", "viewer", "2030-01-01T00:00:00Z", "", false, "business", "Granting a folder to a person with an end date", "T9 + R23 + I1"},
		{"user", "person", "folder", "viewer", "", "sensitive", false, "business", "Granting a folder to a person with a class filter", "T9 + I1"},
		{"user", "person", "folder", "custom", "", "", true, "business", "Granting a folder to a person with a custom role", "T9 + R20 + I1"},
		{"user", "person", "folder", "admin", "", "", false, "business", "Granting a folder to a person with the admin role", "T9 + R1 + I1"},
		{"user", "person", "folder", "owner", "", "", false, "business", "Granting a folder to a person with the owner role", "T9 + R1 + I1"},
		{"user", "person", "folder", "member", "", "", false, "business", "Granting a folder to a person with the member role", "T9 + I10 + I1"},
		{"user", "person", "workspace", "editor", "", "", false, "business", "Granting a workspace to a person", "T9 + T7 + I1"},
		{"user", "person", "agent_group", "editor", "", "", false, "business", "Granting an agent group to a person", "T9 + I9 + I1"},
		{"user", "person", "tenant", "viewer", "", "", false, "business", "Granting an organization to a person", "T9 + I1"},
	} {
		if c.rows == "" {
			t.Fatalf("missing EDITIONS rows for %s", c.reason)
		}
		covered["subject_kind"][c.subject] = true
		covered["scope_tree"][c.scope] = true
		if !c.custom {
			covered["role"][c.role] = true
		}
		t.Run(c.rows+"/"+c.reason, func(t *testing.T) {
			wantShape(t, h, "/v1/m/governance/rbac/grants", map[string]any{"subject_kind": c.subject, "subject_ref": c.ref, "scope_tree": c.scope, "scope_ref": "resource", "role": c.role, "expires_at": c.expiry, "scope_class": c.class, "role_custom": c.custom}, c.edition, c.reason, c.rows)
		})
	}
	doc, ok := governance.New().OperationDocumentation(http.MethodPost, "/rbac/grants")
	if !ok {
		t.Fatal("the grant route has no request schema")
	}
	var schema struct {
		Content map[string]struct {
			Schema struct {
				Properties map[string]struct{ Enum []string }
			}
		}
	}
	raw, err := json.Marshal(doc.RequestBody)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	fields := schema.Content["application/json"].Schema.Properties
	for _, field := range []string{"subject_kind", "scope_tree", "role"} {
		kinds := fields[field].Enum
		if field == "role" {
			kinds = auth.BuiltinRoles
		}
		if len(kinds) == 0 {
			t.Fatalf("the grant contract has no %s kinds", field)
		}
		for _, kind := range kinds {
			if !covered[field][kind] {
				t.Errorf("grant %s=%s has no refusal test citing its EDITIONS rows", field, kind)
			}
		}
	}
	for route, body := range map[string]map[string]string{
		"/v1/m/governance/rbac/grants": {"subject_kind": "unknown", "scope_tree": "folder", "role": "viewer"},
		"/v1/m/sourcescope/bindings":   {"source_type": "mcp", "scope_tree": "unknown"},
	} {
		code, raw := h.req("POST", route, h.adminToken, h.tenantA, body)
		var response routeRefusal
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatal(err)
		}
		if code != 403 || response.Error.Code != "forbidden" || response.Error.Edition != "" {
			t.Errorf("unrecorded recipient on %s: got %d %s, want 403 without an edition", route, code, raw)
		}
	}
}
