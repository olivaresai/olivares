// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package webaddr

import "testing"

func TestForbiddenInDomainP26(t *testing.T) {
	forbidden := []rune{
		0x00, 0x09, 0x0A, 0x0D, 0x1F, 0x7F,
		' ', '#', '/', ':', '<', '>', '?', '@', '[', '\\', ']', '^', '|', '%',
	}
	for _, r := range forbidden {
		if !forbiddenInDomain(r) {
			t.Errorf("forbiddenInDomain(%q / U+%04X) = false, want true", r, r)
		}
	}

	allowed := []rune{'a', 'Z', '0', '-', '_', '.', '\u00e9', '中'}
	for _, r := range allowed {
		if forbiddenInDomain(r) {
			t.Errorf("forbiddenInDomain(%q / U+%04X) = true, want false", r, r)
		}
	}
}

func TestOnlyASCIIDigitsAndDefaultPortP26(t *testing.T) {
	digitCases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"0", true},
		{"0123456789", true},
		{"123a", false},
		{"-1", false},
		{" 42", false},
		{"٤٢", false},
	}
	for _, tc := range digitCases {
		if got := onlyASCIIDigits(tc.in); got != tc.want {
			t.Errorf("onlyASCIIDigits(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	if got := defaultPort("https"); got != "443" {
		t.Errorf("defaultPort(https) = %q, want 443", got)
	}
	if got := defaultPort("http"); got != "80" {
		t.Errorf("defaultPort(http) = %q, want 80", got)
	}
	if got := defaultPort(""); got != "80" {
		t.Errorf("defaultPort('') = %q, want 80", got)
	}
}

func TestEndsInANumberP26(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"", false},
		{".", false},
		{"example.com", false},
		{"example.com.", false},
		{"127.0.0.1", true},
		{"127.0.0.1.", true},
		{"host.0x10", true},
		{"host.077", true},
		{"host.0xffffffffffffffffffff", true},
		{"host.0xzz", false},
		{"a..b", false},
		{"a..", false},
	}
	for _, tc := range cases {
		if got := endsInANumber(tc.host); got != tc.want {
			t.Errorf("endsInANumber(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

func TestParseIPv4P26(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"127.0.0.1", "127.0.0.1"},
		{"127.0.0.1.", "127.0.0.1"},
		{"127.1", "127.0.0.1"},
		{"0x7f.0.0.1", "127.0.0.1"},
		{"0177.0.0.1", "127.0.0.1"},
		{"2130706433", "127.0.0.1"},
		{"0", "0.0.0.0"},
		{"0x", "0.0.0.0"},
		{"192.168.257", "192.168.1.1"},
	}
	for _, tc := range valid {
		got, ok := parseIPv4(tc.in)
		if !ok || got != tc.want {
			t.Errorf("parseIPv4(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
	}

	invalid := []string{
		"1.2.3.4.5",
		"256.0.0.1",
		"1.2.3.256",
		"08.0.0.1",
		"0xffffffffffffffffffff",
		"1.2.3.abc",
		"1..2.3",
	}
	for _, in := range invalid {
		if got, ok := parseIPv4(in); ok {
			t.Errorf("parseIPv4(%q) = (%q, true), want (_, false)", in, got)
		}
	}
}

func TestErasesALabelP26(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"example.com", false},
		{"panel.example.com.", false},
		{"xn--", true},
		{"panel.xn--", true},
		{"panel\u3002xn--", true},
		{"panel\uff0exn--", true},
		{"panel\uff61xn--", true},
		// Fullwidth compatibility spelling of xn--
		{"panel.\uff58\uff4e\uff0d\uff0d", true},
		// Ignored-only code point (soft hyphen) legitimately maps to empty
		{"panel.\u00ad.example.com", false},
	}
	for _, tc := range cases {
		if got := erasesALabel(tc.host); got != tc.want {
			t.Errorf("erasesALabel(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}
