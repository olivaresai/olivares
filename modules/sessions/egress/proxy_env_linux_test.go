// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"slices"
	"strings"
	"testing"
)

// The bridge replaces the host's way out: every host proxy variable in any case (its no_proxy
// too, whose hosts are not the session's to reach directly: the session's own loopback is),
// and the host's CA bundles (git's included: it ignores SSL_CERT_FILE) only when
// the session brings its own CA.
func TestProxyEnvironmentReplacesTheHostWayOut(t *testing.T) {
	host := []string{"PATH=/usr/bin", "HTTPS_PROXY=http://corp:3128", "http_proxy=http://corp:3128", "All_Proxy=socks5://corp",
		"no_proxy=internal", "SSL_CERT_FILE=/etc/corp.pem", "NODE_EXTRA_CA_CERTS=/etc/corp.pem", "SSL_CERT_DIR=/etc/ssl/certs",
		"GIT_SSL_CAINFO=/etc/corp-git.pem"}
	bridge := []string{"HTTP_PROXY=http://127.0.0.1:9", "HTTPS_PROXY=http://127.0.0.1:9", "http_proxy=http://127.0.0.1:9", "https_proxy=http://127.0.0.1:9",
		"NO_PROXY=127.0.0.1,localhost,::1", "no_proxy=127.0.0.1,localhost,::1"}
	for _, tc := range []struct {
		caFile string
		want   []string
	}{
		{"", append([]string{"PATH=/usr/bin", "SSL_CERT_FILE=/etc/corp.pem", "NODE_EXTRA_CA_CERTS=/etc/corp.pem", "SSL_CERT_DIR=/etc/ssl/certs", "GIT_SSL_CAINFO=/etc/corp-git.pem"}, bridge...)},
		{"/run/ca.pem", append(append([]string{"PATH=/usr/bin", "SSL_CERT_DIR=/etc/ssl/certs"}, bridge...),
			"NODE_EXTRA_CA_CERTS=/run/ca.pem", "SSL_CERT_FILE=/run/ca.pem", "REQUESTS_CA_BUNDLE=/run/ca.pem", "CURL_CA_BUNDLE=/run/ca.pem",
			"GIT_SSL_CAINFO=/run/ca.pem")},
	} {
		if got := proxyEnvironment(host, "http://127.0.0.1:9", tc.caFile); !slices.Equal(got, tc.want) {
			t.Errorf("caFile %q:\n got %q\nwant %q", tc.caFile, got, tc.want)
		}
	}
}

// An IPv6 host in brackets in NO_PROXY stops httpx (Python) for every host, the public ones too:
// httpx.Client() raises InvalidURL ("Invalid port: ':1]'"), measured on 0.24.1 to 0.29.0.
func TestTheSessionsNoProxyHasNoBrackets(t *testing.T) {
	for _, value := range proxyEnvironment(nil, "http://127.0.0.1:9", "") {
		if name, hosts, _ := strings.Cut(value, "="); strings.EqualFold(name, "NO_PROXY") && strings.ContainsAny(hosts, "[]") {
			t.Errorf("%s: httpx refuses to start with a host in brackets", value)
		}
	}
}
