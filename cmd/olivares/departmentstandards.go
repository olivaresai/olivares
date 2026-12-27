// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"slices"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	schemasourcescope "github.com/olivaresai/olivares/modules/schema/sourcescope"
	"github.com/olivaresai/olivares/modules/sessions"
)

// What a department carries is assigned by source-scoping bindings (source types "instructions"
// and "template", modules/sourcescope standards.go) and is read from the session templates they
// name (modules/sessions department_standards.go). The two modules do not import each other, so
// the composition root joins them: sessions asks which department a launch belongs to and what is
// assigned to it, and the claude-policy console renders a department's instructions file from
// the very text a session of the department is given.

// departmentScopes is what department standards read of source scoping: the licensed build's
// sourcescope resolver answers them (wire_sourcescope_enterprise.go).
type departmentScopes interface {
	DepartmentOf(ctx context.Context, tenant model.TenantID, principal auth.Principal) (string, error)
	AssignedTo(ctx context.Context, tenant model.TenantID, principal auth.Principal, departments []string, sourceType string) ([]string, error)
	AssignedToGroups(ctx context.Context, tenant model.TenantID, groups, departments []string, sourceType string) ([]string, error)
	IsAssigned(ctx context.Context, tenant model.TenantID, template string) (bool, error)
	DepartmentExists(ctx context.Context, tenant model.TenantID, department string) (bool, error)
	ADRFolder(ctx context.Context, tenant model.TenantID, department string) (string, error)
}

// departmentStandards is the sessions module's DepartmentAssignments.
type departmentStandards struct {
	scopes departmentScopes
	st     store.Store
	// person rebuilds the account a user stands for as the server knows it now (its groups
	// and its standing, as a sign-in reads them), false for an account that is absent,
	// disabled or suspended. nil answers no account's departments.
	person func(ctx context.Context, user model.ID) (auth.Principal, bool, error)
}

var _ sessions.DepartmentsOfAccount = departmentStandards{}

// errNoAccountDepartments refuses the departments of an account on a server that cannot
// rebuild one.
var errNoAccountDepartments = errors.New("department standards: no authenticator is wired to rebuild the account")

// DepartmentsOfAccount is DepartmentsOf for the account user as the server knows it now, with
// no sign-in of it: the launcher of a session another person resumes, whose granted secret's
// use the record names with the launcher's department. An account that is absent, disabled
// or suspended is in none.
func (d departmentStandards) DepartmentsOfAccount(ctx context.Context, tenant model.TenantID, user model.ID) ([]string, error) {
	if d.person == nil {
		return nil, errNoAccountDepartments
	}
	p, found, err := d.person(ctx, user)
	if err != nil || !found {
		return nil, err
	}
	return d.DepartmentsOf(ctx, tenant, p)
}

// DepartmentsOf is the organization-tree departments of the authenticated caller of a launch:
// the one an acting agent lives in or a confined membership names, and the workspace each of the
// caller's directory groups, and the groups above them, is filed in (PUT /v1/groups/{id}/workspace).
// Filing a group is how the organization says which department a group of people is.
func (d departmentStandards) DepartmentsOf(ctx context.Context, tenant model.TenantID, principal auth.Principal) ([]string, error) {
	return d.departmentsOf(ctx, tenant, principal, principal.GroupsIn(tenant))
}

// departmentsOf is DepartmentsOf with groups as the caller's directory groups.
func (d departmentStandards) departmentsOf(ctx context.Context, tenant model.TenantID, principal auth.Principal, groups []string) ([]string, error) {
	var slugs []string
	own, err := d.scopes.DepartmentOf(ctx, tenant, principal)
	if err != nil {
		return nil, err
	}
	if own != "" {
		slugs = append(slugs, own)
	}
	if len(groups) == 0 {
		return slugs, nil
	}
	var filed []model.ID
	if err := d.st.AuthView(ctx, func(as store.AuthScope) error {
		for _, id := range groups {
			group, err := as.Groups().Get(ctx, model.ID(id))
			if errors.Is(err, store.ErrNotFound) {
				continue // a group deleted while the principal was loaded files nowhere
			}
			if err != nil {
				return err
			}
			if group.TargetTenantID == tenant && !group.WorkspaceID.IsZero() {
				filed = append(filed, group.WorkspaceID)
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if len(filed) > 0 {
		if err := d.st.View(ctx, tenant, func(sc store.Scope) error {
			for _, id := range filed {
				ws, err := sc.Workspaces().Get(ctx, id)
				if errors.Is(err, store.ErrNotFound) {
					continue // a group filed in a workspace that is gone is in no department
				}
				if err != nil {
					return err
				}
				slugs = append(slugs, ws.Slug)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	slices.Sort(slugs)
	return slices.Compact(slugs), nil
}

// AssignedTo lists the template ids assigned to the caller and the departments under kind, least
// specific first. What a department or a group imposes on a person (its instructions, its
// mandatory template) binds the API tokens that speak for them too, by the groups the token is
// bound by without being in them; a default template is imposed on nobody. What stands for the
// token itself stays after it: one of those groups never lifts it.
func (d departmentStandards) AssignedTo(ctx context.Context, tenant model.TenantID, principal auth.Principal, departments []string, kind string) ([]string, error) {
	refs, err := d.scopes.AssignedTo(ctx, tenant, principal, departments, kind)
	groups := principal.RestrictingGroupsIn(tenant)
	if err != nil || kind == schemasourcescope.SourceTemplate || len(groups) == len(principal.GroupsIn(tenant)) {
		return refs, err
	}
	places, err := d.departmentsOf(ctx, tenant, principal, groups)
	if err != nil {
		return nil, err
	}
	imposed, err := d.scopes.AssignedToGroups(ctx, tenant, groups, places, kind)
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		if !slices.Contains(imposed, ref) {
			imposed = append(imposed, ref)
		}
	}
	return imposed, nil
}

// IsAssigned reports whether a department or group is given the template.
func (d departmentStandards) IsAssigned(ctx context.Context, tenant model.TenantID, template string) (bool, error) {
	return d.scopes.IsAssigned(ctx, tenant, template)
}

// DepartmentExists reports whether department is a node of the organization tree.
func (d departmentStandards) DepartmentExists(ctx context.Context, tenant model.TenantID, department string) (bool, error) {
	return d.scopes.DepartmentExists(ctx, tenant, department)
}

// ADRFolder is the folder the department points its instructions at, "" when it names none.
func (d departmentStandards) ADRFolder(ctx context.Context, tenant model.TenantID, department string) (string, error) {
	folder, err := d.scopes.ADRFolder(ctx, tenant, department)
	if errors.Is(err, schemasourcescope.ErrSettingNotText) {
		err = sessions.ErrADRFolderNotText
	}
	return folder, err
}

// departmentInstructions is the claude-policy console's InstructionsSource: the text a session of
// the department is given.
type departmentInstructions struct{ sessions *sessions.Module }

func (d departmentInstructions) Instructions(ctx context.Context, tenant model.TenantID, department string) (string, error) {
	return d.sessions.DepartmentInstructions(ctx, tenant, department)
}
