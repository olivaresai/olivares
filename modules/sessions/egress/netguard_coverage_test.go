// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNetworkGuardRefusesCoverage(t *testing.T) {
	guard := networkGuard{
		own: []netip.Addr{
			netip.MustParseAddr("192.168.10.5"),
			netip.MustParseAddr("2001:db8::10"),
		},
		private: []netip.Prefix{
			netip.MustParsePrefix("172.18.0.0/16"),
			netip.MustParsePrefix("fd10:beef::/48"),
		},
	}

	cases := []struct {
		name string
		ip   netip.Addr
		want string
	}{
		{name: "invalid zero addr refused as loopback", ip: netip.Addr{}, want: refusedLoopback},
		{name: "ipv4 loopback refused", ip: netip.MustParseAddr("127.0.0.1"), want: refusedLoopback},
		{name: "ipv4 high loopback refused", ip: netip.MustParseAddr("127.255.255.254"), want: refusedLoopback},
		{name: "ipv6 loopback refused", ip: netip.MustParseAddr("::1"), want: refusedLoopback},
		{name: "ipv4-mapped loopback refused", ip: netip.MustParseAddr("::ffff:127.0.0.1"), want: refusedLoopback},
		{name: "ipv4 unspecified refused", ip: netip.MustParseAddr("0.0.0.0"), want: refusedLoopback},
		{name: "ipv6 unspecified refused", ip: netip.MustParseAddr("::"), want: refusedLoopback},
		{name: "ipv4-mapped unspecified refused", ip: netip.MustParseAddr("::ffff:0.0.0.0"), want: refusedLoopback},
		{name: "aws/gcp/azure metadata ipv4 refused as metadata", ip: netip.MustParseAddr("169.254.169.254"), want: refusedMetadata},
		{name: "ipv4-mapped metadata refused as metadata", ip: netip.MustParseAddr("::ffff:169.254.169.254"), want: refusedMetadata},
		{name: "aws ec2 ipv6 metadata refused as metadata", ip: netip.MustParseAddr("fd00:ec2::254"), want: refusedMetadata},
		{name: "alibaba metadata refused as metadata", ip: netip.MustParseAddr("100.100.100.200"), want: refusedMetadata},
		{name: "ipv4-mapped alibaba metadata refused", ip: netip.MustParseAddr("::ffff:100.100.100.200"), want: refusedMetadata},
		{name: "ipv4 link-local unicast refused", ip: netip.MustParseAddr("169.254.1.1"), want: refusedLinkLocal},
		{name: "ipv4-mapped link-local unicast refused", ip: netip.MustParseAddr("::ffff:169.254.10.20"), want: refusedLinkLocal},
		{name: "ipv6 link-local unicast refused", ip: netip.MustParseAddr("fe80::1"), want: refusedLinkLocal},
		{name: "ipv6 scoped link-local unicast refused", ip: netip.MustParseAddr("fe80::1%eth0"), want: refusedLinkLocal},
		{name: "ipv4 link-local multicast refused", ip: netip.MustParseAddr("224.0.0.251"), want: refusedLinkLocal},
		{name: "ipv6 link-local multicast refused", ip: netip.MustParseAddr("ff02::1"), want: refusedLinkLocal},
		{name: "server own ipv4 address refused", ip: netip.MustParseAddr("192.168.10.5"), want: refusedOwn},
		{name: "server own ipv4-mapped address refused", ip: netip.MustParseAddr("::ffff:192.168.10.5"), want: refusedOwn},
		{name: "server own ipv6 with zone refused", ip: netip.MustParseAddr("2001:db8::10%eth0"), want: refusedOwn},
		{name: "container bridge ipv4 refused", ip: netip.MustParseAddr("172.18.42.9"), want: refusedContainer},
		{name: "container bridge ipv4-mapped refused", ip: netip.MustParseAddr("::ffff:172.18.0.2"), want: refusedContainer},
		{name: "container bridge ipv6 refused", ip: netip.MustParseAddr("fd10:beef::42"), want: refusedContainer},
		{name: "organization lan address outside own and container allowed", ip: netip.MustParseAddr("192.168.10.99"), want: ""},
		{name: "public ipv4 allowed", ip: netip.MustParseAddr("93.184.216.34"), want: ""},
		{name: "public ipv6 allowed", ip: netip.MustParseAddr("2606:4700:4700::1111"), want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := guard.refuses(tc.ip); got != tc.want {
				t.Fatalf("refuses(%v) = %q, want %q", tc.ip, got, tc.want)
			}
		})
	}
}

