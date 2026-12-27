//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// Tool version rings (a candidate release tried on one agent group before it
// reaches everyone) are an Olivares AI Business capability. Community keeps the published
// routes and refuses them; its version resolution reads the pins of folders, agents and
// the organization only.

// toolRingsBusinessRequired returns HTTP 403 with edition_required because tool version rings require Olivares AI Business; no ring is read or changed.
func toolRingsBusinessRequired(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusForbidden, api.EditionRequiredBody("business", "This capability requires Olivares AI Business.", "tool-rings"))
}

func (m *Module) registerToolRingRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/tool-rings", permRunAdmin, toolRingsBusinessRequired)
	reg.Handle("PUT", "/tool-rings/{driver}", permRunAdmin, toolRingsBusinessRequired)
	reg.Handle("POST", "/tool-rings/{driver}/promote", permRunAdmin, toolRingsBusinessRequired)
	reg.Handle("POST", "/tool-rings/{driver}/rollback", permRunAdmin, toolRingsBusinessRequired)
}

// ringToolVersion is the Business hook of ToolVersion: the candidate version a
// ring gives this agent, or "" when none applies. Community has no rings.
func (m *Module) ringToolVersion(context.Context, model.TenantID, string, string, string) (string, error) {
	return "", nil
}
