// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package netbind

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
)

func TestASCIIEqualFoldCoverage(t *testing.T) {
	cases := []struct {
		name string
		a, b string
		want bool
	}{
		{name: "exact_lower", a: "localhost", b: "localhost", want: true},
		{name: "upper_to_lower", a: "LOCALHOST", b: "localhost", want: true},
		{name: "mixed_case", a: "LoCaLhOsT", b: "lOcAlHoSt", want: true},
		{name: "unicode_long_s_rejected", a: "localho\u017ft", b: "localhost", want: false},
		{name: "kelvin_sign_rejected", a: "\u212a", b: "k", want: false},
		{name: "different_lengths", a: "local", b: "localhost", want: false},
		{name: "same_length_mismatch", a: "localh0st", b: "localhost", want: false},
		{name: "empty_strings", a: "", b: "", want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := asciiEqualFold(tc.a, tc.b); got != tc.want {
				t.Errorf("asciiEqualFold(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestIsLoopbackMatrixCoverage(t *testing.T) {
	cases := []struct {
		name string
		addr string
		want bool
	}{
		{name: "ipv4_loopback_with_port", addr: "127.0.0.1:8080", want: true},
		{name: "ipv4_loopback_alt_host", addr: "127.255.0.1:9000", want: true},
		{name: "ipv4_loopback_bare", addr: "127.0.0.1", want: true},
		{name: "ipv6_loopback_with_port", addr: "[::1]:8080", want: true},
		{name: "ipv6_loopback_bare", addr: "::1", want: true},
		{name: "localhost_lower", addr: "localhost:9000", want: true},
		{name: "localhost_upper", addr: "LOCALHOST:9000", want: true},
		{name: "localhost_bare", addr: "LocalHost", want: true},
		{name: "empty_wildcard", addr: "", want: false},
		{name: "colon_port_wildcard", addr: ":8080", want: false},
		{name: "ipv4_wildcard", addr: "0.0.0.0:8080", want: false},
		{name: "ipv6_wildcard", addr: "[::]:8080", want: false},
		{name: "rfc1918_address", addr: "10.0.0.5:8080", want: false},
		{name: "public_address", addr: "198.51.100.10:443", want: false},
		{name: "unicode_long_s_localhost", addr: "localho\u017ft:9000", want: false},
		{name: "arbitrary_hostname", addr: "example.invalid:8080", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsLoopback(tc.addr); got != tc.want {
				t.Errorf("IsLoopback(%q) = %v, want %v", tc.addr, got, tc.want)
			}
		})
	}
}

func TestDescribeOptInAndCheckRefusalCoverage(t *testing.T) {
	cases := []struct {
		name          string
		addr          string
		policy        Policy
		wantErr       bool
		wantSubstr    []string
		wantDescribe  string
		wantOptInName string
	}{
		{
			name:          "zero_policy_blocks_empty_addr",
			addr:          "",
			policy:        Policy{Component: "webhook"},
			wantErr:       true,
			wantSubstr:    []string{"webhook", "WILDCARD", "allow_public_bind"},
			wantDescribe:  "webhook",
			wantOptInName: "allow_public_bind",
		},
		{
			name: "custom_purpose_and_optin_in_refusal",
			addr: "0.0.0.0:9800",
			policy: Policy{
				Component: "engine",
				Purpose:   "OTLP/gRPC receiver",
				OptIn:     "--insecure-allow-public-bind",
			},
			wantErr:       true,
			wantSubstr:    []string{"engine OTLP/gRPC receiver", "0.0.0.0:9800", "--insecure-allow-public-bind"},
			wantDescribe:  "engine OTLP/gRPC receiver",
			wantOptInName: "--insecure-allow-public-bind",
		},
		{
			name:          "protected_allows_wildcard",
			addr:          "0.0.0.0:443",
			policy:        Policy{Component: "engine", Protected: true},
			wantErr:       false,
			wantDescribe:  "engine",
			wantOptInName: "allow_public_bind",
		},
		{
			name:          "allow_public_allows_wildcard",
			addr:          ":9000",
			policy:        Policy{Component: "tak", AllowPublic: true},
			wantErr:       false,
			wantDescribe:  "tak",
			wantOptInName: "allow_public_bind",
		},
		{
			name:          "loopback_allowed_with_strict_policy",
			addr:          "127.0.0.1:0",
			policy:        Policy{Component: "local"},
			wantErr:       false,
			wantDescribe:  "local",
			wantOptInName: "allow_public_bind",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := describe(tc.policy); got != tc.wantDescribe {
				t.Errorf("describe() = %q, want %q", got, tc.wantDescribe)
			}
			if got := optInName(tc.policy); got != tc.wantOptInName {
				t.Errorf("optInName() = %q, want %q", got, tc.wantOptInName)
			}
			err := Check(tc.addr, tc.policy)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Check(%q) = nil, want refusal", tc.addr)
				}
				if !errors.Is(err, ErrPublicPlaintextBind) {
					t.Errorf("error %v does not wrap ErrPublicPlaintextBind", err)
				}
				for _, sub := range tc.wantSubstr {
					if !strings.Contains(err.Error(), sub) {
						t.Errorf("error %q missing substring %q", err.Error(), sub)
					}
				}
			} else if err != nil {
				t.Errorf("Check(%q) = %v, want nil", tc.addr, err)
			}
		})
	}
}

