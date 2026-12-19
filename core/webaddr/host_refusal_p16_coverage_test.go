// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package webaddr

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func TestKindStringAndParseHostP16(t *testing.T) {
	t.Parallel()

	if KindNone.String() != "none" || KindDomain.String() != "domain" || KindIPv4.String() != "ipv4" || KindIPv6.String() != "ipv6" || Kind(99).String() != "none" {
		t.Fatalf("unexpected Kind.String() outputs")
	}

	cases := []struct {
		name     string
		in       string
		wantHost string
		wantKind Kind
		wantCode Code
	}{
		{name: "empty", in: "", wantCode: CodeNoHost},
		{name: "unclosed ipv6", in: "[::1", wantCode: CodeHostNotAName},
		{name: "ipv6 zone id", in: "[fe80::1%eth0]", wantCode: CodeHostZoneIdentifier},
		{name: "invalid ipv6", in: "[not-an-ip]", wantCode: CodeHostNotAnAddress},
		{name: "ipv6 loopback", in: "[0:0:0:0:0:0:0:1]", wantHost: "::1", wantKind: KindIPv6},
		{name: "ipv4-mapped ipv6", in: "[::ffff:127.0.0.1]", wantHost: "::ffff:7f00:1", wantKind: KindIPv6},
		{name: "control byte", in: "bad\x07host", wantCode: CodeControlCharacter},
		{name: "forbidden char", in: "bad/host", wantCode: CodeHostNotAName},
		{name: "empty punycode label", in: "xn--.example.com", wantCode: CodeHostNotAName},
		{name: "browser allows underscore domain", in: "my_host.example.com", wantHost: "my_host.example.com", wantKind: KindDomain},
		{name: "ipv4 hex shorthand", in: "0x7f.1", wantHost: "127.0.0.1", wantKind: KindIPv4},
		{name: "ipv4 octal", in: "0177.0.0.01", wantHost: "127.0.0.1", wantKind: KindIPv4},
		{name: "ipv4 out of range", in: "256.1.1.1", wantCode: CodeHostNotAnAddress},
		{name: "ipv4 overflow hex", in: "0xffffffffffffffffffff", wantCode: CodeHostNotAnAddress},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			host, kind, code := ParseHost(tc.in)
			if host != tc.wantHost || kind != tc.wantKind || code != tc.wantCode {
				t.Fatalf("ParseHost(%q) = (%q, %v, %v), want (%q, %v, %v)", tc.in, host, kind, code, tc.wantHost, tc.wantKind, tc.wantCode)
			}
		})
	}
}

func TestParseIPv4NumberAndSerializeIPv6P16(t *testing.T) {
	t.Parallel()

	numCases := []struct {
		in           string
		wantVal      uint64
		wantIsNum    bool
		wantOverflow bool
	}{
		{in: "", wantIsNum: false},
		{in: "0", wantVal: 0, wantIsNum: true},
		{in: "0x", wantVal: 0, wantIsNum: true},
		{in: "0x1f", wantVal: 31, wantIsNum: true},
		{in: "0XFF", wantVal: 255, wantIsNum: true},
		{in: "077", wantVal: 63, wantIsNum: true},
		{in: "08", wantIsNum: false},
		{in: "0xZZ", wantIsNum: false},
		{in: "99999999999999999999999999", wantIsNum: true, wantOverflow: true},
		{in: "0xffffffffffffffffffffZZ", wantIsNum: false},
	}
	for _, tc := range numCases {
		val, isNum, ov := parseIPv4Number(tc.in)
		if isNum != tc.wantIsNum || ov != tc.wantOverflow || (!ov && val != tc.wantVal) {
			t.Fatalf("parseIPv4Number(%q) = (%d, %v, %v), want (%d, %v, %v)", tc.in, val, isNum, ov, tc.wantVal, tc.wantIsNum, tc.wantOverflow)
		}
	}

	// Single zero piece is NOT compressed to ::.
	addr := netip.MustParseAddr("2001:db8:0:1:2:3:4:5")
	if got := serializeIPv6(addr.As16()); got != "2001:db8:0:1:2:3:4:5" {
		t.Fatalf("serializeIPv6 single zero = %q", got)
	}
	// Tie-breaker compresses leftmost longest run.
	tie := netip.MustParseAddr("1:0:0:2:0:0:3:4")
	if got := serializeIPv6(tie.As16()); got != "1::2:0:0:3:4" {
		t.Fatalf("serializeIPv6 tie = %q, want 1::2:0:0:3:4", got)
	}
}

