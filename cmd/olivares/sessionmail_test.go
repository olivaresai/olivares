// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/webaddr"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/sdk"
)

// recordingOutput is an output connector of a test: it keeps what it was asked to send.
type recordingOutput struct{ sent []sdk.Notification }

func (r *recordingOutput) Descriptor() sdk.Descriptor             { return sdk.Descriptor{Name: "recording"} }
func (r *recordingOutput) Open(context.Context, sdk.Config) error { return nil }
func (r *recordingOutput) Close(context.Context) error            { return nil }
func (r *recordingOutput) Notify(_ context.Context, n sdk.Notification) error {
	r.sent = append(r.sent, n)
	return nil
}

func mailDispatcher(t *testing.T, tenants []string) (*connectorDispatcher, *recordingOutput) {
	t.Helper()
	d := newConnectorDispatcher([]notifyDestinationSpec{{Name: "ops-mail", Kind: "email", Tenants: tenants}}, nil, nil)
	out := &recordingOutput{}
	d.put("ops-mail", out, "fp")
	return d, out
}

func mailEnv(name string) func(string) string {
	return func(k string) string {
		if k == inviteMailDestinationEnv {
			return name
		}
		return ""
	}
}

// TestSessionMailerUsesTheDeploymentMailOnly: session mail goes through the one mail
// destination the operator gave the deployment (the invitations' own), and only when it is
// scoped to no tenant and the console's address is declared. Otherwise there is no mailer,
// and the console says email needs the server's mail settings.
func TestSessionMailerUsesTheDeploymentMailOnly(t *testing.T) {
	console, err := webaddr.Parse("public url", "https://console.example.org")
	if err != nil {
		t.Fatal(err)
	}
	system, _ := mailDispatcher(t, []string{})
	tenantScoped, _ := mailDispatcher(t, nil)
	address := func(context.Context, string) (string, error) { return "a@example.org", nil }
	for _, tc := range []struct {
		name     string
		env      string
		dispatch *connectorDispatcher
		console  webaddr.Address
		want     bool
	}{
		{"configured", "ops-mail", system, console, true},
		{"no destination named", "", system, console, false},
		{"no dispatcher", "ops-mail", nil, console, false},
		{"a destination tenants may address", "ops-mail", tenantScoped, console, false},
		{"no console address to link to", "ops-mail", system, webaddr.Address{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := newSessionMailer(mailEnv(tc.env), tc.dispatch, tc.console, address, nil)
			if (got != nil) != tc.want {
				t.Fatalf("mailer = %v, want present=%v", got, tc.want)
			}
		})
	}
}

// TestSessionMailGoesToTheAccountAddress: the recipient is the launcher's own account
// address, never one the message or a request names; the message carries the console link
// to the session and no tenant, so no tenant route can list or replay it.
func TestSessionMailGoesToTheAccountAddress(t *testing.T) {
	console, err := webaddr.Parse("public url", "https://console.example.org")
	if err != nil {
		t.Fatal(err)
	}
	d, out := mailDispatcher(t, []string{})
	address := func(_ context.Context, owner string) (string, error) {
		switch owner {
		case "alice":
			return "alice@example.org", nil
		case "gone":
			return "", errors.New("no such account")
		}
		return "", nil
	}
	m := newSessionMailer(mailEnv("ops-mail"), d, console, address, nil)
	if m == nil {
		t.Fatal("no mailer")
	}
	tenant := model.TenantID(model.NewID().String())
	mail := sessions.AttentionMail{Kind: "approval", Name: "Review changes", URL: "/sessions?session=run%3Ar1&pane=narrative"}
	if err := m.Send(context.Background(), tenant, "alice", mail); err != nil {
		t.Fatal(err)
	}
	if len(out.sent) != 1 {
		t.Fatalf("sent %d, want 1", len(out.sent))
	}
	n := out.sent[0]
	if n.Fields["to"] != "alice@example.org" || n.Tenant != "" {
		t.Fatalf("to=%q tenant=%q, want the account address and no tenant", n.Fields["to"], n.Tenant)
	}
	// A subject is never substituted (email/build.mjs): the name is in the body.
	if n.Title != "Olivares AI: a session needs you" {
		t.Fatalf("subject = %q", n.Title)
	}
	if !strings.Contains(n.Body, "Review changes") ||
		!strings.Contains(n.Body, "https://console.example.org/sessions?session=run%3Ar1&pane=narrative") {
		t.Fatalf("body = %q, want the session's name and its console link", n.Body)
	}
	if got, err := m.Address(context.Background(), "alice"); err != nil || got != "alice@example.org" {
		t.Fatalf("address = %q %v", got, err)
	}
	for _, owner := range []string{"nobody", "gone"} {
		if err := m.Send(context.Background(), tenant, owner, mail); err == nil {
			t.Fatalf("%s: a person without an address was mailed", owner)
		}
	}
	if len(out.sent) != 1 {
		t.Fatalf("sent %d, want still 1", len(out.sent))
	}
}

// TestSessionMailIsInThePersonsLanguage: the mail is rendered from the generated templates
// in the language the person chose in the console, read in the session's tenant. A language
// the product does not mail in, or one that cannot be read, is English: the person is
// still told.
func TestSessionMailIsInThePersonsLanguage(t *testing.T) {
	console, err := webaddr.Parse("public url", "https://console.example.org")
	if err != nil {
		t.Fatal(err)
	}
	d, out := mailDispatcher(t, []string{})
	address := func(_ context.Context, owner string) (string, error) { return owner + "@example.org", nil }
	tenant := model.TenantID(model.NewID().String())
	language := func(_ context.Context, got model.TenantID, owner string) (string, error) {
		if got != tenant {
			t.Errorf("language read in tenant %s, want %s", got, tenant)
		}
		switch owner {
		case "ana":
			return "es", nil
		case "jun":
			return "ko", nil
		}
		return "", errors.New("the settings row cannot be read")
	}
	m := newSessionMailer(mailEnv("ops-mail"), d, console, address, language)
	mail := sessions.AttentionMail{Kind: "failed", Name: "Revisar <cambios>", URL: "/sessions?session=run%3Ar1&pane=narrative"}
	// The Spanish template's subject and call to action, as the bundle renders them.
	const esSubject = "Olivares AI: una sesión falló" // language-data: es session mail subject
	const esCTA = "Abrir la sesión:"                  // language-data: es session mail call to action
	for _, tc := range []struct{ owner, subject, cta string }{
		{"ana", esSubject, esCTA},
		{"jun", "Olivares AI: a session failed", "Open the session:"},
		{"lee", "Olivares AI: a session failed", "Open the session:"},
	} {
		if err := m.Send(context.Background(), tenant, tc.owner, mail); err != nil {
			t.Fatalf("%s: %v", tc.owner, err)
		}
		n := out.sent[len(out.sent)-1]
		if n.Fields["to"] != tc.owner+"@example.org" || n.Title != tc.subject {
			t.Errorf("%s: to=%q subject=%q, want %q", tc.owner, n.Fields["to"], n.Title, tc.subject)
		}
		// The deployment's mail destination sends text: the text body, unescaped.
		if !strings.Contains(n.Body, tc.cta+"\nhttps://console.example.org/sessions?session=run%3Ar1&pane=narrative") ||
			!strings.Contains(n.Body, "Revisar <cambios>") {
			t.Errorf("%s: body = %q", tc.owner, n.Body)
		}
	}
}
