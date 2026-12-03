// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A grant made to a department names it by its id: the department's workspace, whether or
// not a group is filed in it. It reaches every person in the department or in one below it
// (core/auth carries those departments among a person's subjects), and nobody else.

// departmentOfTheOrganization reads a grant's department subject: ref must be the id of a
// department of this organization, spelled the one way grants store and compare it, and the
// organization itself (its default workspace) is no department. A caller confined to a
// department names only their own. Anything else writes the refusal: a department this
// organization does not have is not found, as a person who is not a member is.
func (m *Module) departmentOfTheOrganization(ctx context.Context, w http.ResponseWriter, mc api.ModuleContext, ref string) (string, bool) {
	id, err := model.ParseID(ref)
	if err != nil || id.IsZero() {
		writeJSON(w, http.StatusBadRequest, errorBody("department subject requires subject_ref (the department's id)"))
		return "", false
	}
	if own, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined && own != id {
		writeStoreError(w, store.ErrNotFound)
		return "", false
	}
	var ws model.Workspace
	if err := mc.Data.View(ctx, func(sc store.Scope) (err error) {
		ws, err = sc.Workspaces().Get(ctx, id)
		return err
	}); err != nil {
		writeStoreError(w, err)
		return "", false
	}
	if ws.Slug == model.DefaultWorkspaceSlug {
		writeJSON(w, http.StatusBadRequest, errorBody("the organization is not a department: grant to everyone with a role, or name a department"))
		return "", false
	}
	return ws.ID.String(), true
}