func TestNetworkGuardRoutePrefixesAndGuardSourceCacheCoverage(t *testing.T) {
	t.Run("routePrefixes includes link-local, metadata, non-loopback own, and container networks", func(t *testing.T) {
		g := networkGuard{
			own: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("::1"),
				netip.MustParseAddr("10.0.0.5"),
				netip.MustParseAddr("fe80::2%eth0"),
			},
			private: []netip.Prefix{
				netip.MustParsePrefix("172.17.0.0/16"),
			},
		}
		got := g.routePrefixes()
		wantPresent := []netip.Prefix{
			netip.MustParsePrefix("169.254.0.0/16"),
			netip.MustParsePrefix("fe80::/10"),
			netip.MustParsePrefix("169.254.169.254/32"),
			netip.MustParsePrefix("fd00:ec2::254/128"),
			netip.MustParsePrefix("100.100.100.200/32"),
			netip.MustParsePrefix("10.0.0.5/32"),
			netip.MustParsePrefix("fe80::2/128"),
			netip.MustParsePrefix("172.17.0.0/16"),
		}
		for _, want := range wantPresent {
			if !slices.Contains(got, want) {
				t.Errorf("routePrefixes() missing %s (got %v)", want, got)
			}
		}
		for _, absent := range []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")} {
			if slices.Contains(got, absent) {
				t.Errorf("routePrefixes() must skip host loopback %s", absent)
			}
		}
	})

	t.Run("guardSource caches within TTL, never caches errors, and resets on hostNetworkGen bump", func(t *testing.T) {
		calls := 0
		failNext := false
		src := &guardSource{
			ttl: time.Hour,
			read: func() (networkGuard, error) {
				calls++
				if failNext {
					return networkGuard{}, errors.New("read failed")
				}
				return networkGuard{own: []netip.Addr{netip.MustParseAddr("10.1.2.3")}}, nil
			},
		}

		if _, err := src.current(); err != nil || calls != 1 {
			t.Fatalf("first current() err=%v calls=%d, want nil, 1", err, calls)
		}
		if _, err := src.current(); err != nil || calls != 1 {
			t.Fatalf("cached current() err=%v calls=%d, want nil, 1", err, calls)
		}

		restore := SetHostNetworkForTest(nil, nil)
		defer restore()
		if _, err := src.current(); err != nil || calls != 2 {
			t.Fatalf("post-generation-bump current() err=%v calls=%d, want nil, 2", err, calls)
		}

		src.at = time.Now().Add(-2 * time.Hour)
		failNext = true
		if _, err := src.current(); err == nil || calls != 3 {
			t.Fatalf("failed refresh current() err=%v calls=%d, want error, 3", err, calls)
		}
		failNext = false
		if _, err := src.current(); err != nil || calls != 4 {
			t.Fatalf("recovery after error current() err=%v calls=%d, want nil, 4", err, calls)
		}
	})
}

