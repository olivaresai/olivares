// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"net/http"

	"github.com/olivaresai/olivares/core/webaddr"
)

// proxyRefusal is errForbidden for a request of this server's own console that a reverse proxy
// brought: what the proxy lacks, which is also the key of its remedy (errorRemedyCase).
type proxyRefusal string

const (
	proxyNotTrusted     = "proxy_not_trusted"
	proxyAddressMissing = "proxy_address_missing"
)

func (e proxyRefusal) Error() string {
	if e == proxyAddressMissing {
		return "The reverse proxy in front of this server did not pass on the address the browser opened, so the server could not confirm that this request comes from its own console."
	}
	return "This request came through a reverse proxy that this server does not trust, so the server could not confirm that it comes from its own console."
}

func (e proxyRefusal) ClientMessage() string { return e.Error() }
func (e proxyRefusal) RemedyCase() string    { return string(e) }
func (e proxyRefusal) Unwrap() error         { return errForbidden }

// originRefusal is the answer to a browser request that BrowserSameOrigin or its CSRF token
// refuses. A page of this server's own whose request arrives at another address than the one
// the browser opened came through a reverse proxy: the answer then says what the proxy lacks,
// and the log names its address, which the setting asks for and the answer never tells. Any
// other request, another site's included, gets the bare refusal.
func (s *Server) originRefusal(r *http.Request) error {
	page, own := s.ownPage(r)
	if !own {
		return errForbidden
	}
	refusal := proxyRefusal(proxyNotTrusted)
	// The peer can be anyone who sends these headers, so the line asks before it advises.
	next := "if the address in proxy is your reverse proxy, add its network to OLIVARES_LOGIN_TRUSTED_PROXIES (--login-trusted-proxies) and restart this server"
	if fromTrustedForwarder(r) {
		refusal = proxyAddressMissing
		next = "have the reverse proxy send the address in opened: its scheme in X-Forwarded-Proto and its host, with the port shown there, in Host or X-Forwarded-Host"
	}
	if s.log != nil {
		readAs, _ := webaddr.Parse("read_as", schemeHost(r)) // the Host header is the client's: only an address is logged
		s.log.Warn("refused a request of this server's console that came through a reverse proxy: "+next,
			"proxy", clientIP(r), "opened", page.Origin, "read_as", readAs.Origin, "path", logPath(r.URL.Path))
	}
	return refusal
}

// maxPageHost is the length of the longest host name, 253 characters, with the root dot after it.
// webaddr measures no name, as a browser's parser does not, but no page is served at a longer one.
const maxPageHost = 254

// ownPage is the address of the page that sent r, and whether that page is this server's own
// while the server reads r at another address. The browser says so where it sends
// Sec-Fetch-Site; without it, the page is this server's when it is at the declared address or
// at the one the proxy passes on.
func (s *Server) ownPage(r *http.Request) (webaddr.Address, bool) {
	page, err := webaddr.Parse("origin", r.Header.Get("Origin"))
	if err != nil || page.IsZero() || len(page.Host) > maxPageHost || BrowserSameOrigin(r) {
		return page, false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin":
		return page, true
	case "", "none":
	default:
		return page, false
	}
	known := []string{forwardedSchemeHost(r, true)}
	if s.serverAddress != nil {
		declared, _ := s.serverAddress()
		known = append(known, declared)
	}
	for _, raw := range known {
		if a, err := webaddr.Parse("known", raw); err == nil && a.Origin == page.Origin {
			return page, true
		}
	}
	return page, false
}
