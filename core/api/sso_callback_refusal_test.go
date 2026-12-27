// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// callbackFed answers the callback's assertion with a fixed identity, or with the error
// its token exchange or assertion check returned.
type callbackFed struct {
	fakeFed
	identity auth.FederatedIdentity
	err      error
}

func (f *callbackFed) ValidateAssertion(context.Context, auth.Assertion) (auth.FederatedIdentity, error) {
	return f.identity, f.err
}

// journal is the server's log, read back by a test.
type journal struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (j *journal) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.buf.Write(p)
}

func (j *journal) String() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.buf.String()
}

// The authorization code a test sends back: it must never reach the journal.
const refusalTestCode = "code-never-logged-7f3a"

// startBrowserSSO presses a sign-in button: the start leg of a browser sign-in that asked
// for /sessions. It answers the state the identity provider sends back, and the flow cookie.
func startBrowserSSO(t *testing.T, h *harness, query string) (string, *http.Cookie) {
	t.Helper()
	start := h.raw("GET", "/v1/auth/federation/start?browser_session=1&return_to=%2Fsessions"+query, nil)
	if start.Code != http.StatusFound {
		t.Fatalf("start = %d %s, want 302 to the identity provider", start.Code, start.Body.String())
	}
	loc, err := url.Parse(start.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	flow := findCookie(start.Result().Cookies(), "olv_sso")
	if flow == nil {
		t.Fatal("start set no olv_sso flow cookie")
	}
	return loc.Query().Get("state"), flow
}

// assertSignInPage is the one answer a browser gets for a refused sign-in: the sign-in page,
// with the reason it names (?sso=) and the page the person asked for, no credential and no
// JSON. The journal (at WARN, read when log is given) names the reason and its cause,
// never the code or the address.
func assertSignInPage(t *testing.T, r *httptest.ResponseRecorder, log *journal, reason, returnTo, cause string) {
	t.Helper()
	if r.Code != http.StatusSeeOther {
		t.Fatalf("callback = %d %s, want 303 to the sign-in page", r.Code, r.Body.String())
	}
	where, err := url.Parse(r.Header().Get("Location"))
	if err != nil || where.Path != "/login" || where.Host != "" {
		t.Fatalf("callback goes to %q, want this server's /login", r.Header().Get("Location"))
	}
	if got := where.Query().Get("sso"); got != reason {
		t.Fatalf("sign-in page reason = %q, want %q", got, reason)
	}
	if got := where.Query().Get("returnTo"); got != returnTo {
		t.Fatalf("sign-in page returnTo = %q, want %q", got, returnTo)
	}
	if strings.Contains(r.Body.String(), `"error"`) {
		t.Fatalf("the browser was shown the raw refusal: %s", r.Body.String())
	}
	for _, ck := range r.Result().Cookies() {
		if ck.Name != "olv_sso" && ck.MaxAge >= 0 && ck.Value != "" {
			t.Fatalf("a refused sign-in set the cookie %q", ck.Name)
		}
	}
	if log == nil {
		return
	}
	text := log.String()
	if !strings.Contains(text, "level=WARN msg=\"sso: a sign-in was refused at the callback\"") || !strings.Contains(text, "reason="+reason) {
		t.Fatalf("the journal does not name the refusal %q:\n%s", reason, text)
	}
	if cause != "" && !strings.Contains(text, cause) {
		t.Fatalf("the journal does not name the cause %q:\n%s", cause, text)
	}
	for _, never := range []string{refusalTestCode, "rocio.sanz@"} {
		if strings.Contains(text, never) {
			t.Fatalf("the journal carries %q:\n%s", never, text)
		}
	}
}

func TestSSOCallbackRefusalLandsOnTheSignInPage(t *testing.T) {
	const tokenURL = "https://sso.larkspur.example/realms/larkspur/protocol/openid-connect/token"
	person := auth.FederatedIdentity{Subject: "rocio-sub", Email: "rocio.sanz@larkspur.example", EmailVerified: true, DisplayName: "Rocio Sanz"}
	untrusted := fmt.Errorf("oidc: token exchange: %w", &url.Error{Op: "Post", URL: tokenURL,
		Err: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}})
	unreachable := fmt.Errorf("oidc: token exchange: %w", &url.Error{Op: "Post", URL: tokenURL,
		Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}})
	refused := errors.New("oidc: id_token verify: oidc: id token issued by a different provider")

	answer := func(state string) url.Values { return url.Values{"code": {refusalTestCode}, "state": {state}} }
	cases := []struct {
		name     string
		fed      *callbackFed
		query    func(state string) url.Values
		prepare  func(t *testing.T, h *harness)
		reason   string
		cause    string
		returnTo string
	}{
		{name: "the identity provider did not sign the person in", fed: &callbackFed{identity: person},
			query: func(state string) url.Values {
				return url.Values{"error": {"access_denied"}, "error_description": {"User is not assigned to this client"}, "state": {state}}
			},
			reason: "denied", cause: "access_denied"},
		{name: "the sign-in came back to another window", fed: &callbackFed{identity: person},
			query:  func(string) url.Values { return url.Values{"code": {refusalTestCode}, "state": {"another-window"}} },
			reason: "expired"},
		{name: "the provider sent no authorization code", fed: &callbackFed{identity: person},
			query:  func(state string) url.Values { return url.Values{"state": {state}} },
			reason: "failed", cause: "authorization code"},
		{name: "the provider's answer is not accepted", fed: &callbackFed{err: refused}, query: answer,
			reason: "failed", cause: "issued by a different provider"},
		{name: "the provider's certificate is not trusted", fed: &callbackFed{err: untrusted}, query: answer,
			reason: "idp_certificate", cause: "x509"},
		{name: "the provider cannot be reached", fed: &callbackFed{err: unreachable}, query: answer,
			reason: "provider_unavailable", cause: "connection refused"},
		{name: "the provider sends no email address", fed: &callbackFed{identity: auth.FederatedIdentity{Subject: "rocio-sub"}}, query: answer,
			reason: "no_email"},
		{name: "the account is not active", fed: &callbackFed{identity: person}, query: answer,
			prepare: func(t *testing.T, h *harness) { inactiveAccount(t, h, person.Email) },
			reason:  "account_unavailable", cause: "not active"},
		{name: "a new account under an id of the directory sync", query: answer,
			fed:    &callbackFed{identity: auth.FederatedIdentity{Subject: "idpsync:okta:rocio.sanz@", Email: person.Email, EmailVerified: true}},
			reason: "account_unavailable", cause: "which only the directory sync gives"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			log := &journal{}
			c.fed.proto = auth.ProtocolOIDC
			h := newHarnessOpts(t, func(o *api.Options) {
				o.Federation = c.fed
				o.Logger = slog.New(slog.NewTextHandler(log, nil))
			})
			h.adminLogin()
			if c.prepare != nil {
				c.prepare(t, h)
			}
			state, flow := startBrowserSSO(t, h, "")
			r := h.raw("GET", "/v1/auth/federation/callback?"+c.query(state).Encode(), []*http.Cookie{flow})
			assertSignInPage(t, r, log, c.reason, "/sessions", c.cause)
		})
	}

	t.Run("an address outside the organization provider's domains", func(t *testing.T) {
		log := &journal{}
		var svc *auth.FederationService
		h := newHarnessOpts(t, func(o *api.Options) {
			build := func(context.Context, auth.FederationParams) (auth.Federation, error) {
				return &callbackFed{fakeFed: fakeFed{proto: auth.ProtocolOIDC}, identity: person}, nil
			}
			svc = auth.NewFederationService(o.Store, fakeSealer{}, build, auth.NoFederation{}, fakeMultiIDP{})
			o.FederationService = svc
			o.Logger = slog.New(slog.NewTextHandler(log, nil))
		})
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "larkspur")
		actor := auth.Principal{Kind: auth.KindUser, Superadmin: true, UserID: model.NewID(), CredID: model.NewID()}
		if _, err := svc.PutConfig(context.Background(), actor, tenant, auth.FederationConfigInput{
			Protocol: auth.ProtocolOIDC, Enabled: true, OIDCIssuer: "https://sso.larkspur.example/realms/larkspur",
			OIDCClientID: "olivares", OIDCClientSecret: "test-client-secret", ClaimedDomains: []string{"sso.larkspur.example"},
		}); err != nil {
			t.Fatalf("store the organization's provider: %v", err)
		}
		state, flow := startBrowserSSO(t, h, "&tenant="+url.QueryEscape(tenant.String()))
		r := h.raw("GET", "/v1/auth/federation/callback?"+answer(state).Encode(), []*http.Cookie{flow})
		assertSignInPage(t, r, log, "outside_scope", "/sessions", "larkspur.example")
	})

	t.Run("a browser that comes back with no sign-in in course", func(t *testing.T) {
		log := &journal{}
		h := newHarnessOpts(t, func(o *api.Options) {
			o.Federation = &callbackFed{fakeFed: fakeFed{proto: auth.ProtocolOIDC}, identity: person}
			o.Logger = slog.New(slog.NewTextHandler(log, nil))
		})
		h.adminLogin()
		req := httptest.NewRequest("GET", "/v1/auth/federation/callback?"+answer("lost").Encode(), http.NoBody)
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		r := httptest.NewRecorder()
		h.srv.Handler().ServeHTTP(r, req)
		// Anybody can send this one: it is no WARN line.
		assertSignInPage(t, r, nil, "expired", "", "")
		if strings.Contains(log.String(), "level=WARN") {
			t.Fatalf("a callback with no sign-in in course is a WARN line:\n%s", log.String())
		}
		// An API caller keeps its answer.
		if again := h.raw("GET", "/v1/auth/federation/callback?"+answer("lost").Encode(), nil); again.Code != http.StatusBadRequest {
			t.Fatalf("API callback with no flow = %d, want 400", again.Code)
		}
	})

	t.Run("the edition's admission refuses the sign-in", func(t *testing.T) {
		log := &journal{}
		h := newHarnessOpts(t, func(o *api.Options) {
			o.Federation = &callbackFed{fakeFed: fakeFed{proto: auth.ProtocolOIDC}, identity: person}
			o.Logger = slog.New(slog.NewTextHandler(log, nil))
		})
		h.adminLogin()
		var admitted model.ID
		h.srv.SetSSOAdmissionForTest(func(_ context.Context, id auth.FederatedIdentity, _ string, sess model.AuthSession, resolved auth.ResolvedIdP) error {
			if id.Email != person.Email || resolved.Scope != auth.GlobalFederationScope || sess.UserID.IsZero() {
				t.Errorf("admission asked about %q in %q with session of %q", id.Email, resolved.Scope, sess.UserID)
			}
			admitted = sess.UserID
			return &auth.SSORefusal{Reason: auth.SSORefusedAccount, Why: "the account is suspended in the organization"}
		})
		state, flow := startBrowserSSO(t, h, "")
		r := h.raw("GET", "/v1/auth/federation/callback?"+answer(state).Encode(), []*http.Cookie{flow})
		assertSignInPage(t, r, log, "account_unavailable", "/sessions", "suspended in the organization")
		if admitted.IsZero() {
			t.Fatal("the admission was not asked")
		}
	})

	t.Run("the edition's admission lets the sign-in through", func(t *testing.T) {
		h := newFedHarness(t, &callbackFed{fakeFed: fakeFed{proto: auth.ProtocolOIDC}, identity: person})
		h.adminLogin()
		asked := false
		h.srv.SetSSOAdmissionForTest(func(context.Context, auth.FederatedIdentity, string, model.AuthSession, auth.ResolvedIdP) error {
			asked = true
			return nil
		})
		state, flow := startBrowserSSO(t, h, "")
		r := h.raw("GET", "/v1/auth/federation/callback?"+answer(state).Encode(), []*http.Cookie{flow})
		if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/sessions" || !asked {
			t.Fatalf("admitted sign-in = %d to %q (asked %t), want 303 to /sessions", r.Code, r.Header().Get("Location"), asked)
		}
		if findCookie(r.Result().Cookies(), "__Host-olivares-session") == nil {
			t.Fatal("an admitted sign-in set no session cookie")
		}
	})

	t.Run("an API sign-in keeps its answer", func(t *testing.T) {
		h := newFedHarness(t, &callbackFed{fakeFed: fakeFed{proto: auth.ProtocolOIDC}, identity: person})
		h.adminLogin()
		inactiveAccount(t, h, person.Email)
		start := h.raw("GET", "/v1/auth/federation/start", nil)
		loc, _ := url.Parse(start.Header().Get("Location"))
		r := h.raw("GET", "/v1/auth/federation/callback?"+answer(loc.Query().Get("state")).Encode(),
			[]*http.Cookie{findCookie(start.Result().Cookies(), "olv_sso")})
		if r.Code != http.StatusUnauthorized || !strings.Contains(r.Body.String(), `"code":"unauthenticated"`) ||
			!strings.Contains(r.Body.String(), `"message":"auth: unauthenticated"`) {
			t.Fatalf("API callback for an inactive account = %d %s, want the fixed 401", r.Code, r.Body.String())
		}
	})
}

// inactiveAccount stores a local account with email that is no longer active.
func inactiveAccount(t *testing.T, h *harness, email string) {
	t.Helper()
	ctx := context.Background()
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Users().Create(ctx, model.User{Email: email, DisplayName: "Rocio Sanz", Status: model.StatusInactive})
		return err
	}); err != nil {
		t.Fatalf("store the inactive account: %v", err)
	}
}
