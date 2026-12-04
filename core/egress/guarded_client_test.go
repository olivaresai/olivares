// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"net"
	"net/http"
	"testing"
	"time"
)

// The dial-time guard re-checks the CONCRETE resolved IP (DNS rebinding): every reserved
// range refuses, loopback only when allowed.
func TestCheckDialIP(t *testing.T) {
	refuse := []string{"10.1.2.3", "172.16.0.9", "192.168.0.1", "169.254.169.254", "224.0.0.1", "0.0.0.0", "fd12::1", "fe80::1", "::"}
	for _, s := range refuse {
		if err := CheckDialIP(net.ParseIP(s), false); err == nil {
			t.Errorf("CheckDialIP(%s) must refuse", s)
		}
		if err := CheckDialIP(net.ParseIP(s), true); err == nil {
			t.Errorf("CheckDialIP(%s, allowLoopback) must still refuse non-loopback reserved ranges", s)
		}
	}
	for _, s := range []string{"127.0.0.1", "::1"} {
		if err := CheckDialIP(net.ParseIP(s), false); err == nil {
			t.Errorf("CheckDialIP(%s) must refuse by default", s)
		}
		if err := CheckDialIP(net.ParseIP(s), true); err != nil {
			t.Errorf("CheckDialIP(%s, allowLoopback) should pass: %v", s, err)
		}
	}
	for _, s := range []string{"93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"} {
		if err := CheckDialIP(net.ParseIP(s), false); err != nil {
			t.Errorf("CheckDialIP(%s) should pass: %v", s, err)
		}
	}
}

// The client refuses redirects, keeps no connection between requests (the pin is read at
// dial time), uses no proxy and bounds each request by the timeout it was given.
func TestGuardedClientShape(t *testing.T) {
	c := GuardedClient(false, 7*time.Second)
	if c.Timeout != 7*time.Second {
		t.Errorf("timeout = %v, want 7s", c.Timeout)
	}
	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport is %T, want *http.Transport", c.Transport)
	}
	if !tr.DisableKeepAlives || tr.Proxy != nil || tr.TLSClientConfig == nil || tr.TLSClientConfig.MinVersion < 0x0303 {
		t.Errorf("transport keepalives disabled=%v proxy=%v tls=%v, want no reuse, no proxy, TLS ≥ 1.2", tr.DisableKeepAlives, tr.Proxy != nil, tr.TLSClientConfig)
	}
	if err := c.CheckRedirect(nil, nil); err != http.ErrUseLastResponse {
		t.Errorf("redirect answer = %v, want http.ErrUseLastResponse", err)
	}
}
