// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const editionShapeBodyLimit = 64 << 10

type assignmentKind struct {
	name, edition, row string
}

// These are the things assigned. A provider catalog entry ("provider") and a
// provisioned provider account ("profile") are different source kinds.
var bindingSources = map[string]assignmentKind{
	"mcp":             {"an MCP server", license.EditionEngineer, "P6"},
	"model":           {"a model", license.EditionEngineer, "P6"},
	"provider":        {"a model provider", license.EditionEngineer, "P6"},
	"knowledge":       {"a knowledge source", license.EditionEngineer, "P6"},
	"data":            {"a data source", license.EditionEngineer, "P6"},
	"profile":         {"a provider account", license.EditionBusiness, "P12"},
	"tool":            {"an AI tool", license.EditionBusiness, "P12"},
	"instructions":    {"instructions", license.EditionBusiness, "R25"},
	"template":        {"a session template", license.EditionBusiness, "R25"},
	"approval-policy": {"an approval policy", license.EditionBusiness, "R22"},
	"dlp-ruleset":     {"a DLP ruleset", license.EditionEngineer, "R4"},
}

var bindingRecipients = map[string]assignmentKind{
	"user":        {"a person", license.EditionCommunity, "I1"},
	"user_group":  {"a directory group", license.EditionBusiness, "I8"},
	"role":        {"a built-in role", license.EditionCommunity, "R1"},
	"folder":      {"a registered folder", license.EditionCommunity, "T7"},
	"agent_group": {"an agent group", license.EditionBusiness, "I9"},
	"session":     {"a session", license.EditionCommunity, "S2"},
	"agent":       {"an agent", license.EditionEngineer, "M3"},
}

var (
	plainWorkspace        = assignmentKind{"a registered workspace", license.EditionCommunity, "T7"}
	department            = assignmentKind{"a department", license.EditionBusiness, "I8"}
	unclassifiedWorkspace = assignmentKind{"a workspace whose department status is unknown", license.EditionBusiness, "T7/I8"}
	memberRole            = assignmentKind{"the member role", license.EditionBusiness, "I10"}
)

type assignmentShape struct {
	SourceType  string `json:"source_type"`
	SubjectKind string `json:"subject_kind"`
	SubjectRef  string `json:"subject_ref"`
	ScopeTree   string `json:"scope_tree"`
	ScopeRef    string `json:"scope_ref"`
	Role        string `json:"role"`
	RoleCustom  bool   `json:"role_custom"`
	ExpiresAt   string `json:"expires_at"`
	ScopeClass  string `json:"scope_class"`
}

func grantShape(g assignmentShape) error {
	var recipient string
	switch strings.TrimSpace(g.SubjectKind) {
	case "user":
		recipient = "a person" // I1
	case "role": // R1, I10
		recipient = "a built-in role"
		if strings.TrimSpace(g.SubjectRef) == auth.RoleMember {
			recipient = memberRole.name
		}
	case "group":
		recipient = "a directory group" // I8
	case "department":
		recipient = "a department" // I8
	default:
		return errForbidden
	}
	tree := strings.TrimSpace(g.ScopeTree)
	scope, ok := map[string]string{"folder": "a folder", "workspace": "a workspace", "tenant": "an organization", "agent_group": "an agent group"}[tree]
	if !ok {
		return errForbidden
	}
	title := "Granting " + scope + " to " + recipient
	edition, capability := license.EditionBusiness, "scoped-grants" // T9
	role := strings.TrimSpace(g.Role)
	switch {
	case strings.TrimSpace(g.ExpiresAt) != "":
		title += " with an end date" // R23
	case strings.TrimSpace(g.ScopeClass) != "":
		title += " with a class filter"
	case g.RoleCustom && role == "helpdesk" && tree == "tenant" && recipient == "a person":
		// P5: the one ready-made role Engineer carries.
		edition, capability, title = license.EditionEngineer, "shared_providers", "Giving a person the helpdesk role"
	case g.RoleCustom:
		title += " with a custom role" // R20
	case role == auth.RoleViewer || role == auth.RoleEditor:
		if tree == "folder" && recipient == "a person" {
			edition, capability = license.EditionEngineer, "folder-grants"
		} // T8
	case auth.IsRole(role):
		title += " with the " + role + " role"
	default:
		return errForbidden
	}
	return NewEditionRequired(edition, capability, title)
}

func (s *Server) bindingShape(r *http.Request, b assignmentShape) error {
	source, ok := bindingSources[strings.ToLower(strings.TrimSpace(b.SourceType))]
	if !ok {
		return errForbidden
	}
	tree := strings.ToLower(strings.TrimSpace(b.ScopeTree))
	recipient, ok := bindingRecipients[tree]
	switch tree {
	case "workspace":
		// These assignments explicitly target the department represented by
		// this workspace, including one that was previously a plain root.
		switch source.row {
		case "P12", "R25", "R22", "R4":
			recipient = department
		default:
			recipient = s.workspaceRecipient(r, strings.TrimSpace(b.ScopeRef))
		}
	case "role":
		if strings.TrimSpace(b.ScopeRef) == auth.RoleMember {
			recipient = memberRole
		}
	default:
		if !ok {
			return errForbidden
		}
	}
	edition := source.edition
	if !license.EditionCovers(edition, recipient.edition) {
		edition = recipient.edition
	}
	title := "Assigning " + source.name + " to " + recipient.name
	capability := "sourcescope"
	if source.row == "P12" {
		capability = "assigned-providers"
	}
	if strings.TrimSpace(b.ExpiresAt) != "" {
		title += " with an end date"
		edition = license.EditionBusiness // R23
	}
	return NewEditionRequired(edition, capability, title)
}

