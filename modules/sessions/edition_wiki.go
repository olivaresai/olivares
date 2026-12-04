// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/modules/skillset"
)

// A folder's wiki (EDITIONS R8, the wiki skill: Olivares AI Engineer) is initialized by
// wiki.go, which sets wikiInit. The Community export withholds that file: a build without it
// answers the route as a build whose skills do not run does, after the folder's own checks,
// 503 «wiki skills are unavailable», and creates nothing. handleInitWikiRoute serves POST
// /workspaces/{ref}/wiki in both; it carries no doc comment, so the operation keeps its
// description from scripts/openapi-op-catalog.tsv.

// wikiInit initializes a folder as a wiki; wiki.go sets it.
var wikiInit func(*Module, http.ResponseWriter, *http.Request, api.ModuleContext)

// UseWikiSkills binds the existing skills publisher at composition, before serving.
func (m *Module) UseWikiSkills(assign func(context.Context, api.ModuleContext, skillset.Target) (skillset.Assignment, error)) {
	m.wikiSkills = assign
}

func (m *Module) handleInitWikiRoute(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if wikiInit != nil {
		wikiInit(m, w, r, mc)
		return
	}
	if !m.workspaceAllowed(w, r, mc, permWsAdmin, auth.TrusteeModify) {
		return
	}
	if !mc.Admits(r.Context(), permWsWrite, mc.Resource) {
		writeRunErr(w, r, forbiddenErr("workspace file write permission is required"))
		return
	}
	writeRunErr(w, r, &runErr{http.StatusServiceUnavailable, "wiki skills are unavailable"})
}
