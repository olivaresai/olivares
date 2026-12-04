// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// A person who presses the sign-in button of an identity provider the server cannot use
// lands back on the sign-in page, which says why in words, never on a JSON page. The
// administrator saved the provider (Test connection may have passed elsewhere, or the
// server's trust store changed since): the most common cause is a certificate the server
// does not trust, and the page names it with its remedy. An API caller keeps its answer.
func TestSSOStartRefusalLandsOnTheSignInPage(t *testing.T) {
	oidc := auth.FederationConfigInput{Protocol: auth.ProtocolOIDC, Enabled: true, OIDCIssuer: "https://sso.larkspur.example/realms/larkspur",
		OIDCClientID: "olivares", OIDCClientSecret: "test-client-secret"}
	untrusted := func(context.Context, auth.FederationParams) (auth.Federation, error) {
		// What go-oidc returns through the licensed builder: the x509 error as text.
		return nil, errors.Join(auth.ClientErrorf(auth.ErrBadFederationConfig, "%s", "the identity provider's TLS certificate is signed by an unknown or untrusted certificate authority"),
			errors.New(`oidc: discovery: Get "https://sso.larkspur.example/realms/larkspur/.well-known/openid-configuration": tls: failed to verify certificate: x509: certificate signed by unknown authority`))
	}
	unreachable := func(context.Context, auth.FederationParams) (auth.Federation, error) {
		return nil, errors.New(`oidc: discovery: Get "https://sso.larkspur.example/realms/larkspur/.well-known/openid-configuration": dial tcp: connection refused`)
	}
	withBuilder := func(t *testing.T, build auth.FederationBuilder) *harness {
		h := newHarnessOpts(t, func(o *api.Options) {
			o.FederationService = auth.NewFederationService(o.Store, fakeSealer{}, build, auth.NoFederation{}, nil)
		})
		h.adminLogin()
		storeSSOConfig(t, h, oidc)
		return h
	}
	cases := []struct {
		name   string
		harn   func(t *testing.T) *harness
		reason string
	}{
		{"an untrusted certificate", func(t *testing.T) *harness { return withBuilder(t, untrusted) }, "idp_certificate"},
		{"an unreachable provider", func(t *testing.T) *harness { return withBuilder(t, unreachable) }, "provider_unavailable"},
		{"no provider", func(t *testing.T) *harness { h := newHarness(t); h.adminLogin(); return h }, "not_configured"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := c.harn(t)
			r := h.raw("GET", "/v1/auth/federation/start?browser_session=1&return_to=%2Fsessions", nil)
			if r.Code != http.StatusSeeOther {
				t.Fatalf("browser start = %d %s, want 303 to the sign-in page", r.Code, r.Body.String())
			}
			where, err := url.Parse(r.Header().Get("Location"))
			if err != nil || where.Path != "/login" || where.Host != "" {
				t.Fatalf("browser start goes to %q, want this server's /login", r.Header().Get("Location"))
			}
			if got := where.Query().Get("sso"); got != c.reason {
				t.Fatalf("sign-in page reason = %q, want %q", got, c.reason)
			}
			if got := where.Query().Get("returnTo"); got != "/sessions" {
				t.Fatalf("sign-in page returnTo = %q, want the page the person asked for", got)
			}
			if strings.Contains(r.Body.String(), "sso_not_configured") {
				t.Fatalf("browser start shows the raw refusal: %s", r.Body.String())
			}
			for _, ck := range r.Result().Cookies() {
				if ck.MaxAge >= 0 && ck.Value != "" {
					t.Fatalf("a refused start set the cookie %q", ck.Name)
				}
			}
			// The API keeps its answer: a start that cannot begin is the fail-closed 501.
			if answer := h.raw("GET", "/v1/auth/federation/start", nil); answer.Code != http.StatusNotImplemented {
				t.Fatalf("API start = %d, want the fail-closed 501", answer.Code)
			}
		})
	}
	t.Run("a return path off this server is dropped", func(t *testing.T) {
		h := withBuilder(t, untrusted)
		for _, rt := range []string{"//evil.example/x", "https://evil.example/", `/\evil.example`} {
			r := h.raw("GET", "/v1/auth/federation/start?browser_session=1&return_to="+url.QueryEscape(rt), nil)
			where, _ := url.Parse(r.Header().Get("Location"))
			if r.Code != http.StatusSeeOther || where.Query().Has("returnTo") {
				t.Fatalf("return_to %q: %d %q, want 303 with no returnTo", rt, r.Code, r.Header().Get("Location"))
			}
		}
	})
}
