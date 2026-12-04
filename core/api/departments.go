// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// DepartmentService is the Business organization-structure surface
// (docs/editions.md, Identity sources): placing a workspace (a department) under
// another, filing a user group in a workspace and nesting a group under another.
// The Community build wires none, so PUT /v1/workspaces/{id}/parent,
// PUT /v1/groups/{id}/workspace and PUT /v1/groups/{id}/parent answer 501
// departments_unavailable. What is already stored stays: the reads show it, and
// the department tree and group nesting keep counting for enforcement.
//
// The handlers decode the request and, for a workspace move, refuse a confined
// caller, a non-owner and a missing step-up before the service runs. The service
// makes the change and audits it, and the Business build gates each write on its
// license.
type DepartmentService interface {
	// SetWorkspaceParent places workspace id under parent; a zero parent makes it a root.
	SetWorkspaceParent(ctx context.Context, p auth.Principal, tenant model.TenantID, id, parent model.ID) (model.Workspace, error)
	// SetGroupWorkspace files group id in workspace; a zero workspace clears the place.
	SetGroupWorkspace(ctx context.Context, p auth.Principal, tenant model.TenantID, id, workspace model.ID) (model.UserGroup, error)
	// SetGroupParent nests group id under parent; a zero parent un-nests it.
	SetGroupParent(ctx context.Context, p auth.Principal, tenant model.TenantID, id, parent model.ID) (model.UserGroup, error)
}

// DepartmentCreator is the OPTIONAL capability of a DepartmentService that creates
// a workspace under a parent: POST /v1/workspaces with a parent_id. It creates ws
// under ws.ParentID in one write and audits it, so an unparented department never
// exists. The route and handler have already refused a confined caller, one who neither
// owns the tenant nor administers the parent (WorkspaceAdministration), and a
// missing step-up. It is optional, the repository's idiom for an added edition
// capability, so a service built before it keeps compiling; a service without it
// answers 501 departments_unavailable, which grants less.
type DepartmentCreator interface {
	CreateWorkspace(ctx context.Context, p auth.Principal, tenant model.TenantID, ws model.Workspace) (model.Workspace, error)
}

// ReservedWorkspaceSettings is the OPTIONAL capability of a DepartmentService that names
// the department settings keys an integration owns and writes itself, such as the Business
// directory's link from a department to one of its units. POST /v1/workspaces and PATCH
// /v1/workspaces/{id} refuse to set, change or remove such a key unless the caller owns the
// tenant and is not confined to a department; a write that leaves a key as it is passes. A
// service without it reserves nothing, as in the Community build.
type ReservedWorkspaceSettings interface {
	ReservedWorkspaceSettings() []string
}

// GroupAdministrator is the OPTIONAL capability of a DepartmentService that lets an
// operator manage a group of their own: POST /v1/groups creates a local ("operator")
// group, DELETE /v1/groups/{id} removes one, and PUT or DELETE
// /v1/groups/{id}/members/{user_id} adds or takes out a member. A group a directory
// provisioned is the directory's to change, so the service refuses it with
// auth.ErrGroupOriginReadOnly. A service without it answers 501
// departments_unavailable, which grants less.
type GroupAdministrator interface {
	// CreateGroup creates an operator group named displayName; a name already in use is store.ErrConflict.
	CreateGroup(ctx context.Context, p auth.Principal, tenant model.TenantID, displayName string) (model.UserGroup, error)
	// DeleteGroup removes group id with its roster; its members keep their accounts and roles.
	DeleteGroup(ctx context.Context, p auth.Principal, tenant model.TenantID, id model.ID) error
	// SetGroupMember adds (member true) or takes out (false) user; both are idempotent.
	SetGroupMember(ctx context.Context, p auth.Principal, tenant model.TenantID, group, user model.ID, member bool) error
}

// GroupRoleMapper is the OPTIONAL capability of a DepartmentService that maps a group
// to a role: PUT /v1/groups/{id}/role sets (or, with role "", clears) the built-in role
// a group's members are elevated to in the group's tenant. The licensed build's service
// gates the write on its license and hands it to auth.Authenticator.ConfigureGroupRole,
// which checks the escalation ceiling against the group's stored tenant and audits
// scim.group.role.map. The mapping is Business (EDITIONS I9): a build or a service
// without it answers a non-empty role with 403 edition_required naming Business, and
// clears a stored mapping (role "") through auth.Authenticator.ClearGroupRole, the
// clear ConfigureGroupRole itself uses. What is stored stays readable (GET /v1/groups)
// and keeps counting for enforcement until it is cleared.
type GroupRoleMapper interface {
	ConfigureGroupRole(ctx context.Context, actor auth.Principal, tenant model.TenantID, groupID model.ID, role string) (model.UserGroup, error)
}

// IdentityProviderGroupCreator creates a group the organization's identity provider fills
// (no provisioner; matched by externalID at sign-in, its roster the provider's): the Business
// department surface, beside GroupAdministrator. POST /v1/groups with origin
// "identity_provider" asks it; without it the route answers 501 departments_unavailable.
type IdentityProviderGroupCreator interface {
	CreateIdentityProviderGroup(ctx context.Context, p auth.Principal, tenant model.TenantID, displayName, externalID string) (model.UserGroup, error)
}

// MemberSuspender is the OPTIONAL capability of a DepartmentService that suspends a
// person without removing them: POST /v1/members/{id}/suspend stops their sessions
// and tokens at once, and .../reactivate restores
// the access. The membership, role and group places stay. A service without it
// answers 501 departments_unavailable.
type MemberSuspender interface {
	SetMemberSuspended(ctx context.Context, p auth.Principal, tenant model.TenantID, user model.ID, suspended bool) error
}

// WorkspaceAdministration is the OPTIONAL capability of a mounted module that says
// whether a caller administers a department: one of its delegation domains (tenant
// administration or an admin-capable scoped grant) contains the workspace. The
// governance module answers it with the definition its delegation ceiling and its
// inheritance filters use, so a department admin creates under its own department
// and nowhere else. Without such a module only the owner creates under a parent.
type WorkspaceAdministration interface {
	AdministersWorkspace(ctx context.Context, p auth.Principal, tenant model.TenantID, workspace model.ID) (bool, error)
}

// WorkspacePlacement is what a stored workspace is to the department mechanism.
type WorkspacePlacement int

const (
	// PlacementUnknown: the records cannot tell a registered workspace from a department.
	PlacementUnknown WorkspacePlacement = iota
	// PlacementPlain: a registered workspace (EDITIONS T7).
	PlacementPlain
	// PlacementDepartment: a department (EDITIONS I8).
	PlacementDepartment
)

// DepartmentPlacement reads whether a stored workspace is a department, from the
// records only the department mechanism keeps: the tree, directory groups and
// memberships placed in it, department grants, assignments and ceilings, and the
// placement history. It belongs with the Business department service and is wired
// only beside an installed one. A refused workspace assignment asks it only after
// the caller is authorized for every one of those reads; without it the refusal
// names the unknown placement for every caller.
type DepartmentPlacement interface {
	WorkspacePlacement(ctx context.Context, tenant model.TenantID, workspace model.ID, slug string) (WorkspacePlacement, error)
}

// ErrDepartmentsUnavailable: no department service is wired (the Community build).
// 501, like the other edition seams.
var ErrDepartmentsUnavailable = errors.New("api: departments unavailable")

// DepartmentReader returns the workspace IDs visible to the caller in this store
// view. A nil set means organization-wide access; an empty set grants no rows.
type DepartmentReader interface {
	ReadableDepartments(context.Context, store.Scope, ModuleContext) (map[model.ID]bool, error)
}
