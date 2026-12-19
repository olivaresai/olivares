//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
)

// Bidirectional Slack, Teams and signed-webhook thread bridges are part of
// Olivares AI Engineer (K3 + R18/R19). Below it the sessions module keeps their
// tables registered (bridge_schema.go) so binary swaps and account retirement
// (retirement.go) observe the exact same schema, while every bridge route answers
// 403 edition_required naming Olivares AI Engineer without reading or changing
// anything.

// bridgeEditionRequired returns HTTP 403 with edition_required because bidirectional thread bridges are part of Olivares AI Engineer; nothing is read or changed.
func bridgeEditionRequired(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(errBridgeEngineerRequired))
}

// bridgeRoutes mounts the thread bridge routes of the licensed build, with the same
// methods, paths and permissions and in the same order, each answering the refusal above.
func (m *Module) bridgeRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/bridges", permBridgeRead, bridgeEditionRequired)
	reg.Handle("POST", "/bridges", permBridgeWrite, bridgeEditionRequired)
	reg.Handle("GET", "/bridges/{id}", permBridgeRead, bridgeEditionRequired)
	reg.Handle("PATCH", "/bridges/{id}", permBridgeWrite, bridgeEditionRequired)
	reg.Handle("DELETE", "/bridges/{id}", permBridgeWrite, bridgeEditionRequired)
	reg.Handle("POST", "/bridges/{id}/pause", permBridgeWrite, bridgeEditionRequired)
	reg.Handle("POST", "/bridges/{id}/resume", permBridgeWrite, bridgeEditionRequired)
	reg.Handle("GET", "/bridges/{id}/events", permBridgeRead, bridgeEditionRequired)
}
