// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Console CRUD for the scoping plane (workspaces, agent-groups). Shipped
// the entities and their store CRUD but no HTTP surface adds it so the
// console can manage them. The handlers mirror the agent CRUD pattern
// (handlers_core.go): authzTenant for collection routes, authzTenantEntity for
// entity routes (so an active scoped grant resolves the entity's true scope), a
// committed Mutate with a single semantic audit event per write. Privileged,
// privilege-shaped actions (creating/archiving a workspace) additionally require
// administrative step-up (requireStepUp) — operational edits (renaming an agent-group) do not.

// SlugPattern bounds a tenant-unique slug to a short, URL-safe handle. A department is a workspace,
// so a module that names one by its slug reads this rule and does not copy it.
var SlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// --- Workspaces --------------------------------------------------------------

// WorkspaceDTO is the JSON shape of a workspace.
type WorkspaceDTO struct {
	ID        string `json:"id"`
	TenantID  string `json:"tenant_id"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	Status    string `json:"status"`
	IsDefault bool   `json:"is_default"`
	// ParentID is the parent department in the organization tree; absent on a
	// root, and in every answer to a workspace-confined caller (workspaceDTOFor:
	// its ancestors' ids are other workspaces' ids/B-03).
	ParentID  string         `json:"parent_id,omitempty"`
	Settings  map[string]any `json:"settings,omitempty"`
	CreatedAt string         `json:"created_at"`
	UpdatedAt string         `json:"updated_at"`
	Version   int64          `json:"version"`
}

func toWorkspaceDTO(w model.Workspace) WorkspaceDTO {
	return WorkspaceDTO{
		ID: w.ID.String(), TenantID: w.TenantID.String(), Name: w.Name, Slug: w.Slug,
		Status: string(w.Status), IsDefault: w.Slug == model.DefaultWorkspaceSlug,
		ParentID: idOrEmpty(w.ParentID), Settings: w.Settings,
		CreatedAt: w.CreatedAt.String(), UpdatedAt: w.UpdatedAt.String(), Version: w.Version,
	}
}

// workspaceDTOFor is the caller's view of a workspace. These core handlers read
// the raw tenant scope, not store.ConfineWorkspace, so the store's own
// concealment of the tree position does not run here: a workspace-confined
// caller would otherwise learn its parent department's id, which is another
// workspace's id it may not enumerate.
func workspaceDTOFor(p auth.Principal, tenant model.TenantID, w model.Workspace) WorkspaceDTO {
	dto := toWorkspaceDTO(w)
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		dto.ParentID = ""
	}
	return dto
}

// createWorkspaceInput is the create payload for a workspace.
type createWorkspaceInput struct {
	Name     string         `json:"name"`
	Slug     string         `json:"slug"`
	Settings map[string]any `json:"settings"`
	ParentID string         `json:"parent_id"`
}

// updateWorkspaceInput is the PATCH payload. Slug is immutable (it is the stable
// scope handle referenced by grants); only name/status/settings change.
type updateWorkspaceInput struct {
	Name     *string         `json:"name"`
	Status   *string         `json:"status"`
	Settings *map[string]any `json:"settings"`
}

// The member admission is available only with a licensed scope reader. The
// original route continues to authorize identities with a credential ceiling.
func (s *Server) departmentReadRoute(param string) coreAdmission {
	const perm auth.Permission = "tenant:read"
	ordinary := s.entityRoute(perm, "", param)
	return func(w http.ResponseWriter, r *http.Request) (ModuleContext, bool) {
		p, ok := principalFrom(r.Context())
		if !ok || s.departmentReader == nil {
			return ordinary(w, r)
		}
		tenant, err := s.resolveTenant(r, p)
		if err != nil || !s.memberReadAvailable(p, tenant) {
			return ordinary(w, r)
		}
		resource := auth.ResourceFor(perm)
		resource.ID = chi.URLParam(r, param)
		p, tenant, ok = s.authzTenantMemberResource(w, r, perm, perm, resource)
		return ModuleContext{Principal: p, Tenant: tenant, Resource: resource}, ok
	}
}

func (s *Server) visibleWorkspaceIDs(r *http.Request, sc store.Scope, mc ModuleContext) (map[model.ID]bool, error) {
	if id, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		return map[model.ID]bool{id: true}, nil
	}
	role, _ := mc.Principal.RoleIn(mc.Tenant)
	if s.departmentReader == nil || role != auth.RoleMember {
		return nil, nil
	}
	return s.departmentReader.ReadableDepartments(r.Context(), sc, mc)
}

func visibleWorkspaceDTO(mc ModuleContext, ws model.Workspace, visible map[model.ID]bool) WorkspaceDTO {
	dto := workspaceDTOFor(mc.Principal, mc.Tenant, ws)
	if visible != nil && !visible[ws.ParentID] {
		dto.ParentID = ""
	}
	return dto
}

func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	tenant := mc.Tenant
	q := parseListQuery(r, stableListDefaultLimit)
	var out listResponse[WorkspaceDTO]
	out.Items = []WorkspaceDTO{}
	err := s.st.View(r.Context(), tenant, func(sc store.Scope) error {
		visible, err := s.visibleWorkspaceIDs(r, sc, mc)
		if err != nil {
			return err
		}
		if visible != nil {
			if len(visible) == 0 {
				return nil
			}
			ids := make([]model.ID, 0, len(visible))
			for id := range visible {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			q.Filters = append(q.Filters, model.Filter{Column: model.ColID, Op: model.OpIn, Value: ids})
		}
		wss, page, err := sc.Workspaces().List(r.Context(), q)
		if err != nil {
			return err
		}
		for _, ws := range wss {
			out.Items = append(out.Items, visibleWorkspaceDTO(mc, ws, visible))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetWorkspace(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	p := mc.Principal
	tenant := mc.Tenant
	// B-03: naming another workspace by id is ErrNotFound, not a distinguishable
	// refusal — otherwise the route stays an oracle for the ids the list no longer
	// enumerates.
	if confinedWS, confined := p.ConfinedWorkspaceIn(tenant); confined && id != confinedWS {
		s.writeError(w, r, store.ErrNotFound)
		return
	}
	var dto WorkspaceDTO
	err := s.st.View(r.Context(), tenant, func(sc store.Scope) error {
		visible, err := s.visibleWorkspaceIDs(r, sc, mc)
		if err != nil {
			return err
		}
		if visible != nil && !visible[id] {
			return store.ErrNotFound
		}
		ws, err := sc.Workspaces().Get(r.Context(), id)
		if err != nil {
			return err
		}
		dto = visibleWorkspaceDTO(mc, ws, visible)
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// workspaceCreateRoute admits POST /v1/workspaces. A root is a tenant act, admitted
// on tenant:admin exactly as before. A create under parent_id is delegated
// administration, gated like the grant routes: coarsely on the Access Control right
// (auth.PermRBACAdmin, which every admin-capable subject holds and an editor does
// not), admitted at the parent department so that a caller confined to it by its
// placement, as a directory does for a person in an OU, is admitted by its admin
// grant there and nowhere else; then the handler asks whether the caller
// administers that parent. A body
// that cannot be read takes the root admission, whose handler answers 400 as before.
func (s *Server) workspaceCreateRoute() coreAdmission {
	root := s.tenantRoute("tenant:admin")
	child := s.collectionRoute(auth.PermRBACAdmin, CollectionScopeRef{WorkspaceBodyField: "parent_id", WorkspaceQueryParam: "parent_id"})
	return func(w http.ResponseWriter, r *http.Request) (ModuleContext, bool) {
		if parent, err := bodyEntityString(r, "parent_id", true); err == nil && parent != "" {
			return child(w, r)
		}
		return root(w, r)
	}
}

// departmentsEditionRefusal enforces Olivares AI Business (row I8) on
// department authoring writes when the server runs with an edition gate. An
// engine without an edition gate (unit tests with Options.EditionRouteGate nil)
// checks no edition here, matching moduleAboveEdition and GatedRouteEdition.
func (s *Server) departmentsEditionRefusal() error {
	if s.editionRouteGate == nil {
		return nil
	}
	err := s.editionRouteGate(http.MethodPost, "/v1/agent-groups")
	if err == nil {
		return nil
	}
	return EditionRefusalNaming(err, "departments", "Departments")
}

// handleCreateWorkspace creates a workspace. Creating a root is OWNER-only
// (a product decision): a workspace-admin administers WITHIN a workspace, it
// does not mint roots. So beyond the tenant:admin RBAC gate we require the caller
// to be the tenant owner (or a superadmin), and — as a privilege-shaped action —
// AAL3. A parent_id creates a sub-department, the Business department surface
// (DepartmentCreator; Community answers 501): the owner may name any parent, and
// anyone else only a parent it administers (WorkspaceAdministration). A caller
// confined to a department is anyone else, and its own admin-or-above role does not
// delegate: it needs an admin grant on the parent.
func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if err := s.departmentsEditionRefusal(); err != nil {
		s.writeError(w, r, err)
		return
	}
	p := mc.Principal
	tenant := mc.Tenant
	// The root path refuses in the order it always has: owner, step-up, then the body.
	if parent, err := bodyEntityString(r, "parent_id", true); err != nil || parent == "" {
		if !s.requireOwner(w, r, p, tenant) || !s.requireStepUp(w, r, p) {
			return
		}
	}
	var in createWorkspaceInput
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	if !SlugPattern.MatchString(in.Slug) {
		s.badRequest(w, r, "slug must match [a-z0-9][a-z0-9-]* (max 63 chars)")
		return
	}
	if in.Slug == model.DefaultWorkspaceSlug {
		s.badRequest(w, r, "slug \"default\" is reserved")
		return
	}
	if idForm(in.Slug) {
		// A department is named by its slug or by its ID in the same places (a budget
		// key, a grant scope), so a slug in ID form would be ambiguous.
		s.badRequest(w, r, "slug must not have the form of an ID")
		return
	}
	if in.Name == "" {
		s.badRequest(w, r, "name is required")
		return
	}
	if s.reservedSettingsRefused(p, tenant, nil, in.Settings) {
		s.writeError(w, r, errReservedWorkspaceSettings)
		return
	}
	ws := model.Workspace{
		Name: in.Name, Slug: in.Slug, Status: model.StatusActive, Settings: in.Settings,
		ParentID: model.ID(in.ParentID),
	}
	if in.ParentID != "" {
		s.createWorkspaceUnder(w, r, p, tenant, ws)
		return
	}
	var dto WorkspaceDTO
	err := s.st.Mutate(r.Context(), tenant, func(sc store.Scope) error {
		created, err := sc.Workspaces().Create(r.Context(), ws)
		if err != nil {
			return err
		}
		dto = workspaceDTOFor(p, tenant, created)
		return appendAudit(r.Context(), sc, p, "workspace.create", "core.workspace", created.ID)
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, dto)
}

// errDepartmentNotDelegated refuses a department under a parent the caller does not
// administer. It names the grant that is missing: the role an administrator holds in
// their department opens its other pages, so a bare refusal here reads as a defect.
var errDepartmentNotDelegated = auth.ClientErrorf(errForbidden, "creating a department under another one takes an admin grant on that parent department")

// createWorkspaceUnder creates ws under ws.ParentID through the Business
// department service, for the owner or an administrator of that parent.
func (s *Server) createWorkspaceUnder(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID, ws model.Workspace) {
	creator, ok := s.departments.(DepartmentCreator)
	if !ok {
		s.writeError(w, r, ErrDepartmentsUnavailable)
		return
	}
	// A member confined to a department is no tenant owner whatever its role, and that
	// role is not the grant that delegates: an admin grant on the parent is, and it
	// creates under the department it administers and nowhere else.
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined || !isOwner(p, tenant) {
		admin := false
		if s.workspaceAdmin != nil {
			var err error
			if admin, err = s.workspaceAdmin.AdministersWorkspace(r.Context(), p, tenant, ws.ParentID); err != nil {
				s.writeError(w, r, err)
				return
			}
		}
		if !admin {
			s.writeError(w, r, errDepartmentNotDelegated)
			return
		}
	}
	if !s.requireStepUp(w, r, p) {
		return
	}
	created, err := creator.CreateWorkspace(r.Context(), p, tenant, ws)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, workspaceDTOFor(p, tenant, created))
}

// handleUpdateWorkspace renames a workspace, edits its settings, or archives it
// (Status inactive). The default workspace cannot be archived (it is the
// resolution target for an unset WorkspaceID). Slug is immutable. AAL3-gated. The settings
// keys an integration reserves (ReservedWorkspaceSettings) change only for the tenant owner.
func (s *Server) handleUpdateWorkspace(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	p := mc.Principal
	tenant := mc.Tenant
	if !s.requireStepUp(w, r, p) {
		return
	}
	var in updateWorkspaceInput
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	if in.Status != nil && *in.Status != string(model.StatusActive) && *in.Status != string(model.StatusInactive) {
		s.badRequest(w, r, "status must be active or inactive")
		return
	}
	var dto WorkspaceDTO
	err := s.st.Mutate(r.Context(), tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Get(r.Context(), id)
		if err != nil {
			return err
		}
		if ws.Slug != model.DefaultWorkspaceSlug {
			pureArchive := in.Status != nil && *in.Status == string(model.StatusInactive) && in.Name == nil && in.Settings == nil
			if !pureArchive {
				if err := s.departmentsEditionRefusal(); err != nil {
					return err
				}
			}
		}
		if in.Name != nil {
			ws.Name = *in.Name
		}
		if in.Settings != nil {
			if s.reservedSettingsRefused(p, tenant, ws.Settings, *in.Settings) {
				return errReservedWorkspaceSettings
			}
			ws.Settings = *in.Settings
		}
		if in.Status != nil {
			if ws.Slug == model.DefaultWorkspaceSlug && *in.Status == string(model.StatusInactive) {
				return errBadRequest // the default workspace cannot be archived
			}
			ws.Status = model.LifecycleStatus(*in.Status)
		}
		updated, err := sc.Workspaces().Update(r.Context(), ws)
		if err != nil {
			return err
		}
		dto = workspaceDTOFor(p, tenant, updated)
		return appendAudit(r.Context(), sc, p, "workspace.update", "core.workspace", id)
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// handleSetWorkspaceParent places a workspace (a department) under another
// workspace of its organization, or with parent_id "" makes it a root. It is the
// Business department surface (DepartmentService): the Community build answers
// 501 departments_unavailable. A grant on a department reaches its
// sub-departments, so reshaping the tree is privilege-shaped like creating a
// workspace: owner-only and step-up gated, both checked here before the service
// runs. A workspace-confined caller is refused (403) even as an owner: where its
// workspace sits is the organization's decision.
func (s *Server) handleSetWorkspaceParent(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.departments == nil {
		s.writeError(w, r, ErrDepartmentsUnavailable)
		return
	}
	id := model.ID(chi.URLParam(r, "id"))
	p := mc.Principal
	tenant := mc.Tenant
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		s.writeError(w, r, auth.ErrWorkspaceConfined)
		return
	}
	if !s.requireOwner(w, r, p, tenant) {
		return
	}
	if !s.requireStepUp(w, r, p) {
		return
	}
	var in struct {
		ParentID *string `json:"parent_id"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	if in.ParentID == nil {
		s.badRequest(w, r, "parent_id is required; use an empty string to make the workspace a root")
		return
	}
	moved, err := s.departments.SetWorkspaceParent(r.Context(), p, tenant, id, model.ID(*in.ParentID))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, workspaceDTOFor(p, tenant, moved))
}

