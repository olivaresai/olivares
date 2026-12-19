// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package olivares

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewValidationAndOptions(t *testing.T) {
	t.Run("rejects invalid endpoints", func(t *testing.T) {
		cases := []struct {
			name     string
			endpoint string
		}{
			{name: "empty", endpoint: ""},
			{name: "bare word", endpoint: "not-a-url"},
			{name: "relative path", endpoint: "/v1/agents"},
			{name: "missing host", endpoint: "https://"},
			{name: "missing scheme", endpoint: "api.example:8443"},
			{name: "control character", endpoint: "https://api.example/\x7f"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := New(tc.endpoint, "olvk_test"); err == nil {
					t.Errorf("New(%q) = nil error, want error", tc.endpoint)
				}
			})
		}
	})

	t.Run("normalizes trailing slash and applies options", func(t *testing.T) {
		var gotPath, gotUA, gotAuth, gotTenant string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotUA = r.Header.Get("User-Agent")
			gotAuth = r.Header.Get("Authorization")
			gotTenant = r.Header.Get("X-Olivares-Tenant")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)

		c, err := New(
			srv.URL+"/",
			"",
			WithTenant("tenant-a"),
			WithUserAgent("custom-app/2.1"),
			WithMaxRetries(0),
		)
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		if _, err := c.do(context.Background(), http.MethodGet, "/v1/ping", "/v1/ping", nil); err != nil {
			t.Fatalf("do() error = %v", err)
		}
		if gotPath != "/v1/ping" {
			t.Errorf("path = %q, want /v1/ping (no double slash)", gotPath)
		}
		wantUA := "custom-app/2.1 olivares-client-go/" + Version + " (api " + APIVersion + ")"
		if gotUA != wantUA {
			t.Errorf("User-Agent = %q, want %q", gotUA, wantUA)
		}
		if gotAuth != "" {
			t.Errorf("Authorization = %q, want empty when token is empty", gotAuth)
		}
		if gotTenant != "tenant-a" {
			t.Errorf("X-Olivares-Tenant = %q, want tenant-a", gotTenant)
		}
	})

	t.Run("default deprecation handler does not panic", func(t *testing.T) {
		c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Deprecation", "@1780272000")
			w.Header().Set("Sunset", "Thu, 01 Jun 2028 00:00:00 GMT")
			_, _ = w.Write([]byte(`{}`))
		}))
		if _, err := c.do(context.Background(), http.MethodGet, "/v1/old", "/v1/old", nil); err != nil {
			t.Fatalf("do() error = %v", err)
		}
	})
}

func TestAPIErrorFormattingAndFallback(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		requestID  string
		wantCode   string
		wantMsg    string
		wantString string
	}{
		{
			name:       "structured error envelope",
			status:     http.StatusForbidden,
			body:       `{"error":{"code":"forbidden","message":"access denied"}}`,
			requestID:  "req-101",
			wantCode:   "forbidden",
			wantMsg:    "access denied",
			wantString: "olivares: access denied (forbidden 403, request req-101)",
		},
		{
			name:       "plain text body fallback",
			status:     http.StatusBadGateway,
			body:       "  upstream gateway error \n",
			requestID:  "req-502",
			wantCode:   "http_502",
			wantMsg:    "upstream gateway error",
			wantString: "olivares: upstream gateway error (http_502 502, request req-502)",
		},
		{
			name:       "empty body fallback",
			status:     http.StatusInternalServerError,
			body:       "",
			requestID:  "",
			wantCode:   "http_500",
			wantMsg:    "",
			wantString: "olivares:  (http_500 500, request )",
		},
		{
			name:       "json without error code falls back",
			status:     http.StatusUnprocessableEntity,
			body:       `{"error":{"code":"","message":"ignored"},"detail":"raw"}`,
			requestID:  "req-422",
			wantCode:   "http_422",
			wantMsg:    `{"error":{"code":"","message":"ignored"},"detail":"raw"}`,
			wantString: `olivares: {"error":{"code":"","message":"ignored"},"detail":"raw"} (http_422 422, request req-422)`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: tc.status,
				Header:     http.Header{},
			}
			if tc.requestID != "" {
				resp.Header.Set("X-Request-ID", tc.requestID)
			}
			ae := apiError(resp, []byte(tc.body))
			if ae.Status != tc.status || ae.Code != tc.wantCode || ae.Message != tc.wantMsg || ae.RequestID != tc.requestID {
				t.Errorf("apiError() = %+v, want status=%d code=%q msg=%q reqID=%q",
					ae, tc.status, tc.wantCode, tc.wantMsg, tc.requestID)
			}
			if got := ae.Error(); got != tc.wantString {
				t.Errorf("Error() = %q, want %q", got, tc.wantString)
			}
		})
	}
}

