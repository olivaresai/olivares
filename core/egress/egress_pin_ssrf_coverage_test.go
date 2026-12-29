// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

type covFakeDialer struct {
	dialed []string
	failOn map[string]error
}

func (d *covFakeDialer) DialContext(_ context.Context, _, address string) (net.Conn, error) {
	d.dialed = append(d.dialed, address)
	if err := d.failOn[address]; err != nil {
		return nil, err
	}
	c1, c2 := net.Pipe()
	_ = c2.Close()
	return c1, nil
}

type covFakeResolver struct {
	calls int
	hosts []string
	ips   []net.IP
	err   error
}

func (r *covFakeResolver) LookupIP(_ context.Context, host string) ([]net.IP, error) {
	r.calls++
	r.hosts = append(r.hosts, host)
	return r.ips, r.err
}

func TestPinAndReservedAuthorizationCoverage(t *testing.T) {
	t.Run("WithReservedAuthorization copies defensively and empty set clears inherited lift", func(t *testing.T) {
		ctx := context.Background()
		if ReservedAuthorizedFor(ctx, "10.0.0.5:443") {
			t.Fatal("unset context must not authorize any reserved IP")
		}

		ips := []net.IP{net.ParseIP("10.0.0.5"), net.ParseIP("fd12::1")}
		outer := WithReservedAuthorization(ctx, ips)
		ips[0] = net.ParseIP("10.0.0.99") // mutate caller slice

		if !ReservedAuthorizedFor(outer, "10.0.0.5:443") {
			t.Fatal("authorized IPv4 address should match")
		}
		if !ReservedAuthorizedFor(outer, "[::ffff:10.0.0.5]:443") {
			t.Fatal("IPv4-mapped IPv6 of authorized address should match via net.IP.Equal")
		}
		if !ReservedAuthorizedFor(outer, "[fd12::1]:8443") {
			t.Fatal("authorized IPv6 address should match")
		}
		if ReservedAuthorizedFor(outer, "10.0.0.99:443") {
			t.Fatal("mutating caller slice must not affect stored authorization set")
		}
		if ReservedAuthorizedFor(outer, "10.0.0.5") || ReservedAuthorizedFor(outer, "siem.internal:443") {
			t.Fatal("unparseable or non-IP address must return false")
		}

		// Nesting an empty set MUST overwrite the inherited set rather than leaving it active.
		cleared := WithReservedAuthorization(outer, nil)
		if ReservedAuthorizedFor(cleared, "10.0.0.5:443") {
			t.Fatal("empty WithReservedAuthorization must clear inherited authorization")
		}
	})

	t.Run("WithPin ignores empty slice and defensively copies non-empty slice", func(t *testing.T) {
		base := context.Background()
		if got := WithPin(base, nil); got != base {
			t.Fatal("empty WithPin must return parent context unchanged")
		}
		if got := PinOf(base); got != nil {
			t.Fatalf("PinOf(base) = %v, want nil", got)
		}

		src := []net.IP{net.ParseIP("93.184.216.34")}
		pinned := WithPin(base, src)
		src[0] = net.ParseIP("127.0.0.1")
		got := PinOf(pinned)
		if len(got) != 1 || !got[0].Equal(net.ParseIP("93.184.216.34")) {
			t.Fatalf("PinOf after caller mutation = %v, want 93.184.216.34", got)
		}
	})

	t.Run("DialPinned enforces pin, substitutes hostnames, and falls back across pinned IPs", func(t *testing.T) {
		// Without a pin, address passes through unchanged.
		d0 := &covFakeDialer{}
		c, err := DialPinned(context.Background(), d0, "tcp", "api.example.com:443")
		if err != nil {
			t.Fatalf("unpinned DialPinned error: %v", err)
		}
		_ = c.Close()
		if !slices.Equal(d0.dialed, []string{"api.example.com:443"}) {
			t.Fatalf("unpinned dialed = %v, want [api.example.com:443]", d0.dialed)
		}

		pinCtx := WithPin(context.Background(), []net.IP{
			net.ParseIP("93.184.216.34"),
			net.ParseIP("2606:2800:220:1:248:1893:25c8:1946"),
		})

		// Unparseable address with pin returns ErrOffPin without dialing.
		dBad := &covFakeDialer{}
		if _, err := DialPinned(pinCtx, dBad, "tcp", "missing-port"); !errors.Is(err, ErrOffPin) || len(dBad.dialed) != 0 {
			t.Fatalf("unparseable addr err=%v dialed=%v, want ErrOffPin and no dials", err, dBad.dialed)
		}

		// Off-pin IP literal returns ErrOffPin without dialing.
		dOff := &covFakeDialer{}
		if _, err := DialPinned(pinCtx, dOff, "tcp", "169.254.169.254:80"); !errors.Is(err, ErrOffPin) || len(dOff.dialed) != 0 {
			t.Fatalf("off-pin IP literal err=%v dialed=%v, want ErrOffPin and no dials", err, dOff.dialed)
		}

		// On-pin IP literal dials directly.
		dOn := &covFakeDialer{}
		c, err = DialPinned(pinCtx, dOn, "tcp", "93.184.216.34:443")
		if err != nil {
			t.Fatalf("on-pin IP literal err: %v", err)
		}
		_ = c.Close()
		if !slices.Equal(dOn.dialed, []string{"93.184.216.34:443"}) {
			t.Fatalf("on-pin IP dialed = %v", dOn.dialed)
		}

		// Hostname substitutes pinned IPs in order, falling back when the first fails.
		dMulti := &covFakeDialer{failOn: map[string]error{"93.184.216.34:443": errors.New("connect refused")}}
		c, err = DialPinned(pinCtx, dMulti, "tcp", "api.example.com:443")
		if err != nil {
			t.Fatalf("multi-homed fallback err: %v", err)
		}
		_ = c.Close()
		wantDialed := []string{"93.184.216.34:443", "[2606:2800:220:1:248:1893:25c8:1946]:443"}
		if !slices.Equal(dMulti.dialed, wantDialed) {
			t.Fatalf("multi-homed dialed = %v, want %v", dMulti.dialed, wantDialed)
		}

		// All pinned IPs failing returns last error.
		lastErr := errors.New("second failed")
		dAllFail := &covFakeDialer{failOn: map[string]error{
			"93.184.216.34:443":                        errors.New("first failed"),
			"[2606:2800:220:1:248:1893:25c8:1946]:443": lastErr,
		}}
		if _, err := DialPinned(pinCtx, dAllFail, "tcp", "api.example.com:443"); !errors.Is(err, lastErr) {
			t.Fatalf("all-fail err = %v, want %v", err, lastErr)
		}
	})

	t.Run("partialDeadline splits remaining time and preserves unbounded or single-remaining contexts", func(t *testing.T) {
		noDL := context.Background()
		got, cancel := partialDeadline(noDL, 3)
		defer cancel()
		if got != noDL {
			t.Fatal("context without deadline should be returned unchanged")
		}

		dlCtx, dlCancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer dlCancel()
		gotOne, cancelOne := partialDeadline(dlCtx, 1)
		defer cancelOne()
		if gotOne != dlCtx {
			t.Fatal("remaining=1 should return parent context unchanged")
		}

		gotSplit, cancelSplit := partialDeadline(dlCtx, 4)
		defer cancelSplit()
		parentDL, _ := dlCtx.Deadline()
		childDL, ok := gotSplit.Deadline()
		if !ok || !childDL.Before(parentDL) {
			t.Fatalf("child deadline %v should precede parent deadline %v", childDL, parentDL)
		}

		expired, expCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer expCancel()
		gotExp, cancelExp := partialDeadline(expired, 2)
		defer cancelExp()
		if gotExp != expired {
			t.Fatal("already-expired context should be returned unchanged")
		}
	})
}

