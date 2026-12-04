// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"maps"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/webaddr"
)

// Use the headers from the shipped nginx example so the test follows the configuration
// an administrator copies for a browser at https://olivares.example.com.
const nginxExample = "../../deploy/reverse-proxy/nginx.conf"

// nginxHeaders is what the example's proxy_set_header lines send for a request to host over
// https from client, with nginx's variables expanded.
func nginxHeaders(t *testing.T, host, client string) (map[string]string, string) {
	t.Helper()
	raw, err := os.ReadFile(nginxExample)
	if err != nil {
		t.Fatal(err)
	}
	conf := string(raw)
	vars := map[string]string{
		"$host": host, "$scheme": "https", "$proxy_add_x_forwarded_for": client,
		"$http_upgrade": "", "$connection_upgrade": "close",
	}
	headers := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*proxy_set_header\s+(\S+)\s+(\S+);`).FindAllStringSubmatch(conf, -1) {
		value, ok := vars[m[2]]
		if !ok {
			t.Fatalf("the example sets %s to %s, a variable this test does not expand: add it", m[1], m[2])
		}
		if value != "" {
			headers[m[1]] = value
		}
	}
	upstream := regexp.MustCompile(`(?m)^\s*proxy_pass\s+(\S+);`).FindStringSubmatch(conf)
	if upstream == nil {
		t.Fatal("the example has no proxy_pass")
	}
	for _, want := range []string{"listen 443 ssl http2;", "listen [::]:443 ssl http2;", "server_name " + host + ";", "proxy_ssl_verify on;"} {
		if !strings.Contains(conf, want) {
			t.Fatalf("the example lost %q", want)
		}
	}
	return headers, upstream[1]
}

func TestReverseProxyExampleIsWhatTheServerTrusts(t *testing.T) {
	const host = "olivares.example.com"
	const publicURL = "https://" + host
	headers, upstream := nginxHeaders(t, host, "203.0.113.7")
	for _, h := range []string{"X-Forwarded-Host", "X-Forwarded-Proto", "X-Forwarded-For"} {
		if headers[h] == "" {
			t.Fatalf("the example does not send %s: %v", h, headers)
		}
	}
	if upstream != "https://127.0.0.1:8443" {
		t.Fatalf("proxy_pass = %s, want the server on loopback 8443", upstream)
	}
	addr, err := webaddr.Parse("public_url", publicURL)
	if err != nil {
		t.Fatal(err)
	}
	rp, ok := auth.WebAuthnRPFromAddress(addr)
	if !ok {
		t.Fatalf("%s cannot be a relying party", publicURL)
	}

	// The server address saved as the guide says: https://olivares.example.com, no port. Its
	// passkeys are made and used at the address the browser shows, through the proxy.
	t.Run("the saved address with no port is the passkey origin", func(t *testing.T) {
		h := newHarnessOpts(t, func(o *api.Options) { o.WebAuthn = rp })
		h.trustProxies("10.0.0.1/32") // the proxy: the harness's peer
		token := h.adminLogin()
		h.confirmPassword(token) // a passkey set up in this session counts for it with the password proven
		soft := newSoftAuthenticator(t)
		soft.rpID = host
		opts := h.do("POST", upstream+"/v1/auth/webauthn/register/options", token, nil, headers)
		if opts.code != http.StatusOK {
			t.Fatalf("register options through the proxy: status %d", opts.code)
		}
		if got := opts.body["publicKey"].(map[string]any)["rp"].(map[string]any)["id"]; got != host {
			t.Fatalf("relying party through the proxy = %v, want %s", got, host)
		}
		if r := h.do("POST", upstream+"/v1/auth/webauthn/register", token,
			map[string]any{"credential": soft.register(t, opts, flagUP|flagUV|flagAT, publicURL)}, headers); r.code != http.StatusOK {
			t.Fatalf("a passkey made at %s through the proxy: status %d", publicURL, r.code)
		}
		// The address with nginx's port spelled out is not the browser's origin: the saved
		// address has no port because the browser shows none.
		opts = h.do("POST", upstream+"/v1/auth/webauthn/authenticate/options", token, nil, headers)
		if r := h.do("POST", upstream+"/v1/auth/webauthn/authenticate", token,
			map[string]any{"credential": soft.assert(t, opts, flagUP|flagUV, publicURL+":8443", false)}, headers); r.code != http.StatusForbidden || errCode(r.body) != "webauthn_verification_failed" {
			t.Fatalf("ceremony at %s:8443: status %d, code %q; want 403 webauthn_verification_failed", publicURL, r.code, errCode(r.body))
		}
		opts = h.do("POST", upstream+"/v1/auth/webauthn/authenticate/options", token, nil, headers)
		if r := h.do("POST", upstream+"/v1/auth/webauthn/authenticate", token,
			map[string]any{"credential": soft.assert(t, opts, flagUP|flagUV, publicURL, false)}, headers); r.code != http.StatusOK || r.body["aal"] != float64(3) {
			t.Fatalf("the passkey at %s through the proxy: status %d, AAL %v", publicURL, r.code, r.body["aal"])
		}
	})

	// The forwarded headers are trusted from the proxy alone. With no saved address the server
	// takes the address from each request: the proxy's X-Forwarded-Host names it, and the same
	// headers from any other peer are ignored.
	t.Run("forwarded headers count only from the trusted proxy", func(t *testing.T) {
		const directHost = "direct.example.net"
		if headers["Host"] != host || headers["X-Forwarded-Host"] != host {
			t.Fatal("the nginx example must forward the browser host in Host and X-Forwarded-Host")
		}
		// Use different names for the two input fields so the response identifies its source.
		control := maps.Clone(headers)
		control["Host"] = directHost
		for _, tc := range []struct {
			name, trusted, want string
		}{
			{"from the proxy", "10.0.0.1/32", host},
			{"from anyone else", "192.0.2.10/32", directHost},
		} {
			h := newHarness(t)
			h.trustProxies(tc.trusted)
			token := h.adminLogin()
			h.confirmPassword(token) // a passkey set up in this session counts for it with the password proven
			opts := h.do("POST", upstream+"/v1/auth/webauthn/register/options", token, nil, control)
			publicKey, _ := opts.body["publicKey"].(map[string]any)
			rp, _ := publicKey["rp"].(map[string]any)
			got, _ := rp["id"].(string)
			if opts.code != http.StatusOK || got != tc.want {
				t.Errorf("%s: status %d, relying party %q; want 200 and %q", tc.name, opts.code, got, tc.want)
			}
		}
	})
}
