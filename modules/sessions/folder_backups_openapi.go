// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// sessionsRestoreFolderSchema is the body of POST /workspaces/{ref}/restore.
func sessionsRestoreFolderSchema() map[string]any {
	return sessionsClosureClosedObject(oas.Obj(
		"backup", oas.Obj("type", "string", "minLength", 1, "description", "The backup to restore from, as GET /workspaces/{ref}/backups names it."),
		"to", oas.Obj("type", "string", "description", "The new subfolder to restore into, relative to the folder. It must not exist. Empty is restored-YYYYMMDD, or the next free restored-YYYYMMDD-N."),
		"passphrase", oas.Obj("type", "string", "writeOnly", true, "description", "The passphrase of a backup made with one of its own. Empty is the server's, which opens its scheduled backups. Never answered, recorded or logged."),
	), "backup")
}

// sessionsFolderBackupResponses publishes the answers of a folder's backups.
func sessionsFolderBackupResponses(method, pattern string) (map[string]any, bool) {
	switch method + " " + pattern {
	case http.MethodGet + " /workspaces/{ref}/backups":
		responses := api.GenericModuleResponses()
		responses["200"] = oas.JSONRespSchema("The backups that hold the folder, newest first, and whether the caller may restore it", sessionsItemsSchema(oas.SchemaFor[folderBackupListDTO](), oas.SchemaFor[folderBackupDTO]()))
		return responses, true
	case http.MethodPost + " /workspaces/{ref}/restore":
		responses := api.GenericModuleResponses()
		delete(responses, "200")
		responses["201"] = oas.JSONRespSchema("The new subfolder, what it holds and the links that were left out", oas.SchemaFor[folderRestoreDTO]())
		return responses, true
	}
	return nil, false
}