func TestDoRawMapsErrorsToAPIError(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", "req-raw-401")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"invalid token"}}`))
	}))

	_, err := c.doRaw(context.Background(), http.MethodGet, "/metrics", "/metrics")
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatalf("err = %v, want *APIError", err)
	}
	if ae.Status != http.StatusUnauthorized || ae.Code != "unauthorized" || ae.RequestID != "req-raw-401" {
		t.Errorf("APIError = %+v", ae)
	}
}

func TestJSONDecodingAndTypedSeams(t *testing.T) {
	t.Run("do returns nil map for empty 204 body", func(t *testing.T) {
		c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		out, err := c.do(context.Background(), http.MethodDelete, "/v1/items/{id}", "/v1/items/1", nil)
		if err != nil || out != nil {
			t.Fatalf("do() = (%v, %v), want (nil, nil)", out, err)
		}
	})

	t.Run("do rejects non-object JSON responses", func(t *testing.T) {
		for _, body := range []string{`[1,2,3]`, `"scalar"`, `{broken`} {
			t.Run(body, func(t *testing.T) {
				c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = w.Write([]byte(body))
				}))
				_, err := c.do(context.Background(), http.MethodGet, "/v1/bad", "/v1/bad", nil)
				if err == nil || !strings.Contains(err.Error(), "response is not a JSON object") {
					t.Errorf("err = %v, want non-object JSON error", err)
				}
			})
		}
	})

	t.Run("doTyped handles valid, empty, and mismatched JSON", func(t *testing.T) {
		type sample struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		}

		cValid, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"name":"alpha","count":7}`))
		}))
		var got sample
		if err := cValid.doTyped(context.Background(), http.MethodGet, "/v1/sample", "/v1/sample", nil, &got); err != nil {
			t.Fatalf("doTyped(valid) error = %v", err)
		}
		if got.Name != "alpha" || got.Count != 7 {
			t.Errorf("doTyped(valid) = %+v, want {alpha 7}", got)
		}

		cEmpty, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("   \n\t "))
		}))
		var empty sample
		if err := cEmpty.doTyped(context.Background(), http.MethodGet, "/v1/sample", "/v1/sample", nil, &empty); err != nil {
			t.Fatalf("doTyped(empty) error = %v", err)
		}
		if empty != (sample{}) {
			t.Errorf("doTyped(empty) = %+v, want zero value", empty)
		}

		cBad, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"count":"not-an-int"}`))
		}))
		var mismatched sample
		err := cBad.doTyped(context.Background(), http.MethodGet, "/v1/sample", "/v1/sample", nil, &mismatched)
		if err == nil || !strings.Contains(err.Error(), "response does not match the typed contract") {
			t.Errorf("doTyped(mismatch) err = %v, want typed contract error", err)
		}
	})

	t.Run("unmarshalable request body fails before network call", func(t *testing.T) {
		var calls atomic.Int32
		c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := c.do(context.Background(), http.MethodPost, "/v1/items", "/v1/items", make(chan int))
		if err == nil || !strings.Contains(err.Error(), "encode request body") {
			t.Fatalf("err = %v, want encode request body error", err)
		}
		if calls.Load() != 0 {
			t.Errorf("server received %d requests, want 0", calls.Load())
		}
	})
}

