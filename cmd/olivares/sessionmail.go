// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/olivaresai/olivares/core/emailtemplate"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/webaddr"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/sdk"
)

// sessionmail.go is the composition-root half of session mail (modules/sessions/
// session_mail.go): the events a person turned on in the Email column of Settings ›
// Notifications, mailed to their own account address.
//
// It has no transport of its own. It mails through the deployment's mail destination,
// the one invitations use (inviteMailDestinationEnv, invitemail.go): a destination the
// operator's notification file scopes to no tenant, with the console's declared address
// for the link. Without those settings there is no mailer, the sessions module answers
// 503 on GET /v1/m/sessions/email, and the console says email needs the server's mail
// settings. newInviteSender already logs why a named destination is not usable.

var errNoMailAddress = errors.New("session mail: the account has no address to mail")

// sessionMailer mails a session event to its launcher's own account address.
type sessionMailer struct {
	dispatch    *connectorDispatcher
	destination string
	console     webaddr.Address
	// addressOf answers a user's account address, "" when it has none or is not active.
	addressOf func(ctx context.Context, owner string) (string, error)
	// languageOf answers the language a user chose in the console, read in the session's
	// tenant; "" when they chose none. Nil reads none.
	languageOf func(ctx context.Context, tenant model.TenantID, owner string) (string, error)
}

// newSessionMailer returns the session mailer when the deployment has its mail settings
// (a destination scoped to no tenant and a declared console address), nil otherwise.
func newSessionMailer(getenv func(string) string, dispatch *connectorDispatcher, console webaddr.Address, addressOf func(context.Context, string) (string, error), languageOf func(context.Context, model.TenantID, string) (string, error)) sessions.SessionMailer {
	name := strings.TrimSpace(getenv(inviteMailDestinationEnv))
	if name == "" || dispatch == nil || console.IsZero() || addressOf == nil || !dispatch.systemDestination(name) {
		return nil
	}
	return sessionMailer{dispatch: dispatch, destination: name, console: console, addressOf: addressOf, languageOf: languageOf}
}

func (m sessionMailer) Address(ctx context.Context, owner string) (string, error) {
	return m.addressOf(ctx, owner)
}

// Send renders the mail from the generated templates (core/emailtemplate) in the person's
// own language and hands it to the deployment's destination for the account address alone.
// The message names the session and links to it on this console; it carries no tenant, so
// no tenant route sees it. The deployment's destination sends text, so the text body goes.
func (m sessionMailer) Send(ctx context.Context, tenant model.TenantID, owner string, mail sessions.AttentionMail) error {
	to, err := m.addressOf(ctx, owner)
	if err != nil {
		return err
	}
	if to == "" {
		return errNoMailAddress
	}
	msg, err := emailtemplate.RenderSession(m.language(ctx, tenant, owner), mail.Kind, emailtemplate.Session{
		Name: printable(mail.Name), URL: m.console.Origin + mail.URL,
	})
	if err != nil {
		return err
	}
	return m.dispatch.DeliverSystem(ctx, m.destination, to, sdk.Notification{
		Type: "sessions." + mail.Kind, Title: msg.Subject, Body: msg.Text, Time: time.Now().UTC(),
	})
}

// language is the shipped locale of the person's console language. A language that cannot
// be read is English, not a lost mail: the person turned this mail on and is still told.
func (m sessionMailer) language(ctx context.Context, tenant model.TenantID, owner string) emailtemplate.Locale {
	if m.languageOf == nil {
		return emailtemplate.DefaultLocale
	}
	tag, err := m.languageOf(ctx, tenant, owner)
	if err != nil {
		slog.Warn("session mail: the person's language could not be read; mailing in English", "err", err)
		return emailtemplate.DefaultLocale
	}
	return emailtemplate.PickLocale(tag)
}

// printable drops control characters from a session's name, so a name cannot break the
// lines of the text body.
func printable(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
}

// accountAddress answers a user's account address from the authentication partition, ""
// for an account that is not active.
func accountAddress(st store.Store) func(context.Context, string) (string, error) {
	return func(ctx context.Context, owner string) (string, error) {
		id, err := model.ParseID(owner)
		if err != nil {
			return "", err
		}
		var address string
		err = st.AuthView(ctx, func(as store.AuthScope) error {
			u, err := as.Users().Get(ctx, id)
			if err != nil {
				return err
			}
			if u.Status == model.StatusActive {
				address = u.Email
			}
			return nil
		})
		return address, err
	}
}
