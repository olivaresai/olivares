// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// Operator surface for groups (core envelope, NOT SCIM). A group is stored by the
// directory that provisioned it (SCIM, LDAP/AD or the operator).
//
// The group→role mapping is how group memberships land on the multi-tenant
// RBAC: a mapped group ELEVATES its members' effective role in the group's
// tenant (loadGrants folds it for session principals; a direct membership is
// still required — groups never grant base access). The mapping is deliberately
// out of the IdP's reach, so it lives here behind membership:read/write
// (admin-tier), ceiling-checked in core/auth.

// handleListGroups returns the tenant's provisioned groups with their mapped
// roles and member counts — the operator's view of what the IdP pushed and what
// each group confers (the effective-role provenance an admin needs when a
// member's direct role and acting role differ).
func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	tenant := mc.Tenant
	groups, err := s.authr.SCIMListGroups(r.Context(), tenant)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	// A workspace-confined caller reads the place of its own workspace only: the
	// id of another workspace is not its to learn.
	confinedWS, confined := mc.Principal.ConfinedWorkspaceIn(tenant)
	items := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		place := g.Group.WorkspaceID.String()
		if confined && g.Group.WorkspaceID != confinedWS {
			place = ""
		}
		// The roster of a group reaches people outside a confined caller's workspace,
		// which the member roster (handleListMembers) withholds from it too.
		memberIDs := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			if !confined {
				memberIDs = append(memberIDs, m.ID.String())
			}
		}
		items = append(items, map[string]any{
			"id":              g.Group.ID.String(),
			"display_name":    g.Group.DisplayName,
			"external_id":     g.Group.ExternalID,
			"provisioned_by":  g.Group.ProvisionedBy,
			"mapped_role":     g.Group.MappedRole,
			"parent_group_id": g.Group.ParentGroupID.String(),
			"workspace_id":    place,
			"members":         len(g.Members),
			"member_ids":      memberIDs,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": items})
}

// handleSetGroupRole sets (or clears, with role "") the role a group's members
// are elevated to in the group's tenant. Ceiling-checked in core/auth against
// the group's STORED tenant, audited as scim.group.role.map. Setting a role is
// the Business department surface (GroupRoleMapper); without it a non-empty role
// answers 403 edition_required naming Business before anything is written, and
// an empty role still clears a stored mapping through the same clear the
// licensed build uses (auth.ClearGroupRole), because removing a stored mapping
// only narrows access (docs/editions.md). The group's role is its members' role,
// so changing it asks a signed-in administrator what changing a person's role
// asks (requireAdminChangeStepUp); an API token keeps the role it was issued with.
func (s *Server) handleSetGroupRole(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	tenant := mc.Tenant
	var in struct {
		Role string `json:"role"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	mapper, maps := s.departments.(GroupRoleMapper)
	if !maps && in.Role != "" {
		writeEditionRouteRefusal(w, groupRoleMappingRequired)
		return
	}
	if p.Kind == auth.KindUser && !s.requireAdminChangeStepUp(w, r, p) {
		return
	}
	id := model.ID(chi.URLParam(r, "id"))
	var (
		g   model.UserGroup
		err error
	)
	if maps {
		g, err = mapper.ConfigureGroupRole(r.Context(), p, tenant, id, in.Role)
	} else {
		g, err = s.authr.ClearGroupRole(r.Context(), p, tenant, id)
	}
	if err != nil {
		if errors.Is(err, auth.ErrInvalidGroupRole) {
			s.badRequest(w, r, "unknown role")
			return
		}
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": g.ID.String(), "display_name": g.DisplayName, "mapped_role": g.MappedRole,
	})
}

// groupRoleMappingRequired is the refusal of PUT /v1/groups/{id}/role with a
// non-empty role where no GroupRoleMapper is wired: mapping a group to a role is Business.
// Clearing a stored mapping stays open.
var groupRoleMappingRequired = NewEditionRequired(license.EditionBusiness, "group-role-mapping", "Mapping a group to a role")

// handleSetGroupParent nests (or, with parent_id "", un-nests) a group under
// another group of the SAME tenant — the S256 group hierarchy. A member of the
// child is then ALSO a member of the parent for authorization, so a scoped grant
// on the parent reaches the child's members. Reshaping the hierarchy needs
// OWNER (or superadmin) authority in the group's tenant (ConfigureGroupParent),
// is refused if it would create a cycle (ErrGroupCycle → 409), and is audited as
// scim.group.nest. Like the role mapping, this is operator-only — never SCIM.
// Group nesting structures an organization, so it is the Business department
// surface (DepartmentService): the Community build answers 501
// departments_unavailable once the route's own authentication and
// membership:write check pass, and a nesting already stored keeps applying to
// authorization and stays listed. The Business service gates and then calls
// ConfigureGroupParent. Nesting gives the child's people every grant made to the
// parent, so it asks a signed-in administrator what adding them to the parent asks
// (requireAdminChangeStepUp); un-nesting gives no grant and asks nothing.
func (s *Server) handleSetGroupParent(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.departments == nil {
		s.writeError(w, r, ErrDepartmentsUnavailable)
		return
	}
	p := mc.Principal
	tenant := mc.Tenant
	var in struct {
		ParentID string `json:"parent_id"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	if in.ParentID != "" && p.Kind == auth.KindUser && !s.requireAdminChangeStepUp(w, r, p) {
		return
	}
	g, err := s.departments.SetGroupParent(r.Context(), p, tenant, model.ID(chi.URLParam(r, "id")), model.ID(in.ParentID))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": g.ID.String(), "display_name": g.DisplayName, "parent_group_id": g.ParentGroupID.String(),
	})
}

