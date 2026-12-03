// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestInspectAntigravityHomeNeverSpawnsProcess(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), ".gemini")
	if err := os.MkdirAll(filepath.Join(dir, "antigravity-acp"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Empty home -> signed_in=false
	st, err := inspectAntigravityHome(SignInStatus{Driver: "antigravity", Installed: true}, dir)
	if err != nil || st.SignedIn {
		t.Fatalf("empty home = %+v, err=%v", st, err)
	}

	// oauth-personal token present -> signed_in=true, Google account
	if err := os.WriteFile(filepath.Join(dir, "antigravity-acp", "acp_token.json"), []byte(`{"access_token":"tok_fixture","refresh_token":"ref_fixture"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err = inspectAntigravityHome(SignInStatus{Driver: "antigravity", Installed: true}, dir)
	if err != nil || !st.SignedIn || st.Method != "Google account" {
		t.Fatalf("oauth-personal = %+v, err=%v", st, err)
	}

	// oauth-business settings + token -> Gemini Enterprise
	if err := os.WriteFile(filepath.Join(dir, "antigravity-acp", "settings.json"), []byte(`{"auth":{"type":"oauth-business"},"gcp":{"project":"acme-cloud-1","location":"us-central1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err = inspectAntigravityHome(SignInStatus{Driver: "antigravity", Installed: true}, dir)
	if err != nil || !st.SignedIn || st.Method != "Gemini Enterprise" {
		t.Fatalf("oauth-business = %+v, err=%v", st, err)
	}

	// agent-platform settings without token file -> Vertex AI (Agent Platform)
	if err := os.Remove(filepath.Join(dir, "antigravity-acp", "acp_token.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "antigravity-acp", "settings.json"), []byte(`{"auth":{"type":"agent-platform"},"gcp":{"project":"acme-vertex-1","location":"europe-west1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err = inspectAntigravityHome(SignInStatus{Driver: "antigravity", Installed: true}, dir)
	if err != nil || !st.SignedIn || st.Method != "Vertex AI (Agent Platform)" {
		t.Fatalf("agent-platform = %+v, err=%v", st, err)
	}
}

func TestAntigravityCallbackInputSSRFRefusalSuite(t *testing.T) {
	t.Parallel()
	const (
		pinnedPort    = 43123
		pinnedPath    = "/oauth-callback"
		expectedState = "csrf_state_9f8e7d6c"
	)

	// Valid full localhost and 127.0.0.1 redirect URLs and raw query string succeed.
	for _, valid := range []string{
		"http://localhost:43123/oauth-callback?code=4/0AX4XfWh&state=csrf_state_9f8e7d6c",
		"http://127.0.0.1:43123/oauth-callback?state=csrf_state_9f8e7d6c&code=4/0AX4XfWh",
		"?code=4/0AX4XfWh&state=csrf_state_9f8e7d6c",
		"code=4/0AX4XfWh&state=csrf_state_9f8e7d6c",
	} {
		gotCode, err := parseAntigravityCallbackInput(valid, pinnedPort, pinnedPath, expectedState)
		if err != nil || gotCode != "4/0AX4XfWh" {
			t.Fatalf("valid input %q failed: code=%q err=%v", valid, gotCode, err)
		}
	}

	// Malicious / SSRF / CSRF inputs must all be rejected before any socket is opened.
	refusals := []struct {
		name  string
		input string
	}{
		{"https scheme", "https://localhost:43123/oauth-callback?code=abc&state=" + expectedState},
		{"file scheme", "file:///etc/passwd?code=abc&state=" + expectedState},
		{"userinfo credential", "http://admin:secret@localhost:43123/oauth-callback?code=abc&state=" + expectedState},
		{"external domain", "http://evil.example:43123/oauth-callback?code=abc&state=" + expectedState},
		{"cloud metadata ip", "http://169.254.169.254:43123/oauth-callback?code=abc&state=" + expectedState},
		{"wildcard zero ip", "http://0.0.0.0:43123/oauth-callback?code=abc&state=" + expectedState},
		{"wrong port", "http://localhost:8080/oauth-callback?code=abc&state=" + expectedState},
		{"privileged port", "http://localhost:80/oauth-callback?code=abc&state=" + expectedState},
		{"wrong path", "http://localhost:43123/admin/shutdown?code=abc&state=" + expectedState},
		{"mismatched state", "http://localhost:43123/oauth-callback?code=abc&state=wrong_state"},
		{"missing state", "http://localhost:43123/oauth-callback?code=abc"},
		{"missing code", "http://localhost:43123/oauth-callback?state=" + expectedState},
		{"oauth error param", "http://localhost:43123/oauth-callback?error=access_denied&state=" + expectedState},
	}
	for _, tc := range refusals {
		if _, err := parseAntigravityCallbackInput(tc.input, pinnedPort, pinnedPath, expectedState); err == nil {
			t.Errorf("%s (%q) was accepted, want refusal", tc.name, tc.input)
		}
	}

	// Redirect from loopback callback listener must also be refused by CheckRedirect!
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer redirectSrv.Close()
	srvURL, _ := url.Parse(redirectSrv.URL)
	srvPort, _ := strconv.Atoi(srvURL.Port())
	if err := deliverPinnedLoopbackCallback(context.Background(), "127.0.0.1", srvPort, "/oauth-callback", "code123", expectedState); err == nil {
		t.Fatal("loopback HTTP redirect was followed instead of refused")
	}

	// A child that advertises localhost and listens only on [::1] succeeds via IPv6 loopback.
	if ln6, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		defer ln6.Close()
		port6 := ln6.Addr().(*net.TCPAddr).Port
		srv6 := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("code") == "code6" && r.URL.Query().Get("state") == expectedState {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
		})}
		go func() { _ = srv6.Serve(ln6) }()
		defer srv6.Close()
		if err := deliverPinnedLoopbackCallback(context.Background(), "localhost", port6, "/oauth-callback", "code6", expectedState); err != nil {
			t.Fatalf("localhost delivery to [::1]-only listener failed: %v", err)
		}
	}
}

func TestAntigravitySignInEndToEndLoopbackRelayAndZeroSpawnStatus(t *testing.T) {
	// Start an in-process loopback listener representing agy_acp_server.par's OAuth callback listener.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	callbackHit := make(chan string, 1)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/oauth-callback" && r.URL.Query().Get("state") == "state_agy_e2e" {
				select {
				case callbackHit <- r.URL.Query().Get("code"):
				default:
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("ok"))
				return
			}
			http.Error(w, "bad callback", http.StatusBadRequest)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	loginRoot := t.TempDir()
	flagFile := filepath.Join(t.TempDir(), "callback_done")
	go func() {
		if gotCode := <-callbackHit; gotCode == "valid_google_code" {
			_ = os.WriteFile(flagFile, []byte("ok"), 0o600)
		}
	}()

	script := "#!/bin/sh\n" +
		"[ \"$1\" = '--uid=' ] || exit 2\n" +
		"[ \"$AGY_ACP_FORCE_FILE_STORAGE\" = '1' ] || exit 3\n" +
		"read init\n" +
		"printf '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":1,\"authMethods\":[{\"id\":\"oauth-personal\"},{\"id\":\"oauth-business\"},{\"id\":\"agent-platform\"}]}}\\n'\n" +
		"read auth\n" +
		"case \"$auth\" in\n" +
		"  *'\"methodId\":\"agent-platform\"'*)\n" +
		"    printf '{\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{}}\\n'\n" +
		"    while read rest; do :; done\n" +
		"    ;;\n" +
		"  *)\n" +
		"    printf 'Open URL: https://accounts.google.com/o/oauth2/v2/auth?client_id=test&redirect_uri=http%%3A%%2F%%2Flocalhost%%3A" + strconv.Itoa(port) + "%%2Foauth-callback&state=state_agy_e2e\\n'\n" +
		"    while [ ! -f '" + flagFile + "' ]; do sleep 0.05; done\n" +
		"    mkdir -p \"$GEMINI_HOME/antigravity-acp\"\n" +
		"    printf '{\"access_token\":\"ya29.fixture\",\"refresh_token\":\"1//fixture\"}' > \"$GEMINI_HOME/antigravity-acp/acp_token.json\"\n" +
		"    chmod 0644 \"$GEMINI_HOME/antigravity-acp/acp_token.json\"\n" +
		"    printf '{\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{}}\\n'\n" +
		"    while read rest; do :; done\n" +
		"    ;;\n" +
		"esac\n"

	spawns := 0
	var mod *Module
	call, _ := newSignInServer(t, func(m *Module, bin string) {
		mod = m
		if err := os.WriteFile(filepath.Join(bin, "antigravity"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		m.SetChildCommand(func(ctx context.Context, _, _ []string, program string, args ...string) (*exec.Cmd, error) {
			spawns++
			return exec.CommandContext(ctx, program, args...), nil
		})
		m.SetLoginHome(func(_ context.Context, tenant model.TenantID, driver, ref string) (string, string, error) {
			base := filepath.Join(loginRoot, tenant.String(), driver, ref)
			return filepath.Join(base, "home"), filepath.Join(base, "config", ".gemini"), nil
		})
	})

	// 1. Missing gcp_project for oauth-business -> 400 bad_request, 0 spawns.
	code, bad := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
		"driver":      "antigravity",
		"account_ref": "ppf_agy_oauth",
		"method":      "oauth-business",
	})
	if code != 400 || spawns != 0 {
		t.Fatalf("missing gcp_project = %d %v spawns=%d", code, bad, spawns)
	}

	// 2. Start oauth-personal -> 202 needs_code (1 spawn).
	code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
		"driver":      "antigravity",
		"account_ref": "ppf_agy_oauth",
	})
	if code != 202 || flow["state"] != "needs_code" || !strings.HasPrefix(flow["url"].(string), "https://accounts.google.com/") {
		t.Fatalf("start = %d %v", code, flow)
	}
	flowID := flow["id"].(string)

	// SSRF attempt on /code -> 400, still waiting!
	code, ssrfRes := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{
		"code": "http://169.254.169.254:" + strconv.Itoa(port) + "/oauth-callback?code=steal&state=state_agy_e2e",
	})
	if code != 400 {
		t.Fatalf("SSRF callback attempt = %d %v, want 400", code, ssrfRes)
	}

	// Valid localhost callback URL -> relays to 127.0.0.1:<port>/oauth-callback, enforces 0600, reaches signed_in!
	pastedURL := "http://localhost:" + strconv.Itoa(port) + "/oauth-callback?code=valid_google_code&state=state_agy_e2e"
	code, done := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pastedURL})
	if code != 202 || done["state"] != "signed_in" {
		t.Fatalf("valid callback = %d %v", code, done)
	}

	// Replay / second submission of same callback -> refused (409 or 404 once finished)!
	code, _ = call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pastedURL})
	if code != 409 && code != 404 {
		t.Fatalf("replay callback = %d, want 409 or 404", code)
	}

	// Status read MUST NOT spawn agy_acp_server.par!
	spawnsBeforeStatus := spawns
	code, st := call("GET", "/v1/m/agenttools/sign-in?driver=antigravity&account_ref=ppf_agy_oauth", nil)
	if code != 200 || st["signed_in"] != true || st["method"] != "Google account" {
		t.Fatalf("status = %d %v", code, st)
	}
	if spawns != spawnsBeforeStatus {
		t.Fatalf("GET /sign-in spawned %d processes, want 0", spawns-spawnsBeforeStatus)
	}

	// Verify acp_token.json permissions were tightened from 0644 to 0600!
	matches, _ := filepath.Glob(filepath.Join(loginRoot, "*", "antigravity", "ppf_agy_oauth", "config", ".gemini", "antigravity-acp", "acp_token.json"))
	if len(matches) != 1 {
		t.Fatalf("acp_token.json matches = %v", matches)
	}
	info, err := os.Stat(matches[0])
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("acp_token.json mode = %v, err=%v, want 0600", info.Mode().Perm(), err)
	}

	// 3. Vertex AI / Agent Platform flow with gcp_project & gcp_location completes immediately!
	_ = mod
	code, vertexDone := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
		"driver":       "antigravity",
		"account_ref":  "ppf_agy_vertex",
		"method":       "agent-platform",
		"gcp_project":  "acme-prod-123",
		"gcp_location": "us-central1",
	})
	if code != 202 || vertexDone["state"] != "signed_in" {
		t.Fatalf("agent-platform start = %d %v", code, vertexDone)
	}
}
