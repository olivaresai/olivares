// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/airgap"
	coreegress "github.com/olivaresai/olivares/core/egress"
)

// serversProxy is the proxy a server goes out through, on that server's own loopback as a local
// relay is: it records what it is asked for and answers every request itself.
func serversProxy(t *testing.T) (proxyURL string, asked func() []string) {
	t.Helper()
	var mu sync.Mutex
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.RequestURI)
		mu.Unlock()
		if r.Method != http.MethodConnect {
			_, _ = io.WriteString(w, "through the proxy")
			return
		}
		c, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		_, _ = io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\nthrough the proxy")
		_ = c.Close()
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := requests
		requests = nil
		return out
	}
}

// noAnswer resolves nothing, as the DNS of a server that goes out only through a proxy.
func noAnswer() *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("no name server")
	}}
}

// upstreamProxy is a session proxy held to no host on a server whose environment is env, whose own
// address is 192.0.2.10, and whose DNS is resolver. A direct dial fails the test.
func upstreamProxy(t *testing.T, resolver *net.Resolver, direct func(string), env ...string) *proxy {
	t.Helper()
	guard := staticGuardSource(networkGuard{own: []netip.Addr{netip.MustParseAddr("192.0.2.10")}, private: []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16")}})
	p, err := startProxy(context.Background(), nil, withOpenNetwork(true),
		withOpenDial(func(_ context.Context, _, address string) (net.Conn, error) {
			direct(address)
			return nil, errors.New("no way out but the proxy")
		}),
		withUpstream(coreegress.UpstreamFromEnv(env), guard, resolver))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	return p
}

// openConnect asks p for a tunnel to target.
func openConnect(t *testing.T, p *proxy, target string) (status int, body string) {
	t.Helper()
	c, err := dialProxyWithin(p, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	reader := bufio.NewReader(c)
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatalf("CONNECT %s: %v", target, err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	b, _ := io.ReadAll(reader)
	return resp.StatusCode, string(b)
}

// A child in a network of its own cannot reach the proxy its server goes out through; the session's
// proxy asks it instead, for a tunnel and for a plain request, by the name the child gave. A server
// that cannot resolve that name still reaches it, as its proxy does.
func TestTheOpenNetworkGoesOutThroughTheServersProxy(t *testing.T) {
	address, asked := serversProxy(t)
	p := upstreamProxy(t, noAnswer(), func(a string) { t.Errorf("%s was dialed direct", a) }, "HTTPS_PROXY="+address, "HTTP_PROXY="+address)
	if status, body := openConnect(t, p, "vendor.example:443"); status != http.StatusOK || body != "through the proxy" {
		t.Fatalf("CONNECT = %d %q, want the server's proxy", status, body)
	}
	resp, err := proxyClient(t, p).Get("http://vendor.example/list?page=1")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "through the proxy" {
		t.Fatalf("GET = %d %q, want the server's proxy", resp.StatusCode, body)
	}
	if got := asked(); len(got) != 2 || got[0] != "CONNECT vendor.example:443" || got[1] != "GET http://vendor.example/list?page=1" {
		t.Fatalf("the server's proxy was asked %q", got)
	}
}

// What NO_PROXY names is dialed direct, where the dial itself is checked.
func TestWhatTheServerReachesWithoutItsProxyIsDialedDirect(t *testing.T) {
	address, asked := serversProxy(t)
	var mu sync.Mutex
	var direct []string
	p := upstreamProxy(t, noAnswer(), func(a string) {
		mu.Lock()
		defer mu.Unlock()
		direct = append(direct, a)
	}, "HTTPS_PROXY="+address, "HTTP_PROXY="+address, "NO_PROXY=internal.example")
	if status, _ := openConnect(t, p, "git.internal.example:443"); status != http.StatusBadGateway {
		t.Fatalf("CONNECT = %d, want the direct dial's failure", status)
	}
	resp, err := proxyClient(t, p).Get("http://git.internal.example/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(direct) != 2 || direct[0] != "git.internal.example:443" || direct[1] != "git.internal.example:80" {
		t.Fatalf("dialed direct: %q, want both", direct)
	}
	if got := asked(); len(got) != 0 {
		t.Fatalf("the server's proxy was asked %q for what NO_PROXY names", got)
	}
}

// The server's proxy makes the connection where it runs, which here is the server itself. What the
// child may not reach is refused before the proxy hears of it: by address, by a name that says
// loopback, by a number some resolvers read as one, and by a name that resolves there.
func TestTheServersProxyIsNeverAskedForTheServerItself(t *testing.T) {
	address, asked := serversProxy(t)
	env := []string{"HTTPS_PROXY=" + address, "HTTP_PROXY=" + address}
	refuse := func(resolver *net.Resolver, target, want string) {
		t.Helper()
		p := upstreamProxy(t, resolver, func(string) {}, env...)
		status, body := openConnect(t, p, target)
		if status == http.StatusOK || want != "" && (status != http.StatusForbidden || !strings.Contains(body, want)) {
			t.Errorf("CONNECT %s = %d %q, want a refusal naming %q", target, status, body, want)
		}
		resp, err := proxyClient(t, p).Get("http://" + target + "/")
		if err != nil {
			t.Fatalf("GET %s: %v", target, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK || want != "" && resp.StatusCode != http.StatusForbidden {
			t.Errorf("GET %s = %d, want a refusal", target, resp.StatusCode)
		}
		if got := asked(); len(got) != 0 {
			t.Errorf("the server's proxy was asked %q", got)
		}
	}
	for _, c := range []struct{ target, want string }{
		{"192.0.2.10:8443", refusedOwn},
		{"172.18.0.5:5432", refusedContainer},
		{"169.254.169.254:80", refusedMetadata},
		{"168.63.129.16:80", refusedMetadata},
		{"[::ffff:169.254.169.254]:80", refusedMetadata},
		{"0.0.0.0:80", refusedLoopback},
		{"app.localhost:80", refusedLoopback},
		{"0x7f000001:80", refusedName},
		{"2130706433:80", refusedName},
		{"127.1:80", refusedName},
		// httpproxy sends these direct, where the dial refuses them.
		{"127.0.0.1:80", ""},
		{"localhost:80", ""},
		{"[::1]:80", ""},
	} {
		refuse(noAnswer(), c.target, c.want)
	}
	for ip, want := range map[string]string{"127.0.0.1": refusedLoopback, "192.0.2.10": refusedOwn, "169.254.169.254": refusedMetadata} {
		refuse(stubResolver(t, netip.MustParseAddr(ip)), "rebound.example:80", want)
	}
}

// In air-gap mode the fence decides every address, and it cannot see past a proxy: the server's proxy,
// here on the loopback that the fence allows, is asked for nothing.
func TestTheServersProxyIsNotAskedInAirgapMode(t *testing.T) {
	before := http.DefaultTransport
	t.Cleanup(func() {
		http.DefaultTransport = before
		airgap.SetActive(false)
	})
	airgap.GuardDefaultTransport(airgap.DialGuardConfig{})
	address, asked := serversProxy(t)
	p := upstreamProxy(t, noAnswer(), func(a string) { t.Errorf("%s was dialed direct", a) }, "HTTPS_PROXY="+address, "HTTP_PROXY="+address)
	if status, _ := openConnect(t, p, "203.0.113.9:443"); status == http.StatusOK {
		t.Error("the fence opened a tunnel")
	}
	resp, err := proxyClient(t, p).Get("http://203.0.113.9/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Error("the fence let a plain request out")
	}
	if got := asked(); len(got) != 0 {
		t.Errorf("the server's proxy was asked %q", got)
	}
}

// A child held to its listed hosts, or with no network, gains none by its server's proxy.
func TestAClosedPolicyGainsNothingByTheServersProxy(t *testing.T) {
	address, asked := serversProxy(t)
	for name, policy := range map[string]Policy{
		"offline":     {Offline: true},
		"listed only": {ListedOnly: true, PublicProviders: []string{"https://203.0.113.9"}},
	} {
		t.Run(name, func(t *testing.T) {
			policy.Upstream = coreegress.UpstreamFromEnv([]string{"HTTPS_PROXY=" + address, "HTTP_PROXY=" + address})
			p, err := startPolicyProxy(context.Background(), policy, nil, withOpenNetwork(policy.OpensNetwork()))
			if err != nil {
				t.Fatal(err)
			}
			defer p.close()
			if status, _ := openConnect(t, p, "vendor.example:443"); status == http.StatusOK {
				t.Error("a closed policy opened a tunnel")
			}
			if got := asked(); len(got) != 0 {
				t.Errorf("the server's proxy was asked %q", got)
			}
		})
	}
}
