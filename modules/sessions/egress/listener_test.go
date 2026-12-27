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
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A service of the engine needs a network of the session's own to be in, and each has an address
// of its own there.
func TestListenNeedsANetworkOfTheSessionsOwn(t *testing.T) {
	for name, policy := range map[string]*Policy{
		"no policy":                 nil,
		"no network at all":         {Offline: true},
		"a container's own network": {OwnNetwork: true},
		"this server's own network": {PassThrough: true},
	} {
		if l, err := policy.Listen(); err == nil || l != nil {
			t.Errorf("%s: Listen = %v, %v, want an error and no listener", name, l, err)
		}
	}
	for name, policy := range map[string]*Policy{
		"closed": {Providers: []string{"https://api.example.com"}},
		"open":   {Open: true},
	} {
		seen := map[string]bool{}
		for range 3 {
			l, err := policy.Listen()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			host, _, err := net.SplitHostPort(l.Addr().String())
			if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() || seen[l.Addr().String()] {
				t.Errorf("%s: a service listens at %s, want a loopback address of its own (%v)", name, l.Addr(), err)
			}
			seen[l.Addr().String()] = true
		}
		if ds, err := listenerDestinations(policy.Listeners); err != nil || len(ds) != 3 {
			t.Errorf("%s: relays = %v, %v, want one per service", name, ds, err)
		}
	}
	// The address is the engine's own. The helper that binds it takes no other from the policy.
	if ds, err := listenerDestinations([]*Listener{{Address: "192.0.2.1:22"}}); err == nil {
		t.Errorf("a service off the loopback is relayed: %v", ds)
	}
}

// A listener that nobody serves, or that is closed, answers its dialer instead of holding it.
func TestListenerAnswersItsDialer(t *testing.T) {
	policy := &Policy{Open: true}
	served, err := policy.Listen()
	if err != nil {
		t.Fatal(err)
	}
	l := policy.Listeners[0]
	short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if c, err := l.dial(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a listener nobody serves = %v, %v, want the dialer's own deadline", c, err)
	}
	accepted := make(chan error, 1)
	go func() { _, err := served.Accept(); accepted <- err }()
	if err := served.Close(); err != nil {
		t.Fatal(err)
	}
	if err := served.Close(); err != nil {
		t.Fatalf("a second close = %v", err)
	}
	select {
	case err := <-accepted:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Accept on a closed listener = %v, want net.ErrClosed", err)
		}
	case <-time.After(testHangBound):
		t.Fatal("Accept is still waiting on a closed listener")
	}
	if c, err := l.dial(t.Context()); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("a closed listener = %v, %v, want net.ErrClosed", c, err)
	}
}

// startListenerProxy starts the proxy of a session that a provider binds and that has one service
// of the engine, an HTTP server that answers with what it was asked for and a vendor's rate-limit
// header. seen counts what the provider's quota observer was told.
func startListenerProxy(t *testing.T) (p *proxy, provider *httptest.Server, address string, asked *atomic.Value, seen *atomic.Int32) {
	t.Helper()
	asked, seen = &atomic.Value{}, &atomic.Int32{}
	provider = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "provider") }))
	t.Cleanup(provider.Close)
	policy := Policy{Providers: []string{provider.URL}, Origin: "the-runs-origin", OnResponseHeaders: func(string, http.Header) { seen.Add(1) }}
	l, err := policy.Listen()
	if err != nil {
		t.Fatal(err)
	}
	service := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.Header.Clone())
		w.Header().Set("Anthropic-Ratelimit-Requests-Remaining", "0")
		_, _ = io.WriteString(w, "service "+r.URL.Path)
	})}
	go func() { _ = service.Serve(l) }()
	t.Cleanup(func() { _ = service.Close() })
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err = startPolicyProxy(t.Context(), policy, ds, withOrigin(policy.Origin), withOpenNetwork(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	return p, provider, l.Addr().String(), asked, seen
}

// A plain request and a CONNECT tunnel of the session both reach its service of the engine. The
// run's stamp never does, and what the service answers is not taken for the provider's quota: it
// may be another company's API.
func TestProxyHandsASessionItsOwnServiceAndNothingOfTheEngines(t *testing.T) {
	p, provider, address, asked, seen := startListenerProxy(t)
	client := proxyClient(t, p)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+"/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(OriginHeader, "forged-by-the-session")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "service /plain" {
		t.Fatalf("a plain request = %d %q, want the service's answer", resp.StatusCode, body)
	}
	if got := asked.Load().(http.Header).Get(OriginHeader); got != "" {
		t.Errorf("the service was handed the header %s: %q", OriginHeader, got)
	}
	status, conn, reader := connectStatus(t, p, address)
	if !strings.Contains(status, "200") {
		t.Fatalf("CONNECT %s = %q", address, status)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "GET /tunnel HTTP/1.1\r\nHost: "+address+"\r\nConnection: close\r\n\r\n")
	tunneled, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(tunneled.Body)
	_ = tunneled.Body.Close()
	if string(body) != "service /tunnel" {
		t.Fatalf("a tunneled request = %q, want the service's answer", body)
	}
	if n := seen.Load(); n != 0 {
		t.Errorf("the provider's quota was read %d times from a service that is not the provider", n)
	}
	// The observer is there and works: the provider's own answers are read.
	resp, err = client.Get(provider.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if n := seen.Load(); n != 1 {
		t.Errorf("the provider's quota was read %d times from one answer of the provider, want once", n)
	}
}

// The service is at its own address alone: another port or another loopback address is refused as
// this server's own loopback, and so is the service's own address for a session that has none.
func TestProxyRefusesEveryLoopbackAddressThatIsNotTheSessionsService(t *testing.T) {
	p, _, address, _, _ := startListenerProxy(t)
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{"127.0.0.1:" + port, "127.0.0.2:1", "127.0.0.3:" + port, "localhost:" + port, "[::1]:" + port, "[::ffff:127.0.0.2]:" + port} {
		if status, conn, _ := connectStatus(t, p, other); !strings.Contains(status, "403") {
			t.Errorf("CONNECT %s = %q, want 403", other, status)
		} else {
			_ = conn.Close()
		}
	}
	bare := Policy{Open: true}
	ds, err := destinations(bare)
	if err != nil {
		t.Fatal(err)
	}
	another, err := startPolicyProxy(t.Context(), bare, ds, withOpenNetwork(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(another.close)
	status, conn, _ := connectStatus(t, another, address)
	defer conn.Close()
	if !strings.Contains(status, "403") {
		t.Errorf("another session's CONNECT %s = %q, want 403", address, status)
	}
}

// The end of the session's proxy ends what it had open with its services.
func TestTheProxysEndEndsItsConnectionsToAService(t *testing.T) {
	policy := Policy{Open: true}
	l, err := policy.Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startPolicyProxy(t.Context(), policy, ds, withOpenNetwork(true))
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			ended <- err
			return
		}
		defer c.Close()
		_, _ = io.WriteString(c, "hello\n")
		_, err = bufio.NewReader(c).ReadByte()
		ended <- err
	}()
	status, conn, reader := connectStatus(t, p, l.Addr().String())
	defer conn.Close()
	if line, err := reader.ReadString('\n'); !strings.Contains(status, "200") || err != nil || line != "hello\n" {
		t.Fatalf("CONNECT = %q, then %q (%v), want the service's greeting", status, line, err)
	}
	p.close()
	select {
	case err := <-ended:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("the service's connection ended with %v, want its end", err)
		}
	case <-time.After(testHangBound):
		t.Fatal("the service's connection outlives the session's proxy")
	}
}
