// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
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
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
)

func TestInspectAntigravityHomeNeverSpawnsProcess(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), ".gemini")
	if err := os.MkdirAll(filepath.Join(dir, "antigravity-acp"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Empty home -> signed_in=false
	st, err := inspectAntigravityHome(SignInStatus{Driver: "antigravity", Installed: true}, dir, "")
	if err != nil || st.SignedIn {
		t.Fatalf("empty home = %+v, err=%v", st, err)
	}

	// oauth-personal token present -> signed_in=true, Google account
	if err := os.WriteFile(filepath.Join(dir, "antigravity-acp", "acp_token.json"), []byte(`{"access_token":"tok_fixture","refresh_token":"ref_fixture"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err = inspectAntigravityHome(SignInStatus{Driver: "antigravity", Installed: true}, dir, "")
	if err != nil || !st.SignedIn || st.Method != "Google account" {
		t.Fatalf("oauth-personal = %+v, err=%v", st, err)
	}

	// oauth-business settings + token -> Gemini Enterprise
	if err := os.WriteFile(filepath.Join(dir, "antigravity-acp", "settings.json"), []byte(`{"auth":{"type":"oauth-business"},"gcp":{"project":"acme-cloud-1","location":"us-central1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err = inspectAntigravityHome(SignInStatus{Driver: "antigravity", Installed: true}, dir, "")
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
	read := func(namedHome string) SignInStatus {
		t.Helper()
		st, err := inspectAntigravityHome(SignInStatus{Driver: "antigravity", Installed: true}, dir, namedHome)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := read(""); st.SignedIn || !strings.Contains(st.Reason, driverfacts.AntigravityGoogleCredentialsFile) {
		t.Fatalf("agent-platform without credentials = %+v, want signed out with the missing file", st)
	}

	// A named account's session runs in the account's HOME, where gcloud's own folder counts.
	home := t.TempDir()
	writeGoogleCredentials(t, filepath.Join(home, gcloudCredentialsFile), googleUserFixture)
	if st := read(home); !st.SignedIn || st.Reason != "" {
		t.Fatalf("agent-platform with gcloud's folder in a named account's HOME = %+v", st)
	}
	if st := read(""); st.SignedIn {
		t.Fatalf("agent-platform with no credentials for the default sign-in = %+v", st)
	}

	file := filepath.Join(dir, filepath.FromSlash(driverfacts.AntigravityGoogleCredentialsFile))
	for name, text := range map[string]string{
		"not JSON":                "nope",
		"no type":                 `{"client_id":"a"}`,
		"half a user's file":      `{"type":"authorized_user","client_id":"a"}`,
		"a key that is not a key": `{"type":"service_account","client_email":"a@b.iam.gserviceaccount.com","private_key":"nope"}`,
	} {
		writeGoogleCredentials(t, file, text)
		if st := read(""); st.SignedIn || !strings.Contains(st.Reason, "cannot be used") {
			t.Errorf("%s = %+v, want signed out with a reason", name, st)
		}
	}
	for name, text := range map[string]string{
		"user":              googleUserFixture,
		"service account":   googleServiceAccountFixture(t),
		"workload identity": `{"type":"external_account"}`,
	} {
		writeGoogleCredentials(t, file, text)
		if st := read(""); !st.SignedIn || st.Method != "Vertex AI (Agent Platform)" || st.Reason != "" {
			t.Errorf("%s = %+v, want signed in", name, st)
		}
	}

	// A link is not followed out of the account's folder.
	outside := filepath.Join(t.TempDir(), "outside.json")
	writeGoogleCredentials(t, outside, googleUserFixture)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, file); err != nil {
		t.Fatal(err)
	}
	if st := read(""); st.SignedIn || st.Reason == "" {
		t.Fatalf("a linked credentials file = %+v, want signed out", st)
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
	if ln6, port6 := listenOnlyOnIPv6Loopback(t); ln6 != nil {
		defer ln6.Close()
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

// TestAFailedCallbackDeliveryNamesItsCauseAndNotTheCallback: the error of a delivery goes to the
// log, so it says what failed and holds neither the authorization code nor the state.
func TestAFailedCallbackDeliveryNamesItsCauseAndNotTheCallback(t *testing.T) {
	t.Parallel()
	const code, state = "fixture_code", "fixture_state" // the same text in a URL as here
	for _, tc := range []struct {
		name, path string
		serve      func(net.Listener)
		cause      error
	}{
		{"closed without an answer", "/oauth-callback", func(ln net.Listener) {
			if c, err := ln.Accept(); err == nil {
				_, _ = http.ReadRequest(bufio.NewReader(c))
				_ = c.Close()
			}
		}, io.EOF},
		{"never accepted", "/oauth-callback", func(net.Listener) {}, context.DeadlineExceeded},
		{"a path no URL can hold", "/oauth\ncallback", func(net.Listener) {}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			go tc.serve(ln)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err = deliverPinnedLoopbackCallback(ctx, "127.0.0.1", ln.Addr().(*net.TCPAddr).Port, tc.path, code, state)
			if err == nil || tc.cause != nil && !errors.Is(err, tc.cause) {
				t.Fatalf("delivery error = %v, want one with the cause %v", err, tc.cause)
			}
			if strings.Contains(err.Error(), code) || strings.Contains(err.Error(), state) {
				t.Fatalf("delivery error repeats the callback: %v", err)
			}
		})
	}
}

func TestAntigravitySignInEndToEndLoopbackRelayAndZeroSpawnStatus(t *testing.T) {
	loginRoot := t.TempDir()
	script := "#!/bin/sh\n" +
		"export GO_WANT_AGY_E2E_CHILD=1\n" +
		"export AGY_E2E_ARG1=\"$1\"\n" +
		"exec '" + strings.ReplaceAll(os.Args[0], "'", `'\''`) + "' -test.run='^TestHelperAntigravityE2EChild$'\n"

	spawns := 0
	call, _ := newSignInServer(t, func(m *Module, bin string) {
		m.googleTransport = googleDouble(t, nil)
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
	_, _, port, _, _, ok := parseAntigravityAuthURL(flow["url"].(string))
	if !ok {
		t.Fatalf("could not parse auth url %q", flow["url"])
	}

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

	// 3. Vertex AI: without credentials the sign-in is refused, says where they go, starts no
	// process and saves nothing.
	vertex := map[string]string{
		"driver":       "antigravity",
		"account_ref":  "ppf_agy_vertex",
		"method":       "agent-platform",
		"gcp_project":  "acme-prod-123",
		"gcp_location": "us-central1",
	}
	before := spawns
	code, refused := call("POST", "/v1/m/agenttools/sign-in", vertex)
	folders, _ := filepath.Glob(filepath.Join(loginRoot, "*", "antigravity", "ppf_agy_vertex", "config", ".gemini"))
	if len(folders) != 1 {
		t.Fatalf("account folders = %v", folders)
	}
	file := filepath.Join(folders[0], filepath.FromSlash(driverfacts.AntigravityGoogleCredentialsFile))
	if text := fmt.Sprint(refused); code != 409 || !strings.Contains(text, "account_login_refused") || !strings.Contains(text, file) {
		t.Fatalf("agent-platform without credentials = %d %v", code, refused)
	}
	if _, err := os.Lstat(filepath.Join(folders[0], "antigravity-acp", "settings.json")); spawns != before || !os.IsNotExist(err) {
		t.Fatalf("a refused sign-in started %d processes and left settings (%v)", spawns-before, err)
	}

	// With credentials Google accepts, it completes.
	writeGoogleCredentials(t, file, googleUserFixture)
	code, vertexDone := call("POST", "/v1/m/agenttools/sign-in", vertex)
	if code != 202 || vertexDone["state"] != "signed_in" {
		t.Fatalf("agent-platform start = %d %v", code, vertexDone)
	}
}

// listenOnlyOnIPv6Loopback listens on [::1] at a port nothing answers at on 127.0.0.1, or
// returns nil on a host without IPv6. The kernel gives out the two families' ports apart, so a
// port taken on [::1] alone may be the port of any server of this host on 127.0.0.1, which
// localhost tries first.
func listenOnlyOnIPv6Loopback(t *testing.T) (net.Listener, int) {
	t.Helper()
	probe, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		return nil, 0
	}
	_ = probe.Close()
	for range 100 {
		ln4, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln4.Addr().(*net.TCPAddr).Port
		ln6, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port)))
		_ = ln4.Close()
		if err == nil {
			return ln6, port
		}
	}
	t.Fatal("no port is free on both 127.0.0.1 and [::1]")
	return nil, 0
}
