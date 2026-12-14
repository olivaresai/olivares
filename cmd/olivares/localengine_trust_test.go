// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net"
	"net/url"
	"strings"
	"testing"
)

// An address that is not this machine's engine is checked as before: another port or scheme, a
// name its certificate does not list, a name that leads to another machine (a certificate shared
// by several servers lists them too), an address of this machine the certificate does not list.
func TestOnlyAnAddressOfThisMachinesEngineIsTrustedThroughItsCertificate(t *testing.T) {
	srv, _ := loginEngine(t)
	u, _ := url.Parse(srv.URL)
	port := u.Port()
	prevLookup, prevOwn := lookupHostIPs, thisMachineIPs
	t.Cleanup(func() { lookupHostIPs, thisMachineIPs = prevLookup, prevOwn })
	thisMachineIPs = func() []net.IP { return []net.IP{net.ParseIP("10.1.1.1"), net.ParseIP("127.0.0.1")} }
	resolve := map[string][]net.IP{}
	lookupHostIPs = func(_ context.Context, host string) ([]net.IP, error) {
		if ips, ok := resolve[host]; ok {
			return ips, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	// httptest's certificate lists example.com, 127.0.0.1 and ::1.
	for _, tc := range []struct {
		server string
		ips    []net.IP
		want   bool
	}{
		{"https://127.0.0.1:" + port, nil, true},
		{"https://localhost:" + port, nil, true},
		{"https://[::1]:" + port, nil, true},
		{"https://example.com:" + port, []net.IP{net.ParseIP("10.1.1.1")}, true},
		{"https://example.com:" + port, []net.IP{net.ParseIP("127.0.1.1")}, true},
		{"https://example.com:" + port, []net.IP{net.ParseIP("192.0.2.7")}, false},
		{"https://example.com:" + port, []net.IP{net.ParseIP("10.1.1.1"), net.ParseIP("192.0.2.7")}, false},
		{"https://example.com:" + port, nil, false},
		{"https://other.example:" + port, []net.IP{net.ParseIP("10.1.1.1")}, false},
		{"https://10.1.1.1:" + port, nil, false},
		{"https://127.0.0.1:1", nil, false},
		{"https://127.0.0.1", nil, false},
		{"http://127.0.0.1:" + port, nil, false},
		{"https://192.0.2.7:" + port, nil, false},
	} {
		delete(resolve, "example.com")
		if tc.ips != nil {
			resolve["example.com"] = tc.ips
		}
		engine, _, ok := localEngineTrust(tc.server)
		if ok != tc.want {
			t.Errorf("localEngineTrust(%s) with %v = %v, want %v", tc.server, tc.ips, ok, tc.want)
		}
		if ok && !strings.HasSuffix(engine.caCert, "tls.crt") {
			t.Errorf("localEngineTrust(%s) trusts %q, want the engine's tls.crt", tc.server, engine.caCert)
		}
	}
	// A loopback name the certificate does not list is checked as the listener it reaches.
	if _, name, ok := localEngineTrust("https://localhost:" + port); !ok || name != "127.0.0.1" {
		t.Fatalf("localhost: name %q ok %v, want it checked as 127.0.0.1", name, ok)
	}
	// Without an engine on this machine nothing is trusted.
	t.Setenv("OLIVARES_DATA_DIR", t.TempDir())
	if _, _, ok := localEngineTrust("https://127.0.0.1:" + port); ok {
		t.Fatal("trusted a certificate with no engine recorded on this machine")
	}
}
