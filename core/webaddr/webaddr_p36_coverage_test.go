// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package webaddr

import (
	"errors"
	"strings"
	"testing"
)

func TestAddressPredicatesAndMutatorsP36(t *testing.T) {
	var zero Address
	if !zero.IsZero() || zero.IsIP() || zero.IsLoopback() || zero.PotentiallyTrustworthy() || zero.CanBeRelyingParty() {
		t.Fatalf("zero Address predicates unexpected: %+v", zero)
	}

	a, err := Parse("--public-url", "https://panel.example.com:8443")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.PortNumber() != 8443 {
		t.Fatalf("PortNumber() = %d, want 8443", a.PortNumber())
	}

	// Switching to default port 443 clears Port and omits :443 from Origin.
	def := a.WithPort(443)
	if def.Port != "" || def.PortNumber() != 443 || def.Origin != "https://panel.example.com" {
		t.Fatalf("WithPort(443) = %+v", def)
	}

	// WithHost updates Host, Kind, and Origin (bracketing IPv6); invalid host is a no-op.
	v6 := a.WithHost("[::1]")
	if v6.Kind != KindIPv6 || v6.Host != "::1" || v6.Origin != "https://[::1]:8443" || !v6.IsIP() || !v6.IsLoopback() {
		t.Fatalf("WithHost([::1]) = %+v", v6)
	}
	unchanged := a.WithHost("bad host")
	if unchanged != a {
		t.Fatalf("WithHost(invalid) altered address: got %+v, want %+v", unchanged, a)
	}

	httpAddr, err := Parse("--public-url", "http://localhost:8080")
	if err != nil {
		t.Fatalf("Parse(http): %v", err)
	}
	if httpDef := httpAddr.WithPort(80); httpDef.Port != "" || httpDef.PortNumber() != 80 || httpDef.Origin != "http://localhost" {
		t.Fatalf("WithPort(80) = %+v", httpDef)
	}
}

func TestRefusalErrorNeverEchoesValueAndCoversAllCodesP36(t *testing.T) {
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
		named := refuse("--public-url", c).Error()
		if !strings.HasPrefix(named, "--public-url ") || !strings.Contains(named, unshownNotice) {
			t.Errorf("Refusal(code=%d) = %q, missing field prefix or unshownNotice", c, named)
		}
		fallback := refuse("", c).Error()
		if !strings.HasPrefix(fallback, "the console address ") {
			t.Errorf("Refusal(empty field, code=%d) = %q, want default field", c, fallback)
		}
	}

	const secret = "s3cr3t-tok3n-p36"
	for _, raw := range []string{
		"https://user:" + secret + "@panel.example.com",
		"https://panel.example.com/" + secret,
		"https://panel.example.com?token=" + secret,
		"https://panel.example.com#" + secret,
		"https://bad " + secret + ".example",
	} {
		_, err := Parse("OLIVARES_PUBLIC_URL", raw)
		if err == nil {
			t.Fatalf("Parse(%q) succeeded, want Refusal", raw)
		}
		var ref *Refusal
		if !errors.As(err, &ref) {
			t.Fatalf("Parse(%q) err type = %T, want *Refusal", raw, err)
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("Refusal leaked secret %q in %q", secret, err.Error())
		}
	}
}

func TestFromListenWildcardsAndFallbackP36(t *testing.T) {
	a1, w1 := FromListen(":8443", "https")
	if !w1 || a1.Host != "localhost" || a1.Origin != "https://localhost:8443" {
		t.Fatalf("FromListen(:8443) = (%+v, %v)", a1, w1)
	}

	a2, w2 := FromListen("0.0.0.0:443", "https")
	if !w2 || a2.Port != "" || a2.Origin != "https://localhost" {
		t.Fatalf("FromListen(0.0.0.0:443) = (%+v, %v)", a2, w2)
	}

	a3, w3 := FromListen("[::]:80", "http")
	if !w3 || a3.Port != "" || a3.Origin != "http://localhost" {
		t.Fatalf("FromListen([::]:80) = (%+v, %v)", a3, w3)
	}

	a4, w4 := FromListen("127.0.0.1:8080", "http")
	if w4 || a4.Kind != KindIPv4 || !a4.IsLoopback() || !a4.PotentiallyTrustworthy() {
		t.Fatalf("FromListen(127.0.0.1:8080) = (%+v, %v)", a4, w4)
	}

	// Unparseable listen value never fails and preserves the raw origin string.
	bad, wBad := FromListen("[unclosed", "https")
	if wBad || bad.Origin != "https://[unclosed" || bad.Scheme != "https" {
		t.Fatalf("FromListen([unclosed) = (%+v, %v)", bad, wBad)
	}
}

