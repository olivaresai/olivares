// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package governance

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

type agentCoreExportState struct{} //nolint:unused // the type of the Module field that modules/governance/agentcoreexport.go (//go:build enterprise) uses

func (m *Module) handleAgentCoreExportPlan(w http.ResponseWriter, r *http.Request, _ api.ModuleContext) {
	var in struct {
		EnforcementMode string `json:"enforcement_mode,omitempty"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	writeJSON(w, http.StatusNotImplemented, errorBody("AgentCore export is not configured for this tenant"))
}

func (m *Module) handleAgentCoreExportApply(w http.ResponseWriter, r *http.Request, _ api.ModuleContext) {
	var in struct {
		PlanHash string `json:"plan_hash"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	writeJSON(w, http.StatusNotImplemented, errorBody("AgentCore export is not configured for this tenant"))
}

func (m *Module) createScopedGrant(w http.ResponseWriter, r *http.Request, _ api.ModuleContext, _ string) {
	var in scopedGrantDTO
	if !decodeJSON(w, r, &in) {
		return
	}
	if len(in.Note) > maxNoteLen {
		writeJSON(w, http.StatusBadRequest, errorBody("note too long"))
		return
	}
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(api.NewEditionRequired(license.EditionEngineer, "folder-grants", "Granting a folder to a person")))
}
