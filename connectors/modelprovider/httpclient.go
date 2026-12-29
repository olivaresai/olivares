// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package modelprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/boundedhttp"
	"github.com/olivaresai/olivares/connectors/internal/keyguard"
	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk/netbind"
)

// Doer is the minimal HTTP capability a connector needs to read a provider API.
// *http.Client satisfies it; a test injects a stub that returns fixture bytes so
// no live network call is made. Keeping the surface this small is what makes every
// connector trivially testable against recorded API shapes.
type Doer interface {
	// Do issues req and returns the response, exactly like http.Client.Do.
	Do(req *http.Request) (*http.Response, error)
}

// AuthScheme names how a provider expects the operator credential to be presented.
// The credential itself is a reference resolved by the engine (docs/SECURITY-HARDENING.md) and is
// held only in memory by Client for the lifetime of a request.
type AuthScheme string

const (
	// AuthBearer sends "Authorization: Bearer <cred>" (OpenAI, Anthropic Admin API).
	AuthBearer AuthScheme = "bearer"
	// AuthAnthropicKey sends "x-api-key: <cred>" (Anthropic Messages/Models API).
	AuthAnthropicKey AuthScheme = "x-api-key"
	// AuthGoogleKey sends "x-goog-api-key: <cred>" (Gemini API).
	AuthGoogleKey AuthScheme = "x-goog-api-key"
	// AuthFalKey sends "Authorization: Key <cred>" (fal.ai). The credential is the
	// fal "<key_id>:<key_secret>" pair; fal uses the literal "Key " prefix, not "Bearer".
	AuthFalKey AuthScheme = "fal-key"
	// AuthNone sends no credential (local inference: Ollama/vLLM open endpoints).
	AuthNone AuthScheme = "none"
)

// Client is a read-only JSON API client. It exposes GET only, by construction, so
// a connector built on it cannot mutate a provider (the read-first guarantee,
// docs/SECURITY-HARDENING.md). The operator credential is held in memory and applied per request;
// it is never logged, never placed in a URL, and never persisted. A bounded slice
// of an error response body is surfaced for diagnostics (provider error messages,
// which do not carry prompts/PII), but the credential never appears in any error.
type Client struct {
	base    string
	doer    Doer
	scheme  AuthScheme
	cred    string
	headers map[string]string
}

// defaultHTTPTransport has no limit of its own on the wait for an answer: the client that
// uses it has one (a caller's Timeout, or boundedhttp.StallLimit).
var defaultHTTPTransport = netbind.WrapOutboundTransport(&http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          100,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ExpectContinueTimeout: time.Second,
})

func refuseCrossOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return fmt.Errorf("modelprovider: stopped after 10 redirects")
	}
	first := via[0].URL
	if !originEqual(req.URL, first) {
		return fmt.Errorf("modelprovider: refusing cross-origin redirect to %q (request origin is %q)", req.URL.Host, first.Host)
	}
	return nil
}

