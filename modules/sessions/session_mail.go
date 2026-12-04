// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// A person's SESSION MAIL: the events they turned on in the Email column of Settings ›
// Notifications, mailed to their own account address when a session of theirs needs them
// or has ended. Like Web Push it tells the account that launched the session and nobody
// else, and it never blocks or fails the run. Unlike Web Push the transport is not the
// engine's own: the composition root mails through the deployment's mail destination, the
// one invitations use, so a server without mail settings has no Mailer and says so.
//
// The address is the account's own, never one a request or a preference names, so a
// person cannot aim the deployment's mail at someone else.

// AttentionMail is what one session mail says: the kind of event, the session's name (see
// mailName), and the console path that opens it.
type AttentionMail struct {
	Kind string
	Name string
	URL  string
}

// SessionMailer is the deployment's mail for session events. A port, so the module sends
// nothing it was not given and a test sees every message.
type SessionMailer interface {
	// Address is the account address a person's session mail goes to, "" when the
	// account has none.
	Address(ctx context.Context, owner string) (string, error)
	// Send mails one session event to the owner's account address.
	Send(ctx context.Context, tenant model.TenantID, owner string, mail AttentionMail) error
}

var errMailUnavailable = errors.New("email needs this server's mail settings")

// sessionMailer is the wired mailer, or nil when this engine has no mail settings.
func (m *Module) sessionMailer() SessionMailer {
	if m.rt == nil || m.rt.Dependencies == nil {
		return nil
	}
	return m.rt.Mailer
}

// mailRoutes mounts GET /v1/m/sessions/email. READ permission, as the push routes: every
// signed-in person reads where their own email goes.
func (m *Module) mailRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/email", permRunRead, m.handleEmail)
}

// handleEmail answers the caller's own address for session mail, and 503 when this server
// has no mail settings. Nothing about the mail destination itself is answered.
func (m *Module) handleEmail(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	mailer := m.sessionMailer()
	if mailer == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody(errMailUnavailable.Error()))
		return
	}
	if mc.Principal.UserID.IsZero() {
		writeJSON(w, http.StatusForbidden, errorBody("session mail belongs to a signed-in person"))
		return
	}
	address, err := mailer.Address(r.Context(), mc.Principal.UserID.String())
	if err != nil {
		m.warnf("sessions: could not read a person's mail address", "err", redactErr(err))
		writeJSON(w, http.StatusInternalServerError, errorBody("could not read your account's address"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"address": address})
}

// deliverMail mails one session event to its launcher when their Email column allows it
// now. No choice reader mails nothing: email is opt-in.
func (m *Module) deliverMail(ctx context.Context, mailer SessionMailer, tenant model.TenantID, owner, kind string, run model.Record) {
	if m.rt.EmailAllowed == nil {
		return
	}
	allowed, err := m.rt.EmailAllowed(ctx, tenant, owner, kind)
	if err != nil {
		m.warnf("sessions: could not read email choices", "err", redactErr(err))
		return
	}
	if !allowed {
		return
	}
	mail := AttentionMail{Kind: kind, Name: mailName(run), URL: noticePath(run)}
	if err := mailer.Send(ctx, tenant, owner, mail); err != nil {
		m.warnf("sessions: a session mail was not delivered", "err", redactErr(err))
	}
}

// mailName is how a session mail names the session, never blank: a mail is read away from
// the console, where «a session failed» does not say which. The person's own name for it,
// else its title, else its reference, cut as a push notice's name is.
func mailName(run model.Record) string {
	for _, col := range []string{colRunName, colRunTitle, colRunRef} {
		name := []rune(strings.TrimSpace(run.String(col)))
		if len(name) == 0 {
			continue
		}
		if len(name) > maxPushNameRunes {
			name = name[:maxPushNameRunes]
		}
		return string(name)
	}
	return ""
}
