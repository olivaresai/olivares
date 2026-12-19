// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package httpx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

type httpxCoverageDoer struct {
	fn func(req *http.Request) (*http.Response, error)
}

func (d httpxCoverageDoer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

func TestHTTPXCoverageAuthFuncs(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://api.example.test/items", nil)
	Bearer("")(req)
	if got := req.Header.Get("Authorization"); got != "" {
		t.Fatalf("Bearer(\"\") set Authorization=%q", got)
	}
	Bearer("tok-1")(req)
	if got := req.Header.Get("Authorization"); got != "Bearer tok-1" {
		t.Fatalf("Bearer(\"tok-1\") set Authorization=%q", got)
	}

	req2, _ := http.NewRequest(http.MethodGet, "https://api.example.test/items", nil)
	Header("X-Token", "secret", "")(req2)
	if got := req2.Header.Get("X-Token"); got != "" {
		t.Fatalf("Header with empty guard set X-Token=%q", got)
	}
	Header("X-Token", "secret", "guard")(req2)
	if got := req2.Header.Get("X-Token"); got != "secret" {
		t.Fatalf("Header with guard set X-Token=%q", got)
	}
}

func TestHTTPXCoverageStatusErrorAndDisplayPath(t *testing.T) {
	se := &StatusError{Path: "/v1/users", Status: http.StatusForbidden, Excerpt: "denied"}
	if got := se.Error(); got != "httpx: GET /v1/users: status 403: denied" {
		t.Fatalf("StatusError.Error() = %q", got)
	}

	if got := displayPath("/v1/users"); got != "/v1/users" {
		t.Fatalf("relative displayPath = %q", got)
	}
	if got := displayPath("https://api.example.test/v1/users"); got != "https://api.example.test/v1/users" {
		t.Fatalf("clean absolute displayPath = %q", got)
	}
	if got := displayPath("https://user:pass@api.example.test/v1/users"); got != "https://api.example.test/v1/users" {
		t.Fatalf("userinfo displayPath = %q", got)
	}
	if got := displayPath("https://bad host\x7f://x"); got != "[unparsable URL not shown]" {
		t.Fatalf("unparsable displayPath = %q", got)
	}
}

func TestHTTPXCoverageStripURLUserinfo(t *testing.T) {
	plain := errors.New("plain error")
	if got := stripURLUserinfo(plain); got != plain {
		t.Fatalf("non-url error should be unchanged, got %v", got)
	}

	clean := &url.Error{Op: "Get", URL: "https://api.example.test/a", Err: plain}
	gotClean := stripURLUserinfo(clean)
	if gotClean.Error() != clean.Error() {
		t.Fatalf("clean url.Error mismatch: got %q, want %q", gotClean.Error(), clean.Error())
	}

	nested := &url.Error{
		Op:  "Get",
		URL: "https://alice:pw1@api.example.test/outer",
		Err: &url.Error{
			Op:  "Get",
			URL: "https://bob:pw2@api.example.test/inner",
			Err: plain,
		},
	}
	gotNested := stripURLUserinfo(nested)
	if strings.Contains(gotNested.Error(), "pw1") || strings.Contains(gotNested.Error(), "pw2") {
		t.Fatalf("credentials leaked in stripped error: %q", gotNested.Error())
	}
	if !errors.Is(gotNested, plain) {
		t.Fatal("stripped error lost underlying cause")
	}

	bad := &url.Error{Op: "Get", URL: "http://\x7fbad", Err: plain}
	gotBad := stripURLUserinfo(bad)
	if !strings.Contains(gotBad.Error(), "[unparsable URL not shown]") {
		t.Fatalf("unparsable url.Error should use marker, got %q", gotBad.Error())
	}
}

func TestHTTPXCoverageOriginEqualAndEffectivePort(t *testing.T) {
	mustURL := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("url.Parse(%q): %v", raw, err)
		}
		return u
	}

	if !originEqual(mustURL("HTTPS://API.Example.Test/a"), mustURL("https://api.example.test:443/b")) {
		t.Fatal("expected https default port 443 to match explicit :443")
	}
	if !originEqual(mustURL("http://api.example.test/a"), mustURL("http://api.example.test:80/b")) {
		t.Fatal("expected http default port 80 to match explicit :80")
	}
	if originEqual(mustURL("https://api.example.test/a"), mustURL("http://api.example.test/a")) {
		t.Fatal("different schemes must not match")
	}
	if originEqual(mustURL("https://api.example.test:8443/a"), mustURL("https://api.example.test/a")) {
		t.Fatal("different ports must not match")
	}
	if p := effectivePort(mustURL("ftp://files.example.test/x")); p != "" {
		t.Fatalf("effectivePort for ftp = %q, want empty", p)
	}
}

