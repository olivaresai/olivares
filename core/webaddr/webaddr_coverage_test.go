// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package webaddr

import (
	"errors"
	"strings"
	"testing"
)

func TestKindStringCoverage(t *testing.T) {
	cases := []struct {
		kind Kind
		want string
	}{
		{KindNone, "none"},
		{KindDomain, "domain"},
		{KindIPv4, "ipv4"},
		{KindIPv6, "ipv6"},
		{Kind(99), "none"},
	}
	for _, tc := range cases {
		if got := tc.kind.String(); got != tc.want {
			t.Errorf("Kind(%d).String() = %q, want %q", tc.kind, got, tc.want)
		}
	}
}

func TestAddressPortAndMutatorsCoverage(t *testing.T) {
	t.Run("PortNumber and WithPort", func(t *testing.T) {
		httpsAddr, err := Parse("--public-url", "https://panel.example.com")
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if got := httpsAddr.PortNumber(); got != 443 {
			t.Errorf("https default PortNumber() = %d, want 443", got)
		}
		custom := httpsAddr.WithPort(8443)
		if custom.Port != "8443" || custom.Origin != "https://panel.example.com:8443" || custom.PortNumber() != 8443 {
			t.Errorf("WithPort(8443) = %+v", custom)
		}
		backDefault := custom.WithPort(443)
		if backDefault.Port != "" || backDefault.Origin != "https://panel.example.com" {
			t.Errorf("WithPort(443) = %+v", backDefault)
		}

		httpAddr, err := Parse("--public-url", "http://[::1]:8080")
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if got := httpAddr.PortNumber(); got != 8080 {
			t.Errorf("http explicit PortNumber() = %d, want 8080", got)
		}
		httpDefault := httpAddr.WithPort(80)
		if httpDefault.Port != "" || httpDefault.Origin != "http://[::1]" || httpDefault.PortNumber() != 80 {
			t.Errorf("WithPort(80) = %+v", httpDefault)
		}
	})

	t.Run("WithHost invalid leaves address unchanged and valid IPv6 brackets origin", func(t *testing.T) {
		base, err := Parse("--public-url", "https://panel.example.com:8443")
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		for _, bad := range []string{"", "[::1", "bad host", "256.1.1.1"} {
			if got := base.WithHost(bad); got != base {
				t.Errorf("WithHost(%q) = %+v, want unchanged %+v", bad, got, base)
			}
		}
		v6 := base.WithHost("[::1]")
		if v6.Host != "::1" || v6.Kind != KindIPv6 || v6.Origin != "https://[::1]:8443" {
			t.Errorf("WithHost([::1]) = %+v", v6)
		}
	})

	t.Run("IsZero IsIP IsLoopback", func(t *testing.T) {
		var zero Address
		if !zero.IsZero() || zero.IsIP() || zero.IsLoopback() {
			t.Fatalf("zero Address predicates = (%t, %t, %t), want (true, false, false)", zero.IsZero(), zero.IsIP(), zero.IsLoopback())
		}
		cases := []struct {
			raw      string
			isIP     bool
			loopback bool
		}{
			{"http://127.0.0.1:8080", true, true},
			{"http://127.1.2.3", true, true},
			{"http://[::1]", true, true},
			{"http://10.0.0.1", true, false},
			{"http://localhost", false, true},
			{"http://localhost.", false, true},
			{"http://console.localhost", false, true},
			{"http://console.localhost.", false, true},
			{"https://panel.example.com", false, false},
		}
		for _, tc := range cases {
			a, err := Parse("--public-url", tc.raw)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.raw, err)
			}
			if a.IsZero() {
				t.Errorf("%q unexpectedly IsZero", tc.raw)
			}
			if a.IsIP() != tc.isIP {
				t.Errorf("%q IsIP() = %t, want %t", tc.raw, a.IsIP(), tc.isIP)
			}
			if a.IsLoopback() != tc.loopback {
				t.Errorf("%q IsLoopback() = %t, want %t", tc.raw, a.IsLoopback(), tc.loopback)
			}
		}
	})
}

func TestRefusalCodesAndEmptyFieldCoverage(t *testing.T) {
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
		if !strings.HasPrefix(msg, "the console address ") {
			t.Errorf("Code(%d) empty field prefix = %q", c, msg)
		}
		if !strings.Contains(msg, unshownNotice) {
			t.Errorf("Code(%d) missing unshown notice: %q", c, msg)
		}
	}
}