// handleSetGroupWorkspace places (or, with workspace_id "", takes out) a user
// group in a workspace of its tenant, so the workspace's contents list it. It is
// the Business department surface (DepartmentService): the Community build
// answers 501 departments_unavailable, and a place already stored stays listed.
// Like the role mapping, this is operator-only — never SCIM. A group filed in a
// department makes its people subjects of the grants made to that department, and the
// department's people subjects of the group's, so filing asks a signed-in
// administrator what nesting asks; taking the group out asks nothing.
func (s *Server) handleSetGroupWorkspace(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.departments == nil {
		s.writeError(w, r, ErrDepartmentsUnavailable)
		return
	}
	var in struct {
		WorkspaceID *string `json:"workspace_id"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	if in.WorkspaceID == nil {
		s.badRequest(w, r, "workspace_id is required; use an empty string to clear the group placement")
		return
	}
	if *in.WorkspaceID != "" && mc.Principal.Kind == auth.KindUser && !s.requireAdminChangeStepUp(w, r, mc.Principal) {
		return
	}
	g, err := s.departments.SetGroupWorkspace(r.Context(), mc.Principal, mc.Tenant, model.ID(chi.URLParam(r, "id")), model.ID(*in.WorkspaceID))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": g.ID.String(), "display_name": g.DisplayName, "workspace_id": g.WorkspaceID.String(),
	})
}

// handleCreateGroup creates a group of the operator's own (origin "operator"): the
// local counterpart of a directory group, for people the directory does not know. It
// is the Business department surface (GroupAdministrator, the engine's local groups
// over the Business edition port); the Community build answers 501
// departments_unavailable. The name is trimmed, and one already in use is a 409.
func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	admin, ok := s.departments.(GroupAdministrator)
	if !ok {
		s.writeError(w, r, ErrDepartmentsUnavailable)
		return
	}
	var in struct {
		DisplayName string `json:"display_name"`
		// Origin "identity_provider" makes a group the organization's identity provider
		// fills (IdentityProviderGroupCreator); absent, a group of the operator's own.
		Origin     string `json:"origin"`
		ExternalID string `json:"external_id"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	name := strings.TrimSpace(in.DisplayName)
	if name == "" {
		s.badRequest(w, r, "display_name is required")
		return
	}
	externalID := strings.TrimSpace(in.ExternalID)
	var (
		g   model.UserGroup
		err error
	)
	switch in.Origin {
	case "":
		if externalID != "" {
			s.badRequest(w, r, "external_id names the identity provider's group: send it with origin identity_provider")
			return
		}
		g, err = admin.CreateGroup(r.Context(), mc.Principal, mc.Tenant, name)
	case "identity_provider":
		creator, ok := s.departments.(IdentityProviderGroupCreator)
		if !ok {
			s.writeError(w, r, ErrDepartmentsUnavailable)
			return
		}
		g, err = creator.CreateIdentityProviderGroup(r.Context(), mc.Principal, mc.Tenant, name, externalID)
	default:
		s.badRequest(w, r, "origin must be identity_provider, or absent for a group of the operator's own")
		return
	}
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": g.ID.String(), "display_name": g.DisplayName, "provisioned_by": g.ProvisionedBy, "external_id": g.ExternalID,
	})
}

// handleDeleteGroup removes a group of the operator's own, or one made for the
// sign-in, with its roster. The members keep their accounts and lose only what
// the group gave; a group a directory provisioned is the directory's to remove
// (403 group_origin_read_only).
func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	admin, ok := s.departments.(GroupAdministrator)
	if !ok {
		s.writeError(w, r, ErrDepartmentsUnavailable)
		return
	}
	if err := admin.DeleteGroup(r.Context(), mc.Principal, mc.Tenant, model.ID(chi.URLParam(r, "id"))); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSetGroupMember adds (PUT) or takes out (DELETE) one person of the tenant in
// a group of the operator's own. Both are idempotent, and the engine refuses a
// person who is not a member of the tenant and a role the caller cannot confer.
// Adding a person gives them the group's role and every grant made to the group, or
// to one it sits under, so it asks a signed-in administrator what changing the
// person's role asks (requireAdminChangeStepUp). Taking a person out gives none of
// that and asks nothing; an API token keeps the role it was issued with.
func (s *Server) handleSetGroupMember(member bool) func(http.ResponseWriter, *http.Request, ModuleContext) {
	return func(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
		admin, ok := s.departments.(GroupAdministrator)
		if !ok {
			s.writeError(w, r, ErrDepartmentsUnavailable)
			return
		}
		if member && mc.Principal.Kind == auth.KindUser && !s.requireAdminChangeStepUp(w, r, mc.Principal) {
			return
		}
		err := admin.SetGroupMember(r.Context(), mc.Principal, mc.Tenant,
			model.ID(chi.URLParam(r, "id")), model.ID(chi.URLParam(r, "user_id")), member)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