func TestKindStringAndLoopbackRelyingPartyRulesP36(t *testing.T) {
	if KindNone.String() != "none" || KindDomain.String() != "domain" || KindIPv4.String() != "ipv4" || KindIPv6.String() != "ipv6" || Kind(99).String() != "none" {
		t.Fatal("Kind.String() returned unexpected value")
	}

	loopbackCases := []struct {
		raw  string
		want bool
	}{
		{"http://127.0.0.1:8080", true},
		{"http://127.0.0.2:8080", true},
		{"http://[::1]:8080", true},
		{"http://localhost:8080", true},
		{"http://localhost.:8080", true},
		{"http://app.localhost:8080", true},
		{"http://app.localhost.:8080", true},
		{"http://notlocalhost:8080", false},
		{"http://192.168.1.10:8080", false},
		{"http://panel.example.com:8080", false},
	}
	for _, tc := range loopbackCases {
		addr, err := Parse("--public-url", tc.raw)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.raw, err)
		}
		if addr.IsLoopback() != tc.want {
			t.Errorf("%q IsLoopback() = %v, want %v", tc.raw, addr.IsLoopback(), tc.want)
		}
		if addr.PotentiallyTrustworthy() != tc.want {
			t.Errorf("%q PotentiallyTrustworthy() = %v, want %v", tc.raw, addr.PotentiallyTrustworthy(), tc.want)
		}
	}

	rpCases := []struct {
		host string
		want bool
	}{
		{"panel.example.com", true},
		{"panel.example.com.", true},
		{"localhost", true},
		{"", false},
		{".", false},
		{"panel.example.com..", false},
		{"my_host.example.com", false},
		{"singlelabel", false},
		{"127.0.0.1", false},
	}
	for _, tc := range rpCases {
		if got := IsRelyingPartyDomain(tc.host); got != tc.want {
			t.Errorf("IsRelyingPartyDomain(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

func TestParseEmptyWhitespaceAndIPv6SerializationP36(t *testing.T) {
	zero, err := Parse("--public-url", " \t\r\n ")
	if err != nil || !zero.IsZero() {
		t.Fatalf("Parse(whitespace) = (%+v, %v), want zero Address and nil err", zero, err)
	}

	// Empty query ("?") and empty fragment ("#") are refused.
	for _, tc := range []struct {
		raw  string
		want Code
	}{
		{"https://panel.example.com?", CodeQueryPresent},
		{"https://panel.example.com#", CodeFragmentPresent},
	} {
		_, err := Parse("--public-url", tc.raw)
		var ref *Refusal
		if !errors.As(err, &ref) || ref.Code != tc.want {
			t.Fatalf("Parse(%q) err = %v, want code %d", tc.raw, err, tc.want)
		}
	}

	// IPv6 compression: longest zero run wins, ties go leftmost, single zero is not compressed.
	v6Cases := []struct {
		in   string
		want string
	}{
		{"[2001:0:0:1:0:0:0:1]", "2001:0:0:1::1"},
		{"[0:0:1:0:0:2:3:4]", "::1:0:0:2:3:4"},
		{"[2001:db8:0:1:1:1:1:1]", "2001:db8:0:1:1:1:1:1"},
	}
	for _, tc := range v6Cases {
		host, kind, code := ParseHost(tc.in)
		if code != 0 || kind != KindIPv6 || host != tc.want {
			t.Errorf("ParseHost(%q) = (%q, %v, %d), want (%q, ipv6, 0)", tc.in, host, kind, code, tc.want)
		}
	}
}
