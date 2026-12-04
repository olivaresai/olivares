// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"net/http"

	"github.com/olivaresai/olivares/core/auth"
)

// InvitationSettings is the deployment-wide invitations policy: how many days an onboarding
// invitation stays valid. Unset, it reads as seven days.
type InvitationSettings struct {
	TTLDays int `json:"ttl_days"`
}

// handleInvitationSettings reads (GET) or saves (PUT) the invitations policy. System
// administration is the gate (the route), and a write also meets the configured administrative
// step-up. The field is required and bounded, so an empty body can never reset the policy.
func (s *Server) handleInvitationSettings(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if r.Method == http.MethodPut && !s.requireStepUp(w, r, mc.Principal) {
		return
	}
	var policy auth.InvitationPolicy
	var err error
	if r.Method == http.MethodPut {
		var in struct {
			TTLDays *int `json:"ttl_days"`
		}
		if err = decodeJSON(w, r, &in); err != nil || in.TTLDays == nil {
			s.badRequest(w, r, "invalid invitation settings: ttl_days is required")
			return
		}
		next := auth.InvitationPolicy{TTLDays: *in.TTLDays}
		if err = next.Validate(); err != nil {
			s.badRequest(w, r, s.sentinelText(r, err, auth.ErrInvitationPolicyInvalid))
			return
		}
		policy, err = s.authr.SetInvitationPolicy(r.Context(), mc.Principal, next)
	} else {
		policy, err = s.authr.InvitationPolicy(r.Context())
	}
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, InvitationSettings{TTLDays: policy.TTLDays})
}