func TestEgressAllowlistCIDRValidateAndSSRFCoverage(t *testing.T) {
	t.Run("Policy.Validate refusal matrix", func(t *testing.T) {
		cases := []struct {
			name    string
			policy  Policy
			wantErr string
		}{
			{name: "rule setting both host and cidr rejected", policy: Policy{InForce: true, Allow: []Rule{{Host: "example.com", CIDR: "93.184.216.0/24"}}}, wantErr: "both host and cidr"},
			{name: "rule setting neither host nor cidr rejected", policy: Policy{InForce: true, Allow: []Rule{{}}}, wantErr: "neither host nor cidr"},
			{name: "wildcard IP literal rejected", policy: Policy{InForce: true, Allow: []Rule{{Host: "*.1.2.3.4"}}}, wantErr: "no subdomains"},
			{name: "wildcard IPv6 literal rejected", policy: Policy{InForce: true, Allow: []Rule{{Host: "*.[::1]"}}}, wantErr: "no subdomains"},
			{name: "numeric TLD octal-like IP rejected", policy: Policy{InForce: true, Allow: []Rule{{Host: "127.000.000.001"}}}, wantErr: "not a hostname"},
			{name: "decimal integer IP rejected", policy: Policy{InForce: true, Allow: []Rule{{Host: "2130706433"}}}, wantErr: "not a hostname"},
			{name: "control character in host rejected", policy: Policy{InForce: true, Allow: []Rule{{Host: "example.com\r"}}}, wantErr: "control character"},
			{name: "space in host rejected", policy: Policy{InForce: true, Allow: []Rule{{Host: "exa mple.com"}}}, wantErr: "contains a space"},
			{name: "trailing dot only host rejected", policy: Policy{InForce: true, Allow: []Rule{{Host: "."}}}, wantErr: "empty after the trailing dot"},
			{name: "malformed cidr rejected", policy: Policy{InForce: true, Allow: []Rule{{CIDR: "10.0.0.1"}}}, wantErr: "cidr:"},
			{name: "port range low zero rejected", policy: Policy{InForce: true, Allow: []Rule{{Host: "example.com", Ports: []PortRange{{Low: 0, High: 443}}}}}, wantErr: "invalid port range"},
			{name: "port range high above 65535 rejected", policy: Policy{InForce: true, Allow: []Rule{{Host: "example.com", Ports: []PortRange{{Low: 443, High: 65536}}}}}, wantErr: "invalid port range"},
			{name: "port range inverted rejected", policy: Policy{InForce: true, Allow: []Rule{{Host: "example.com", Ports: []PortRange{{Low: 443, High: 80}}}}}, wantErr: "invalid port range"},
			{name: "an empty port range says how to write one", policy: Policy{InForce: true, Allow: []Rule{{Host: "example.com", Ports: []PortRange{{}}}}}, wantErr: `write one as {"low": 443, "high": 443}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p := tc.policy
				err := p.Validate()
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Validate() = %v, want substring %q", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("ReservedAddress full special-use and IPv4-mapped IPv6 matrix", func(t *testing.T) {
		cases := []struct {
			ip   string
			want bool
		}{
			{"127.0.0.1", true},
			{"::1", true},
			{"::ffff:127.0.0.1", true},
			{"0.0.0.0", true},
			{"::", true},
			{"10.0.0.1", true},
			{"172.16.0.1", true},
			{"192.168.1.1", true},
			{"::ffff:10.0.0.1", true},
			{"fc00::1", true},
			{"fd12:3456::1", true},
			{"169.254.169.254", true},
			{"::ffff:169.254.169.254", true},
			{"fe80::1", true},
			{"224.0.0.1", true},
			{"ff02::1", true},
			{"100.64.0.1", true},
			{"::ffff:100.64.0.1", true},
			{"192.0.0.192", true},
			{"168.63.129.16", true},
			{"::ffff:168.63.129.16", true},
			{"168.63.129.15", false},
			{"168.63.129.17", false},
			{"100.96.0.96", true},
			{"192.0.2.10", true},
			{"198.51.100.10", true},
			{"203.0.113.10", true},
			{"198.18.0.1", true},
			{"240.0.0.1", true},
			{"255.255.255.255", true},
			{"64:ff9b::10.0.0.1", true},
			{"64:ff9b:1::1", true},
			{"2001:db8::1", true},
			{"3fff::1", true},
			{"100::1", true},
			{"2001::1", true},
			{"1.1.1.1", false},
			{"8.8.8.8", false},
			{"93.184.216.34", false},
			{"2606:4700:4700::1111", false},
		}
		for _, tc := range cases {
			ip := net.ParseIP(tc.ip)
			if ip == nil {
				t.Fatalf("bad test IP %q", tc.ip)
			}
			if got := ReservedAddress(ip); got != tc.want {
				t.Errorf("ReservedAddress(%s) = %v, want %v", tc.ip, got, tc.want)
			}
		}
	})

	t.Run("NetworkCoversReserved distinguishes supernets from public blocks", func(t *testing.T) {
		cases := []struct {
			cidr string
			want bool
		}{
			{"0.0.0.0/0", true},
			{"::/0", true},
			{"172.0.0.0/8", true},
			{"192.0.0.0/8", true},
			{"10.10.0.0/16", true},
			{"93.184.216.0/24", false},
			{"2606:4700::/32", false},
		}
		for _, tc := range cases {
			_, n, err := net.ParseCIDR(tc.cidr)
			if err != nil {
				t.Fatalf("parse %q: %v", tc.cidr, err)
			}
			if got := NetworkCoversReserved(n); got != tc.want {
				t.Errorf("NetworkCoversReserved(%s) = %v, want %v", tc.cidr, got, tc.want)
			}
		}
	})

	t.Run("Evaluate handles Indeterminate, unresolvable, never-liftable metadata, CIDR port scoping, and malformed rules", func(t *testing.T) {
		dest := Destination{Host: "collector.internal", Port: 443, Scheme: "https"}

		dIndet := Evaluate(Indeterminate("policy-ref-1"), dest, []net.IP{net.ParseIP("93.184.216.34")})
		if dIndet.Permitted || dIndet.Code != CodePolicyUnavailable || !dIndet.Retryable() || dIndet.PolicyRef != "policy-ref-1" {
			t.Fatalf("Indeterminate Evaluate = %+v", dIndet)
		}

		dUnres := Evaluate(Policy{InForce: true, Allow: []Rule{{Host: "collector.internal"}}}, dest, nil)
		if dUnres.Permitted || dUnres.Code != CodeUnresolvable || !dUnres.Retryable() {
			t.Fatalf("unresolvable Evaluate = %+v", dUnres)
		}

		// Metadata/link-local is NEVER liftable even when an explicit CIDR covers 169.254.0.0/16.
		metaPol := Policy{
			InForce: true,
			Allow: []Rule{
				{Host: "collector.internal", Ports: []PortRange{{Low: 443, High: 443}}},
				{CIDR: "169.254.0.0/16", Ports: []PortRange{{Low: 443, High: 443}}},
			},
		}
		dMeta := Evaluate(metaPol, dest, []net.IP{net.ParseIP("169.254.169.254")})
		if dMeta.Permitted || dMeta.Code != CodeAddressNotAllowlisted || dMeta.Lifts(net.ParseIP("169.254.169.254")) {
			t.Fatalf("metadata Evaluate = %+v, want denied and never liftable", dMeta)
		}

		// RFC 1918 is lifted ONLY when both CIDR and port match.
		lanPol := Policy{
			InForce: true,
			Allow: []Rule{
				{Host: "collector.internal"},
				{CIDR: "10.10.0.0/16", Ports: []PortRange{{Low: 8088, High: 8088}}},
			},
		}
		lanIP := net.ParseIP("10.10.1.5")
		dWrongPort := Evaluate(lanPol, Destination{Host: "collector.internal", Port: 443, Scheme: "https"}, []net.IP{lanIP})
		if dWrongPort.Permitted || dWrongPort.Code != CodeAddressNotAllowlisted {
			t.Fatalf("RFC 1918 on unapproved CIDR port = %+v, want denied", dWrongPort)
		}
		dRightPort := Evaluate(lanPol, Destination{Host: "collector.internal", Port: 8088, Scheme: "https"}, []net.IP{lanIP})
		if !dRightPort.Permitted || dRightPort.Code != CodeAllowed || !dRightPort.Lifts(lanIP) || dRightPort.Lifts(net.ParseIP("10.10.1.6")) {
			t.Fatalf("RFC 1918 on approved CIDR port = %+v, want permitted with exact lift", dRightPort)
		}

		// Host match + wrong port when CIDR also exists returns CodePortNotAllowed.
		dPortDeny := Evaluate(Policy{
			InForce: true,
			Allow: []Rule{
				{Host: "collector.internal", Ports: []PortRange{{Low: 443, High: 443}}},
				{CIDR: "198.51.100.0/24", Ports: []PortRange{{Low: 443, High: 443}}},
			},
		}, Destination{Host: "collector.internal", Port: 22, Scheme: "https"}, []net.IP{net.ParseIP("93.184.216.34")})
		if dPortDeny.Permitted || dPortDeny.Code != CodePortNotAllowed || dPortDeny.Retryable() {
			t.Fatalf("host+port mismatch with CIDR = %+v, want CodePortNotAllowed (non-retryable)", dPortDeny)
		}

		// Malformed CIDR in an unvalidated policy fails closed instead of matching.
		dBadCIDR := Evaluate(Policy{InForce: true, Allow: []Rule{{CIDR: "not-a-cidr"}}}, dest, []net.IP{net.ParseIP("93.184.216.34")})
		if dBadCIDR.Permitted || dBadCIDR.Code != CodeAddressNotAllowlisted {
			t.Fatalf("malformed CIDR Evaluate = %+v, want denied", dBadCIDR)
		}
	})

	t.Run("CoversAuthority, Retryable matrix, ParseDestination, and Resolve", func(t *testing.T) {
		pol := Policy{
			InForce: true,
			Allow: []Rule{
				{Host: "*.example.com", Ports: []PortRange{{Low: 443, High: 443}}},
				{CIDR: "93.184.216.0/24", Ports: []PortRange{{Low: 8443, High: 8443}}},
			},
		}
		if CoversAuthority(Policy{InForce: false}, Destination{Host: "api.example.com", Port: 443}) {
			t.Fatal("inactive policy must report CoversAuthority false")
		}
		if CoversAuthority(Indeterminate("x"), Destination{Host: "api.example.com", Port: 443}) {
			t.Fatal("unavailable policy must report CoversAuthority false")
		}
		if !CoversAuthority(pol, Destination{Host: "api.example.com", Port: 443}) {
			t.Fatal("matching wildcard host+port should be covered")
		}
		if CoversAuthority(pol, Destination{Host: "api.example.com", Port: 80}) {
			t.Fatal("mismatched port must not be covered")
		}
		if !CoversAuthority(pol, Destination{Host: "93.184.216.34", Port: 8443, IP: net.ParseIP("93.184.216.34")}) {
			t.Fatal("IP literal matching CIDR+port should be covered")
		}
		if CoversAuthority(pol, Destination{Host: "unrelated.org", Port: 8443}) {
			t.Fatal("hostname with only CIDR rule must not be covered")
		}

		retryCases := map[string]bool{
			CodeAllowed:               false,
			CodeNoPolicy:              false,
			CodeNotAllowlisted:        false,
			CodePortNotAllowed:        false,
			CodeAddressNotAllowlisted: false,
			CodePolicyRequired:        false,
			CodeLegacyException:       false,
			CodeReservedAddress:       false,
			CodeUnresolvable:          true,
			CodePolicyUnavailable:     true,
			CodeRolloutUnavailable:    true,
			CodeSeedIncomplete:        true,
		}
		for code, want := range retryCases {
			if got := (Decision{Code: code}).Retryable(); got != want {
				t.Errorf("Decision{Code: %q}.Retryable() = %v, want %v", code, got, want)
			}
		}

		// ParseDestination refuses credentials, bad ports, and strips path/query in String().
		if _, err := ParseDestination("https://user:pass@api.example.com/v1"); !errors.Is(err, ErrBadHost) {
			t.Fatalf("URL with userinfo err = %v, want ErrBadHost", err)
		}
		if _, err := ParseDestination("https://api.example.com:0/v1"); !errors.Is(err, ErrBadHost) {
			t.Fatalf("URL with port 0 err = %v, want ErrBadHost", err)
		}
		if _, err := ParseDestination("https://api.example.com:65536/v1"); !errors.Is(err, ErrBadHost) {
			t.Fatalf("URL with port 65536 err = %v, want ErrBadHost", err)
		}
		parsed, err := ParseDestination("HTTPS://API.EXAMPLE.COM./v1/events?token=secret")
		if err != nil {
			t.Fatalf("ParseDestination valid URL err: %v", err)
		}
		if parsed.String() != "api.example.com:443" {
			t.Fatalf("Destination.String() = %q, want api.example.com:443", parsed.String())
		}

		// Resolve short-circuits IP literals and resolves hostnames once.
		res := &covFakeResolver{ips: []net.IP{net.ParseIP("93.184.216.34")}}
		ipDest, err := ParseDestination("https://[2606:4700:4700::1111]:8443/x")
		if err != nil {
			t.Fatalf("ParseDestination IPv6 err: %v", err)
		}
		gotIPs, err := Resolve(context.Background(), res, ipDest)
		if err != nil || len(gotIPs) != 1 || res.calls != 0 {
			t.Fatalf("Resolve IP literal = (%v, %v, calls=%d), want 1 IP and 0 resolver calls", gotIPs, err, res.calls)
		}
		gotHostIPs, err := Resolve(context.Background(), res, parsed)
		if err != nil || len(gotHostIPs) != 1 || res.calls != 1 || res.hosts[0] != "api.example.com" {
			t.Fatalf("Resolve host = (%v, %v, calls=%d, hosts=%v)", gotHostIPs, err, res.calls, res.hosts)
		}
	})
}
