// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func TestValidRepoPathP50(t *testing.T) {
	cases := []struct {
		name string
		path string
		want bool
	}{
		{"owner and repo", "org/repo", true},
		{"nested gitlab group", "group/sub-group/project_1.git", true},
		{"digits and symbols", "a1/b-2_3.4", true},
		{"single segment", "onlyone", false},
		{"empty", "", false},
		{"leading slash", "/org/repo", false},
		{"trailing slash", "org/repo/", false},
		{"empty middle segment", "org//repo", false},
		{"dot segment", "org/./repo", false},
		{"dotdot segment", "org/../repo", false},
		{"space in segment", "org/my repo", false},
		{"colon in segment", "org/re:po", false},
		{"exceeds 512 chars", "org/" + strings.Repeat("a", 509), false},
		{"exactly 512 chars", "org/" + strings.Repeat("a", 508), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ValidRepoPath(tc.path); got != tc.want {
				t.Errorf("ValidRepoPath(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

func TestIsDNSNameP50(t *testing.T) {
	cases := []struct {
		name string
		host string
		want bool
	}{
		{"simple hostname", "git.example.com", true},
		{"single label", "localhost", true},
		{"digits and hyphen", "git-01.internal.example", true},
		{"empty", "", false},
		{"leading hyphen", "-git.example.com", false},
		{"trailing hyphen", "git.example.com-", false},
		{"label leading hyphen", "git.-example.com", false},
		{"label trailing hyphen", "git.example-.com", false},
		{"empty label", "git..example.com", false},
		{"uppercase rejected", "Git.example.com", false},
		{"underscore rejected", "git_host.example.com", false},
		{"exceeds 253 chars", strings.Repeat("a", 254), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isDNSName(tc.host); got != tc.want {
				t.Errorf("isDNSName(%q) = %v, want %v", tc.host, got, tc.want)
			}
		})
	}
}

func TestCheckLocalPathP50(t *testing.T) {
	valid := []string{
		"README.md",
		"dir/sub/file.go",
		".gitignore",
		"a/.git-keep",
	}
	for _, p := range valid {
		if err := CheckLocalPath(p); err != nil {
			t.Errorf("CheckLocalPath(%q) = %v, want nil", p, err)
		}
	}

	invalid := []string{
		"",
		strings.Repeat("a", 4097),
		string([]byte{0xff, 0xfe}),
		"dir/file\x00name",
		"/abs/path.go",
		"dir//file.go",
		"dir/./file.go",
		".",
		"..",
		"../escape.go",
		".git",
		".git/config",
	}
	for _, p := range invalid {
		err := CheckLocalPath(p)
		if !errors.Is(err, ErrLocalInput) {
			t.Errorf("CheckLocalPath(%q) = %v, want ErrLocalInput", p, err)
		}
	}
}

func TestRefusedPeerAndGiteaFamilyP50(t *testing.T) {
	ipCases := []struct {
		name string
		ip   net.IP
		want bool
	}{
		{"nil ip", nil, true},
		{"ipv4 loopback", net.ParseIP("127.0.0.1"), true},
		{"ipv6 loopback", net.ParseIP("::1"), true},
		{"ipv4 link-local unicast", net.ParseIP("169.254.169.254"), true},
		{"ipv6 link-local unicast", net.ParseIP("fe80::1"), true},
		{"ipv4 link-local multicast", net.ParseIP("224.0.0.1"), true},
		{"ipv4 unspecified", net.ParseIP("0.0.0.0"), true},
		{"ipv6 unspecified", net.ParseIP("::"), true},
		{"ipv4 multicast", net.ParseIP("239.1.2.3"), true},
		{"rfc1918 lan allowed", net.ParseIP("10.20.30.40"), false},
		{"public ipv4 allowed", net.ParseIP("198.51.100.10"), false},
		{"public ipv6 allowed", net.ParseIP("2001:db8::42"), false},
	}
	for _, tc := range ipCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RefusedPeer(tc.ip); got != tc.want {
				t.Errorf("RefusedPeer(%v) = %v, want %v", tc.ip, got, tc.want)
			}
		})
	}

	if !GiteaFamily("gitea") || !GiteaFamily("forgejo") {
		t.Fatal("GiteaFamily must return true for gitea and forgejo")
	}
	for _, other := range []string{"", "github", "gitlab", "Gitea", "plain"} {
		if GiteaFamily(other) {
			t.Errorf("GiteaFamily(%q) = true, want false", other)
		}
	}
}
