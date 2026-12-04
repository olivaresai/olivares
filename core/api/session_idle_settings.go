// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

// SessionIdleSettings is the single instance-wide idle-stop policy. Zero is off.
// Enabled values count minutes after the runtime's five-minute idle projection.
type SessionIdleSettings struct {
	IdleStopMinutes int `json:"idle_stop_minutes"`
}

func (s SessionIdleSettings) Validate() error {
	if s.IdleStopMinutes != 0 && (s.IdleStopMinutes <= 5 || s.IdleStopMinutes > 10080) {
		return publicError("idle_stop_minutes must be 0 (off) or between 6 and 10080")
	}
	return nil
}

type SessionIdleSettingsService interface {
	SessionIdleSettings(context.Context) (SessionIdleSettings, error)
	SaveSessionIdleSettings(context.Context, auth.Principal, SessionIdleSettings) (SessionIdleSettings, error)
}

var ErrSessionIdleSettingsUnavailable = errors.New("session idle settings are unavailable")

// SessionIdleStopStats is what the idle policy did in a window: the sessions it
// stopped, and how many of those were resumed after their stop.
type SessionIdleStopStats struct {
	SessionsStopped int `json:"sessions_stopped"`
	SessionsResumed int `json:"sessions_resumed"`
}

// sessionIdleRead is the idle-stop read: the policy and, when a stats reader is
// wired, the last seven days.
type sessionIdleRead struct {
	SessionIdleSettings
	Last7Days *SessionIdleStopStats `json:"last_7_days,omitempty"`
}

const sessionIdleStatsWindow = 7 * 24 * time.Hour

func (s *Server) handleSessionIdleSettings(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if r.Method == http.MethodPut && !s.requireStepUp(w, r, mc.Principal) {
		return
	}
	if s.sessionIdleSettings == nil {
		s.writeError(w, r, ErrSessionIdleSettingsUnavailable)
		return
	}
	var dto SessionIdleSettings
	var err error
	if r.Method == http.MethodPut {
		// The field is required: an empty body must not silently turn the policy off.
		var in struct {
			IdleStopMinutes *int `json:"idle_stop_minutes"`
		}
		if err = decodeJSON(w, r, &in); err != nil || in.IdleStopMinutes == nil {
			s.badRequest(w, r, "invalid session idle settings: idle_stop_minutes is required")
			return
		}
		dto.IdleStopMinutes = *in.IdleStopMinutes
		if err = dto.Validate(); err != nil {
			s.badRequest(w, r, s.refusalText(r, err, "invalid session idle settings"))
			return
		}
		dto, err = s.sessionIdleSettings.SaveSessionIdleSettings(r.Context(), mc.Principal, dto)
	} else {
		dto, err = s.sessionIdleSettings.SessionIdleSettings(r.Context())
	}
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	out := sessionIdleRead{SessionIdleSettings: dto}
	if r.Method == http.MethodGet && s.sessionIdleStats != nil {
		// The week is extra to the policy: a failure to count leaves it out (absent is
		// unknown) and is logged, never a failed read of the setting itself.
		week, serr := s.sessionIdleStats(r.Context(), time.Now().Add(-sessionIdleStatsWindow))
		if serr != nil {
			s.log.Warn("session idle stats: cannot count the last seven days", "err", serr)
		} else {
			out.Last7Days = &week
		}
	}
	writeJSON(w, http.StatusOK, out)
}
