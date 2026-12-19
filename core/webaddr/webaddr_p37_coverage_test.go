// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package webaddr

import (
	"errors"
	"strings"
	"testing"
)

func TestKindStringAndRefusalErrorP37(t *testing.T) {
	kindCases := []struct {
		kind Kind
		want string
	}{
		{KindNone, "none"},
		{KindDomain, "domain"},
		{KindIPv4, "ipv4"},
		{KindIPv6, "ipv6"},
		{Kind(99), "none"},
	}
	for _, tc := range kindCases {
		if got := tc.kind.String(); got != tc.want {
			t.Errorf("Kind(%d).String() = %q, want %q", tc.kind, got, tc.want)
		}
	}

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
		r := &Refusal{Field: "--public-url", Code: c}
		msg := r.Error()
		if !strings.HasPrefix(msg, "--public-url ") {
			t.Errorf("Code(%d) Error() = %q, want field prefix", c, msg)
		}
		if !strings.Contains(msg, unshownNotice) {
			t.Errorf("Code(%d) Error() missing unshownNotice: %q", c, msg)
		}
	}

	emptyField := (&Refusal{Code: CodeNoHost}).Error()
	if !strings.HasPrefix(emptyField, "the console address ") {
		t.Errorf("empty Field Error() = %q, want default subject", emptyField)
	}
}

func TestParseHostNumericAndIPv6EdgeCasesP37(t *testing.T) {
	validCases := []struct {
		in       string
		wantHost string
		wantKind Kind
	}{
		{"example.com", "example.com", KindDomain},
		{"panel.example.com.", "panel.example.com.", KindDomain},
		{"my_host.example.com", "my_host.example.com", KindDomain},
		{"127.0.0.1", "127.0.0.1", KindIPv4},
		{"0x7f.1", "127.0.0.1", KindIPv4},
		{"0177.0.0.1", "127.0.0.1", KindIPv4},
		{"[::1]", "::1", KindIPv6},
		{"[::ffff:127.0.0.1]", "::ffff:7f00:1", KindIPv6},
		{"[2001:0db8:0000:0000:0000:0000:0000:0001]", "2001:db8::1", KindIPv6},
	}
	for _, tc := range validCases {
		host, kind, code := ParseHost(tc.in)
		if code != 0 || host != tc.wantHost || kind != tc.wantKind {
			t.Errorf("ParseHost(%q) = (%q, %v, %d), want (%q, %v, 0)", tc.in, host, kind, code, tc.wantHost, tc.wantKind)
		}
	}

	invalidCases := []struct {
		in       string
		wantCode Code
	}{
		{"", CodeNoHost},
		{"[::1", CodeHostNotAName},
		{"[fe80::1%eth0]", CodeHostZoneIdentifier},
		{"[not-ipv6]", CodeHostNotAnAddress},
		{"bad host", CodeControlCharacter},
		{"host/path", CodeHostNotAName},
		{"256.1.1.1", CodeHostNotAnAddress},
		{"0xffffffffffffffffffff", CodeHostNotAnAddress},
		{"1.2.3.4.5", CodeHostNotAnAddress},
		{"panel.xn--", CodeHostNotAName},
	}
	for _, tc := range invalidCases {
		_, kind, code := ParseHost(tc.in)
		if code != tc.wantCode || kind != KindNone {
			t.Errorf("ParseHost(%q) = (_, %v, %d), want (KindNone, %d)", tc.in, kind, code, tc.wantCode)
		}
	}
}

