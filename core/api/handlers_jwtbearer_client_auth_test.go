// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// recordingEMAReceiver records the client id each assertion reaches it with, and refuses
// every assertion as invalid_grant: a request that reaches it has passed client
// authentication, and that is all these tests ask.
type recordingEMAReceiver struct {
	mu      sync.Mutex
	clients []string
}

func (r *recordingEMAReceiver) ValidateAssertion(_ context.Context, _ string, clientID string) (auth.EMAResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clients = append(r.clients, clientID)
	return auth.EMAResult{}, errors.New("idjag: invalid_grant: refused by the test receiver")
}

func (r *recordingEMAReceiver) reached() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.clients...)
}

// jwtBearerHarness wires an EMA grant over receiver; configure adjusts its configuration.
func jwtBearerHarness(t *testing.T, receiver auth.EMAReceiver, configure func(*auth.EMAGrantConfig)) *harness {
	t.Helper()
	return jwtBearerHarnessOpts(t, receiver, nil, configure)
}

// jwtBearerHarnessOpts is jwtBearerHarness with options set before the grant is built. Setup is
// finished, as on any installed engine, so the token endpoint answers for itself instead of the
// first-run 409 setup_required.
func jwtBearerHarnessOpts(t *testing.T, receiver auth.EMAReceiver, options func(*api.Options), configure func(*auth.EMAGrantConfig)) *harness {
	t.Helper()
	h := newHarnessOpts(t, func(o *api.Options) {
		if options != nil {
			options(o)
		}
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cfg := auth.EMAGrantConfig{Receiver: receiver, SigningKey: priv, Issuer: "https://issuer.example.test"}
		if configure != nil {
			configure(&cfg)
		}
		grant, err := auth.NewEMAGrant(cfg, o.Authenticator) //nolint:staticcheck // SA1019: the test covers the deprecated EMA grant the server still serves
		if err != nil {
			t.Fatal(err)
		}
		o.EMAGrant = grant
	})
	h.adminLogin()
	return h
}

// basicCredentials is how a request presents its client (HTTP Basic); nil sends no
// Authorization.
type basicCredentials struct{ id, secret string }

func postJWTBearer(t *testing.T, h *harness, creds *basicCredentials) (int, http.Header, map[string]any) {
	t.Helper()
	return postTokenForm(t, h, "/v1/auth/token", func(req *http.Request) {
		if creds != nil {
			req.SetBasicAuth(creds.id, creds.secret)
		}
	})
}

// postTokenForm posts a JWT-bearer token request's form to path through the server's whole
// handler, middleware included; authorize sets the request's credentials.
func postTokenForm(t *testing.T, h *harness, path string, authorize func(*http.Request)) (int, http.Header, map[string]any) {
	t.Helper()
	form := url.Values{
		"grant_type": {auth.GrantTypeJWTBearer},
		"assertion":  {"eyJhbGciOiJFZERTQSJ9.e30.c2ln"},
		"resource":   {"https://mcp.example.test"},
	}
	req := httptest.NewRequest(http.MethodPost, "https://cp.example.test"+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	authorize(req)
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s answered %d with a body that is not JSON: %s", path, rec.Code, rec.Body.String())
	}
	return rec.Code, rec.Header(), body
}

// wantInvalidClient fails unless the answer is the token endpoint's 401 invalid_client with the
// Basic scheme (RFC 6749 §5.2).
func wantInvalidClient(t *testing.T, name string, code int, hdr http.Header, body map[string]any) {
	t.Helper()
	if code != http.StatusUnauthorized || body["error"] != "invalid_client" {
		t.Errorf("%s: answer = %d %v, want 401 invalid_client", name, code, body)
		return
	}
	if got := hdr.Get("WWW-Authenticate"); !strings.HasPrefix(got, "Basic ") {
		t.Errorf("%s: WWW-Authenticate = %q, want the Basic scheme", name, got)
	}
}

// A JWT-bearer grant with no client authentication configured is deny-closed: no request
// reaches the grant, whatever client id and secret it names, and each is refused 401
// invalid_client. Red on main twice over: the engine's credential check refused every HTTP
// Basic header 401 unauthenticated before the route, and past that check the handler dropped
// the Basic password, so any named client id reached the grant.
func TestJWTBearerGrantWithoutClientAuthenticationIsRefused(t *testing.T) {
	receiver := &recordingEMAReceiver{}
	h := jwtBearerHarness(t, receiver, nil)
	for name, creds := range map[string]*basicCredentials{
		"no client credentials":     nil,
		"a client id and no secret": {"client-abc", ""},
		"a wrong client secret":     {"client-abc", "not-the-secret"},
		"any other secret":          {"client-abc", "s3cret-client-password"},
	} {
		code, hdr, body := postJWTBearer(t, h, creds)
		wantInvalidClient(t, name, code, hdr, body)
	}
	if reached := receiver.reached(); len(reached) != 0 {
		t.Errorf("requests reached the grant without client authentication, as clients %q", reached)
	}
}

