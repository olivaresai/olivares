// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api

import "net/http"

// Creating and changing an agent group is Business (EDITIONS I9; placedRoutes refuses
// POST, PUT and PATCH under /v1/agent-groups below Business). The Community build does
// not carry those handlers: each answers the route gate's own 403 edition_required.
// Listing, reading, deleting a group and taking an agent out of one stay Community
// (handlers_workspace_scoping.go), so what is stored stays readable and removable.
var agentGroupWriteRefusal = placedRouteRefusal("agent-groups")

func (*Server) handleCreateAgentGroup(w http.ResponseWriter, _ *http.Request, _ ModuleContext) {
	writeEditionRouteRefusal(w, agentGroupWriteRefusal)
}

func (*Server) handleUpdateAgentGroup(w http.ResponseWriter, _ *http.Request, _ ModuleContext) {
	writeEditionRouteRefusal(w, agentGroupWriteRefusal)
}

func (*Server) handleAddAgentGroupMember(w http.ResponseWriter, _ *http.Request, _ ModuleContext) {
	writeEditionRouteRefusal(w, agentGroupWriteRefusal)
}
