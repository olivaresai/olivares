// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/model"
)

// publicReads answer without a credential by design: liveness, the published
// API descriptions, discovery metadata and the unauthenticated metrics scrape.
var publicReads = map[string]bool{
	"GET /healthz": true, "GET /livez": true, "GET /readyz": true, "GET /pod-readyz": true,
	"GET /status": true, "GET /metrics": true, "GET /v1/server-info": true, "GET /v1/server/ca.crt": true,
	"GET /openapi.json": true, "GET /openapi.beta.json": true,
	"GET /.well-known/authzen-configuration": true, "GET /.well-known/oauth-authorization-server": true,
	// The passkey sign-in's options: a single-use challenge for whoever asks, kept
	// in a bounded store and naming no account; nothing is written.
	"POST /v1/auth/webauthn/sign-in/options": true,
}

// proofRoutes take no credential because the request itself carries the proof
// (setup token, password, passkey assertion, IdP or jwt-bearer assertion, pending login credential,
// single-use invite token, read by accept and by preview). Without that proof they answer a proofRefusal.
var proofRoutes = map[string]bool{
	"POST /v1/setup":                        true,
	"POST /v1/auth/login":                   true,
	"POST /v1/auth/webauthn/sign-in":        true, // the passkey's signed assertion
	"POST /v1/auth/token":                   true,
	"GET /v1/auth/federation/start":         true,
	"GET /v1/auth/federation/saml/metadata": true,
	"GET /v1/auth/federation/callback":      true,
	"POST /v1/auth/federation/callback":     true,
	"POST /v1/auth/totp/enrol":              true, //nolint:misspell // Published API path.
	"POST /v1/auth/totp/activate":           true,
	"POST /v1/auth/totp/challenge":          true,
	"POST /v1/invites/accept":               true,
	"POST /v1/invites/preview":              true, // A person not yet signed in previews an invitation; the token in the body is the gate and is not spent.

	// The IdP supplies a signed logout_token, not a session credential.
	"POST /v1/auth/federation/oidc/backchannel-logout": true,
}

// proofRefusal are the answers of a proofRoute without its proof: rejected, or
// 501 while its feature is unconfigured.
var proofRefusal = map[int]bool{
	http.StatusBadRequest: true, http.StatusUnauthorized: true, http.StatusForbidden: true,
	http.StatusConflict: true, http.StatusUnprocessableEntity: true, http.StatusNotImplemented: true,
}

// refusedBeforeAuth answers another refusal before any credential check. The
// OS-account routes accept only a direct TLS handshake (over TLS they answer
// 401); an unknown MCP gateway server is refused before its own bearer check
// (404), and POST /mcp/gateway/{tenant}/{id} below Engineer is refused before
// auth by the live edition gate (403); an image of the organization's branding,
// which the sign-in page shows, is refused by the same gate below Business, and
// only its read exists (403); /session/mcp serves POST (401 here) and
// refuses every other method; the session preview takes its credential from the
// token in its path, so a token without a live grant is a 404 and never reaches
// the previewed app.
// An unknown gateway server is all a route walk can name; the bearer check of an
// enabled one is pinned by TestMCPManagementRuntimeTestEnableAudienceAndDisable.
func refusedBeforeAuth(method, route string, overTLS bool, code int) bool {
	switch route {
	case "/v1/auth/os-account-bindings", "/v1/auth/os-account-bindings/complete", "/v1/auth/os-account-bindings/{id}":
		return !overTLS && code == http.StatusForbidden
	case "/mcp/gateway/{tenant}/{id}":
		return code == http.StatusNotFound || (method == http.MethodPost && code == http.StatusForbidden)
	case "/.well-known/oauth-protected-resource/mcp/gateway/{tenant}/{id}":
		return code == http.StatusNotFound || (method != http.MethodGet && code == http.StatusMethodNotAllowed)
	case "/v1/branding/assets/{slot}":
		return method == http.MethodGet && code == http.StatusForbidden
	case "/session/mcp":
		return method != http.MethodPost && code == http.StatusMethodNotAllowed
	case "/session/preview":
		return code == http.StatusNotFound
	}
	return false
}