func TestDestinationsWithGrantsAndGrantRefusedCoverage(t *testing.T) {
	tooManyProviders := make([]string, MaxEndpoints+1)
	for i := range tooManyProviders {
		tooManyProviders[i] = fmt.Sprintf("https://p%d.example.com", i)
	}

	destCases := []struct {
		name      string
		policy    Policy
		wantErr   string
		wantCount int
	}{
		{name: "offline empty policy returns nil", policy: Policy{Offline: true}, wantCount: 0},
		{name: "offline policy with provider rejected", policy: Policy{Offline: true, Providers: []string{"https://api.example.com"}}, wantErr: "offline session egress cannot grant endpoints"},
		{name: "empty non-open policy rejected", policy: Policy{}, wantErr: "bounded provider endpoint list"},
		{name: "open empty policy accepted", policy: Policy{Open: true}, wantCount: 0},
		{name: "endpoints exceeding MaxEndpoints rejected", policy: Policy{Providers: tooManyProviders}, wantErr: "bounded provider endpoint list"},
		{name: "secrets exceeding MaxSecretDoors rejected", policy: Policy{Open: true, Secrets: make([]SecretDoor, MaxSecretDoors+1)}, wantErr: "bounded list of secret addresses"},
		{name: "provider with userinfo rejected", policy: Policy{Providers: []string{"https://user:pass@api.example.com"}}, wantErr: "endpoint is invalid"},
		{name: "provider with query rejected", policy: Policy{Providers: []string{"https://api.example.com?a=1"}}, wantErr: "endpoint is invalid"},
		{name: "provider with unsupported scheme rejected", policy: Policy{Providers: []string{"ftp://api.example.com"}}, wantErr: "endpoint is invalid"},
		{name: "ssh provider not listed in PublicProviders rejected", policy: Policy{Providers: []string{"ssh://git.example.com"}}, wantErr: "ssh endpoint must be a listed host"},
		{name: "ssh in PublicProviders accepted", policy: Policy{Providers: []string{"https://api.example.com"}, PublicProviders: []string{"ssh://git.example.com"}}, wantCount: 2},
		{name: "provider wildcard host rejected", policy: Policy{Providers: []string{"https://*.example.com"}}, wantErr: "endpoint host is invalid"},
		{name: "provider port zero rejected", policy: Policy{Providers: []string{"https://api.example.com:0"}}, wantErr: "endpoint port is invalid"},
		{name: "provider port above 65535 rejected", policy: Policy{Providers: []string{"https://api.example.com:65536"}}, wantErr: "endpoint port is invalid"},
		{name: "control endpoint on https rejected", policy: Policy{Open: true, Controls: []string{"https://127.0.0.1:9000/"}}, wantErr: "control relay requires an HTTP loopback endpoint"},
		{name: "control endpoint on non-loopback rejected", policy: Policy{Open: true, Controls: []string{"http://10.0.0.1:9000/"}}, wantErr: "control relay requires an HTTP loopback endpoint"},
		{name: "control endpoint with disallowed path rejected", policy: Policy{Open: true, Controls: []string{"http://127.0.0.1:9000/admin"}}, wantErr: "control relay path is invalid"},
		{name: "control endpoints on same host:port merge paths", policy: Policy{Open: true, Controls: []string{"http://127.0.0.1:9000/", "http://127.0.0.1:9000/permission-prompt", "http://127.0.0.1:9000/session/mcp"}}, wantCount: 1},
		{name: "provider and control overlap on same address rejected", policy: Policy{Providers: []string{"http://127.0.0.1:9000"}, Controls: []string{"http://127.0.0.1:9000/"}}, wantErr: "provider and control endpoints overlap"},
		{name: "tunnel on http rejected", policy: Policy{Open: true, Tunnels: []string{"http://gw.example.com:8443"}}, wantErr: "tunnel is invalid"},
		{name: "tunnel with wildcard host rejected", policy: Policy{Open: true, Tunnels: []string{"https://*.example.com:8443"}}, wantErr: "tunnel host is invalid"},
		{name: "tunnel port out of range rejected", policy: Policy{Open: true, Tunnels: []string{"https://gw.example.com:70000"}}, wantErr: "tunnel port is invalid"},
		{name: "tunnel overlapping https provider rejected", policy: Policy{Providers: []string{"https://gw.example.com:8443"}, Tunnels: []string{"https://gw.example.com:8443"}}, wantErr: "tunnel and another endpoint overlap"},
		{name: "valid tunnel accepted", policy: Policy{Open: true, Tunnels: []string{"https://gw.example.com:8443"}}, wantCount: 1},
	}

	for _, tc := range destCases {
		t.Run(tc.name, func(t *testing.T) {
			ds, err := destinations(tc.policy)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("destinations() err = %v (ds=%v), want substring %q", err, ds, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("destinations() unexpected error: %v", err)
			}
			if len(ds) != tc.wantCount {
				t.Fatalf("len(destinations) = %d, want %d (%+v)", len(ds), tc.wantCount, ds)
			}
		})
	}

	t.Run("withGrants enforces room, format, deduplication, and refuses loopback/metadata literals", func(t *testing.T) {
		base := []destination{{host: "existing.example.com", port: "443", scheme: "https"}}
		grants := []string{
			"https://localhost:443",
			"https://127.0.0.1:443",
			"https://169.254.169.254:80",
			"https://100.100.100.200:80",
			"https://*.example.com:443",
			"https://no-port.example.com",
			"https://badpath.example.com:443/v1",
			"https://existing.example.com:443",
			"https://allowed1.example.com:443",
			"ssh://allowed2.example.com:22",
			"https://over-room.example.com:443",
		}
		got := withGrants(base, grants, 2)
		if len(got) != 3 {
			t.Fatalf("withGrants count = %d, want 3 (base + 2 admitted): %+v", len(got), got)
		}
		if !got[1].granted || got[1].host != "allowed1.example.com" || !got[2].granted || got[2].host != "allowed2.example.com" {
			t.Fatalf("unexpected admitted grants: %+v", got[1:])
		}
	})

	t.Run("grantRefused covers reserved classes, all metadata services, own IPs, and inventory failure", func(t *testing.T) {
		ownIPs := func() ([]net.Addr, error) {
			return []net.Addr{
				&net.IPNet{IP: net.ParseIP("10.20.30.40"), Mask: net.CIDRMask(24, 32)},
			}, nil
		}
		failInv := func() ([]net.Addr, error) { return nil, errors.New("netlink denied") }

		cases := []struct {
			name string
			ips  []net.IP
			inv  func() ([]net.Addr, error)
			want string
		}{
			{name: "loopback ipv4 refused", ips: []net.IP{net.ParseIP("127.0.0.1")}, inv: ownIPs, want: "loopback"},
			{name: "loopback ipv6 refused", ips: []net.IP{net.ParseIP("::1")}, inv: ownIPs, want: "loopback"},
			{name: "link-local ipv4 refused", ips: []net.IP{net.ParseIP("169.254.169.254")}, inv: ownIPs, want: "link-local"},
			{name: "link-local ipv6 refused", ips: []net.IP{net.ParseIP("fe80::1")}, inv: ownIPs, want: "link-local"},
			{name: "unspecified refused", ips: []net.IP{net.ParseIP("0.0.0.0")}, inv: ownIPs, want: "no single host"},
			{name: "multicast refused", ips: []net.IP{net.ParseIP("239.0.0.1")}, inv: ownIPs, want: "no single host"},
			{name: "alibaba metadata refused", ips: []net.IP{net.ParseIP("100.100.100.200")}, inv: ownIPs, want: "cloud metadata"},
			{name: "ipv4-mapped alibaba metadata refused", ips: []net.IP{net.ParseIP("::ffff:100.100.100.200")}, inv: ownIPs, want: "cloud metadata"},
			{name: "aws ipv6 metadata refused", ips: []net.IP{net.ParseIP("fd00:ec2::254")}, inv: ownIPs, want: "cloud metadata"},
			{name: "gcp ipv6 metadata refused", ips: []net.IP{net.ParseIP("fd20:ce::254")}, inv: ownIPs, want: "cloud metadata"},
			{name: "azure wire server refused", ips: []net.IP{net.ParseIP("168.63.129.16")}, inv: ownIPs, want: "cloud metadata"},
			{name: "oracle legacy metadata refused", ips: []net.IP{net.ParseIP("192.0.0.192")}, inv: ownIPs, want: "cloud metadata"},
			{name: "server own address refused", ips: []net.IP{net.ParseIP("10.20.30.40")}, inv: ownIPs, want: "this server itself"},
			{name: "unreadable inventory fails closed", ips: []net.IP{net.ParseIP("93.184.216.34")}, inv: failInv, want: "cannot be listed"},
			{name: "private LAN peer allowed", ips: []net.IP{net.ParseIP("10.20.30.99")}, inv: ownIPs, want: ""},
			{name: "public IP allowed", ips: []net.IP{net.ParseIP("93.184.216.34")}, inv: ownIPs, want: ""},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := grantRefused(tc.ips, tc.inv)
				if tc.want == "" {
					if got != "" {
						t.Fatalf("grantRefused = %q, want empty", got)
					}
					return
				}
				if !strings.Contains(got, tc.want) {
					t.Fatalf("grantRefused = %q, want substring %q", got, tc.want)
				}
			})
		}
	})
}

