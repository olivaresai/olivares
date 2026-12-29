// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"encoding/json"
	"io"
	"net"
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

// A policy held to its listed hosts (Policy.ListedOnly) names at least one and takes no other
// network with it: one that says both does not start. The field crosses to another host with the
// policy, as JSON, and a policy without it is written as it was before the field existed.
func TestAPolicyHeldToItsListedHostsTakesNoOtherNetwork(t *testing.T) {
	listed := []string{"https://listed.example"}
	for name, p := range map[string]Policy{
		"no host":                   {ListedOnly: true},
		"held to no host as well":   {ListedOnly: true, Providers: listed, Open: true},
		"a container's own network": {ListedOnly: true, Providers: listed, OwnNetwork: true},
		"this server's own network": {ListedOnly: true, Providers: listed, PassThrough: true},
	} {
		if ds, err := destinations(p); err == nil {
			t.Errorf("%s: accepted, with destinations %v", name, ds)
		}
	}
	for _, held := range []bool{false, true} {
		sent := Policy{Providers: listed, PublicOnly: true, ListedOnly: held}
		if _, err := destinations(sent); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(sent)
		if err != nil {
			t.Fatal(err)
		}
		var got Policy
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.ListedOnly != held || got.OpensNetwork() == held || strings.Contains(string(raw), "ListedOnly") != held {
			t.Errorf("held %v: sent as %s, read as held %v", held, raw, got.ListedOnly)
		}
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

// Nothing a policy names opens a cloud metadata service, by a name that resolves there or not: the
// proxy refuses to start and says which endpoint it is, the session's own provider included.
func TestAnEndpointAtAMetadataServiceIsRefused(t *testing.T) {
	for _, ip := range []string{"169.254.169.254", "fd00:ec2::254", "fd00:ec2::23", "fd20:ce::254", "fd00:c1::a9fe:a9fe", "fd00:a9fe:a9fe::1", "fd00:42::42",
		"100.100.100.200", "100.96.0.96", "168.63.129.16", "192.0.0.192"} {
		for what, policy := range map[string]Policy{
			"provider":    {Providers: []string{"http://metadata.example/v1"}},
			"listed host": {Open: true, PublicProviders: []string{"https://metadata.example/"}},
			"tunnel":      {Open: true, Tunnels: []string{"https://metadata.example"}},
		} {
			ds, err := destinations(policy)
			if err != nil {
				t.Fatal(err)
			}
			policy.Resolver = hostResolver{"metadata.example": net.ParseIP(ip)}
			p, err := startPolicyProxy(context.Background(), policy, ds)
			if err == nil {
				p.close()
			}
			if err == nil || !strings.Contains(err.Error(), "metadata.example resolves to the cloud metadata service") {
				t.Errorf("a %s at %s: %v, want the start refused, naming the endpoint and the service", what, ip, err)
			}
		}
	}
}

// Whether a session's network is closed is what its policy holds it to, never that it has one.
func TestPolicyClosed(t *testing.T) {
	for name, tc := range map[string]struct {
		policy *Policy
		closed bool
	}{
		"no policy":                     {nil, false},
		"a bound provider":              {&Policy{Providers: []string{"https://api.example.com"}}, true},
		"a vendor's hosts":              {VendorPolicy([]string{"https://api.example.com", "https://login.example.com"}), true},
		"no network at all":             {&Policy{Offline: true}, true},
		"held to no host":               {&Policy{Open: true}, false},
		"held to no host, with a relay": {&Policy{Open: true, Controls: []string{"http://127.0.0.1:1/session/mcp"}}, false},
		"a container's own network":     {&Policy{OwnNetwork: true}, false},
		"this server's own network":     {&Policy{PassThrough: true}, false},
	} {
		if got := tc.policy.Closed(); got != tc.closed {
			t.Errorf("%s: closed = %v, want %v", name, got, tc.closed)
		}
	}
}
