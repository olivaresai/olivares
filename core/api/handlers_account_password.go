// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/olivaresai/olivares/core/auth"
)

func (s *Server) handleAccountPassword(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if p.Kind != auth.KindUser {
		s.forbidden(w, r, "Sign in with your account to change your password.")
		return
	}
	var in struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "Enter your current and new passwords."))
		return
	}
	err := s.authr.ChangeOwnPassword(r.Context(), p, in.CurrentPassword, in.NewPassword, clientIP(r), r.Header.Values("X-Forwarded-For"))
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, auth.ErrCurrentPasswordIncorrect), errors.Is(err, auth.ErrNoLocalPassword), errors.Is(err, auth.ErrPasswordUnchanged):
		s.badRequest(w, r, s.sentinelText(r, err, auth.ErrCurrentPasswordIncorrect, auth.ErrNoLocalPassword, auth.ErrPasswordUnchanged))
	case errors.Is(err, auth.ErrWeakPassword):
		s.badRequest(w, r, fmt.Sprintf("Choose a password of at least %d characters.", auth.MinPasswordLen))
	case errors.Is(err, auth.ErrLockedOut):
		var body errorBody
		body.Error.Code, body.Error.Message = "locked_out", "Too many attempts. Try again later."
		writeJSON(w, http.StatusTooManyRequests, body)
	default:
		s.writeError(w, r, err)
	}
}

// handleAccountPasswordStatus accepts no account selector. Only the live
// human session may ask when its own local password was set.
func (s *Server) handleAccountPasswordStatus(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if mc.Principal.Kind != auth.KindUser {
		s.forbidden(w, r, "Sign in with your account to view your password status.")
		return
	}
	if r.URL.RawQuery != "" {
		s.badRequest(w, r, "Password status takes no parameters.")
		return
	}
	status, err := s.authr.OwnPasswordStatus(r.Context(), mc.Principal)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, status)
}
