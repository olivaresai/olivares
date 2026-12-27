// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

// harnessPeer is the address every request of harness.do comes from: the proxy, in these tests.
const harnessPeer = "10.0.0.1"

// behindProxy is what a console page opened at https://ai.test:9443 sends, as it reaches a
// server that serves plain HTTP behind a reverse proxy that ends TLS (Traefik's own headers).
func behindProxy(change map[string]string) map[string]string {
	h := map[string]string{
		"X-Olivares-Session": "cookie",
		"Host":               "ai.test:9443",
		"Origin":             "https://ai.test:9443",
		"Sec-Fetch-Site":     "same-origin",
		"X-Forwarded-Proto":  "https",
		"X-Forwarded-Host":   "ai.test:9443",
		"X-Forwarded-For":    "198.51.100.8",
	}
	for k, v := range change {
		if v == "" {
			delete(h, k)
			continue
		}
		h[k] = v
	}
	return h
}

// newOriginHarness is a server that logs to the returned sink and declares publicURL.
func newOriginHarness(t *testing.T, publicURL string) (*harness, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	h := newHarnessOpts(t, func(o *api.Options) {
		o.Logger = slog.New(slog.NewTextHandler(logs, nil))
		o.ServerAddress = func() (string, bool) { return publicURL, publicURL != "" }
	})
	return h, logs
}

type originAnswer struct{ code, message, remedy, key string }

func originAnswerOf(t *testing.T, r resp) originAnswer {
	t.Helper()
	if r.code != http.StatusForbidden {
		t.Fatalf("status = %d %s, want 403", r.code, r.raw)
	}
	e, _ := r.body["error"].(map[string]any)
	text := func(k string) string { s, _ := e[k].(string); return s }
	return originAnswer{text("code"), text("message"), text("remedy"), text("remedy_key")}
}

// TestSignInBehindAnUntrustedProxySaysSo: a request from the console's own page that a reverse
// proxy the server does not trust brought is refused, as before, and the refusal says so and
// names the setting. The log names the proxy's address, for the setting; the answer never does.
func TestSignInBehindAnUntrustedProxySaysSo(t *testing.T) {
	h, logs := newOriginHarness(t, "")
	h.adminLogin()
	for _, path := range []string{
		"/v1/auth/login", "/v1/setup", "/v1/auth/webauthn/sign-in",
		"/v1/invites/accept", "/v1/auth/sessions/pairing/accept", "/v1/auth/browser-session",
	} {
		t.Run(path, func(t *testing.T) {
			before := len(logs.String())
			r := h.do("POST", path, "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, behindProxy(nil))
			got := originAnswerOf(t, r)
			if got.code != "forbidden" || got.key != "proxy_not_trusted" {
				t.Fatalf("answer = %+v, want forbidden with remedy_key proxy_not_trusted", got)
			}
			if !strings.Contains(got.message, "reverse proxy") {
				t.Errorf("message = %q, want it to name the reverse proxy", got.message)
			}
			for _, setting := range []string{"OLIVARES_LOGIN_TRUSTED_PROXIES", "--login-trusted-proxies"} {
				if !strings.Contains(got.remedy, setting) {
					t.Errorf("remedy = %q, want it to name %s", got.remedy, setting)
				}
			}
			if strings.Contains(r.raw, harnessPeer) {
				t.Errorf("the answer tells the client the proxy's address: %s", r.raw)
			}
			line := logs.String()[before:]
			for _, want := range []string{"level=WARN", "proxy=" + harnessPeer, "OLIVARES_LOGIN_TRUSTED_PROXIES", "opened=https://ai.test:9443", "read_as=http://ai.test:9443", "path=" + path} {
				if !strings.Contains(line, want) {
					t.Errorf("the log lacks %q:\n%s", want, line)
				}
			}
		})
	}

	// The setting the refusal names is the one that lets the same request in.
	h.trustProxies("10.0.0.0/8")
	r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, behindProxy(nil))
	if r.code != http.StatusOK {
		t.Fatalf("sign-in through the trusted proxy = %d %s, want 200", r.code, r.raw)
	}
}

