// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/modules/skillset"
)

// A folder's wiki (the wiki skill: Olivares AI Engineer) is initialized by
// wiki.go, which sets wikiInit in enterprise builds. A Community build withholds that file
// and answers the route after the folder's own checks with 403 edition_required naming
// Olivares AI Engineer, creating nothing. handleInitWikiRoute serves POST
// /workspaces/{ref}/wiki in both; it carries no doc comment, so the operation keeps its
// description from scripts/openapi-op-catalog.tsv.

// wikiInit initializes a folder as a wiki; wiki.go sets it.
var wikiInit func(*Module, http.ResponseWriter, *http.Request, api.ModuleContext)

// UseWikiSkills binds the existing skills publisher at composition, before serving.
func (m *Module) UseWikiSkills(assign func(context.Context, api.ModuleContext, skillset.Target) (skillset.Assignment, error)) {
	m.wikiSkills = assign
}

func (m *Module) handleInitWikiRoute(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := refuseSessionFolderChange(mc); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if wikiInit != nil {
		wikiInit(m, w, r, mc)
		return
	}
	if !m.workspaceAllowed(w, r, mc, permWsAdmin, auth.TrusteeWrite) {
		return
	}
	if !mc.Admits(r.Context(), permWsWrite, mc.Resource) {
		writeRunErr(w, r, forbiddenErr("workspace file write permission is required"))
		return
	}
	writeJSON(w, http.StatusForbidden, api.EditionRequiredBody(license.EditionEngineer,
		"Workspace wiki initialization requires Olivares AI Engineer.", "skills"))
}