func TestRequestOptionsHeadersTenantAndQuery(t *testing.T) {
	var gotQuery string
	var gotTenant, gotIfMatch, gotExtra string
	var gotAccept, gotContentType string
	var gotBody string

	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		gotTenant = r.Header.Get("X-Olivares-Tenant")
		gotIfMatch = r.Header.Get("If-Match")
		gotExtra = r.Header.Get("X-Extra")
		gotAccept = r.Header.Get("Accept")
		gotContentType = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`{}`))
	}), WithTenant("default-t"))

	// Empty Tenant("") falls back to client default; Query appends repeated keys;
	// requestQuery overwrites its key; Header sets custom headers.
	_, err := c.do(
		context.Background(),
		http.MethodPost,
		"/v1/items",
		"/v1/items",
		map[string]any{"k": "v"},
		Tenant(""),
		Query("tag", "one"),
		Query("tag", "two"),
		requestQuery("limit", "10"),
		requestQuery("limit", "25"),
		Header("If-Match", `"etag-1"`),
		Header("X-Extra", "val"),
	)
	if err != nil {
		t.Fatalf("do() error = %v", err)
	}
	if gotTenant != "default-t" {
		t.Errorf("X-Olivares-Tenant = %q, want default-t", gotTenant)
	}
	if gotQuery != "limit=25&tag=one&tag=two" {
		t.Errorf("RawQuery = %q, want limit=25&tag=one&tag=two", gotQuery)
	}
	if gotIfMatch != `"etag-1"` || gotExtra != "val" {
		t.Errorf("headers If-Match=%q X-Extra=%q", gotIfMatch, gotExtra)
	}
	if gotAccept != "application/json" || gotContentType != "application/json" {
		t.Errorf("Accept=%q Content-Type=%q", gotAccept, gotContentType)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(gotBody), &decoded); err != nil || decoded["k"] != "v" {
		t.Errorf("body = %q, want JSON object with k=v", gotBody)
	}
}

func TestIsRetryableStatusMatrix(t *testing.T) {
	cases := []struct {
		status int
		method string
		code   string
		want   bool
	}{
		{http.StatusTooManyRequests, http.MethodGet, "rate_limited", true},
		{http.StatusTooManyRequests, http.MethodPost, "rate_limited", true},
		{http.StatusTooManyRequests, http.MethodPut, "rate_limited", true},
		{http.StatusTooManyRequests, http.MethodPatch, "rate_limited", true},
		{http.StatusTooManyRequests, http.MethodDelete, "rate_limited", true},
		{http.StatusTooManyRequests, http.MethodGet, CodeCommitOutcomeUnknown, false},
		{http.StatusServiceUnavailable, http.MethodGet, "not_leader", true},
		{http.StatusServiceUnavailable, http.MethodGet, CodeCommitOutcomeUnknown, false},
		{http.StatusServiceUnavailable, http.MethodPost, "not_leader", false},
		{http.StatusServiceUnavailable, http.MethodPut, "not_leader", false},
		{http.StatusServiceUnavailable, http.MethodPatch, "not_leader", false},
		{http.StatusServiceUnavailable, http.MethodDelete, "not_leader", false},
		{http.StatusBadRequest, http.MethodGet, "bad_request", false},
		{http.StatusUnauthorized, http.MethodGet, "unauthorized", false},
		{http.StatusForbidden, http.MethodGet, "forbidden", false},
		{http.StatusNotFound, http.MethodGet, "not_found", false},
		{http.StatusInternalServerError, http.MethodGet, "internal", false},
		{http.StatusBadGateway, http.MethodGet, "bad_gateway", false},
		{http.StatusGatewayTimeout, http.MethodGet, "gateway_timeout", false},
	}

	for _, tc := range cases {
		if got := isRetryableStatus(tc.status, tc.method, tc.code); got != tc.want {
			t.Errorf("isRetryableStatus(%d, %s, %q) = %t, want %t",
				tc.status, tc.method, tc.code, got, tc.want)
		}
	}
}