func TestParseAllRefusalClassesCoverage(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want Code
	}{
		{"control byte", "https://panel.example.com/\x01", CodeControlCharacter},
		{"interior space", "https://a b.example.com", CodeControlCharacter},
		{"bare host:port", "panel.example.com:8443", CodeNoScheme},
		{"bare host", "panel.example.com", CodeNoScheme},
		{"ftp scheme", "ftp://panel.example.com", CodeUnsupportedScheme},
		{"userinfo", "https://user:secret@panel.example.com", CodeUserInfoPresent},
		{"query", "https://panel.example.com?a=1", CodeQueryPresent},
		{"empty query", "https://panel.example.com?", CodeQueryPresent},
		{"fragment", "https://panel.example.com#section", CodeFragmentPresent},
		{"empty fragment", "https://panel.example.com#", CodeFragmentPresent},
		{"non-root path", "https://panel.example.com/console", CodePathPresent},
		{"missing host", "https://:8443", CodeNoHost},
		{"port zero", "https://panel.example.com:0", CodePortOutOfRange},
		{"port above 65535", "https://panel.example.com:65536", CodePortOutOfRange},
		{"port too many digits", "https://panel.example.com:999999", CodePortOutOfRange},
		{"non-numeric port", "https://panel.example.com:abc", CodeNotAURL},
		{"invalid ipv4", "https://256.1.1.1", CodeHostNotAnAddress},
		{"overflow ipv4 hex", "https://0xffffffffffffffffffff", CodeHostNotAnAddress},
		{"erased ACE label", "https://panel.xn--", CodeHostNotAName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse("--public-url", tc.raw)
			if err == nil {
				t.Fatalf("Parse(%q) succeeded, want refusal %d", tc.raw, tc.want)
			}
			var ref *Refusal
			if !errors.As(err, &ref) {
				t.Fatalf("Parse(%q) error type = %T, want *Refusal", tc.raw, err)
			}
			if ref.Code != tc.want {
				t.Errorf("Parse(%q) code = %d, want %d (err=%q)", tc.raw, ref.Code, tc.want, err.Error())
			}
		})
	}

	t.Run("ParseHost zone identifier and bad brackets", func(t *testing.T) {
		if _, _, code := ParseHost("[fe80::1%eth0]"); code != CodeHostZoneIdentifier {
			t.Errorf("zone id code = %d, want %d", code, CodeHostZoneIdentifier)
		}
		if _, _, code := ParseHost("[::1"); code != CodeHostNotAName {
			t.Errorf("unclosed bracket code = %d, want %d", code, CodeHostNotAName)
		}
		if _, _, code := ParseHost("[not-ipv6]"); code != CodeHostNotAnAddress {
			t.Errorf("bad ipv6 code = %d, want %d", code, CodeHostNotAnAddress)
		}
		if _, _, code := ParseHost(""); code != CodeNoHost {
			t.Errorf("empty host code = %d, want %d", code, CodeNoHost)
		}
	})
}

func TestParseIPv4NumberAndSerializeIPv6Coverage(t *testing.T) {
	t.Run("parseIPv4Number", func(t *testing.T) {
		cases := []struct {
			in         string
			wantVal    uint64
			wantNum    bool
			wantOverfl bool
		}{
			{"", 0, false, false},
			{"0x", 0, true, false},
			{"0Xff", 255, true, false},
			{"010", 8, true, false},
			{"08", 0, false, false},
			{"0xZZ", 0, false, false},
			{"99999999999999999999999", 0, true, true},
			{"0xffffffffffffffffffffZ", 0, false, false},
		}
		for _, tc := range cases {
			val, isNum, overfl := parseIPv4Number(tc.in)
			if isNum != tc.wantNum || overfl != tc.wantOverfl || (!overfl && val != tc.wantVal) {
				t.Errorf("parseIPv4Number(%q) = (%d, %t, %t), want (%d, %t, %t)",
					tc.in, val, isNum, overfl, tc.wantVal, tc.wantNum, tc.wantOverfl)
			}
		}
	})

	t.Run("serializeIPv6", func(t *testing.T) {
		cases := []struct {
			name string
			in   [16]byte
			want string
		}{
			{
				name: "all zero",
				in:   [16]byte{},
				want: "::",
			},
			{
				name: "ipv4 mapped uses hex pieces",
				in:   [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 127, 0, 0, 1},
				want: "::ffff:7f00:1",
			},
			{
				name: "tie breaks to leftmost zero run",
				in:   [16]byte{0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 2, 0, 3, 0, 4},
				want: "::1:0:0:2:3:4",
			},
			{
				name: "single zero piece not compressed",
				in:   [16]byte{0, 1, 0, 0, 0, 2, 0, 3, 0, 4, 0, 5, 0, 6, 0, 7},
				want: "1:0:2:3:4:5:6:7",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := serializeIPv6(tc.in); got != tc.want {
					t.Errorf("serializeIPv6 = %q, want %q", got, tc.want)
				}
			})
		}
	})
}

func TestFromListenEdgeCasesCoverage(t *testing.T) {
	cases := []struct {
		name     string
		listen   string
		scheme   string
		wantOrig string
		wantWild bool
	}{
		{"unclosed bracket fallback", "[::1", "https", "https://[::1", false},
		{"trailing garbage after bracket", "[::1]junk", "https", "https://[::1]junk", false},
		{"wildcard ipv6 default https port", "[::]:443", "https", "https://localhost", true},
		{"wildcard ipv4 default http port", "0.0.0.0:80", "http", "http://localhost", true},
		{"invalid port preserved verbatim", "127.0.0.1:0", "https", "https://127.0.0.1:0", false},
		{"unparseable host fallback", "bad host:8443", "https", "https://bad host:8443", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addr, wild := FromListen(tc.listen, tc.scheme)
			if addr.Origin != tc.wantOrig || wild != tc.wantWild {
				t.Errorf("FromListen(%q, %q) = (%q, %t), want (%q, %t)",
					tc.listen, tc.scheme, addr.Origin, wild, tc.wantOrig, tc.wantWild)
			}
		})
	}
}
