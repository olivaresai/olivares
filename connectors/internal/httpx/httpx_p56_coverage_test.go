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

type doerFuncP56 func(req *http.Request) (*http.Response, error)

func (f doerFuncP56) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestNewRedirectHardeningDoesNotMutateCallerClientP56(t *testing.T) {
	cNil := New("https://api.example.com/", nil, nil, nil)
	hcNil, ok := cNil.doer.(*http.Client)
	if !ok || hcNil.CheckRedirect == nil {
		t.Fatalf("New(nil) did not install hardened *http.Client: %T", cNil.doer)
	}
	if cNil.base != "https://api.example.com" {
		t.Fatalf("base trailing slash not trimmed: %q", cNil.base)
	}

	caller := &http.Client{Timeout: 5 * time.Second}
	cCopy := New("https://api.example.com", caller, nil, nil)
	if caller.CheckRedirect != nil {
		t.Fatal("New mutated caller's CheckRedirect")
	}
	hcCopy, ok := cCopy.doer.(*http.Client)
	if !ok || hcCopy == caller || hcCopy.CheckRedirect == nil {
		t.Fatal("New did not shallow-copy caller client with redirect guard")
	}

	customCalled := false
	customPolicy := func(*http.Request, []*http.Request) error {
		customCalled = true
		return nil
	}
	callerWithPolicy := &http.Client{
		CheckRedirect: customPolicy,
		Timeout:       5 * time.Second,
		Transport:     defaultHTTPTransport,
	}
	cKeep := New("https://api.example.com", callerWithPolicy, nil, nil)
	hcKeep, ok := cKeep.doer.(*http.Client)
	if !ok || hcKeep != callerWithPolicy {
		t.Fatal("New replaced caller client that already had CheckRedirect, Timeout, and Transport")
	}
	_ = hcKeep.CheckRedirect(nil, nil)
	if !customCalled {
		t.Fatal("preserved CheckRedirect was not the caller's policy")
	}

	// Direct checks on refuseCrossOriginRedirect.
	firstReq, _ := http.NewRequest(http.MethodGet, "https://api.example.com/v1/users", nil)
	sameReq, _ := http.NewRequest(http.MethodGet, "https://API.EXAMPLE.COM:443/v2/users", nil)
	crossReq, _ := http.NewRequest(http.MethodGet, "https://evil.example.net/steal", nil)

	if err := refuseCrossOriginRedirect(sameReq, []*http.Request{firstReq}); err != nil {
		t.Fatalf("same-origin redirect rejected: %v", err)
	}
	if err := refuseCrossOriginRedirect(crossReq, []*http.Request{firstReq}); err == nil || !strings.Contains(err.Error(), "cross-origin redirect") {
		t.Fatalf("cross-origin redirect err = %v, want refusal", err)
	}
	tenVia := make([]*http.Request, 10)
	for i := range tenVia {
		tenVia[i] = firstReq
	}
	if err := refuseCrossOriginRedirect(sameReq, tenVia); err == nil || !strings.Contains(err.Error(), "10 redirects") {
		t.Fatalf("10-hop redirect err = %v, want limit error", err)
	}
}

