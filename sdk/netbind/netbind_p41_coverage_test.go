// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package netbind

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func TestAsciiEqualFoldP41(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"", "", true},
		{"localhost", "localhost", true},
		{"LOCALHOST", "localhost", true},
		{"LoCaLhOsT", "lOcAlHoSt", true},
		{"localhost", "localhos", false},
		{"localho\u017ft", "localhost", false},
		{"loc\u0430lhost", "localhost", false},
		{"127.0.0.1", "127.0.0.1", true},
	}
	for _, tc := range cases {
		if got := asciiEqualFold(tc.a, tc.b); got != tc.want {
			t.Errorf("asciiEqualFold(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestDescribeAndOptInNameDefaultsP41(t *testing.T) {
	if got := describe(Policy{Component: "engine"}); got != "engine" {
		t.Errorf("describe(component only) = %q, want engine", got)
	}
	if got := describe(Policy{Component: "engine", Purpose: "OTLP receiver"}); got != "engine OTLP receiver" {
		t.Errorf("describe(component+purpose) = %q", got)
	}
	if got := optInName(Policy{}); got != "allow_public_bind" {
		t.Errorf("optInName(empty) = %q, want allow_public_bind", got)
	}
	if got := optInName(Policy{OptIn: "--insecure-allow-public-bind"}); got != "--insecure-allow-public-bind" {
		t.Errorf("optInName(custom) = %q", got)
	}

	err := refusal("", Policy{Component: "gateway"})
	if !errors.Is(err, ErrPublicPlaintextBind) {
		t.Fatalf("refusal error %v does not wrap ErrPublicPlaintextBind", err)
	}
	for _, want := range []string{"gateway", "WILDCARD", "allow_public_bind"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal empty-addr error missing %q: %v", want, err)
		}
	}
}

func TestConfirmBoundPolicyAndAddressMatrixP41(t *testing.T) {
	base := Policy{Component: "mcp", Purpose: "http", OptIn: "allow_public"}

	if err := confirmBound("localhost:8080", nil, base); err != nil {
		t.Errorf("confirmBound(nil addr) = %v, want nil", err)
	}
	if err := confirmBound("localhost:8080", &net.TCPAddr{IP: net.ParseIP("0.0.0.0"), Port: 8080}, Policy{Protected: true}); err != nil {
		t.Errorf("confirmBound(Protected=true) = %v, want nil", err)
	}
	if err := confirmBound("localhost:8080", &net.TCPAddr{IP: net.ParseIP("0.0.0.0"), Port: 8080}, Policy{AllowPublic: true}); err != nil {
		t.Errorf("confirmBound(AllowPublic=true) = %v, want nil", err)
	}
	if err := confirmBound("localhost:8080", &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8080}, base); err != nil {
		t.Errorf("confirmBound(127.0.0.1) = %v, want nil", err)
	}
	if err := confirmBound("localhost:8080", &net.TCPAddr{IP: net.ParseIP("::1"), Port: 8080}, base); err != nil {
		t.Errorf("confirmBound(::1) = %v, want nil", err)
	}

	err := confirmBound("localhost:8080", &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 8080}, base)
	if !errors.Is(err, ErrPublicPlaintextBind) {
		t.Fatalf("confirmBound(192.0.2.10) = %v, want ErrPublicPlaintextBind", err)
	}
	for _, want := range []string{"mcp http", "localhost:8080", "192.0.2.10:8080", "allow_public"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("confirmBound refusal missing %q: %v", want, err)
		}
	}
}

func TestListenMulticastUDPGuardsP41(t *testing.T) {
	pc, err := ListenMulticastUDP("udp4", nil, nil, Policy{Component: "tak"})
	if err == nil || pc != nil {
		if pc != nil {
			_ = pc.Close()
		}
		t.Fatalf("ListenMulticastUDP(nil gaddr) = (%v, %v), want (nil, error)", pc, err)
	}
	if !strings.Contains(err.Error(), "nil multicast group address") || !strings.Contains(err.Error(), "tak") {
		t.Errorf("unexpected nil gaddr error: %v", err)
	}

	// Protected: true must still be refused for multicast because group joins are unprotected off-host traffic.
	gaddr := &net.UDPAddr{IP: net.ParseIP("239.2.3.1"), Port: 6969}
	pc, err = ListenMulticastUDP("udp4", nil, gaddr, Policy{Component: "tak", Protected: true, AllowPublic: false})
	if !errors.Is(err, ErrPublicPlaintextBind) || pc != nil {
		if pc != nil {
			_ = pc.Close()
		}
		t.Fatalf("ListenMulticastUDP(Protected=true, AllowPublic=false) = (%v, %v), want ErrPublicPlaintextBind", pc, err)
	}
}

func TestIsLoopbackIPv4AndIPv6BoundariesP41(t *testing.T) {
	loopbackCases := []string{
		"127.0.0.1:0",
		"127.255.255.254:443",
		"::1",
		"[::1]:9090",
		"[::ffff:127.0.0.1]:8080",
		"localhost",
		"LOCALHOST",
	}
	for _, addr := range loopbackCases {
		if !IsLoopback(addr) {
			t.Errorf("IsLoopback(%q) = false, want true", addr)
		}
	}

	nonLoopbackCases := []string{
		"",
		":0",
		"0.0.0.0",
		"0.0.0.0:80",
		"::",
		"[::]:80",
		"10.0.0.1:80",
		"192.168.1.1:80",
		"128.0.0.1:80",
		"fe80::1",
	}
	for _, addr := range nonLoopbackCases {
		if IsLoopback(addr) {
			t.Errorf("IsLoopback(%q) = true, want false", addr)
		}
	}
}
