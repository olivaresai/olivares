// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

// A session's proxy stamps its run's origin on the requests it carries to the engine's control
// endpoints, and on nothing else; a stamp the session forged is never forwarded. A proxy with no
// origin (a terminal's) stamps nothing and still removes a forged one.
func TestProxyStampsTheRunsOriginOnlyOnItsControls(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	record := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen[name] = r.Header.Get(OriginHeader)
			mu.Unlock()
		})
	}
	control := httptest.NewServer(record("control"))
	t.Cleanup(control.Close)
	provider := httptest.NewServer(record("provider"))
	t.Cleanup(provider.Close)
	ds, err := destinations(Policy{Providers: []string{provider.URL}, Controls: []string{control.URL + "/session/mcp"}})
	if err != nil {
		t.Fatal(err)
	}
	send := func(p *proxy, target string) {
		t.Helper()
		transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: "proxy"}),
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialSessionProxy(ctx, p.socket, p.key)
			}}
		t.Cleanup(transport.CloseIdleConnections)
		req, err := http.NewRequest(http.MethodPost, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(OriginHeader, "forged-by-the-session")
		// A control endpoint is admitted only with a bearer (allowedDestination), as a
		// session's tool sends its own.
		req.Header.Set("Authorization", "Bearer fixture")
		resp, err := (&http.Client{Transport: transport, Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s through the proxy = %d", target, resp.StatusCode)
		}
	}
	stamped, err := startProxy(t.Context(), ds, withOrigin("the-runs-origin"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stamped.close)
	send(stamped, control.URL+"/session/mcp")
	send(stamped, provider.URL+"/")
	mu.Lock()
	if seen["control"] != "the-runs-origin" || seen["provider"] != "" {
		t.Errorf("stamped proxy: the control saw %q (want the run's origin), the provider saw %q (want none)", seen["control"], seen["provider"])
	}
	mu.Unlock()
	bare, err := startProxy(t.Context(), ds)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bare.close)
	send(bare, control.URL+"/session/mcp")
	mu.Lock()
	if seen["control"] != "" {
		t.Errorf("a proxy with no origin forwarded %q to the control, want no stamp", seen["control"])
	}
	mu.Unlock()
}
