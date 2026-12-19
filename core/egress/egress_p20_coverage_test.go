// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"
	"time"
)

type p20Dialer struct {
	dialed []string
	failOn map[string]error
}

func (d *p20Dialer) DialContext(_ context.Context, _, address string) (net.Conn, error) {
	d.dialed = append(d.dialed, address)
	if err := d.failOn[address]; err != nil {
		return nil, err
	}
	c1, c2 := net.Pipe()
	_ = c2.Close()
	return c1, nil
}

type p20Resolver struct {
	ips []net.IP
	err error
}

func (r p20Resolver) LookupIP(context.Context, string) ([]net.IP, error) {
	return r.ips, r.err
}

func TestCanonicalHostAndParseDestinationP20(t *testing.T) {
	t.Parallel()

	goodHosts := []struct {
		in   string
		want string
	}{
		{in: "API.Example.COM.", want: "api.example.com"},
		{in: "  example.org  ", want: "example.org"},
		{in: "[0:0:0:0:0:0:0:1]", want: "::1"},
		{in: "2001:0db8:0000:0000:0000:0000:0000:0001", want: "2001:db8::1"},
		{in: "93.184.216.34", want: "93.184.216.34"},
	}
	for _, tc := range goodHosts {
		got, err := CanonicalHost(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("CanonicalHost(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}

	for _, bad := range []string{"", "   ", ".", "example.com\r", "example.com\n", "a b.com", "127.000.000.001", "2130706433", "example.123"} {
		if _, err := CanonicalHost(bad); !errors.Is(err, ErrBadHost) {
			t.Fatalf("CanonicalHost(%q) err = %v, want ErrBadHost", bad, err)
		}
	}

	d1, err := ParseDestination("https://API.Example.COM./v1/events?secret=1")
	if err != nil || d1.Host != "api.example.com" || d1.Port != 443 || d1.Scheme != "https" || d1.String() != "api.example.com:443" {
		t.Fatalf("ParseDestination(https) = (%+v, %v)", d1, err)
	}
	d2, err := ParseDestination("http://[2001:db8::1]:8080/hook")
	if err != nil || d2.Port != 8080 || d2.IP == nil || d2.String() != "[2001:db8::1]:8080" {
		t.Fatalf("ParseDestination(http ipv6) = (%+v, %v)", d2, err)
	}

	for _, badURL := range []string{
		"https://user:pass@example.com/",
		"ftp://example.com:21/",
		"https://example.com:0/",
		"https://example.com:70000/",
	} {
		if _, err := ParseDestination(badURL); !errors.Is(err, ErrBadHost) {
			t.Fatalf("ParseDestination(%q) err = %v, want ErrBadHost", badURL, err)
		}
	}
}

func TestPolicyValidateAndEvaluateP20(t *testing.T) {
	t.Parallel()

	invalidPolicies := []Policy{
		{InForce: true, Allow: []Rule{{Host: "example.com", CIDR: "10.0.0.0/8"}}},
		{InForce: true, Allow: []Rule{{}}},
		{InForce: true, Allow: []Rule{{Host: "*.10.0.0.1"}}},
		{InForce: true, Allow: []Rule{{CIDR: "not-a-cidr"}}},
		{InForce: true, Allow: []Rule{{Host: "example.com", Ports: []PortRange{{Low: 0, High: 80}}}}},
		{InForce: true, Allow: []Rule{{Host: "example.com", Ports: []PortRange{{Low: 443, High: 80}}}}},
	}
	for i := range invalidPolicies {
		if err := invalidPolicies[i].Validate(); err == nil {
			t.Fatalf("invalidPolicies[%d].Validate() succeeded, want error", i)
		}
	}

	p := Policy{
		InForce: true,
		Ref:     "pol-p20",
		Allow: []Rule{
			{Host: "*.Example.COM.", Ports: []PortRange{{Low: 443, High: 443}}},
			{Host: "siem.internal", Ports: []PortRange{{Low: 8443, High: 8443}}},
			{CIDR: " 10.20.0.0/16 ", Ports: []PortRange{{Low: 8443, High: 8443}}},
		},
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("p.Validate() = %v", err)
	}
	if p.Allow[0].Host != "*.example.com" || !p.Allow[2].reachesReserved {
		t.Fatalf("p.Validate() did not canonicalize/mark rules: %+v", p.Allow)
	}

	// Indeterminate policy
	ind := Evaluate(Indeterminate("store-down"), Destination{Host: "a.example.com", Port: 443}, []net.IP{net.ParseIP("93.184.216.34")})
	if ind.Permitted || ind.Code != CodePolicyUnavailable || !ind.Retryable() {
		t.Fatalf("Evaluate(Indeterminate) = %+v", ind)
	}

	// No policy in force
	noPol := Evaluate(Policy{InForce: false}, Destination{Host: "any.invalid", Port: 443}, []net.IP{net.ParseIP("93.184.216.34")})
	if !noPol.Permitted || noPol.Code != CodeNoPolicy {
		t.Fatalf("Evaluate(!InForce) = %+v", noPol)
	}

	// Unresolvable
	unres := Evaluate(p, Destination{Host: "a.example.com", Port: 443}, nil)
	if unres.Permitted || unres.Code != CodeUnresolvable || !unres.Retryable() {
		t.Fatalf("Evaluate(nil ips) = %+v", unres)
	}

	// Wildcard covers subdomain on 443, refuses apex and wrong port
	pubIP := net.ParseIP("93.184.216.34")
	okSub := Evaluate(p, Destination{Host: "sub.example.com", Port: 443}, []net.IP{pubIP})
	if !okSub.Permitted || okSub.Code != CodeAllowed {
		t.Fatalf("Evaluate(sub.example.com:443) = %+v", okSub)
	}
	wrongPort := Evaluate(p, Destination{Host: "sub.example.com", Port: 80}, []net.IP{pubIP})
	if wrongPort.Permitted || wrongPort.Code != CodePortNotAllowed || wrongPort.Retryable() {
		t.Fatalf("Evaluate(sub.example.com:80) = %+v", wrongPort)
	}
	apex := Evaluate(p, Destination{Host: "example.com", Port: 443}, []net.IP{pubIP})
	if apex.Permitted || apex.Code != CodeAddressNotAllowlisted {
		t.Fatalf("Evaluate(apex) = %+v", apex)
	}

	// Host rule + CIDR rule authorizing RFC 1918 lifts reserved floor
	lanIP := net.ParseIP("10.20.1.5")
	liftedDec := Evaluate(p, Destination{Host: "siem.internal", Port: 8443}, []net.IP{lanIP})
	if !liftedDec.Permitted || !liftedDec.Lifts(lanIP) || liftedDec.Lifts(net.ParseIP("169.254.169.254")) {
		t.Fatalf("Evaluate(siem.internal -> 10.20.1.5) = %+v", liftedDec)
	}

	// Host rule resolving to unauthorized link-local metadata IP is refused
	metaDec := Evaluate(p, Destination{Host: "siem.internal", Port: 8443}, []net.IP{net.ParseIP("169.254.169.254")})
	if metaDec.Permitted || metaDec.Code != CodeAddressNotAllowlisted {
		t.Fatalf("Evaluate(metadata IP) = %+v", metaDec)
	}

	// CoversAuthority reporting predicate
	if !CoversAuthority(p, Destination{Host: "a.example.com", Port: 443}) {
		t.Fatal("CoversAuthority(wildcard) should be true")
	}
	if CoversAuthority(p, Destination{Host: "example.com", Port: 443}) {
		t.Fatal("CoversAuthority(apex) should be false")
	}
	if !CoversAuthority(p, Destination{Host: "10.20.1.5", Port: 8443, IP: lanIP}) {
		t.Fatal("CoversAuthority(IP in CIDR) should be true")
	}
	if CoversAuthority(Indeterminate("down"), Destination{Host: "a.example.com", Port: 443}) {
		t.Fatal("CoversAuthority(Indeterminate) should be false")
	}
}

func TestReservedAddressAndNetworkCoversReservedP20(t *testing.T) {
	t.Parallel()

	for _, s := range []string{"127.0.0.1", "10.0.0.1", "::ffff:10.0.0.1", "100.64.0.1", "169.254.169.254", "64:ff9b::1", "2001:db8::1"} {
		if !ReservedAddress(net.ParseIP(s)) {
			t.Fatalf("ReservedAddress(%s) = false, want true", s)
		}
	}
	if ReservedAddress(net.ParseIP("93.184.216.34")) {
		t.Fatal("ReservedAddress(93.184.216.34) = true, want false")
	}

	_, supernet, _ := net.ParseCIDR("172.0.0.0/8")
	if !NetworkCoversReserved(supernet) {
		t.Fatal("NetworkCoversReserved(172.0.0.0/8) = false, want true")
	}
	_, pubNet, _ := net.ParseCIDR("93.184.216.0/24")
	if NetworkCoversReserved(pubNet) {
		t.Fatal("NetworkCoversReserved(93.184.216.0/24) = true, want false")
	}
}

func TestPinAndReservedAuthorizationAndResolveP20(t *testing.T) {
	t.Parallel()

	lanIP := net.ParseIP("10.20.1.5")
	ctx := WithReservedAuthorization(context.Background(), []net.IP{lanIP})
	if !ReservedAuthorizedFor(ctx, "10.20.1.5:8443") {
		t.Fatal("ReservedAuthorizedFor(authorized IP) should be true")
	}
	if ReservedAuthorizedFor(ctx, "10.20.1.6:8443") || ReservedAuthorizedFor(ctx, "badaddr") {
		t.Fatal("ReservedAuthorizedFor should reject non-matching or bad addr")
	}
	cleared := WithReservedAuthorization(ctx, nil)
	if ReservedAuthorizedFor(cleared, "10.20.1.5:8443") {
		t.Fatal("WithReservedAuthorization(nil) must clear inherited authorization")
	}

	// Empty pin attaches nothing
	if PinOf(WithPin(context.Background(), nil)) != nil {
		t.Fatal("WithPin(nil) should attach nothing")
	}

	// DialPinned without pin passes through
	d := &p20Dialer{}
	conn, err := DialPinned(context.Background(), d, "tcp", "example.com:443")
	if err != nil {
		t.Fatalf("DialPinned(unpinned) = %v", err)
	}
	_ = conn.Close()
	if !slices.Equal(d.dialed, []string{"example.com:443"}) {
		t.Fatalf("unpinned dialed = %v", d.dialed)
	}

	// DialPinned with IP literal off-pin fails with ErrOffPin
	ip1 := net.ParseIP("93.184.216.34")
	ip2 := net.ParseIP("93.184.216.35")
	pinnedCtx := WithPin(context.Background(), []net.IP{ip1, ip2})
	if _, err := DialPinned(pinnedCtx, &p20Dialer{}, "tcp", "1.2.3.4:443"); !errors.Is(err, ErrOffPin) {
		t.Fatalf("DialPinned(off-pin IP) err = %v, want ErrOffPin", err)
	}
	if _, err := DialPinned(pinnedCtx, &p20Dialer{}, "tcp", "no-port"); !errors.Is(err, ErrOffPin) {
		t.Fatalf("DialPinned(unparseable) err = %v, want ErrOffPin", err)
	}

	// DialPinned with hostname falls back to second pinned IP when first fails
	d2 := &p20Dialer{failOn: map[string]error{"93.184.216.34:443": errors.New("refused")}}
	dlCtx, cancel := context.WithTimeout(pinnedCtx, 5*time.Second)
	defer cancel()
	conn2, err := DialPinned(dlCtx, d2, "tcp", "example.com:443")
	if err != nil {
		t.Fatalf("DialPinned(fallback) = %v", err)
	}
	_ = conn2.Close()
	if !slices.Equal(d2.dialed, []string{"93.184.216.34:443", "93.184.216.35:443"}) {
		t.Fatalf("fallback dialed = %v", d2.dialed)
	}

	// Resolve with IP literal skips resolver
	ips, err := Resolve(context.Background(), p20Resolver{err: errors.New("must not call")}, Destination{Host: "93.184.216.34", IP: ip1})
	if err != nil || len(ips) != 1 || !ips[0].Equal(ip1) {
		t.Fatalf("Resolve(IP literal) = (%v, %v)", ips, err)
	}
	ips2, err := Resolve(context.Background(), p20Resolver{ips: []net.IP{ip2}}, Destination{Host: "example.com"})
	if err != nil || len(ips2) != 1 || !ips2[0].Equal(ip2) {
		t.Fatalf("Resolve(hostname) = (%v, %v)", ips2, err)
	}
}
