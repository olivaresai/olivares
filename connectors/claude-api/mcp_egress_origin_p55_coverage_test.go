// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"errors"
	"strings"
	"testing"
)

func TestMCPEgressErrorAndEscapeHelpersP55(t *testing.T) {
	refErr := mcpRefusal("origin_denied")
	var egressErr *MCPEgressError
	if !errors.As(refErr, &egressErr) {
		t.Fatalf("expected *MCPEgressError, got %T", refErr)
	}
	if got := egressErr.Error(); got != "claudeapi: MCP egress refused (origin_denied)" {
		t.Fatalf("Error() = %q", got)
	}

	origErr := originError("bad port")
	if !errors.Is(origErr, ErrInvalidMCPOrigin) {
		t.Fatalf("expected originError to wrap ErrInvalidMCPOrigin, got %v", origErr)
	}

	for _, c := range []byte{'0', '9', 'a', 'f', 'A', 'F'} {
		if !isHexDigit(c) {
			t.Errorf("isHexDigit(%q) = false, want true", c)
		}
	}
	for _, c := range []byte{'g', 'G', '/', ':', ' '} {
		if isHexDigit(c) {
			t.Errorf("isHexDigit(%q) = true, want false", c)
		}
	}

	validEscapes := []string{"", "/v1/tools", "/a%20b?x=%2F%3a"}
	for _, s := range validEscapes {
		if !validPercentEscapes(s) {
			t.Errorf("validPercentEscapes(%q) = false, want true", s)
		}
	}
	invalidEscapes := []string{"%", "/a%", "/a%2", "/a%2G", "/a%zz"}
	for _, s := range invalidEscapes {
		if validPercentEscapes(s) {
			t.Errorf("validPercentEscapes(%q) = true, want false", s)
		}
	}
}

func TestParseMCPPortAndNumericLabelP55(t *testing.T) {
	goodPorts := map[string]int{
		"1":     1,
		"443":   443,
		"00443": 443,
		"65535": 65535,
	}
	for raw, want := range goodPorts {
		got, err := parseMCPPort(raw)
		if err != nil || got != want {
			t.Errorf("parseMCPPort(%q) = (%d, %v), want (%d, nil)", raw, got, err, want)
		}
	}
	badPorts := []string{"", "0", "0000", "65536", "100000", "-1", "44a", "+443"}
	for _, raw := range badPorts {
		if _, err := parseMCPPort(raw); !errors.Is(err, ErrInvalidMCPOrigin) {
			t.Errorf("parseMCPPort(%q) err = %v, want ErrInvalidMCPOrigin", raw, err)
		}
	}

	if !numericMCPLabel("12345") || !numericMCPLabel("0x1aF") || !numericMCPLabel("0x") {
		t.Fatal("expected numeric/hex labels to return true")
	}
	if numericMCPLabel("") || numericMCPLabel("0xzz") || numericMCPLabel("com") || numericMCPLabel("12a") {
		t.Fatal("expected non-numeric labels to return false")
	}
}

func TestCanonicalMCPHostAndIPv6P55(t *testing.T) {
	got6, err := canonicalMCPIPv6("2001:0db8:0000:0000::1")
	if err != nil || got6 != "[2001:db8::1]" {
		t.Fatalf("canonicalMCPIPv6() = (%q, %v), want ([2001:db8::1], nil)", got6, err)
	}
	for _, bad := range []string{"127.0.0.1", "::ffff:192.0.2.1", "fe80::1%eth0", "not-ip"} {
		if _, err := canonicalMCPIPv6(bad); !errors.Is(err, ErrInvalidMCPOrigin) {
			t.Errorf("canonicalMCPIPv6(%q) err = %v, want ErrInvalidMCPOrigin", bad, err)
		}
	}

	goodHosts := map[string]string{
		"API.Example.COM":       "api.example.com",
		"192.0.2.10":            "192.0.2.10",
		"xn--bcher-kva.example": "xn--bcher-kva.example",
	}
	for raw, want := range goodHosts {
		got, err := canonicalMCPHost(raw)
		if err != nil || got != want {
			t.Errorf("canonicalMCPHost(%q) = (%q, %v), want (%q, nil)", raw, got, err, want)
		}
	}

	longHost := strings.Repeat("a.", 127) + "com"
	longLabel := strings.Repeat("a", 64) + ".example"
	badHosts := []string{
		"bücher.example",
		"example.com.",
		longHost,
		longLabel,
		"-bad.example",
		"bad-.example",
		"a..b.example",
		"bad_char.example",
		"192.0.2",
		"example.0x10",
		"xn--invalid---.example",
	}
	for _, raw := range badHosts {
		if _, err := canonicalMCPHost(raw); !errors.Is(err, ErrInvalidMCPOrigin) {
			t.Errorf("canonicalMCPHost(%q) err = %v, want ErrInvalidMCPOrigin", raw, err)
		}
	}
}

func TestSplitMCPAuthorityAndOriginNormalizationP55(t *testing.T) {
	host, port, err := splitMCPAuthority("[2001:db8::1]:8443")
	if err != nil || host != "[2001:db8::1]" || port != 8443 {
		t.Fatalf("splitMCPAuthority IPv6+port = (%q, %d, %v)", host, port, err)
	}
	host, port, err = splitMCPAuthority("mcp.example.com")
	if err != nil || host != "mcp.example.com" || port != mcpDefaultPort {
		t.Fatalf("splitMCPAuthority default port = (%q, %d, %v)", host, port, err)
	}
	for _, badAuth := range []string{"[2001:db8::1", "[2001:db8::1]extra", "", ":443", "mcp.example.com:"} {
		if _, _, err := splitMCPAuthority(badAuth); !errors.Is(err, ErrInvalidMCPOrigin) {
			t.Errorf("splitMCPAuthority(%q) err = %v, want ErrInvalidMCPOrigin", badAuth, err)
		}
	}

	orig, err := NormalizeMCPOrigin("HTTPS://MCP.Example.COM/")
	if err != nil || orig != "https://mcp.example.com:443" {
		t.Fatalf("NormalizeMCPOrigin() = (%q, %v)", orig, err)
	}
	badURLs := []string{
		"https://mcp.example.com/path",
		"https://mcp.example.com?q=1",
		"http://mcp.example.com",
		"https:mcp.example.com",
		"https://user@mcp.example.com",
		"https://mcp.example.com#frag",
		"https://mcp.example.com\\path",
		"https://mcp.example.com/a%2G",
		" https://mcp.example.com",
	}
	for _, raw := range badURLs {
		if _, err := NormalizeMCPOrigin(raw); !errors.Is(err, ErrInvalidMCPOrigin) {
			t.Errorf("NormalizeMCPOrigin(%q) err = %v, want ErrInvalidMCPOrigin", raw, err)
		}
	}
}
