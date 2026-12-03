// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api

import "net/http"

// Choosing the default role of a new person from the organization's identity is Business
// (placedRoutes refuses PUT /v1/members/default-role below Business). The Community build
// does not carry the handler (handlers_default_role_write.go): it answers the route gate's
// own 403 edition_required, and reading the default role stays (handlers_default_role.go).
var defaultRoleWriteRefusal = func() *EditionRequiredError {
	for _, r := range placedRoutes {
		if r.prefix == "/v1/members/default-role" {
			return &EditionRequiredError{Edition: r.edition, Capability: r.capability, title: r.title}
		}
	}
	panic("api: /v1/members/default-role is not a placed route")
}()

func (*Server) handlePutDefaultRole(w http.ResponseWriter, _ *http.Request, _ ModuleContext) {
	writeEditionRouteRefusal(w, defaultRoleWriteRefusal)
}
