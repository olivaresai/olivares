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

// handlePdpDisable refuses to disable the authored Cedar policy in a build without custom policy
// authoring, which is part of Olivares AI Business: it answers 403 edition_required naming Olivares
// AI Business, as the route gate does, and what was stored stays in the store for a build that
// carries the capability.
func (m *Module) handlePdpDisable(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(api.NewEditionRequired(license.EditionBusiness, "ent:custom-rbac", "Custom policy authoring")))
}
