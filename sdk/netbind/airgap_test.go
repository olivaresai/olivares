// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package netbind

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
)

// The rule of air-gap mode, the one a server and its plugins apply: a connection stays on this
// machine or goes to a listed prefix, a name passes only when every address it has does, and the
// address to dial is one that was checked.
func TestAirgapFencePinsAnAddressItChecked(t *testing.T) {
	inside, outside := netip.MustParseAddr("10.99.0.10"), netip.MustParseAddr("192.0.2.10")
	noSuchHost := &net.DNSError{Err: "no such host", Name: "gone.example", IsNotFound: true}
	var asked []string
	fence := AirgapFence{
		Allow: []netip.Prefix{netip.MustParsePrefix("10.99.0.0/24"), netip.MustParsePrefix("2001:db8::/64")},
		LookupIP: func(_ context.Context, network, host string) ([]netip.Addr, error) {
			asked = append(asked, network+" "+host)
			switch host {
			case "inside.example":
				return []netip.Addr{inside, netip.MustParseAddr("2001:db8::10")}, nil
			case "both.example":
				return []netip.Addr{inside, outside}, nil
			case "empty.example":
				return nil, nil
			}
			return nil, noSuchHost
		},
	}

	for _, tc := range []struct {
		network, addr string
		dial          string // what is dialed, or
		ip, reason    string // why it is refused
		asks          string // what the resolver is asked
	}{
		{network: "tcp", addr: "127.0.0.1:11434", dial: "127.0.0.1:11434"},
		{network: "tcp", addr: "[::1]:11434", dial: "[::1]:11434"},
		{network: "tcp", addr: "localhost:11434", dial: "127.0.0.1:11434"},
		{network: "tcp", addr: "LocalHost.:11434", dial: "127.0.0.1:11434"},
		{network: "unix", addr: "/run/broker.sock", dial: "/run/broker.sock"},
		{network: "tcp", addr: "10.99.0.10:443", dial: "10.99.0.10:443"},
		{network: "tcp", addr: "[::ffff:10.99.0.10]:443", dial: "10.99.0.10:443"},
		{network: "tcp", addr: "[2001:db8::7]:443", dial: "[2001:db8::7]:443"},
		{network: "tcp", addr: "inside.example:443", dial: "10.99.0.10:443", asks: "ip inside.example"},
		{network: "tcp4", addr: "inside.example:443", dial: "10.99.0.10:443", asks: "ip4 inside.example"},
		{network: "udp6", addr: "inside.example:443", dial: "10.99.0.10:443", asks: "ip6 inside.example"},

		{network: "tcp", addr: "192.0.2.10:443", ip: "192.0.2.10", reason: "destination IP not in loopback or allowlist"},
		{network: "tcp", addr: "[::ffff:192.0.2.10]:443", ip: "192.0.2.10", reason: "destination IP not in loopback or allowlist"},
		{network: "tcp", addr: "[2001:db8:1::7]:443", ip: "2001:db8:1::7", reason: "destination IP not in loopback or allowlist"},
		{network: "tcp", addr: "0.0.0.0:443", ip: "0.0.0.0", reason: "destination IP not in loopback or allowlist"},
		{network: "tcp", addr: "both.example:443", ip: "192.0.2.10", reason: "resolved IP not in loopback or allowlist", asks: "ip both.example"},
		{network: "tcp", addr: "empty.example:443", reason: "hostname resolution failed or blocked in air-gap mode", asks: "ip empty.example"},
		{network: "tcp", addr: "gone.example:443", reason: "hostname resolution failed or blocked in air-gap mode", asks: "ip gone.example"},
		{network: "tcp", addr: "gone.example", reason: "malformed host:port"},
		{network: "tcp", addr: ":443", reason: "empty host"},
	} {
		asked = nil
		dial, refused := fence.Pin(context.Background(), tc.network, tc.addr)
		if got := strings.Join(asked, ", "); got != tc.asks {
			t.Errorf("%s %s asked the resolver %q, want %q", tc.network, tc.addr, got, tc.asks)
		}
		if tc.reason == "" {
			if refused != nil || dial != tc.dial {
				t.Errorf("%s %s = %q, %v, want %q", tc.network, tc.addr, dial, refused, tc.dial)
			}
			continue
		}
		if refused == nil || dial != "" {
			t.Errorf("%s %s = %q, want a refusal", tc.network, tc.addr, dial)
			continue
		}
		if refused.Address != tc.addr || refused.IP != tc.ip || refused.Reason != tc.reason || !errors.Is(refused, ErrAirgapBlocked) {
			t.Errorf("%s %s = %+v, want %q for %q", tc.network, tc.addr, refused, tc.reason, tc.ip)
		}
	}
}

// A refusal says which address and why, and keeps the resolver's own error: a caller tells a name
// that does not exist from an address outside the list.
func TestAirgapRefusalTellsAMissingNameFromAnAddressOutside(t *testing.T) {
	fence := AirgapFence{LookupIP: func(context.Context, string, string) ([]netip.Addr, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "gone.example", IsNotFound: true}
	}}
	_, unresolved := fence.Pin(context.Background(), "tcp", "gone.example:443")
	var dns *net.DNSError
	if !errors.As(unresolved, &dns) || !dns.IsNotFound || !errors.Is(unresolved, ErrAirgapBlocked) {
		t.Fatalf("a name that does not exist = %v, want the resolver's error and ErrAirgapBlocked", unresolved)
	}
	if want := "airgap: outbound network connection blocked by air-gap mode: gone.example:443: hostname resolution failed or blocked in air-gap mode: lookup gone.example: no such host"; unresolved.Error() != want {
		t.Errorf("a name that does not exist = %q, want %q", unresolved, want)
	}
	_, outside := fence.Pin(context.Background(), "tcp", "192.0.2.10:443")
	if errors.As(outside, &dns) {
		t.Error("an address outside the list is taken for a name that does not resolve")
	}
	if want := "airgap: outbound network connection blocked by air-gap mode: 192.0.2.10:443 (192.0.2.10): destination IP not in loopback or allowlist"; outside.Error() != want {
		t.Errorf("an address outside the list = %q, want %q", outside, want)
	}
}
