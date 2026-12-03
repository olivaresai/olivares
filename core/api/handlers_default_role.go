// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import "net/http"

// defaultRoleDTO is GET and PUT /v1/members/default-role: the role a new person from
// the organization's identity provider, directory or SCIM client receives, and the
// roles this server lets the organization choose (never owner). The PUT is Business
// (handlers_default_role_write.go; its Community twin answers edition_required).
type defaultRoleDTO struct {
	Role    string   `json:"role"`
	Choices []string `json:"choices"`
}

// handleGetDefaultRole answers the resolved tenant's default role to its
// administrators (membership:read): until one is chosen, member where this server
// gives the member role and viewer where it does not.
func (s *Server) handleGetDefaultRole(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	role, err := s.authr.DefaultRole(r.Context(), mc.Tenant)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, defaultRoleDTO{Role: role, Choices: s.authr.AssignableDefaultRoles()})
}