// With client authentication configured, only the registered client with its secret reaches
// the grant, under its own client id; every other request answers 401 invalid_client with
// the Basic scheme.
func TestJWTBearerGrantAuthenticatesTheClient(t *testing.T) {
	receiver := &recordingEMAReceiver{}
	clients, err := auth.NewEMAClientSecrets(map[string]string{"client-abc": "s3cret-client-password"})
	if err != nil {
		t.Fatal(err)
	}
	h := jwtBearerHarness(t, receiver, func(cfg *auth.EMAGrantConfig) { cfg.Clients = clients })
	for name, creds := range map[string]*basicCredentials{
		"no client credentials":          nil,
		"a client id and no secret":      {"client-abc", ""},
		"a wrong client secret":          {"client-abc", "not-the-secret"},
		"another client with the secret": {"client-xyz", "s3cret-client-password"},
	} {
		code, hdr, body := postJWTBearer(t, h, creds)
		wantInvalidClient(t, name, code, hdr, body)
	}
	if reached := receiver.reached(); len(reached) != 0 {
		t.Fatalf("unauthenticated requests reached the grant, as clients %q", reached)
	}
	code, _, body := postJWTBearer(t, h, &basicCredentials{"client-abc", "s3cret-client-password"})
	if code != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Errorf("the authenticated client: answer = %d %v, want the receiver's 400 invalid_grant", code, body)
	}
	if reached := receiver.reached(); len(reached) != 1 || reached[0] != "client-abc" {
		t.Errorf("the grant was reached as clients %q, want exactly [client-abc]", reached)
	}
}

// leakyClients refuses with an error that quotes the presented secret: the shape an
// implementer must not be able to put in the engine log.
type leakyClients struct{}

func (leakyClients) AuthenticateClient(_ context.Context, _, clientSecret string) error {
	return fmt.Errorf("secret %q does not match", clientSecret)
}

// A refused client is logged with its client id and the request id only: nothing an
// authenticator returns reaches the log line, so no implementation can write the presented
// secret there.
func TestJWTBearerRefusalLogsNoAuthenticatorText(t *testing.T) {
	var logs bytes.Buffer
	receiver := &recordingEMAReceiver{}
	h := jwtBearerHarnessOpts(t, receiver, func(o *api.Options) {
		o.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}, func(cfg *auth.EMAGrantConfig) { cfg.Clients = leakyClients{} })
	const presented = "presented-secret-7f3a"
	code, _, body := postJWTBearer(t, h, &basicCredentials{"client-abc", presented})
	if code != http.StatusUnauthorized || body["error"] != "invalid_client" {
		t.Fatalf("answer = %d %v, want 401 invalid_client", code, body)
	}
	if strings.Contains(logs.String(), presented) || strings.Contains(logs.String(), "does not match") {
		t.Errorf("the log carries the authenticator's text: %q", logs.String())
	}
	if !strings.Contains(logs.String(), "client_id=client-abc") {
		t.Errorf("the refusal is not logged with its client id: %q", logs.String())
	}
	if len(receiver.reached()) != 0 {
		t.Error("a refused client reached the grant")
	}
}

// Only the token endpoint of a wired JWT-bearer grant takes HTTP Basic, as its client's
// authentication. Everywhere else the engine's credential check refuses a header that is not a
// bearer as before, 401 unauthenticated: the same endpoint on a server with no grant wired (every
// shipped build), another route of a server with one, and a scheme other than Basic at the
// endpoint itself.
func TestBasicAuthorizationIsTheClientsOnlyAtAWiredTokenEndpoint(t *testing.T) {
	basic := func(req *http.Request) { req.SetBasicAuth("client-abc", "s3cret-client-password") }
	unwired := newHarness(t)
	unwired.adminLogin()
	receiver := &recordingEMAReceiver{}
	wired := jwtBearerHarness(t, receiver, nil)
	for name, c := range map[string]struct {
		h         *harness
		path      string
		authorize func(*http.Request)
	}{
		"Basic at the token endpoint with no grant wired": {unwired, "/v1/auth/token", basic},
		"Basic at another route":                          {wired, "/v1/auth/login", basic},
		"an invalid bearer at the token endpoint": {wired, "/v1/auth/token", func(req *http.Request) {
			req.Header.Set("Authorization", "Bearer not-a-credential")
		}},
	} {
		code, _, body := postTokenForm(t, c.h, c.path, c.authorize)
		refusal, _ := body["error"].(map[string]any)
		if code != http.StatusUnauthorized || refusal["code"] != "unauthenticated" {
			t.Errorf("%s: answer = %d %v, want the engine's 401 unauthenticated", name, code, body)
		}
	}
	if reached := receiver.reached(); len(reached) != 0 {
		t.Errorf("requests reached the grant, as clients %q", reached)
	}
}
