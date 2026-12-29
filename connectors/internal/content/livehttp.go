// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package content

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/boundedhttp"
	"github.com/olivaresai/olivares/connectors/internal/keyguard"
)

// liveTransport is the transport of a client with the given timeout. Without one, a call
// that has stopped is ended, so it cannot hang a sync worker, and one that is only slow (a
// long query, a large document) is not. Neither sends a private key.
func liveTransport(timeout time.Duration) http.RoundTripper {
	if timeout > 0 {
		return keyguard.Transport(nil)
	}
	return boundedhttp.StallTransport(nil)
}

// NewLiveHTTPClient returns an *http.Client with a timeout for the whole call (0 for
// none: only a stalled call is ended) and a redirect policy that refuses cross-origin redirects (preventing Bearer,
// Basic, or API-key credentials from leaking to third-party or internal hosts).
func NewLiveHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       max(timeout, 0),
		Transport:     liveTransport(timeout),
		CheckRedirect: RefuseCrossOriginRedirect,
	}
}

// NewDownloadHTTPClient returns an *http.Client for pre-signed content
// downloads (e.g. Microsoft Graph /content redirects) that may cross origins.
// Its timeout is NewLiveHTTPClient's; it refuses HTTPS-to-HTTP downgrades and
// non-HTTP(S) schemes, and strips authentication headers on cross-origin hops.
func NewDownloadHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       max(timeout, 0),
		Transport:     liveTransport(timeout),
		CheckRedirect: redirectStripAuthNoDowngrade,
	}
}

// RefuseCrossOriginRedirect is a CheckRedirect policy that allows up to 10
// same-origin redirects (RFC 6454 origin equality with default-port
// normalization) and refuses any cross-origin or scheme-downgrade redirect.
func RefuseCrossOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("content: stopped after 10 redirects")
	}
	first := via[0].URL
	if !OriginEqual(req.URL, first) {
		return fmt.Errorf("content: refusing cross-origin redirect to %q (request origin does not match %q)", req.URL.Host, first.Host)
	}
	return nil
}

func redirectStripAuthNoDowngrade(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("content: stopped after 10 redirects")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "https" && scheme != "http" {
		return fmt.Errorf("content: refusing redirect to unsupported scheme %q", req.URL.Scheme)
	}
	first := via[0].URL
	if strings.EqualFold(first.Scheme, "https") && scheme != "https" {
		return fmt.Errorf("content: refusing HTTPS-to-HTTP redirect downgrade to %q", req.URL.Host)
	}
	if scheme == "http" && !isLoopbackHost(req.URL.Hostname()) {
		return fmt.Errorf("content: refusing non-HTTPS redirect to non-loopback host %q", req.URL.Host)
	}
	if !OriginEqual(req.URL, first) {
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
		req.Header.Del("api-key")
		req.Header.Del("X-Api-Key")
		req.Header.Del("Proxy-Authorization")
	}
	return nil
}

// ValidateBaseURL checks that raw is a valid HTTP(S) base URL without userinfo.
// HTTPS is required for all non-loopback hosts; plaintext HTTP is permitted
// only for loopback addresses (127.0.0.1, ::1, localhost) used in local tests.
func ValidateBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("base URL is empty")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid base URL %q", trimmed)
	}
	if u.User != nil {
		return "", errors.New("base URL must not contain userinfo")
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return "", fmt.Errorf("base URL %q must use https for non-loopback hosts", u.Host)
		}
	default:
		return "", fmt.Errorf("base URL scheme %q must be https", u.Scheme)
	}
	return strings.TrimRight(trimmed, "/"), nil
}

// ValidateSameOriginURL validates a pagination, delta, or cursor URL against a
// configured baseURL before attaching credentials. Relative paths starting with
// a single "/" are resolved against baseURL's origin. Absolute URLs must carry
// no userinfo, must use HTTPS (except when baseURL is a loopback HTTP test
// server), and must match baseURL's origin (scheme, host, and effective port).
func ValidateSameOriginURL(baseURL, target string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", errors.New("link URL is empty")
	}
	if strings.ContainsAny(target, "\r\n\\") {
		return "", errors.New("link URL contains invalid characters")
	}
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return "", fmt.Errorf("invalid configured base URL %q", baseURL)
	}
	baseScheme := strings.ToLower(base.Scheme)
	if baseScheme != "https" && (baseScheme != "http" || !isLoopbackHost(base.Hostname())) {
		return "", fmt.Errorf("configured base URL %q must use https", base.Host)
	}

	u, err := url.Parse(target)
	if err != nil {
		return "", fmt.Errorf("invalid link URL: %w", err)
	}
	if u.User != nil {
		return "", errors.New("link URL must not contain userinfo")
	}

	// Relative path (e.g. Salesforce nextRecordsUrl "/services/data/v59.0/query/...").
	if u.Scheme == "" && u.Host == "" {
		if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") {
			return "", fmt.Errorf("relative link %q must start with a single '/'", target)
		}
		resolved := base.Scheme + "://" + base.Host + target
		parsed, perr := url.Parse(resolved)
		if perr != nil || parsed.User != nil || !OriginEqual(parsed, base) {
			return "", fmt.Errorf("resolved link %q does not match configured base %q", target, base.Host)
		}
		return resolved, nil
	}

	targetScheme := strings.ToLower(u.Scheme)
	if targetScheme != "https" && (targetScheme != "http" || baseScheme != "http" || !isLoopbackHost(base.Hostname())) {
		return "", fmt.Errorf("link URL scheme %q does not match required https for configured base %q", u.Scheme, base.Host)
	}
	if !OriginEqual(u, base) {
		return "", fmt.Errorf("link URL host %q does not match configured base %q", u.Host, base.Host)
	}
	return target, nil
}

// ValidateRFC3339 parses raw as an RFC3339 / RFC3339Nano timestamp and returns
// its UTC time and canonical formatted string. Any trailing characters, quotes,
// or filter/query injection payload causes an error.
func ValidateRFC3339(raw string) (time.Time, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, "", errors.New("timestamp token is empty")
	}
	t, err := time.Parse(time.RFC3339Nano, trimmed)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("invalid RFC3339 timestamp %q: %w", trimmed, err)
	}
	utc := t.UTC()
	return utc, utc.Format(time.RFC3339Nano), nil
}

// CredentialOrigin refuses target unless it is on the origin of one of the endpoints its
// credential is for, so a link in an answer never takes the credential to another server.
// Unlike ValidateSameOriginURL it takes an endpoint as the operator configured it, plain
// HTTP on a private network included.
func CredentialOrigin(target string, endpoints ...string) error {
	u, err := url.Parse(target)
	if err != nil {
		return errors.New("content: invalid link URL")
	}
	for _, endpoint := range endpoints {
		if e, err := url.Parse(strings.TrimSpace(endpoint)); err == nil && e.Host != "" && OriginEqual(u, e) {
			return nil
		}
	}
	return fmt.Errorf("content: refusing to send the credential to %q: it is not the configured endpoint", u.Host)
}

// OriginEqual reports whether a and b share the same RFC 6454 origin (scheme,
// case-insensitive hostname, and effective port).
func OriginEqual(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	if !strings.EqualFold(a.Scheme, b.Scheme) {
		return false
	}
	return strings.EqualFold(a.Hostname(), b.Hostname()) && effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
