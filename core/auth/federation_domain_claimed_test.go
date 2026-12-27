// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// One email domain has one sign-in authority, and the refusal of a second claim says what
// holds the domain, so the administrator knows what to do: this organization's directory or
// identity provider, by name, and for a directory the two setups that serve a company whose
// people are in its directory and in its identity provider. Another organization's provider is
// never named. The message never carries the sentinel's own text.
func TestAClaimedDomainNamesWhatHoldsIt(t *testing.T) {
	f := newExternalFixture(t)
	ctx := context.Background()
	refusal := func(t *testing.T, err error) string {
		t.Helper()
		var public interface{ ClientMessage() string }
		if !errors.Is(err, auth.ErrDomainClaimed) || !errors.As(err, &public) {
			t.Fatalf("err = %v; want the domain_claimed refusal", err)
		}
		msg := public.ClientMessage()
		if strings.Contains(msg, "auth:") || strings.Contains(msg, "domain_claimed") {
			t.Errorf("message %q carries the sentinel's text", msg)
		}
		return msg
	}
	contains := func(t *testing.T, msg string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(msg, want) {
				t.Errorf("message %q lacks %q", msg, want)
			}
		}
	}

	directory := externalInput(true)
	directoryName := "Larkspur LDAP"
	directory.DisplayName = &directoryName
	if _, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "corp", directory); err != nil {
		t.Fatal(err)
	}
	keycloak := oidcDomains("https://keycloak.corp.example/realms/corp", false, "corp.example")
	_, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "keycloak", keycloak)
	contains(t, refusal(t, err), `"corp.example"`, `this organization's directory "Larkspur LDAP"`, "user federation", "disable the directory", "Global scope")

	sso := oidcDomains("https://sso.corp.example", false, "sso.example")
	ssoName := "Larkspur SSO"
	sso.DisplayName = &ssoName
	if _, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "sso", sso); err != nil {
		t.Fatal(err)
	}
	_, err = f.service.PutConfigIdP(ctx, f.super, f.tenant, "second", oidcDomains("https://second.corp.example", false, "sso.example"))
	contains(t, refusal(t, err), `"sso.example"`, `this organization's identity provider "Larkspur SSO"`)

	other := provisionTenant(t, f.st, "another-organization")
	_, err = f.service.PutConfigIdP(ctx, f.super, other, "keycloak", keycloak)
	msg := refusal(t, err)
	contains(t, msg, `"corp.example"`, "another scope")
	if strings.Contains(msg, directoryName) {
		t.Errorf("another organization reads the holder's name: %q", msg)
	}
}