// TestOriginRefusalTellsAProxyFromAnotherSite: what each refused request is answered with. Only
// a request from this server's own page names the proxy; another site's gets the bare refusal.
func TestOriginRefusalTellsAProxyFromAnotherSite(t *testing.T) {
	const own = "https://ai.test:9443"
	for _, tc := range []struct {
		name      string
		publicURL string
		trust     string
		change    map[string]string
		key       string
	}{
		{"the browser says it is the same site", "", "", nil, "proxy_not_trusted"},
		{"the proxy renames the host", "", "", map[string]string{"Host": "olivares:8443", "X-Forwarded-Host": ""}, "proxy_not_trusted"},
		{"no Sec-Fetch-Site, the page is at the declared address", own, "", map[string]string{"Sec-Fetch-Site": "", "X-Forwarded-Proto": "", "X-Forwarded-Host": "", "Host": "olivares:8443"}, "proxy_not_trusted"},
		{"no Sec-Fetch-Site, the page is at the address the proxy passes on", "", "", map[string]string{"Sec-Fetch-Site": ""}, "proxy_not_trusted"},
		{"another network is trusted", "", "192.168.0.0/16", nil, "proxy_not_trusted"},
		{"a trusted proxy that does not say https", "", "10.0.0.0/8", map[string]string{"X-Forwarded-Proto": ""}, "proxy_address_missing"},
		{"a trusted proxy that drops the port", own, "10.0.0.0/8", map[string]string{"X-Forwarded-Host": "ai.test"}, "proxy_address_missing"},

		{"another site", own, "", map[string]string{"Origin": "https://attacker.example", "Sec-Fetch-Site": "cross-site"}, ""},
		{"another site through a trusted proxy", own, "10.0.0.0/8", map[string]string{"Origin": "https://attacker.example", "Sec-Fetch-Site": "cross-site"}, ""},
		{"another host of the same site", own, "", map[string]string{"Origin": "https://www.ai.test", "Sec-Fetch-Site": "same-site"}, ""},
		{"another site, no Sec-Fetch-Site", own, "", map[string]string{"Origin": "https://attacker.example", "Sec-Fetch-Site": ""}, ""},
		{"an opaque page", own, "", map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-origin"}, ""},
		{"a page address nobody could open", own, "", map[string]string{"Origin": "https://" + strings.Repeat("a", 4096), "Sec-Fetch-Site": "same-origin"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, logs := newOriginHarness(t, tc.publicURL)
			h.adminLogin()
			h.trustProxies(tc.trust)
			got := originAnswerOf(t, h.do("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, behindProxy(tc.change)))
			if got.code != "forbidden" || got.key != tc.key || (got.remedy == "") != (tc.key == "") {
				t.Fatalf("answer = %+v, want forbidden with remedy_key %q", got, tc.key)
			}
			if tc.key == "" && got.message != "forbidden" {
				t.Errorf("message = %q, want the bare refusal", got.message)
			}
			if named := strings.Contains(logs.String(), "proxy="+harnessPeer); named != (tc.key != "") {
				t.Errorf("the log names a proxy: %v, want %v\n%s", named, tc.key != "", logs)
			}
			if tc.key == "proxy_address_missing" && !strings.Contains(got.remedy, "X-Forwarded-Proto") {
				t.Errorf("remedy = %q, want the header the proxy must send", got.remedy)
			}
		})
	}
}

// TestSignedInWriteBehindAnUntrustedProxySaysSo: a browser that is signed in already sends no
// X-Olivares-Session header; its writes meet the same origin check with their CSRF token, and
// the same refusal. A wrong CSRF token stays a bare refusal: the proxy is not its cause.
func TestSignedInWriteBehindAnUntrustedProxySaysSo(t *testing.T) {
	h, _ := newOriginHarness(t, "")
	h.adminLogin()
	h.trustProxies("10.0.0.0/8")
	in := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, behindProxy(nil))
	if in.code != http.StatusOK {
		t.Fatalf("sign-in = %d %s", in.code, in.raw)
	}
	cookie := (&http.Response{Header: in.hdr}).Cookies()[0].String()
	csrf, _ := in.body["csrf_token"].(string)
	signedIn := behindProxy(map[string]string{"X-Olivares-Session": "", "Cookie": cookie, "X-CSRF-Token": csrf})

	h.trustProxies("")
	if got := originAnswerOf(t, h.do("POST", "/v1/auth/logout", "", nil, signedIn)); got.key != "proxy_not_trusted" {
		t.Errorf("a signed-in write behind an untrusted proxy = %+v, want proxy_not_trusted", got)
	}

	h.trustProxies("10.0.0.0/8")
	wrong := maps.Clone(signedIn)
	wrong["X-CSRF-Token"] = "not-this-session"
	if got := originAnswerOf(t, h.do("POST", "/v1/auth/logout", "", nil, wrong)); got.key != "" || got.message != "forbidden" {
		t.Errorf("a wrong CSRF token = %+v, want the bare refusal", got)
	}
	if r := h.do("POST", "/v1/auth/logout", "", nil, signedIn); r.code != http.StatusNoContent {
		t.Errorf("sign-out through the trusted proxy = %d %s, want 204", r.code, r.raw)
	}
}