// --- Agent-groups ------------------------------------------------------------

// AgentGroupDTO is the JSON shape of an agent-group.
type AgentGroupDTO struct {
	ID          string         `json:"id"`
	TenantID    string         `json:"tenant_id"`
	WorkspaceID string         `json:"workspace_id,omitempty"`
	Name        string         `json:"name"`
	Slug        string         `json:"slug"`
	Description string         `json:"description,omitempty"`
	Status      string         `json:"status"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	CreatedAt   string         `json:"created_at"`
	UpdatedAt   string         `json:"updated_at"`
	Version     int64          `json:"version"`
}

func toAgentGroupDTO(g model.AgentGroup) AgentGroupDTO {
	return AgentGroupDTO{
		ID: g.ID.String(), TenantID: g.TenantID.String(), WorkspaceID: idOrEmpty(g.WorkspaceID),
		Name: g.Name, Slug: g.Slug, Description: g.Description, Status: string(g.Status),
		Metadata: g.Metadata, CreatedAt: g.CreatedAt.String(), UpdatedAt: g.UpdatedAt.String(), Version: g.Version,
	}
}

// AgentGroupMemberDTO is the JSON shape of one (group → agent) membership.
type AgentGroupMemberDTO struct {
	ID      string `json:"id"`
	GroupID string `json:"group_id"`
	AgentID string `json:"agent_id"`
}

func (s *Server) handleListAgentGroups(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	tenant := mc.Tenant
	confinedWS, _ := p.ConfinedWorkspaceIn(tenant)
	var out listResponse[AgentGroupDTO]
	out.Items = []AgentGroupDTO{}
	// Confined like handleListAgents: the scope, not the OpEq filter, is the boundary.
	err := NewScopedData(s.st, tenant).View(withModuleRequestBoundary(r.Context(), tenant, p), func(sc store.Scope) error {
		sc, err := listScope(r.Context(), r, sc, confinedWS)
		if err != nil {
			return err
		}
		gs, page, err := sc.AgentGroups().List(r.Context(), parseFilteredListQuery(r, confinedWS, 0))
		if err != nil {
			return err
		}
		for _, g := range gs {
			out.Items = append(out.Items, toAgentGroupDTO(g))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetAgentGroup(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	// F3: authorize against the GROUP entity (not the "agent" kind the permission implies)
	// so the scoped engine derives the group's workspace and confinement applies.
	tenant := mc.Tenant
	var dto AgentGroupDTO
	err := s.st.View(r.Context(), tenant, func(sc store.Scope) error {
		g, err := sc.AgentGroups().Get(r.Context(), id)
		if err != nil {
			return err
		}
		dto = toAgentGroupDTO(g)
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// handleDeleteAgentGroup deletes a group and its roster (the membership rows),
// never the member agents themselves.
func (s *Server) handleDeleteAgentGroup(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	p := mc.Principal
	tenant := mc.Tenant
	err := s.st.Mutate(r.Context(), tenant, func(sc store.Scope) error {
		if _, err := sc.AgentGroups().Get(r.Context(), id); err != nil {
			return err
		}
		// Drains: deleting «whatever fits» would leave rows pointing at a nonexistent group.
		members, err := drainGroupRoster(r, sc, id)
		if err != nil {
			return err
		}
		for _, m := range members {
			if err := sc.AgentGroupMembers().Delete(r.Context(), m.ID); err != nil {
				return err
			}
		}
		if err := sc.AgentGroups().Delete(r.Context(), id); err != nil {
			return err
		}
		return appendAudit(r.Context(), sc, p, "agent_group.delete", "core.agent_group", id)
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListAgentGroupMembers(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	// F3: authorize against the GROUP entity so the scoped engine derives the group's
	// workspace — otherwise a workspace-confined operator reads a cross-workspace group.
	tenant := mc.Tenant
	out := listResponse[AgentGroupMemberDTO]{Items: []AgentGroupMemberDTO{}}
	err := s.st.View(r.Context(), tenant, func(sc store.Scope) error {
		if _, err := sc.AgentGroups().Get(r.Context(), id); err != nil {
			return err
		}
		// Paginates like its neighbors in this same file (`:74`, `:317`): it respects the caller's `limit`
		// and `cursor` and DECLARES the cut, instead of serving a mute cap.
		q := parseListQuery(r, 0)
		q.Filters = append(q.Filters, model.Filter{
			Column: "group_id", Op: model.OpEq, Value: id.String(),
		})
		members, page, err := sc.AgentGroupMembers().List(r.Context(), q)
		if err != nil {
			return err
		}
		for _, m := range members {
			out.Items = append(out.Items, AgentGroupMemberDTO{
				ID: m.ID.String(), GroupID: m.GroupID.String(), AgentID: m.AgentID.String(),
			})
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRemoveAgentGroupMember(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	groupID := model.ID(chi.URLParam(r, "id"))
	agentID := model.ID(chi.URLParam(r, "agentID"))
	p := mc.Principal
	tenant := mc.Tenant
	err := s.st.Mutate(r.Context(), tenant, func(sc store.Scope) error {
		if _, err := sc.AgentGroups().Get(r.Context(), groupID); err != nil {
			return err
		}
		// Exact: with the trimmed list, a real member beyond the cut was answered 404.
		row, found, err := groupMemberRow(r, sc, groupID, agentID)
		if err != nil {
			return err
		}
		if !found {
			return store.ErrNotFound // not a member
		}
		if err := sc.AgentGroupMembers().Delete(r.Context(), row.ID); err != nil {
			return err
		}
		return appendAudit(r.Context(), sc, p, "agent_group.member.remove", "core.agent_group", groupID)
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Workspace summary -------------------------------------------------------

// WorkspaceSummaryDTO is the JSON shape of a workspace's entity counts.
type WorkspaceSummaryDTO struct {
	WorkspaceID   string `json:"workspace_id"`
	Name          string `json:"name"`
	Slug          string `json:"slug"`
	IsDefault     bool   `json:"is_default"`
	AgentCount    int    `json:"agent_count"`
	SessionCount  int    `json:"session_count"`
	ResourceCount int    `json:"resource_count"`
	GroupCount    int    `json:"group_count"`
	// The *Capped flags say the matching count is a FLOOR, not a total.
	//
	// These counts are derived from a List page, and the store clamps any page to
	// maxLimit (1000) — it SUBSTITUTES the limit, which is its documented contract
	// and is correct. What was not correct was throwing away the model.Page that
	// says so: a truncated LIST is visible (rows, plus a "see all"), but a
	// truncated COUNT is not. A tenant with 1001 agents and one with 50000 both
	// rendered "1000", and nothing on the screen differed.
	//
	// So the page travels now. When a flag is true the console must read the number
	// as "at least N", never as a total.
	AgentCountCapped    bool `json:"agent_count_capped"`
	SessionCountCapped  bool `json:"session_count_capped"`
	ResourceCountCapped bool `json:"resource_count_capped"`
	GroupCountCapped    bool `json:"group_count_capped"`
}

// handleWorkspaceSummary returns a workspace with counts of its scoped entities.
func (s *Server) handleWorkspaceSummary(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	p := mc.Principal
	tenant := mc.Tenant
	// Match Workspace GET's concealment before reading metadata or scoped counts.
	if confinedWS, confined := p.ConfinedWorkspaceIn(tenant); confined && id != confinedWS {
		s.writeError(w, r, store.ErrNotFound)
		return
	}
	var dto WorkspaceSummaryDTO
	err := s.st.View(r.Context(), tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Get(r.Context(), id)
		if err != nil {
			return err
		}
		dto.WorkspaceID = ws.ID.String()
		dto.Name = ws.Name
		dto.Slug = ws.Slug
		dto.IsDefault = ws.Slug == model.DefaultWorkspaceSlug
		// The published counts come from the workspace's one contents read, which
		// counts through the confined scope, including the rows without a workspace
		// that belong to the default one. The summary publishes only core counts,
		// so it asks for no module kind.
		contents, err := store.ReadWorkspaceContents(r.Context(), sc, ws.ID, nil)
		if err != nil {
			return err
		}
		agents, sessions := contents["core.agent"], contents["core.session"]
		resources, groups := contents["core.resource"], contents["core.agent_group"]
		dto.AgentCount, dto.AgentCountCapped = agents.Count, agents.Capped
		dto.SessionCount, dto.SessionCountCapped = sessions.Count, sessions.Capped
		dto.ResourceCount, dto.ResourceCountCapped = resources.Count, resources.Capped
		dto.GroupCount, dto.GroupCountCapped = groups.Count, groups.Capped
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// --- Workspace contents ------------------------------------------------------

// errWorkspaceContentsUnavailable: no store registry was handed in, so the
// route cannot say which kinds a workspace holds. 501, never a partial list.
var errWorkspaceContentsUnavailable = errors.New("api: workspace contents unavailable")

// userGroupKind is the contents line of the user groups placed in a workspace.
const userGroupKind = "core.user_group"

// WorkspaceContentsDTO is the JSON shape of a workspace's one contents read.
type WorkspaceContentsDTO struct {
	WorkspaceID string                  `json:"workspace_id"`
	Kinds       []WorkspaceKindCountDTO `json:"kinds"`
}

// WorkspaceKindCountDTO is how many rows of one kind the workspace holds.
type WorkspaceKindCountDTO struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
	// Capped says Count is a floor ("at least Count"), never a total.
	Capped bool `json:"capped"`
}

// handleWorkspaceContents counts every kind that declares workspace lineage in
// the workspace, through store.ReadWorkspaceContents, sorted by kind. A kind
// gains a line by declaring lineage in its descriptor, with no handler code,
// unless the descriptor marks it Internal (a module's own bookkeeping rows).
func (s *Server) handleWorkspaceContents(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.census == nil {
		s.writeError(w, r, errWorkspaceContentsUnavailable)
		return
	}
	id := model.ID(chi.URLParam(r, "id"))
	// Match Workspace GET's concealment before reading anything.
	if confinedWS, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined && id != confinedWS {
		s.writeError(w, r, store.ErrNotFound)
		return
	}
	var dto WorkspaceContentsDTO
	err := s.st.View(r.Context(), mc.Tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Get(r.Context(), id)
		if err != nil {
			return err
		}
		contents, err := store.ReadWorkspaceContents(r.Context(), sc, ws.ID, s.census.CensusDescriptors())
		if err != nil {
			return err
		}
		dto.WorkspaceID = ws.ID.String()
		dto.Kinds = make([]WorkspaceKindCountDTO, 0, len(contents)+1)
		for kind, c := range contents {
			dto.Kinds = append(dto.Kinds, WorkspaceKindCountDTO{Kind: string(kind), Count: c.Count, Capped: c.Capped})
		}
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	// User groups live in the authentication partition, outside the tenant scope
	// above, so their count is read from it by the workspace id the first read
	// just proved exists in this tenant.
	err = s.st.AuthView(r.Context(), func(as store.AuthScope) error {
		c, err := store.ReadWorkspaceUserGroups(r.Context(), as, mc.Tenant, model.ID(dto.WorkspaceID))
		if err != nil {
			return err
		}
		dto.Kinds = append(dto.Kinds, WorkspaceKindCountDTO{Kind: userGroupKind, Count: c.Count, Capped: c.Capped})
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	slices.SortFunc(dto.Kinds, func(a, b WorkspaceKindCountDTO) int { return strings.Compare(a.Kind, b.Kind) })
	writeJSON(w, http.StatusOK, dto)
}

// --- helpers -----------------------------------------------------------------

// requireOwner enforces that the caller is the tenant owner (or a superadmin),
// the bar for actions reserved to ownership (e.g. minting a workspace). It writes
// a 403 and returns false otherwise. It runs AFTER the RBAC gate.
func (s *Server) requireOwner(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID) bool {
	if isOwner(p, tenant) {
		return true
	}
	s.writeError(w, r, errForbidden)
	return false
}

// isOwner reports whether p is the tenant owner or a superadmin.
func isOwner(p auth.Principal, tenant model.TenantID) bool {
	if p.Superadmin {
		return true
	}
	role, ok := p.RoleIn(tenant)
	return ok && role == auth.RoleOwner
}

// errReservedWorkspaceSettings refuses a department write that sets, changes or removes
// a settings key an integration owns. It is a 403 whose text is its own.
var errReservedWorkspaceSettings = reservedSettingsRefusal{}

type reservedSettingsRefusal struct{}

func (reservedSettingsRefusal) Error() string {
	return "settings keys reserved for the directory integration cannot be set through the department API"
}

func (reservedSettingsRefusal) Unwrap() error { return errForbidden }

// ClientMessage is Error: the refusal's own sentence is the answer, not the 403 sentinel's.
func (e reservedSettingsRefusal) ClientMessage() string { return e.Error() }

// reservedSettingsRefused reports whether p may not write after as a department's
// settings, where before is what it holds now (nil for a new department). The keys an
// integration owns (ReservedWorkspaceSettings) are written by that integration, and by
// the tenant owner, who also reshapes the organization tree; a department administrator,
// a member confined to the department and a tenant administrator may not set, change or
// remove one. A key the write leaves as it is does not count, so editing the other
// settings of a department that carries one still works. A build without a department
// service reserves nothing.
func (s *Server) reservedSettingsRefused(p auth.Principal, tenant model.TenantID, before, after map[string]any) bool {
	reserver, ok := s.departments.(ReservedWorkspaceSettings)
	if !ok {
		return false
	}
	if _, confined := p.ConfinedWorkspaceIn(tenant); !confined && isOwner(p, tenant) {
		return false
	}
	for _, key := range reserver.ReservedWorkspaceSettings() {
		was, had := before[key]
		now, has := after[key]
		if had != has || (had && !reflect.DeepEqual(was, now)) {
			return true
		}
	}
	return false
}

// idForm reports whether s reads as an ID: model.ParseID accepts it. Beyond the canonical
// form, that is 32 hex digits and a canonical ID with one character on each side (uuid.Parse
// does not check the braces), both in the slug alphabet; a resolver that takes a slug or an
// ID, such as a department budget's key, reads all three as the ID.
func idForm(s string) bool {
	_, err := model.ParseID(s)
	return err == nil
}

// ⛔ HERE THERE WAS A SINGLE `groupRoster` THAT CLAIMED TO PAGINATE AND CUT. Its comment claimed
//    «It paginates to a bounded ceiling», but it asked for `Limit: 1000` all at once and tied the
//    `Page` to `_`: it neither paginated nor declared the cut. The concern that motivated it was legitimate
//    —a huge group must not be a memory amplifier— and is kept; what changes is that
//    each caller asks the question it really has, instead of sharing a trimmed list:
//
//      · LIST     -> really paginates and declares `has_more` (the handler itself does it)
//      · ADD/REMOVE-> EXACT query by (group_id, agent_id): does not load the list
//      · DELETE   -> drains, and fails instead of deleting halfway
//
//    With the single helper, a group of more than a thousand members produced: broken idempotency on add
//    (a duplicate if the existing member fell outside the cut), a false 404 on remove, a
//    `has_more:false` that the console could not refute, and —worst— an INCOMPLETE DELETE that
//    left membership rows pointing at a group that no longer exists. That last one is not a short
//    list: it is silent corruption.

// groupMemberRow finds ONE membership row by (group_id, agent_id) with an exact query.
//
// ⛔ EXACT, NOT A SWEEP. Asking «is this agent a member?» by loading the whole list and
//
//	searching inside is correct only while the list fits: as soon as it is trimmed, the
//	NEGATIVE answer stops meaning «it is not a member» and starts meaning «it was not in the part I
//	looked at». The two operations that depended on that —idempotent add and remove— built
//	their verdict on that ambiguity.
func groupMemberRow(
	r *http.Request, sc store.Scope, groupID, agentID model.ID,
) (model.AgentGroupMember, bool, error) {
	rows, _, err := sc.AgentGroupMembers().List(r.Context(), model.Query{
		Filters: []model.Filter{
			{Column: "group_id", Op: model.OpEq, Value: groupID.String()},
			{Column: "agent_id", Op: model.OpEq, Value: agentID.String()},
		},
		Limit: 2, // one is enough; the second reveals a duplicate that this same defect may have created
	})
	if err != nil {
		return model.AgentGroupMember{}, false, err
	}
	if len(rows) == 0 {
		return model.AgentGroupMember{}, false, nil
	}
	return rows[0], true, nil
}

// drainGroupRoster returns EVERY membership row of a group, or an error.
//
// ⛔ FAIL-CLOSED, and it is the only honest form for a DELETE: returning a partial list would make
//
//	the caller delete what it sees and leave the rest orphaned, silently. If the traversal
//	cannot complete —empty cursor with `HasMore`, repeated cursor, or more pages than
//	expected— this returns an error and the whole transaction is rolled back. It is the same stance as
//	`drainList` in core/auth, which the engine already uses for the tenant roster.
func drainGroupRoster(
	r *http.Request, sc store.Scope, groupID model.ID,
) ([]model.AgentGroupMember, error) {
	return drainMemberRows(r, sc, model.Filter{Column: "group_id", Op: model.OpEq, Value: groupID.String()})
}

// drainMemberRows returns EVERY membership row matching one filter (a group's roster, or an
// agent's memberships), or an error. Same fail-closed traversal as drainGroupRoster.
func drainMemberRows(
	r *http.Request, sc store.Scope, filter model.Filter,
) ([]model.AgentGroupMember, error) {
	const pageSize, maxPages = 1000, 100
	q := model.Query{
		Filters: []model.Filter{filter},
		Limit:   pageSize,
	}
	var out []model.AgentGroupMember
	seen := make(map[string]struct{}, maxPages)
	for i := 0; i < maxPages; i++ {
		rows, page, err := sc.AgentGroupMembers().List(r.Context(), q)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if !page.HasMore {
			return out, nil
		}
		if page.Cursor == "" {
			return nil, errGroupRosterIncomplete
		}
		if _, dup := seen[page.Cursor]; dup {
			return nil, errGroupRosterIncomplete
		}
		seen[page.Cursor] = struct{}{}
		q.Cursor = page.Cursor
	}
	return nil, errGroupRosterIncomplete
}

// errGroupRosterIncomplete says the traversal could not be completed. It is never a partial
// result: a caller that deletes what it can see would corrupt the rest.
var errGroupRosterIncomplete = errors.New("group roster traversal incomplete")