func TestIsRelyingPartyDomainAndSeparatorsP16(t *testing.T) {
	t.Parallel()

	rpCases := []struct {
		host string
		want bool
	}{
		{host: "", want: false},
		{host: ".", want: false},
		{host: "panel.example.com", want: true},
		{host: "panel.example.com.", want: true},
		{host: "panel.example.com..", want: false},
		{host: "localhost", want: true},
		{host: "my_host.example.com", want: false},
		{host: "singlelabel", want: false},
	}
	for _, tc := range rpCases {
		if got := IsRelyingPartyDomain(tc.host); got != tc.want {
			t.Fatalf("IsRelyingPartyDomain(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}

	if got := normalizeSeparators("a\u3002b\uff0ec\uff61d"); got != "a.b.c.d" {
		t.Fatalf("normalizeSeparators = %q, want a.b.c.d", got)
	}
	labels := splitDomainLabels("a\u3002b\uff0ec\uff61d")
	if len(labels) != 4 || labels[0] != "a" || labels[3] != "d" {
		t.Fatalf("splitDomainLabels = %v", labels)
	}
}

func TestRefusalNeverEchoesSecretAndCoversAllCodesP16(t *testing.T) {
	t.Parallel()

	codes := []Code{
		CodeControlCharacter,
		CodeNotAURL,
		CodeNoScheme,
		CodeUnsupportedScheme,
		CodeUserInfoPresent,
		CodePathPresent,
		CodeQueryPresent,
		CodeFragmentPresent,
		CodeNoHost,
		CodePortOutOfRange,
		CodeHostZoneIdentifier,
		CodeHostNotAnAddress,
		CodeHostNotAName,
		Code(255),
	}
	for _, c := range codes {
		r := refuse("", c)
		msg := r.Error()
		if !strings.HasPrefix(msg, "the console address ") || !strings.Contains(msg, unshownNotice) {
			t.Fatalf("Refusal(%d).Error() = %q", c, msg)
		}
	}

	secret := "top-" + "secret-token-xyz"
	badInputs := []struct {
		raw  string
		want Code
	}{
		{raw: "https://example.com/" + secret, want: CodePathPresent},
		{raw: "https://user:" + secret + "@example.com", want: CodeUserInfoPresent},
		{raw: "https://example.com?k=" + secret, want: CodeQueryPresent},
		{raw: "https://example.com#" + secret, want: CodeFragmentPresent},
		{raw: "ftp://example.com", want: CodeUnsupportedScheme},
		{raw: "example.com:8443", want: CodeNoScheme},
		{raw: "https://example.com:0", want: CodePortOutOfRange},
		{raw: "https://example.com:65536", want: CodePortOutOfRange},
		{raw: "https://example.com:abc", want: CodeNotAURL},
		{raw: "https://:8443", want: CodeNoHost},
	}
	for _, tc := range badInputs {
		_, err := Parse("--public-url", tc.raw)
		var ref *Refusal
		if !errors.As(err, &ref) {
			t.Fatalf("Parse(%q) expected *Refusal, got %v", tc.raw, err)
		}
		if ref.Code != tc.want {
			t.Fatalf("Parse(%q) code = %v, want %v", tc.raw, ref.Code, tc.want)
		}
		if strings.Contains(ref.Error(), secret) {
			t.Fatalf("Refusal echoed secret value: %q", ref.Error())
		}
	}
}

func TestAddressMethodsAndFromListenP16(t *testing.T) {
	t.Parallel()

	zero, err := Parse("--public-url", "   ")
	if err != nil || !zero.IsZero() || zero.IsIP() || zero.IsLoopback() || zero.CanBeRelyingParty() {
		t.Fatalf("unexpected zero Address: (%+v, %v)", zero, err)
	}

	addr, err := Parse("--public-url", "HTTPS://Panel.Example.COM:0443/")
	if err != nil {
		t.Fatalf("Parse valid https failed: %v", err)
	}
	if addr.Origin != "https://panel.example.com" || addr.Port != "" || addr.PortNumber() != 443 || !addr.PotentiallyTrustworthy() || !addr.CanBeRelyingParty() {
		t.Fatalf("unexpected parsed Address: %+v", addr)
	}

	with8443 := addr.WithPort(8443)
	if with8443.Origin != "https://panel.example.com:8443" || with8443.PortNumber() != 8443 {
		t.Fatalf("WithPort(8443) = %+v", with8443)
	}
	backToDefault := with8443.WithPort(443)
	if backToDefault.Port != "" || backToDefault.Origin != "https://panel.example.com" {
		t.Fatalf("WithPort(443) = %+v", backToDefault)
	}

	// WithHost ignores invalid host and updates valid host.
	unchanged := with8443.WithHost("bad/host")
	if unchanged != with8443 {
		t.Fatalf("WithHost(invalid) modified address: %+v", unchanged)
	}
	local := with8443.WithHost("sub.localhost.")
	if !local.IsLoopback() || local.Origin != "https://sub.localhost.:8443" {
		t.Fatalf("WithHost(sub.localhost.) = %+v", local)
	}

	// FromListen wildcard and specific binds.
	wAddr, wildcard := FromListen(":8443", "https")
	if !wildcard || wAddr.Origin != "https://localhost:8443" {
		t.Fatalf("FromListen(:8443) = (%+v, %v)", wAddr, wildcard)
	}
	wAddr0, wildcard0 := FromListen("0.0.0.0:80", "http")
	if !wildcard0 || wAddr0.Origin != "http://localhost" {
		t.Fatalf("FromListen(0.0.0.0:80) = (%+v, %v)", wAddr0, wildcard0)
	}
	v6Addr, wildcard6 := FromListen("[::1]:9000", "http")
	if wildcard6 || v6Addr.Origin != "http://[::1]:9000" || !v6Addr.IsLoopback() {
		t.Fatalf("FromListen([::1]:9000) = (%+v, %v)", v6Addr, wildcard6)
	}
	rawFallback, wFallback := FromListen("[unclosed", "https")
	if wFallback || rawFallback.Origin != "https://[unclosed" {
		t.Fatalf("FromListen(malformed) = (%+v, %v)", rawFallback, wFallback)
	}
}
