//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// folderBackupsRefusal answers a person who sees a folder and may not restore it.
const folderBackupsRefusal = "only the folder's owner, an administrator of the organization for a folder of no department, or a superadministrator can restore it from a backup"

// departmentFolderBackups says what the caller may do with the backups of a shared folder,
// beyond what every edition allows (folderBackupRightsOf). Here that is nothing.
func (m *Module) departmentFolderBackups(context.Context, api.ModuleContext, model.ID) (folderBackupRights, error) {
	return folderBackupRights{}, nil
}

// folderBackupsAudit is the question whose yes lets a caller list the backups of a shared
// folder of department without reading it. Here there is none.
func (m *Module) folderBackupsAudit(auth.Principal, model.TenantID, model.ID) (auth.Permission, auth.ResourceAttrs, bool) {
	return "", auth.ResourceAttrs{}, false
}

// administersOnlyADepartment names the callers told every refusal as 403 on the folder
// backup routes (api.EntityRef.RefusalDisclosedTo). Here there are none: a folder a person
// may not see does not exist for them.
func (m *Module) administersOnlyADepartment(auth.Principal, model.TenantID) bool { return false }