// TestNoAnonymousWriteOrAdminFromLoopback pins that the engine has no "trusted
// local" path: every route and method of the production router refuses a request
// that carries no credential, even from the IPv4 or IPv6 loopback address, over
// plain HTTP or TLS, naming a real tenant and claiming a loopback client in the
// proxy headers. The only answers that are not 401 are the publicReads, the
// proofRoutes without their proof, and refusedBeforeAuth. The session-local hook
// listener, which also serves /session/mcp, refuses the same request.
func TestNoAnonymousWriteOrAdminFromLoopback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	eng, err := boot(ctx, bootConfig{
		Engine: "sqlite", DSN: filepath.Join(dir, "loopback.db"), DataDir: dir,
		Version: "loopback-test", Logger: log, NoIngest: true, ServeMode: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	// Setup is finished, as on any installed engine, so routes answer for real
	// instead of the first-run 409.
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "loopback@example.invalid", "loopback-fixture-123"); err != nil {
		t.Fatal(err)
	}
	_, _, err = eng.authr.Login(ctx, "loopback@example.invalid", "loopback-fixture-123", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	tenant := createOrganizationFixture(t, eng.store, "Loopback", "loopback").TenantID.String()
	handler := thisEdition.routes(eng.api.Handler(), eng, log)
	router, ok := handler.(chi.Routes)
	if !ok {
		t.Fatal("the production HTTP wrapper does not expose its registered routes")
	}
	checked, listed := 0, map[string]bool{}
	err = chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.ReplaceAll(strings.TrimSuffix(route, "/*"), "/*/", "/")
		key := method + " " + route
		if publicReads[key] {
			listed[key] = true
			return nil
		}
		path := routeParam.ReplaceAllString(route, model.NewID().String())
		if route == "/session/preview" {
			// The walk trims the wildcard; ask for a path under a made-up token.
			path += "/" + model.NewID().String() + "/index.html"
		}
		for _, via := range []struct {
			remote string
			tls    bool
		}{{"127.0.0.1:5555", false}, {"[::1]:5555", false}, {"127.0.0.1:5555", true}} {
			req := httptest.NewRequest(method, path, strings.NewReader("{}"))
			req.RemoteAddr = via.remote
			if via.tls {
				req.TLS = &tls.ConnectionState{}
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Olivares-Tenant", tenant)
			req.Header.Set("X-Forwarded-For", "127.0.0.1")
			req.Header.Set("X-Real-IP", "127.0.0.1")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			switch {
			case proofRoutes[key]:
				listed[key] = true
				if !proofRefusal[rec.Code] {
					t.Errorf("%s from %s (tls=%v) without its proof = %d, want a refusal", key, via.remote, via.tls, rec.Code)
				}
			case rec.Code != http.StatusUnauthorized && !refusedBeforeAuth(method, route, via.tls, rec.Code):
				t.Errorf("%s from %s (tls=%v) without a credential = %d, want 401", key, via.remote, via.tls, rec.Code)
			}
		}
		checked++
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	for _, list := range []map[string]bool{publicReads, proofRoutes} {
		for key := range list {
			if !listed[key] {
				t.Errorf("%s is listed as anonymous, but the router no longer serves it", key)
			}
		}
	}
	// A floor, not an exact count: a walk far below the router is no longer it. The paid
	// modules are wired in the licensed build only, so the router of this build serves fewer
	// routes than it did (723 in the development tree and 713 in its Community export, measured
	// on 2026-12-02 once the paid modules left the Community export); the licensed build serves
	// more.
	if checked < 600 {
		t.Fatalf("the walk checked only %d routes; this test would pass vacuously", checked)
	}
	t.Logf("checked %d routes from IPv4 and IPv6 loopback, over plain HTTP and TLS", checked)

	// The session hook listener answers a hook with a decision, not a status code:
	// an anonymous tool call must be denied, and its /session/mcp edge refuses with 401.
	pep, err := buildClaudeHookPEPServer(eng, log)
	if err != nil || pep == nil {
		t.Fatalf("build the session hook listener: %v", err)
	}
	for _, probe := range []struct{ path, body, refusal string }{
		{"/", `{"session_id":"anon","hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"tu-anon","tool_input":{"command":"touch /tmp/anon"}}`, `"permissionDecision":"deny"`},
		{"/permission-prompt", `{"session_id":"anon","tool_name":"Bash","tool_use_id":"tu-anon","tool_input":{"command":"touch /tmp/anon"}}`, `"behavior":"deny"`},
		{"/session/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, ""},
	} {
		req := httptest.NewRequest(http.MethodPost, probe.path, strings.NewReader(probe.body))
		req.RemoteAddr = "127.0.0.1:5555"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Olivares-Hook-Tenant", tenant)
		rec := httptest.NewRecorder()
		pep.Handler.ServeHTTP(rec, req)
		switch {
		case probe.refusal == "" && rec.Code != http.StatusUnauthorized:
			t.Errorf("session hook listener POST %s without a credential = %d, want 401", probe.path, rec.Code)
		case probe.refusal != "" && (rec.Code != http.StatusOK || !json.Valid(rec.Body.Bytes()) || !strings.Contains(rec.Body.String(), probe.refusal)):
			t.Errorf("session hook listener POST %s without a credential = %d %s, want a %s decision", probe.path, rec.Code, rec.Body.String(), probe.refusal)
		}
	}
}
