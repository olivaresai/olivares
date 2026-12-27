// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/airgap"
)

// In air-gap mode the fence decides every address a session's proxy connects to: the provider the
// session is bound to and the hosts its policy lists as much as any other. An address the operator
// listed is still reached.
func TestAirgapHoldsForASessionsProxy(t *testing.T) {
	before := http.DefaultTransport
	t.Cleanup(func() {
		http.DefaultTransport = before
		airgap.SetActive(false)
	})
	airgap.GuardDefaultTransport(airgap.DialGuardConfig{
		AllowCIDRs: []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16")},
		LookupIP: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.36")}, nil
		},
	})
	// Every dial that is made lands here and is recorded.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer server.Close()
	var mu sync.Mutex
	var dialed []string
	reach := func(ctx context.Context, network, address string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, address)
		mu.Unlock()
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	ds, err := destinations(Policy{Providers: []string{"http://vendor.example:8080", "http://house.example:8080"}, PublicProviders: []string{"ssh://listed.example/"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := startProxyWithDialer(context.Background(), ds,
		hostResolver{"vendor.example": net.ParseIP("93.184.216.34"), "house.example": net.ParseIP("10.1.2.3"), "listed.example": net.ParseIP("93.184.216.35")},
		func(ctx context.Context, network, address string, _ time.Duration) (net.Conn, error) {
			return reach(ctx, network, address)
		}, withOpenNetwork(true), withOpenDial(reach))
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	client := proxyClient(t, p)
	for _, tc := range []struct {
		url     string
		reached bool
	}{
		{"http://vendor.example:8080/", false},
		{"http://elsewhere.example/", false},
		{"http://house.example:8080/", true},
	} {
		resp, err := client.Get(tc.url)
		if err != nil {
			t.Errorf("%s: %v", tc.url, err)
			continue
		}
		_ = resp.Body.Close()
		if (resp.StatusCode == http.StatusNoContent) != tc.reached {
			t.Errorf("%s answered %d, reached must be %t", tc.url, resp.StatusCode, tc.reached)
		}
	}
	for _, tc := range []struct {
		authority string
		reached   bool
	}{
		{"listed.example:22", false},
		{"elsewhere.example:443", false},
		{"10.1.9.9:443", true},
	} {
		if status, _, _ := connectStatus(t, p, tc.authority); strings.Contains(status, " 200 ") != tc.reached {
			t.Errorf("CONNECT %s: %q, reached must be %t", tc.authority, status, tc.reached)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"10.1.2.3:8080", "10.1.9.9:443"}; !slices.Equal(dialed, want) {
		t.Errorf("the proxy dialed %v, want only %v", dialed, want)
	}
}
