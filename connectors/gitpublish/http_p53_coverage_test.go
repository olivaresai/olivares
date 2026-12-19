// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type doerFuncP53 func(*http.Request) (*http.Response, error)

func (f doerFuncP53) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

type errReaderP53 struct{}

func (errReaderP53) Read(_ []byte) (int, error) { return 0, errors.New("read failed") }
func (errReaderP53) Close() error               { return nil }

func TestValidateEndpointP53(t *testing.T) {
	valid := []struct {
		name    string
		raw     string
		allowed []string
	}{
		{"default github", "https://api.github.com", nil},
		{"default gitlab with path", "https://gitlab.com/api/v4", nil},
		{"allowlisted custom port and mixed case", "https://Forge.Internal.Example:8443/api", []string{"  forge.internal.example  "}},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateEndpoint(tc.raw, tc.allowed); err != nil {
				t.Fatalf("ValidateEndpoint(%q) unexpected error: %v", tc.raw, err)
			}
		})
	}

	invalid := []struct {
		name    string
		raw     string
		allowed []string
		errSub  string
	}{
		{"unparsable url", "https://[::1", nil, "unparsable"},
		{"http scheme refused", "http://api.github.com", nil, "scheme"},
		{"userinfo refused", "https://user:pass@api.github.com", nil, "userinfo"},
		{"query refused", "https://api.github.com?foo=bar", nil, "query"},
		{"fragment refused", "https://api.github.com#frag", nil, "fragment"},
		{"empty host", "https:///path", nil, "DNS name"},
		{"ipv4 literal", "https://192.0.2.10", []string{"192.0.2.10"}, "DNS name"},
		{"ipv6 literal", "https://[2001:db8::1]", []string{"2001:db8::1"}, "DNS name"},
		{"port zero", "https://api.github.com:0", nil, "port"},
		{"port out of range", "https://api.github.com:70000", nil, "port"},
		{"dot segment", "https://api.github.com/a/./b", nil, "dot segment"},
		{"double dot segment", "https://api.github.com/a/../b", nil, "dot segment"},
		{"not allowlisted", "https://untrusted.example.com", []string{"other.example.com"}, "not allowlisted"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateEndpoint(tc.raw, tc.allowed)
			if err == nil {
				t.Fatalf("ValidateEndpoint(%q) expected error, got nil", tc.raw)
			}
			if !errors.Is(err, ErrEndpoint) {
				t.Fatalf("ValidateEndpoint(%q) error %v does not wrap ErrEndpoint", tc.raw, err)
			}
			if !strings.Contains(err.Error(), tc.errSub) {
				t.Fatalf("ValidateEndpoint(%q) error %q missing %q", tc.raw, err.Error(), tc.errSub)
			}
		})
	}
}

func TestNewHTTPClientAndRefusePeerP53(t *testing.T) {
	c := NewHTTPClient(15 * time.Second)
	if c.Timeout != 15*time.Second {
		t.Fatalf("Timeout = %v, want 15s", c.Timeout)
	}
	if err := c.CheckRedirect(nil, nil); !errors.Is(err, errRedirectRefused) {
		t.Fatalf("CheckRedirect err = %v, want errRedirectRefused", err)
	}

	if err := refusePeer("tcp", "not-a-host-port", nil); err == nil {
		t.Fatalf("expected error for malformed host:port")
	}
	for _, blocked := range []string{"127.0.0.1:443", "[::1]:443", "169.254.169.254:443", "0.0.0.0:443", "224.0.0.1:443"} {
		if err := refusePeer("tcp", blocked, nil); !errors.Is(err, ErrEndpoint) {
			t.Fatalf("refusePeer(%q) = %v, want ErrEndpoint", blocked, err)
		}
	}
	for _, okAddr := range []string{"10.20.30.40:443", "198.51.100.12:443"} {
		if err := refusePeer("tcp", okAddr, nil); err != nil {
			t.Fatalf("refusePeer(%q) unexpected error: %v", okAddr, err)
		}
	}
}

