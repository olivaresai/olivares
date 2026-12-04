// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// A session held to no host (Policy.Open) has a boundary of its own and no provider; the
// engine's own https endpoint it is given (its inference gateway, Policy.Tunnels) is reached as an
// opaque tunnel to the address pinned at the proxy's start, never decrypted, so the tool checks
// that endpoint's own certificate, and never as this server's address through the open network.

func TestOpenPolicyNeedsNoProviderAndAnEmptyPolicyStillDoesNot(t *testing.T) {
	if ds, err := destinations(Policy{Open: true}); err != nil || len(ds) != 0 {
		t.Fatalf("an open policy = %v, %v; want no destination and no error", ds, err)
	}
	if _, err := destinations(Policy{}); err == nil {
		t.Fatal("a policy with nothing in it is accepted: an unset policy must not become a boundary by accident")
	}
	// It travels to the helper in its JSON: an open policy the helper reads as empty would be refused there.
	if _, err := destinations(Policy{Open: true, Offline: true, Tunnels: []string{"https://127.0.0.1:8443/v1"}}); err == nil {
		t.Fatal("an offline policy accepted a tunnel")
	}
}

func TestTunnelsAreHTTPSEndpointsTheProxyNeverOpens(t *testing.T) {
	ds, err := destinations(Policy{Open: true, Tunnels: []string{"https://127.0.0.1:8443/v1", "https://gateway.example", "https://127.0.0.1:8443/other"},
		Controls: []string{"http://127.0.0.1:8447/"}})
	if err != nil {
		t.Fatal(err)
	}
	var tunnels []string
	for _, d := range ds {
		if d.scheme == schemeTunnel {
			tunnels = append(tunnels, d.address())
		}
	}
	if strings.Join(tunnels, " ") != "127.0.0.1:8443 gateway.example:443" {
		t.Fatalf("tunnels = %v, want each address once, 443 by default", tunnels)
	}
	if _, tlsConfig, err := sessionTLS(ds); err != nil || tlsConfig != nil {
		t.Fatalf("a tunnel is decrypted: TLS %v, %v", tlsConfig != nil, err)
	}
	for _, bad := range []string{"http://127.0.0.1:8080/", "ssh://127.0.0.1/", "https://u:p@127.0.0.1/", "https://127.0.0.1/?q=1", "https://127.0.0.1:0/", "https://*.example/"} {
		if _, err := destinations(Policy{Open: true, Tunnels: []string{bad}}); err == nil {
			t.Errorf("tunnel %q accepted", bad)
		}
	}
	if _, err := destinations(Policy{Open: true, Providers: []string{"https://127.0.0.1:8443"}, Tunnels: []string{"https://127.0.0.1:8443"}}); err == nil {
		t.Error("a tunnel at a provider's address accepted: the address would be both decrypted and not")
	}
	// A tunnel is a CONNECT and nothing else: a plain request naming it is not carried.
	tunnel := []destination{{host: "127.0.0.1", port: "8443", scheme: schemeTunnel}}
	connect := &http.Request{Method: http.MethodConnect, Host: "127.0.0.1:8443", URL: mustURL(t, "//127.0.0.1:8443")}
	if _, ok := allowedDestination(connect, tunnel); !ok {
		t.Error("a CONNECT to a tunnel is refused")
	}
	for _, target := range []string{"http://127.0.0.1:8443/v1/messages", "https://127.0.0.1:8443/v1/messages"} {
		plain := &http.Request{Method: http.MethodPost, Host: "127.0.0.1:8443", URL: mustURL(t, target)}
		if _, ok := allowedDestination(plain, tunnel); ok {
			t.Errorf("a plain request to %s is carried to a tunnel", target)
		}
	}
}

// The gateway's TLS reaches the session as the gateway serves it: the client checks the gateway's
// own certificate (not the session's CA, which the proxy does not even make for a tunnel), and the
// same loopback address undeclared is refused, as the server's own.
func TestTunnelCarriesTheEndpointsOwnTLSAndTheLoopbackStaysClosed(t *testing.T) {
	var served atomic.Int32
	gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		_, _ = io.WriteString(w, "gateway "+r.URL.Path)
	}))
	defer gateway.Close()
	undeclared := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served.Add(100) }))
	defer undeclared.Close()

	policy := Policy{Open: true, Tunnels: []string{gateway.URL + "/v1"}}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startPolicyProxy(context.Background(), policy, ds, withCredential(policy), withOpenNetwork(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	if len(p.caPEM) != 0 {
		t.Fatal("the proxy made a session CA for a policy with nothing to decrypt")
	}
	client := proxyClientTrusting(t, p, gateway.Certificate())
	resp, err := client.Get(gateway.URL + "/v1/messages")
	if err != nil {
		t.Fatalf("the gateway through its tunnel: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "gateway /v1/messages" || resp.TLS == nil ||
		!resp.TLS.PeerCertificates[0].Equal(gateway.Certificate()) {
		t.Fatalf("the gateway answered %d %q: want its own answer over its own certificate", resp.StatusCode, body)
	}
	if _, err := client.Get(undeclared.URL + "/"); err == nil || served.Load() >= 100 {
		t.Fatalf("an undeclared listener on the server's loopback was reached through the open network (%v)", err)
	}
}

// A tunnel never opens a cloud metadata service or a link-local address, whatever its name
// resolves to: the proxy refuses to start.
func TestTunnelToAMetadataOrLinkLocalAddressIsRefused(t *testing.T) {
	for _, target := range []string{"https://169.254.169.254", "https://169.254.10.10:8443", "https://100.100.100.200"} {
		policy := Policy{Open: true, Tunnels: []string{target}}
		ds, err := destinations(policy)
		if err != nil {
			t.Fatal(err)
		}
		if p, err := startPolicyProxy(context.Background(), policy, ds, withOpenNetwork(true)); err == nil {
			p.close()
			t.Errorf("a tunnel to %s started", target)
		}
	}
}