func TestAllowedDestinationAuthorityTLSAndRefusalCoverage(t *testing.T) {
	ds := []destination{
		{host: "api.example.com", port: "443", scheme: "https"},
		{host: "plain.example.com", port: "8080", scheme: "http"},
		{host: "git.example.com", port: "22", scheme: "ssh"},
		{host: "gw.example.com", port: "8443", scheme: schemeTunnel},
		{host: "127.0.0.1", port: "9100", scheme: "http", control: true, paths: map[string]bool{"/": true, "/session/mcp": true}},
	}

	makeReq := func(method, rawURL, hostHeader, authHeader string) *http.Request {
		u, err := url.Parse(rawURL)
		if err != nil {
			t.Fatalf("parse %q: %v", rawURL, err)
		}
		r := &http.Request{Method: method, URL: u, Host: hostHeader, Header: make(http.Header)}
		if authHeader != "" {
			r.Header.Set("Authorization", authHeader)
		}
		return r
	}

	allowCases := []struct {
		name string
		req  *http.Request
		want bool
	}{
		{name: "https default port allowed", req: makeReq(http.MethodPost, "https://API.example.com/v1", "api.example.com", ""), want: true},
		{name: "https wrong port refused", req: makeReq(http.MethodGet, "https://api.example.com:8443/v1", "api.example.com:8443", ""), want: false},
		{name: "host header mismatch refused", req: makeReq(http.MethodGet, "https://api.example.com/v1", "evil.example.com", ""), want: false},
		{name: "host header port mismatch refused", req: makeReq(http.MethodGet, "https://api.example.com/v1", "api.example.com:8443", ""), want: false},
		{name: "CONNECT to https allowed", req: makeReq(http.MethodConnect, "//api.example.com:443", "api.example.com:443", ""), want: true},
		{name: "CONNECT to ssh allowed", req: makeReq(http.MethodConnect, "//git.example.com:22", "git.example.com:22", ""), want: true},
		{name: "CONNECT to tunnel allowed", req: makeReq(http.MethodConnect, "//gw.example.com:8443", "gw.example.com:8443", ""), want: true},
		{name: "CONNECT to plain http refused by allowedDestination", req: makeReq(http.MethodConnect, "//plain.example.com:8080", "plain.example.com:8080", ""), want: false},
		{name: "GET to ssh tunnel refused", req: makeReq(http.MethodGet, "ssh://git.example.com:22/", "git.example.com:22", ""), want: false},
		{name: "GET to schemeTunnel refused", req: makeReq(http.MethodGet, "https://gw.example.com:8443/", "gw.example.com:8443", ""), want: false},
		{name: "control endpoint POST with Bearer on allowed path allowed", req: makeReq(http.MethodPost, "http://127.0.0.1:9100/session/mcp", "127.0.0.1:9100", "Bearer tok"), want: true},
		{name: "control endpoint missing Bearer refused", req: makeReq(http.MethodPost, "http://127.0.0.1:9100/session/mcp", "127.0.0.1:9100", ""), want: false},
		{name: "control endpoint PUT refused", req: makeReq(http.MethodPut, "http://127.0.0.1:9100/session/mcp", "127.0.0.1:9100", "Bearer tok"), want: false},
		{name: "control endpoint disallowed path refused", req: makeReq(http.MethodGet, "http://127.0.0.1:9100/other", "127.0.0.1:9100", "Bearer tok"), want: false},
		{name: "control endpoint CONNECT refused", req: makeReq(http.MethodConnect, "//127.0.0.1:9100", "127.0.0.1:9100", "Bearer tok"), want: false},
	}
	for _, tc := range allowCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := allowedDestination(tc.req, ds); ok != tc.want {
				t.Fatalf("allowedDestination = %v, want %v", ok, tc.want)
			}
		})
	}

	t.Run("plainHTTPConnectDestination checks CONNECT method, host:port, and URL consistency", func(t *testing.T) {
		if _, ok := plainHTTPConnectDestination(makeReq(http.MethodConnect, "//plain.example.com:8080", "plain.example.com:8080", ""), ds); !ok {
			t.Fatal("CONNECT to declared http provider should be admitted as plainHTTPConnectDestination")
		}
		if _, ok := plainHTTPConnectDestination(makeReq(http.MethodConnect, "//127.0.0.1:9100", "127.0.0.1:9100", ""), ds); !ok {
			t.Fatal("CONNECT to declared http control should be admitted as plainHTTPConnectDestination")
		}
		if _, ok := plainHTTPConnectDestination(makeReq(http.MethodGet, "http://plain.example.com:8080/", "plain.example.com:8080", ""), ds); ok {
			t.Fatal("non-CONNECT must not match plainHTTPConnectDestination")
		}
		if _, ok := plainHTTPConnectDestination(makeReq(http.MethodConnect, "//other.example.com:8080", "plain.example.com:8080", ""), ds); ok {
			t.Fatal("mismatched URL.Host vs r.Host must be refused")
		}
		if _, ok := plainHTTPConnectDestination(makeReq(http.MethodConnect, "//api.example.com:443", "api.example.com:443", ""), ds); ok {
			t.Fatal("https destination must not match plainHTTPConnectDestination")
		}
	})

	t.Run("sameAuthority handles default ports, case, and IPv6", func(t *testing.T) {
		cases := []struct {
			raw, want, defPort string
			ok                 bool
		}{
			{"example.com", "example.com:80", "80", true},
			{"EXAMPLE.COM:80", "example.com", "80", true},
			{"[::1]:8080", "[::1]:8080", "80", true},
			{"example.com:8080", "example.com:80", "80", false},
			{"", "example.com:80", "80", false},
		}
		for _, tc := range cases {
			if got := sameAuthority(tc.raw, tc.want, tc.defPort); got != tc.ok {
				t.Errorf("sameAuthority(%q, %q, %q) = %v, want %v", tc.raw, tc.want, tc.defPort, got, tc.ok)
			}
		}
	})

	t.Run("sessionTLS skips non-https and mints TLS 1.2+ CA and SAN leaf for https hosts and IPs", func(t *testing.T) {
		pemBytes, cfg, err := sessionTLS([]destination{{host: "plain.example.com", port: "80", scheme: "http"}})
		if err != nil || pemBytes != nil || cfg != nil {
			t.Fatalf("http-only sessionTLS = (%v, %v, %v), want nil", pemBytes, cfg, err)
		}
		pemBytes, cfg, err = sessionTLS([]destination{
			{host: "api.example.com", port: "443", scheme: "https"},
			{host: "192.0.2.10", port: "443", scheme: "https"},
		})
		if err != nil || cfg == nil || len(pemBytes) == 0 {
			t.Fatalf("https sessionTLS failed: err=%v cfg=%v pemLen=%d", err, cfg, len(pemBytes))
		}
		if cfg.MinVersion < tls.VersionTLS12 {
			t.Fatalf("MinVersion = %#x, want >= TLS 1.2", cfg.MinVersion)
		}
		block, _ := pem.Decode(pemBytes)
		if block == nil || block.Type != "CERTIFICATE" {
			t.Fatalf("expected PEM CERTIFICATE block, got %v", block)
		}
		leaf, err := x509.ParseCertificate(cfg.Certificates[0].Certificate[0])
		if err != nil {
			t.Fatalf("parse leaf cert: %v", err)
		}
		if !slices.Contains(leaf.DNSNames, "api.example.com") {
			t.Fatalf("leaf DNSNames = %v, want api.example.com", leaf.DNSNames)
		}
		if len(leaf.IPAddresses) != 1 || !leaf.IPAddresses[0].Equal(net.ParseIP("192.0.2.10")) {
			t.Fatalf("leaf IPAddresses = %v, want 192.0.2.10", leaf.IPAddresses)
		}
	})

	t.Run("refusedDestination formatting and refusal error unwrapping", func(t *testing.T) {
		rMeta := refusedDestination{what: refusedMetadata}
		if !strings.Contains(rMeta.Error(), refusedMetadata) || !strings.Contains(rMeta.Error(), "not the organisation's network") {
			t.Fatalf("metadata refusal = %q", rMeta.Error())
		}
		rUnreadable := refusedDestination{what: refusedUnreadable}
		if rUnreadable.Error() != "session destination denied: "+refusedUnreadable {
			t.Fatalf("unreadable refusal = %q", rUnreadable.Error())
		}
		wrapped := fmt.Errorf("dial failed: %w", rMeta)
		if got := refusal(wrapped); got != rMeta.Error() {
			t.Fatalf("refusal(wrapped) = %q, want %q", got, rMeta.Error())
		}
		if got := refusal(errors.New("connection reset")); got != "" {
			t.Fatalf("refusal(other err) = %q, want empty", got)
		}
	})
}
