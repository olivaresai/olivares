//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

func authorizationRequiresBusiness(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotImplemented, errorBody("Editing custom policies, roles and grants requires Olivares AI Business."))
}

// afterStepUp asks nothing here: this build refuses every write it stands in front of, and a
// person is not sent to a step-up for a request that would be refused after it.
func afterStepUp(next api.ModuleHandler) api.ModuleHandler { return next }

func (m *Module) handleCreateCustomRole(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	authorizationRequiresBusiness(w)
}

func (m *Module) handleUpdateCustomRole(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	authorizationRequiresBusiness(w)
}

func (m *Module) handleCreatePermGroup(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	authorizationRequiresBusiness(w)
}

func (m *Module) handleUpdatePermGroup(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	authorizationRequiresBusiness(w)
}

// handleCreateScopedGrant authors a folder grant at the edition the composition root wires:
// the Community build wires none, so every grant answers 403
// edition_required naming Olivares AI Engineer (createScopedGrant), as the route gate does first.
func (m *Module) handleCreateScopedGrant(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	edition := license.EditionCommunity
	if m.grantEdition != nil {
		edition = m.grantEdition()
	}
	m.createScopedGrant(w, r, mc, edition)
}

func (m *Module) registerScopedGrantReads(reg api.RouteRegistrar) {
	reg.Handle("GET", "/rbac/delegation-authority", permRBACRead, m.handleDelegationAuthority)
	reg.Handle("GET", "/rbac/grants", permRBACRead, m.handleListScopedGrants)
}

func (m *Module) registerCreateScopedGrant(reg api.RouteRegistrar) {
	reg.Handle("POST", "/rbac/grants", permRBACAdmin, m.handleCreateScopedGrant)
}

func (m *Module) handleCedarPublish(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext, _ pdpEngineSourceBody) {
	authorizationRequiresBusiness(w)
}

func (m *Module) handleCedarRollback(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext, _ pdpRollbackBody) {
	authorizationRequiresBusiness(w)
}