func TestConfirmBoundAndMulticastValidationCoverage(t *testing.T) {
	loopbackAddr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8080}
	publicAddr := &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 8080}

	cases := []struct {
		name      string
		requested string
		bound     net.Addr
		policy    Policy
		wantErr   bool
	}{
		{name: "nil_bound_addr_allowed", requested: "localhost:0", bound: nil, policy: Policy{Component: "svc"}, wantErr: false},
		{name: "loopback_bound_allowed", requested: "localhost:8080", bound: loopbackAddr, policy: Policy{Component: "svc"}, wantErr: false},
		{name: "public_bound_refused", requested: "localhost:8080", bound: publicAddr, policy: Policy{Component: "svc", Purpose: "api"}, wantErr: true},
		{name: "public_bound_allowed_when_protected", requested: "localhost:8080", bound: publicAddr, policy: Policy{Component: "svc", Protected: true}, wantErr: false},
		{name: "public_bound_allowed_when_opted_in", requested: "localhost:8080", bound: publicAddr, policy: Policy{Component: "svc", AllowPublic: true}, wantErr: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := confirmBound(tc.requested, tc.bound, tc.policy)
			if tc.wantErr {
				if err == nil || !errors.Is(err, ErrPublicPlaintextBind) {
					t.Errorf("confirmBound() = %v, want ErrPublicPlaintextBind", err)
				}
			} else if err != nil {
				t.Errorf("confirmBound() = %v, want nil", err)
			}
		})
	}

	t.Run("multicast_nil_gaddr_returns_error", func(t *testing.T) {
		pc, err := ListenMulticastUDP("udp4", nil, nil, Policy{Component: "tak", AllowPublic: true})
		if pc != nil || err == nil {
			t.Fatalf("ListenMulticastUDP(nil) = (%v, %v), want nil conn and error", pc, err)
		}
		if errors.Is(err, ErrPublicPlaintextBind) {
			t.Errorf("nil gaddr error should not wrap ErrPublicPlaintextBind: %v", err)
		}
	})

	t.Run("multicast_ignores_protected_flag", func(t *testing.T) {
		gaddr := &net.UDPAddr{IP: net.ParseIP("239.2.3.1"), Port: 6969}
		pc, err := ListenMulticastUDP("udp4", nil, gaddr, Policy{Component: "tak", Protected: true})
		if pc != nil || !errors.Is(err, ErrPublicPlaintextBind) {
			t.Fatalf("ListenMulticastUDP(Protected:true) = (%v, %v), want ErrPublicPlaintextBind", pc, err)
		}
	})

	t.Run("listen_and_listen_packet_refuse_public_without_socket", func(t *testing.T) {
		ctx := context.Background()
		p := Policy{Component: "probe"}
		if ln, err := Listen(ctx, "tcp", "0.0.0.0:0", p); ln != nil || !errors.Is(err, ErrPublicPlaintextBind) {
			t.Errorf("Listen(public) = (%v, %v), want ErrPublicPlaintextBind", ln, err)
		}
		if pc, err := ListenPacket(ctx, "udp", "0.0.0.0:0", p); pc != nil || !errors.Is(err, ErrPublicPlaintextBind) {
			t.Errorf("ListenPacket(public) = (%v, %v), want ErrPublicPlaintextBind", pc, err)
		}
	})
}