func TestParseRefusalClassesAndNoEchoP37(t *testing.T) {
	if addr, err := Parse("OLIVARES_PUBLIC_URL", "  \t\n "); err != nil || !addr.IsZero() {
		t.Fatalf("Parse blank = (%+v, %v), want zero Address and nil error", addr, err)
	}

	secret := "super-" + "secret-token-value"
	refusalCases := []struct {
		raw      string
		wantCode Code
	}{
		{"https://host " + secret + ".example.com", CodeControlCharacter},
		{"panel.example.com:8443", CodeNoScheme},
		{"ftp://" + secret + ".example.com", CodeUnsupportedScheme},
		{"https://user:" + secret + "@example.com", CodeUserInfoPresent},
		{"https://example.com/" + secret, CodePathPresent},
		{"https://example.com?" + secret, CodeQueryPresent},
		{"https://example.com#" + secret, CodeFragmentPresent},
		{"https://:8443", CodeNoHost},
		{"https://example.com:0", CodePortOutOfRange},
		{"https://example.com:65536", CodePortOutOfRange},
		{"https://example.com:abc", CodeNotAURL},
		{"https://[fe80::1%25eth0]:8443", CodeHostZoneIdentifier},
		{"https://256.0.0.1:8443", CodeHostNotAnAddress},
		{"https://[::1:8443", CodeNotAURL},
		{"https://xn--.example", CodeHostNotAName},
	}
	for _, tc := range refusalCases {
		_, err := Parse("OLIVARES_PUBLIC_URL", tc.raw)
		if err == nil {
			t.Errorf("Parse(%q) succeeded, want Refusal code %d", tc.raw, tc.wantCode)
			continue
		}
		var ref *Refusal
		if !errors.As(err, &ref) {
			t.Errorf("Parse(%q) error type = %T, want *Refusal", tc.raw, err)
			continue
		}
		if ref.Code != tc.wantCode {
			t.Errorf("Parse(%q) refusal code = %d, want %d", tc.raw, ref.Code, tc.wantCode)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("Parse(%q) echoed secret in error message: %q", tc.raw, err.Error())
		}
	}

	// Default ports and leading zeros are normalized away, and root "/" is accepted.
	addr, err := Parse("OLIVARES_PUBLIC_URL", "HTTPS://Panel.Example.COM:0443/")
	if err != nil {
		t.Fatalf("Parse valid URL failed: %v", err)
	}
	if addr.Origin != "https://panel.example.com" || addr.Port != "" || addr.PortNumber() != 443 {
		t.Errorf("normalized addr = %+v (PortNumber=%d)", addr, addr.PortNumber())
	}
}

func TestAddressPredicatesAndModifiersP37(t *testing.T) {
	httpLocal, err := Parse("f", "http://sub.localhost:8080")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if !httpLocal.IsLoopback() || !httpLocal.PotentiallyTrustworthy() || httpLocal.IsIP() {
		t.Errorf("sub.localhost predicates unexpected: %+v", httpLocal)
	}
	if !httpLocal.CanBeRelyingParty() {
		t.Errorf("sub.localhost should be a valid relying party")
	}

	// WithPort strips scheme default and formats explicit ports.
	on80 := httpLocal.WithPort(80)
	if on80.Port != "" || on80.Origin != "http://sub.localhost" || on80.PortNumber() != 80 {
		t.Errorf("WithPort(80) = %+v", on80)
	}
	on9090 := on80.WithPort(9090)
	if on9090.Port != "9090" || on9090.Origin != "http://sub.localhost:9090" || on9090.PortNumber() != 9090 {
		t.Errorf("WithPort(9090) = %+v", on9090)
	}

	// WithHost updates host/kind/origin on valid host and leaves unchanged on invalid host.
	onIPv6 := on9090.WithHost("[::1]")
	if onIPv6.Kind != KindIPv6 || onIPv6.Origin != "http://[::1]:9090" || !onIPv6.IsIP() || !onIPv6.IsLoopback() {
		t.Errorf("WithHost([::1]) = %+v", onIPv6)
	}
	if onIPv6.CanBeRelyingParty() {
		t.Errorf("IPv6 literal must not be a relying party")
	}
	unchanged := onIPv6.WithHost("bad host")
	if unchanged != onIPv6 {
		t.Errorf("WithHost(invalid) mutated address: got %+v, want %+v", unchanged, onIPv6)
	}

	// IsRelyingPartyDomain strict rejections.
	for _, bad := range []string{"", ".", "example..", "panel.example.com..", "my_host.example.com", "intranet"} {
		if IsRelyingPartyDomain(bad) {
			t.Errorf("IsRelyingPartyDomain(%q) = true, want false", bad)
		}
	}
	for _, good := range []string{"localhost", "localhost.", "panel.example.com", "panel.example.com."} {
		if !IsRelyingPartyDomain(good) {
			t.Errorf("IsRelyingPartyDomain(%q) = false, want true", good)
		}
	}
}

func TestFromListenWildcardsAndFallbacksP37(t *testing.T) {
	cases := []struct {
		listen       string
		scheme       string
		wantOrigin   string
		wantWildcard bool
	}{
		{":8443", "https", "https://localhost:8443", true},
		{"0.0.0.0:443", "https", "https://localhost", true},
		{"[::]:80", "http", "http://localhost", true},
		{"[::1]:8443", "https", "https://[::1]:8443", false},
		{"127.0.0.1:8080", "http", "http://127.0.0.1:8080", false},
		{"[::1", "https", "https://[::1", false},
		{"bad host:8443", "https", "https://bad host:8443", false},
	}
	for _, tc := range cases {
		addr, wildcard := FromListen(tc.listen, tc.scheme)
		if addr.Origin != tc.wantOrigin || wildcard != tc.wantWildcard {
			t.Errorf("FromListen(%q, %q) = (%q, %v), want (%q, %v)",
				tc.listen, tc.scheme, addr.Origin, wildcard, tc.wantOrigin, tc.wantWildcard)
		}
	}
}