func TestRetryAfterOfParsing(t *testing.T) {
	cases := []struct {
		name   string
		header string
		want   time.Duration
	}{
		{name: "missing", header: "", want: 0},
		{name: "zero seconds", header: "0", want: 0},
		{name: "positive seconds", header: "12", want: 12 * time.Second},
		{name: "negative seconds ignored", header: "-5", want: 0},
		{name: "non-numeric ignored", header: "soon", want: 0},
		{name: "http date ignored", header: "Wed, 21 Oct 2026 07:28:00 GMT", want: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{Header: http.Header{}}
			if tc.header != "" {
				resp.Header.Set("Retry-After", tc.header)
			}
			if got := retryAfterOf(resp); got != tc.want {
				t.Errorf("retryAfterOf(%q) = %v, want %v", tc.header, got, tc.want)
			}
		})
	}
}

func TestRetryLinearBackoffZeroRetriesAndContextCancellation(t *testing.T) {
	t.Run("linear backoff when Retry-After absent", func(t *testing.T) {
		var calls atomic.Int32
		c, slept := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) <= 2 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"code":"rate_limited","message":"wait"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		}), WithMaxRetries(2))

		if _, err := c.do(context.Background(), http.MethodGet, "/v1/items", "/v1/items", nil); err != nil {
			t.Fatalf("do() error = %v", err)
		}
		want := []time.Duration{500 * time.Millisecond, 1000 * time.Millisecond}
		if len(*slept) != len(want) || (*slept)[0] != want[0] || (*slept)[1] != want[1] {
			t.Errorf("slept = %v, want %v", *slept, want)
		}
	})

	t.Run("WithMaxRetries(0) disables retries", func(t *testing.T) {
		var calls atomic.Int32
		c, slept := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"rate_limited","message":"wait"}}`))
		}), WithMaxRetries(0))

		_, err := c.do(context.Background(), http.MethodGet, "/v1/items", "/v1/items", nil)
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusTooManyRequests {
			t.Fatalf("err = %v, want 429 *APIError", err)
		}
		if calls.Load() != 1 || len(*slept) != 0 {
			t.Errorf("calls=%d slept=%v, want 1 call and no sleeps", calls.Load(), *slept)
		}
	})

	t.Run("context cancellation during retry sleep aborts immediately", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"rate_limited","message":"wait"}}`))
		}))
		t.Cleanup(srv.Close)

		c, err := New(srv.URL, "olvk_test", WithMaxRetries(2))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		c.sleep = func(sleepCtx context.Context, d time.Duration) error {
			cancel()
			return sleepCtx.Err()
		}
		_, err = c.do(ctx, http.MethodGet, "/v1/items", "/v1/items", nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if calls.Load() != 1 {
			t.Errorf("calls = %d, want 1", calls.Load())
		}
	})

	t.Run("client timeout surfaces without retrying", func(t *testing.T) {
		var calls atomic.Int32
		unblock := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			select {
			case <-unblock:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(func() {
			close(unblock)
			srv.Close()
		})

		hc := &http.Client{Timeout: 25 * time.Millisecond}
		c, err := New(srv.URL, "olvk_test", WithHTTPClient(hc), WithMaxRetries(2))
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.do(context.Background(), http.MethodGet, "/v1/slow", "/v1/slow", nil)
		if err == nil {
			t.Fatal("expected timeout error, got nil")
		}
		if calls.Load() != 1 {
			t.Errorf("calls = %d, want 1 (transport timeouts must not retry)", calls.Load())
		}
	})
}