// A distinction may be disclosed only to a reader of all its evidence. The
// evidence is read by the installed department service's placement reader
// (DepartmentPlacement); without it even the administrator gets the unknown answer.
func (s *Server) workspaceRecipient(r *http.Request, slug string) assignmentKind {
	if s.departments == nil || s.placement == nil {
		return unclassifiedWorkspace
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	p, authenticated := principalFrom(ctx)
	tenant, err := s.resolveTenant(r, p)
	if !authenticated || err != nil {
		return unclassifiedWorkspace
	}
	if _, member := p.RoleIn(tenant); !member && !p.Superadmin {
		return unclassifiedWorkspace
	}
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		return unclassifiedWorkspace
	}
	if !s.canReadWorkspacePlacement(ctx, p, tenant) {
		return unclassifiedWorkspace
	}
	if slug == "" {
		slug = model.DefaultWorkspaceSlug
	}
	var workspace model.Workspace
	err = s.st.View(ctx, tenant, func(sc store.Scope) error {
		rows, _, err := sc.Workspaces().List(ctx, model.Query{Filters: []model.Filter{{Column: "slug", Op: model.OpEq, Value: slug}}, Limit: 1})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return store.ErrNotFound
		}
		workspace = rows[0]
		return nil
	})
	if err != nil {
		return unclassifiedWorkspace
	}
	// Match the resource checked by GET /v1/workspaces/{id}. An entity-level
	// deny can narrow the collection permission checked before the lookup.
	const read auth.Permission = "tenant:read"
	resource := auth.ResourceFor(read)
	resource.ID = workspace.ID.String()
	if _, err := s.admit(ctx, auth.Request{Principal: p, Tenant: tenant, Permission: read, Resource: resource}, errForbidden, ungovernedRoute); err != nil {
		return unclassifiedWorkspace
	}
	switch placement, err := s.placement.WorkspacePlacement(ctx, tenant, workspace.ID, slug); {
	case err != nil:
		return unclassifiedWorkspace
	case placement == PlacementDepartment:
		return department
	case placement == PlacementPlain:
		return plainWorkspace
	default:
		return unclassifiedWorkspace
	}
}

// Match the tenant-wide collection reads before looking up even the workspace.
// Governance also checks its grants' row filter and that ceilings are visible
// through its policy collection in this build.
func (s *Server) canReadWorkspacePlacement(ctx context.Context, p auth.Principal, tenant model.TenantID) bool {
	if !s.moduleEnabled("governance") || !s.moduleEnabled("sourcescope") {
		return false
	}
	visible := false
	for _, module := range s.modules {
		if module.APINamespace() == "governance" {
			reader, ok := module.(interface {
				ReadsDepartmentPlacement(auth.Principal, model.TenantID) bool
			})
			visible = ok && reader.ReadsDepartmentPlacement(p, tenant)
			break
		}
	}
	if !visible {
		return false
	}
	for _, check := range []struct {
		path string
		perm auth.Permission
	}{
		{"/v1/workspaces", "tenant:read"},
		{"/v1/members", "user:read"},
		{"/v1/groups", "membership:read"},
		{"/v1/m/governance/rbac/grants", "governance:rbac:read"},
		{"/v1/m/governance/rbac/inheritance-filters", "governance:rbac:read"},
		{"/v1/m/governance/policies", "governance:policy:read"},
		{"/v1/m/sourcescope/bindings", "sourcescope:binding:read"},
		{"/v1/audit", "audit:read"},
	} {
		matched := chi.NewRouteContext()
		if s.mux == nil || !s.mux.Match(matched, http.MethodGet, check.path) || canonicalRoutePattern(matched.RoutePattern()) != check.path {
			return false
		}
		if s.editionRouteGate != nil && s.editionRouteGate(http.MethodGet, check.path) != nil {
			return false
		}
		if _, err := s.admit(ctx, auth.Request{Principal: p, Tenant: tenant, Permission: check.perm, Resource: auth.ResourceFor(check.perm)}, errForbidden, ungovernedRoute); err != nil {
			return false
		}
	}
	const write auth.Permission = "sourcescope:binding:write"
	_, err := s.admit(ctx, auth.Request{Principal: p, Tenant: tenant, Permission: write, Resource: auth.ResourceFor(write)}, errForbidden, ungovernedRoute)
	return err == nil
}

// This classifier runs only after an edition refusal. Activation and renewal
// failures keep their own remediation, and no classification admits a request.
func (s *Server) editionShapeRefusal(r *http.Request, method, pattern string, refused error) error {
	if _, placed := refused.(*EditionRequiredError); !placed || method != http.MethodPost || r.Body == nil {
		return refused
	}
	if pattern != "/v1/m/governance/rbac/grants" && pattern != "/v1/m/sourcescope/bindings" {
		return refused
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, editionShapeBodyLimit+1))
	if err != nil || len(raw) > editionShapeBodyLimit {
		return errForbidden
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return refused
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(trimmed, &fields) != nil || fields == nil {
		return errForbidden
	}
	if len(fields) == 0 {
		return refused
	}
	var b assignmentShape
	if json.Unmarshal(trimmed, &b) != nil {
		return errForbidden
	}
	if pattern == "/v1/m/governance/rbac/grants" {
		return grantShape(b)
	}
	return s.bindingShape(r, b)
}
