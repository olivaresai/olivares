//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// What a department carries (EDITIONS I8: its instruction templates, its default and required
// template, the folder of its decision records) is part of Olivares AI Business. A build without
// it binds no assignments (rt.Standards stays nil): a launch belongs to no department, nothing is
// imposed on it, and a department carries no instructions. A run that was given its department's
// instructions in a licensed build records them (standards_refs); its resume is refused naming
// Olivares AI Business rather than continued without them.

// departmentStandardsTitle names the capability in the edition refusal.
const departmentStandardsTitle = "Department standards"

// errDepartmentStandardsEditionRequired is the refusal of a resume that needs its department's
// standards below Business.
var errDepartmentStandardsEditionRequired = api.NewEditionRequired(license.EditionBusiness, "departments", departmentStandardsTitle)

// askStanding is nil: no assignments are wired below Business.
func (m *Module) askStanding(context.Context, model.TenantID, auth.Principal) func() (launchStanding, error) {
	return nil
}

// applyDepartmentDefaultTemplate names no template: a launch has no department here.
func (m *Module) applyDepartmentDefaultTemplate(context.Context, model.TenantID, *CreateRunParams, *launchStanding) (bool, error) {
	return false, nil
}

// errDefaultTemplate is the error itself: no default template governs a launch here.
func (m *Module) errDefaultTemplate(_ *launchStanding, err error) error {
	return err
}

// attributedToDefault is the error itself: no default template governs a launch here.
func (m *Module) attributedToDefault(_ bool, _ *launchStanding, err error) error {
	return err
}

// applyDepartmentInstructions gives no launch a department's instructions, and refuses the
// resume of a Claude run that was launched with them: its standards belong to the session.
func (m *Module) applyDepartmentInstructions(_ context.Context, _ model.TenantID, p *CreateRunParams, _ *launchStanding) error {
	if p.ProviderHome == nil || p.ProviderHome.Driver != providerDriverClaude {
		return nil
	}
	if len(p.standardsRefs) > 0 {
		return errDepartmentStandardsEditionRequired
	}
	return nil
}

// DepartmentInstructions is "": no department carries instructions here.
func (m *Module) DepartmentInstructions(context.Context, model.TenantID, string) (string, error) {
	return "", nil
}

// RequireAdminToChangeAssigned lets every change go ahead: no template is assigned here.
func (m *Module) RequireAdminToChangeAssigned(context.Context, model.TenantID, auth.Principal, model.ID) error {
	return nil
}