func TestOriginEqualAndEffectivePortP56(t *testing.T) {
	mustURL := func(raw string) *url.URL {
		t.Helper()
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("url.Parse(%q): %v", raw, err)
		}
		return u
	}

	cases := []struct {
		name string
		a, b string
		want bool
	}{
		{"https implicit and explicit 443", "https://api.example.com/a", "HTTPS://API.EXAMPLE.COM:443/b", true},
		{"http implicit and explicit 80", "http://api.example.com", "http://api.example.com:80/x", true},
		{"different schemes", "https://api.example.com", "http://api.example.com", false},
		{"different ports", "https://api.example.com:8443", "https://api.example.com:443", false},
		{"different hosts", "https://a.example.com", "https://b.example.com", false},
		{"custom scheme default port empty", "ftp://files.example.com/a", "ftp://files.example.com/b", true},
		{"custom scheme explicit port mismatch", "ftp://files.example.com:21/a", "ftp://files.example.com/b", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := originEqual(mustURL(tc.a), mustURL(tc.b)); got != tc.want {
				t.Fatalf("originEqual(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}

	if got := effectivePort(mustURL("ftp://files.example.com")); got != "" {
		t.Fatalf("effectivePort(ftp) = %q, want empty", got)
	}
	if got := effectivePort(mustURL("https://api.example.com:9443")); got != "9443" {
		t.Fatalf("effectivePort(https:9443) = %q, want 9443", got)
	}
}

func TestClientURLAndSameOriginValidationP56(t *testing.T) {
	c := New("https://dir.example.com/api/", doerFuncP56(nil), nil, nil)

	if got, err := c.url("users"); err != nil || got != "https://dir.example.com/api/users" {
		t.Fatalf("url(users) = (%q, %v)", got, err)
	}
	if got, err := c.url("/groups"); err != nil || got != "https://dir.example.com/api/groups" {
		t.Fatalf("url(/groups) = (%q, %v)", got, err)
	}
	if got, err := c.url("https://dir.example.com:443/api/users?page=2"); err != nil || got != "https://dir.example.com:443/api/users?page=2" {
		t.Fatalf("same-origin absolute url = (%q, %v)", got, err)
	}
	if _, err := c.url("https://other.example.net/api/users"); err == nil || !strings.Contains(err.Error(), "cross-origin pagination link") {
		t.Fatalf("cross-origin err = %v, want refusal", err)
	}

	baseless := New("", doerFuncP56(nil), nil, nil)
	if got, err := baseless.url("https://any.example.org/jwks"); err != nil || got != "https://any.example.org/jwks" {
		t.Fatalf("baseless url = (%q, %v)", got, err)
	}

	badBase := New("not-a-valid-base", doerFuncP56(nil), nil, nil)
	if _, err := badBase.url("https://dir.example.com/next"); err == nil || !strings.Contains(err.Error(), "configured base is unparseable") {
		t.Fatalf("bad base err = %v, want unparseable base error", err)
	}
}

func TestRetryAfterHTTPDateAndXRateLimitResetP56(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	mkResp := func(k, v string) *http.Response {
		h := make(http.Header)
		if k != "" {
			h.Set(k, v)
		}
		return &http.Response{Header: h}
	}

	if d, ok := retryAfter(mkResp("Retry-After", "0"), now); !ok || d != 0 {
		t.Fatalf("Retry-After 0 = (%v, %v), want (0, true)", d, ok)
	}
	if d, ok := retryAfter(mkResp("Retry-After", "15"), now); !ok || d != 15*time.Second {
		t.Fatalf("Retry-After 15 = (%v, %v), want (15s, true)", d, ok)
	}
	if d, ok := retryAfter(mkResp("Retry-After", "999999"), now); !ok || d != maxRetryAfter+time.Second {
		t.Fatalf("Retry-After oversized = (%v, %v), want (%v, true)", d, ok, maxRetryAfter+time.Second)
	}

	futureDate := now.Add(20 * time.Second).Format(http.TimeFormat)
	if d, ok := retryAfter(mkResp("Retry-After", futureDate), now); !ok || d != 20*time.Second {
		t.Fatalf("Retry-After future date = (%v, %v), want (20s, true)", d, ok)
	}
	pastDate := now.Add(-10 * time.Second).Format(http.TimeFormat)
	if d, ok := retryAfter(mkResp("Retry-After", pastDate), now); !ok || d != 0 {
		t.Fatalf("Retry-After past date = (%v, %v), want (0, true)", d, ok)
	}

	futureEpoch := now.Add(12 * time.Second).Unix()
	if d, ok := retryAfter(mkResp("X-Rate-Limit-Reset", strconv.FormatInt(futureEpoch, 10)), now); !ok || d != 12*time.Second {
		t.Fatalf("X-Rate-Limit-Reset future = (%v, %v), want (12s, true)", d, ok)
	}
	if d, ok := retryAfter(mkResp("X-Rate-Limit-Reset", "100"), now); !ok || d != 0 {
		t.Fatalf("X-Rate-Limit-Reset past = (%v, %v), want (0, true)", d, ok)
	}
	if d, ok := retryAfter(mkResp("Retry-After", "garbage"), now); ok || d != 0 {
		t.Fatalf("invalid header = (%v, %v), want (0, false)", d, ok)
	}
}

func TestGetJSONNilOutDecodeErrorAndGetRawStatusErrorP56(t *testing.T) {
	t.Run("GetJSON with nil out discards 200 body and sends static headers", func(t *testing.T) {
		var gotAccept, gotVer, gotAuth string
		c := New("https://api.example.com", doerFuncP56(func(req *http.Request) (*http.Response, error) {
			gotAccept = req.Header.Get("Accept")
			gotVer = req.Header.Get("X-API-Version")
			gotAuth = req.Header.Get("Authorization")
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"ignored":true}`)),
				Header:     make(http.Header),
			}, nil
		}), Bearer(""), map[string]string{"X-API-Version": "2026-01"})

		if err := c.GetJSON(context.Background(), "/ping", url.Values{"q": {"1"}}, nil); err != nil {
			t.Fatalf("GetJSON(nil out): %v", err)
		}
		if gotAccept != "application/json" || gotVer != "2026-01" || gotAuth != "" {
			t.Fatalf("headers = (Accept=%q, Ver=%q, Auth=%q)", gotAccept, gotVer, gotAuth)
		}
	})

	t.Run("GetJSON decode error and GetRaw non-2xx StatusError", func(t *testing.T) {
		cBadJSON := New("https://api.example.com", doerFuncP56(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{not-json`)),
				Header:     make(http.Header),
			}, nil
		}), nil, nil)
		var out map[string]any
		if err := cBadJSON.GetJSON(context.Background(), "/broken", nil, &out); err == nil || !strings.Contains(err.Error(), "decode /broken") {
			t.Fatalf("decode err = %v, want decode /broken", err)
		}

		cErr := New("https://api.example.com", doerFuncP56(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusForbidden,
				Body:       io.NopCloser(strings.NewReader("missing scope")),
				Header:     http.Header{"X-Request-Id": {"req-56"}},
			}, nil
		}), Header("X-Api-Key", "secret-val", "secret-val"), nil)

		resp, err := cErr.GetRaw(context.Background(), "/admin", nil)
		if resp == nil || resp.Header.Get("X-Request-Id") != "req-56" {
			t.Fatalf("GetRaw non-2xx should still return response headers: %+v", resp)
		}
		var se *StatusError
		if !errors.As(err, &se) || se.Status != http.StatusForbidden || se.Path != "/admin" {
			t.Fatalf("GetRaw err = %v, want *StatusError 403 /admin", err)
		}
		if !strings.Contains(se.Error(), "status 403") {
			t.Fatalf("StatusError.Error() = %q", se.Error())
		}
	})

	t.Run("stripURLUserinfo and displayPath edge cases", func(t *testing.T) {
		plain := errors.New("plain error")
		if got := stripURLUserinfo(plain); got != plain {
			t.Fatalf("stripURLUserinfo(plain) changed non-url error")
		}
		unparsable := &url.Error{Op: "Get", URL: "https://user:pass@host:badport", Err: errors.New("fail")}
		if got := stripURLUserinfo(unparsable); !strings.Contains(got.Error(), "[unparsable URL not shown]") || strings.Contains(got.Error(), "pass") {
			t.Fatalf("stripURLUserinfo(unparsable) = %q", got.Error())
		}
		if got := displayPath("https://user:pass@host:badport"); got != "[unparsable URL not shown]" {
			t.Fatalf("displayPath(unparsable) = %q", got)
		}
		if got := displayPath("https://user:secret@api.example.com/v1"); got != "https://api.example.com/v1" {
			t.Fatalf("displayPath(userinfo) = %q", got)
		}
	})
}