func originEqual(a, b *url.URL) bool {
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

// keyDoer is a doer of the caller's own, which asks nothing of what it sends.
type keyDoer struct{ doer Doer }

func (d keyDoer) Do(req *http.Request) (*http.Response, error) {
	if err := keyguard.Check(req); err != nil {
		return nil, err
	}
	return d.doer.Do(req)
}

// NewClient builds a read-only client. base is the API root (no trailing slash
// required); doer is the HTTP transport (a *http.Client in production, a stub in
// tests); scheme/cred are the auth scheme and the in-memory credential reference;
// headers are static, non-secret headers always sent (e.g. "anthropic-version").
// When doer is nil, a client that ends a stalled call (boundedhttp) and refuses a
// cross-origin redirect is used; an injected *http.Client is shallow-copied, with the
// timeout, transport or redirect policy it is missing filled in. Neither limits how
// long an answer takes in all: models answer through it. Whatever doer is, a request
// that carries a private key is refused before it gets it (keyguard).
func NewClient(base string, doer Doer, scheme AuthScheme, cred string, headers map[string]string) *Client {
	switch d := doer.(type) {
	case nil:
		doer = &http.Client{
			Transport:     boundedhttp.StallTransport(defaultHTTPTransport),
			CheckRedirect: refuseCrossOriginRedirect,
		}
	case *http.Client:
		guarded := *d
		if guarded.CheckRedirect == nil {
			guarded.CheckRedirect = refuseCrossOriginRedirect
		}
		if guarded.Transport == nil {
			guarded.Transport = defaultHTTPTransport
		}
		if guarded.Timeout <= 0 {
			guarded.Transport = boundedhttp.StallTransport(guarded.Transport)
		} else {
			guarded.Transport = keyguard.Transport(guarded.Transport)
		}
		doer = &guarded
	default:
		doer = keyDoer{doer}
	}
	return &Client{
		base:    strings.TrimRight(base, "/"),
		doer:    doer,
		scheme:  scheme,
		cred:    cred,
		headers: headers,
	}
}

// maxErrBody bounds how much of an error response body is read for diagnostics.
const maxErrBody = 2 << 10 // 2 KiB

// maxJSONBody bounds complete metadata pages and liveness bodies to 16 MiB,
// matching the shared directory client. Existing catalog/usage fixtures fit this
// bound; no endpoint exception is currently needed. Inference/batch downloads
// have their own limits and do not use this read-only client.
const maxJSONBody = 16 << 20

// ErrResponseTooLarge identifies a provider response that exceeded its byte bound.
var ErrResponseTooLarge = errors.New("modelprovider: JSON response exceeds 16 MiB")

// maxTextBody bounds a GetText body (a /metrics exposition can be large but not
// unbounded — protect memory against a hostile or runaway endpoint).
const maxTextBody = 4 << 20 // 4 MiB

// GetJSON issues a read-only GET to base+path with the given query and decodes the
// JSON response body into out. It applies the auth header from the in-memory
// credential, sends Accept: application/json, and honors ctx. A non-2xx status is
// returned as an error carrying the status code and a bounded body excerpt (never
// the credential). out may be nil to discard the body (a liveness probe).
func (c *Client) GetJSON(ctx context.Context, path string, query url.Values, out any) error {
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("modelprovider: build request %s: %w", redactURL(path), redactTransportError(err))
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	c.applyAuth(req)

	resp, err := c.doer.Do(req)
	if err != nil {
		return fmt.Errorf("modelprovider: GET %s: %w", redactURL(path), redactTransportError(err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		excerpt := redact.ReadHTTPError(resp.Body, maxErrBody, req, c.cred)
		// Typed *APIError so a caller can route on the status (403 vs 404 vs 5xx) without
		// substring-matching a string that includes a server-controlled body excerpt. Its
		// Safe provider reasons retain their spelling; reflected secrets are masked.
		return &APIError{Method: http.MethodGet, Path: path, Status: resp.StatusCode, Body: excerpt}
	}
	limited := io.LimitReader(resp.Body, maxJSONBody+1)
	if out == nil {
		n, err := io.Copy(io.Discard, limited)
		if n > maxJSONBody {
			err = errors.Join(ErrResponseTooLarge, err)
		}
		if err != nil {
			return fmt.Errorf("modelprovider: read %s: %w", path, err)
		}
		return nil
	}
	raw, err := io.ReadAll(limited)
	if len(raw) > maxJSONBody {
		err = errors.Join(ErrResponseTooLarge, err)
	}
	if err != nil {
		return fmt.Errorf("modelprovider: read %s: %w", path, err)
	}
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(out); err != nil {
		return fmt.Errorf("modelprovider: decode %s: %w", path, err)
	}
	return nil
}

// GetText issues a read-only GET to base+path with the given query and returns the
// response body as text. It is the non-JSON sibling of GetJSON, for endpoints that
// speak a text format (e.g. a Prometheus /metrics exposition from local inference).
// It applies auth and honors ctx identically, bounds the body to a sane size, and
// never logs the credential. A non-2xx status is a returned error.
func (c *Client) GetText(ctx context.Context, path string, query url.Values) (string, error) {
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", fmt.Errorf("modelprovider: build request %s: %w", redactURL(path), redactTransportError(err))
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	c.applyAuth(req)

	resp, err := c.doer.Do(req)
	if err != nil {
		return "", fmt.Errorf("modelprovider: GET %s: %w", redactURL(path), redactTransportError(err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &APIError{Method: http.MethodGet, Path: path, Status: resp.StatusCode, Body: redact.ReadHTTPError(resp.Body, maxErrBody, req, c.cred)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTextBody))
	if err != nil {
		return "", fmt.Errorf("modelprovider: read %s: %w", redactURL(path), redactTransportError(err))
	}
	return string(body), nil
}

// redactTransportError keeps the standard HTTP failure kind and cause while
// removing confidential URL components. Copy it rather than changing the input.
func redactTransportError(err error) error {
	var failure *url.Error
	if !errors.As(err, &failure) {
		return err
	}
	safe := *failure
	safe.URL = redactURL(failure.URL)
	safe.Err = redactTransportError(failure.Err)
	return &safe
}

// applyAuth sets the credential header for the configured scheme. It is a no-op
// for AuthNone or an empty credential, so a local endpoint or an unconfigured
// connector sends no Authorization header rather than an empty one.
func (c *Client) applyAuth(req *http.Request) {
	if c.scheme == AuthNone || c.cred == "" {
		return
	}
	switch c.scheme {
	case AuthBearer:
		req.Header.Set("Authorization", "Bearer "+c.cred)
	case AuthAnthropicKey:
		req.Header.Set("x-api-key", c.cred)
	case AuthGoogleKey:
		req.Header.Set("x-goog-api-key", c.cred)
	case AuthFalKey:
		req.Header.Set("Authorization", "Key "+c.cred)
	}
}