func TestDoRequestMarshalingAndErrorRedactionP53(t *testing.T) {
	var gotMethod, gotCT, gotAuth, gotBody string
	okDoer := doerFuncP53(func(req *http.Request) (*http.Response, error) {
		gotMethod = req.Method
		gotCT = req.Header.Get("Content-Type")
		gotAuth = req.Header.Get("Authorization")
		b, _ := io.ReadAll(req.Body)
		gotBody = string(b)
		return &http.Response{
			StatusCode: http.StatusCreated,
			Header:     http.Header{"X-Request-Id": []string{"req-123"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":9}`)),
		}, nil
	})

	res, err := do(context.Background(), okDoer, http.MethodPost, "https://api.github.com/repos/a/b/pulls",
		map[string]string{"Authorization": "Bearer test-value"}, map[string]string{"title": "hi"})
	if err != nil {
		t.Fatalf("do unexpected error: %v", err)
	}
	if res.status != http.StatusCreated || string(res.body) != `{"id":9}` || res.header.Get("X-Request-Id") != "req-123" {
		t.Fatalf("unexpected call result: %+v", res)
	}
	if gotMethod != http.MethodPost || gotCT != "application/json" || gotAuth != "Bearer test-value" || gotBody != `{"title":"hi"}` {
		t.Fatalf("unexpected request: method=%q ct=%q auth=%q body=%q", gotMethod, gotCT, gotAuth, gotBody)
	}

	// Unmarshalable payload fails before transport.
	if _, err := do(context.Background(), okDoer, http.MethodPost, "https://api.github.com/x", nil, make(chan int)); err == nil {
		t.Fatalf("expected marshal error for chan payload")
	}

	// Transport error is replaced with sentinel errTransport (never wraps underlying URL/headers).
	failDoer := doerFuncP53(func(_ *http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: secret-header-leak")
	})
	if _, err := do(context.Background(), failDoer, http.MethodGet, "https://api.github.com/x", nil, nil); !errors.Is(err, errTransport) || strings.Contains(err.Error(), "secret-header-leak") {
		t.Fatalf("transport error = %v, want errTransport without leak", err)
	}

	// Body read failure returns errTransport while preserving status and header.
	bodyFailDoer := doerFuncP53(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusBadGateway,
			Header:     http.Header{"X-Request-Id": []string{"req-bad"}},
			Body:       errReaderP53{},
		}, nil
	})
	res, err = do(context.Background(), bodyFailDoer, http.MethodGet, "https://api.github.com/x", nil, nil)
	if !errors.Is(err, errTransport) || res.status != http.StatusBadGateway || res.header.Get("X-Request-Id") != "req-bad" {
		t.Fatalf("body read fail = (%+v, %v), want status 502 + errTransport", res, err)
	}
}

func TestSameOriginNextLinkAndEscapeRefP53(t *testing.T) {
	if !sameOrigin("https://API.GitHub.com:443/a", "https://api.github.com:443/b?page=2") {
		t.Fatalf("expected sameOrigin true for case-insensitive host match")
	}
	if sameOrigin("https://api.github.com/a", "http://api.github.com/b") {
		t.Fatalf("expected sameOrigin false on scheme mismatch")
	}
	if sameOrigin("https://api.github.com/a", "https://evil.example.com/b") {
		t.Fatalf("expected sameOrigin false on host mismatch")
	}
	if sameOrigin("https://[::1", "https://api.github.com") {
		t.Fatalf("expected sameOrigin false on invalid URL")
	}

	h := http.Header{}
	h.Set("Link", `<https://api.github.com/items?page=1>; rel="prev", <https://api.github.com/items?page=3>; rel="next", <https://api.github.com/items?page=5>; rel="last"`)
	if got := nextLink(h); got != "https://api.github.com/items?page=3" {
		t.Fatalf("nextLink = %q, want page=3", got)
	}
	if got := nextLink(http.Header{"Link": []string{`<https://api.github.com/items?page=1>; rel="prev"`}}); got != "" {
		t.Fatalf("nextLink without rel=next = %q, want empty", got)
	}

	if got := escapeRef("feature/foo bar/baz+1"); got != "feature/foo%20bar/baz+1" {
		t.Fatalf("escapeRef = %q, want feature/foo%%20bar/baz+1", got)
	}
}