func TestHTTPXCoverageURLAndSameOrigin(t *testing.T) {
	c := New("https://api.example.test/", nil, nil, nil)
	if u, err := c.url("v1/items"); err != nil || u != "https://api.example.test/v1/items" {
		t.Fatalf("relative path without slash: got (%q, %v)", u, err)
	}
	if u, err := c.url("https://api.example.test:443/v1/items?page=2"); err != nil || u != "https://api.example.test:443/v1/items?page=2" {
		t.Fatalf("same-origin pagination link: got (%q, %v)", u, err)
	}
	if _, err := c.url("https://evil.example.test/v1/items"); err == nil {
		t.Fatal("cross-origin pagination link must fail")
	}

	baseless := New("", nil, nil, nil)
	if u, err := baseless.url("https://any.example.test/meta"); err != nil || u != "https://any.example.test/meta" {
		t.Fatalf("baseless client absolute URL: got (%q, %v)", u, err)
	}

	badBase := New("not-a-base", nil, nil, nil)
	if _, err := badBase.url("https://api.example.test/x"); err == nil {
		t.Fatal("unparseable base must reject absolute link")
	}
	if err := c.sameOrigin("https://\x7fbad"); err == nil {
		t.Fatal("unparseable link must fail sameOrigin")
	}
}

func TestHTTPXCoverageRetryAfterVariants(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	makeResp := func(k, v string) *http.Response {
		h := make(http.Header)
		if k != "" {
			h.Set(k, v)
		}
		return &http.Response{Header: h}
	}

	if d, ok := retryAfter(makeResp("Retry-After", "5"), now); !ok || d != 5*time.Second {
		t.Fatalf("seconds Retry-After: got (%v, %v)", d, ok)
	}
	if d, ok := retryAfter(makeResp("Retry-After", "999"), now); !ok || d != maxRetryAfter+time.Second {
		t.Fatalf("oversized Retry-After: got (%v, %v)", d, ok)
	}
	futureDate := now.Add(12 * time.Second).Format(http.TimeFormat)
	if d, ok := retryAfter(makeResp("Retry-After", futureDate), now); !ok || d != 12*time.Second {
		t.Fatalf("future HTTP-date Retry-After: got (%v, %v)", d, ok)
	}
	pastDate := now.Add(-10 * time.Second).Format(http.TimeFormat)
	if d, ok := retryAfter(makeResp("Retry-After", pastDate), now); !ok || d != 0 {
		t.Fatalf("past HTTP-date Retry-After: got (%v, %v)", d, ok)
	}

	if d, ok := retryAfter(makeResp("X-Rate-Limit-Reset", strconv.FormatInt(now.Add(10*time.Second).Unix(), 10)), now); !ok || d != 10*time.Second {
		t.Fatalf("future X-Rate-Limit-Reset: got (%v, %v)", d, ok)
	}
	if d, ok := retryAfter(makeResp("X-Rate-Limit-Reset", "100"), now); !ok || d != 0 {
		t.Fatalf("past X-Rate-Limit-Reset: got (%v, %v)", d, ok)
	}
	if d, ok := retryAfter(makeResp("", ""), now); ok || d != 0 {
		t.Fatalf("absent headers: got (%v, %v), want (0, false)", d, ok)
	}
}

func TestHTTPXCoverageRedirectGuardAndGetJSONNilOut(t *testing.T) {
	first, _ := http.NewRequest(http.MethodGet, "https://api.example.test/start", nil)
	same, _ := http.NewRequest(http.MethodGet, "https://api.example.test/next", nil)
	cross, _ := http.NewRequest(http.MethodGet, "https://other.example.test/next", nil)

	if err := refuseCrossOriginRedirect(same, []*http.Request{first}); err != nil {
		t.Fatalf("same-origin redirect should be allowed: %v", err)
	}
	if err := refuseCrossOriginRedirect(cross, []*http.Request{first}); err == nil {
		t.Fatal("cross-origin redirect must be refused")
	}
	tenVia := make([]*http.Request, 10)
	for i := range tenVia {
		tenVia[i] = first
	}
	if err := refuseCrossOriginRedirect(same, tenVia); err == nil {
		t.Fatal("10 redirects must be stopped")
	}

	// Shallow copy preserves caller's nil CheckRedirect.
	caller := &http.Client{Timeout: 3 * time.Second}
	cl := New("https://api.example.test", caller, nil, nil)
	if caller.CheckRedirect != nil {
		t.Fatal("New must not mutate caller's *http.Client")
	}
	hc, ok := cl.doer.(*http.Client)
	if !ok || hc.CheckRedirect == nil {
		t.Fatal("New should install CheckRedirect on cloned *http.Client")
	}

	// GetJSON with out == nil discards body without error.
	c := New("https://api.example.test", httpxCoverageDoer{fn: func(_ *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"ignored":true}`)),
			Header:     make(http.Header),
		}, nil
	}}, nil, nil)
	if err := c.GetJSON(context.Background(), "/discard", nil, nil); err != nil {
		t.Fatalf("GetJSON(nil out): %v", err)
	}
}
