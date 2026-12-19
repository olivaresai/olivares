// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package delivery

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type deliveryCoverageDoer struct {
	fn func(req *http.Request) (*http.Response, error)
}

func (d deliveryCoverageDoer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

type failingReader struct {
	err error
}

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }
func (f failingReader) Close() error             { return nil }

func TestDeliveryCoverageOptionsDefaultsAndRetryableOverride(t *testing.T) {
	var zero Options
	if zero.maxAttempts() != defaultMaxAttempts {
		t.Fatalf("maxAttempts = %d, want %d", zero.maxAttempts(), defaultMaxAttempts)
	}
	if zero.baseDelay() != defaultBaseDelay {
		t.Fatalf("baseDelay = %v, want %v", zero.baseDelay(), defaultBaseDelay)
	}
	if zero.maxDelay() != defaultMaxDelay {
		t.Fatalf("maxDelay = %v, want %v", zero.maxDelay(), defaultMaxDelay)
	}
	if !zero.retryable(http.StatusInternalServerError) || zero.retryable(http.StatusBadRequest) {
		t.Fatal("default retryable mismatch")
	}

	custom := Options{
		MaxAttempts: 2,
		BaseDelay:   10 * time.Millisecond,
		MaxDelay:    50 * time.Millisecond,
		Retryable:   func(status int) bool { return status == http.StatusTooManyRequests },
	}
	if custom.maxAttempts() != 2 || custom.baseDelay() != 10*time.Millisecond || custom.maxDelay() != 50*time.Millisecond {
		t.Fatal("custom options getters mismatch")
	}
	if custom.retryable(http.StatusInternalServerError) || !custom.retryable(http.StatusTooManyRequests) {
		t.Fatal("custom Retryable override not honored")
	}

	// Nil doer defaults to a hardened *http.Client with its own transport and redirect guard and no total limit.
	c := New(nil, Options{})
	hc, ok := c.doer.(*http.Client)
	if !ok || hc == http.DefaultClient || hc.Timeout != 0 || hc.Transport == nil || hc.CheckRedirect == nil {
		t.Fatalf("New(nil, ...).doer = %#v, want hardened *http.Client", c.doer)
	}
}

func TestDeliveryCoverageBackoffExponentialCapAndJitter(t *testing.T) {
	c := New(nil, Options{
		BaseDelay: 100 * time.Millisecond,
		MaxDelay:  350 * time.Millisecond,
	})
	if d := c.backoff(1, 200*time.Millisecond); d != 200*time.Millisecond {
		t.Fatalf("retryAfter within cap = %v, want 200ms", d)
	}
	if d := c.backoff(1, 900*time.Millisecond); d != 350*time.Millisecond {
		t.Fatalf("retryAfter above cap = %v, want 350ms", d)
	}
	if d := c.backoff(1, 0); d != 100*time.Millisecond {
		t.Fatalf("attempt 1 = %v, want 100ms", d)
	}
	if d := c.backoff(2, 0); d != 200*time.Millisecond {
		t.Fatalf("attempt 2 = %v, want 200ms", d)
	}
	if d := c.backoff(3, 0); d != 350*time.Millisecond {
		t.Fatalf("attempt 3 capped = %v, want 350ms", d)
	}

	// Jitter clamps negative values to 0 and >=1 to 0.999.
	cNeg := New(nil, Options{BaseDelay: 100 * time.Millisecond, Jitter: func() float64 { return -5 }})
	if d := cNeg.backoff(1, 0); d != 100*time.Millisecond {
		t.Fatalf("negative jitter should clamp to 0, got %v", d)
	}
	cHigh := New(nil, Options{BaseDelay: 100 * time.Millisecond, Jitter: func() float64 { return 2.5 }})
	dHigh := cHigh.backoff(1, 0)
	if dHigh < 49*time.Millisecond || dHigh > 51*time.Millisecond {
		t.Fatalf("high jitter should clamp near 50ms, got %v", dHigh)
	}
}

func TestDeliveryCoverageSleepDefaultTimer(t *testing.T) {
	c := New(nil, Options{})

	if err := c.sleep(context.Background(), 0); err != nil {
		t.Fatalf("sleep(0) = %v, want nil", err)
	}
	if err := c.sleep(context.Background(), time.Millisecond); err != nil {
		t.Fatalf("sleep(1ms) = %v, want nil", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.sleep(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("sleep(0) with canceled ctx = %v, want context.Canceled", err)
	}
	if err := c.sleep(ctx, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("sleep(1s) with canceled ctx = %v, want context.Canceled", err)
	}
}

func TestDeliveryCoverageSafeURLAndUnwrapURLError(t *testing.T) {
	if got := safeURL("https://user:pass@hooks.example.test/secret/path?k=v"); got != "https://hooks.example.test" {
		t.Fatalf("safeURL = %q", got)
	}
	if got := safeURL("/relative-only"); got != "<redacted-url>" {
		t.Fatalf("safeURL relative = %q", got)
	}
	if got := safeURL("://bad"); got != "<redacted-url>" {
		t.Fatalf("safeURL unparsable = %q", got)
	}

	inner := errors.New("connection reset")
	if got := unwrapURLError(&url.Error{Op: "Post", URL: "https://secret", Err: inner}); got != inner {
		t.Fatalf("unwrapURLError = %v, want %v", got, inner)
	}
	if got := unwrapURLError(inner); got != inner {
		t.Fatalf("unwrapURLError plain = %v, want %v", got, inner)
	}
	nilInner := &url.Error{Op: "Post", URL: "https://secret", Err: nil}
	if got := unwrapURLError(nilInner); got != nilInner {
		t.Fatalf("unwrapURLError nil inner = %v, want original", got)
	}
}

func TestDeliveryCoverageParseRetryAfterEdgeCases(t *testing.T) {
	if d := parseRetryAfter(""); d != 0 {
		t.Fatalf("empty = %v, want 0", d)
	}
	if d := parseRetryAfter("  -5  "); d != 0 {
		t.Fatalf("negative = %v, want 0", d)
	}
	if d := parseRetryAfter("0"); d != 0 {
		t.Fatalf("zero = %v, want 0", d)
	}
	if d := parseRetryAfter("garbage"); d != 0 {
		t.Fatalf("garbage = %v, want 0", d)
	}
	past := time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat)
	if d := parseRetryAfter(past); d != 0 {
		t.Fatalf("past HTTP-date = %v, want 0", d)
	}
	future := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	if d := parseRetryAfter(future); d <= 0 || d > 31*time.Second {
		t.Fatalf("future HTTP-date = %v, want (0, 31s]", d)
	}
}

func TestDeliveryCoverageSendBuildRequestAndBodyReadError(t *testing.T) {
	calls := 0
	c := New(deliveryCoverageDoer{fn: func(_ *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("should not be called")
	}}, Options{MaxAttempts: 3})

	// Malformed URL fails immediately without retry.
	res, err := c.Send(context.Background(), Request{URL: "http://\x7fbad"})
	if err == nil || !strings.Contains(err.Error(), "build request") || res.Attempts != 1 || calls != 0 {
		t.Fatalf("expected 1-attempt build request error, got res=%+v err=%v calls=%d", res, err, calls)
	}

	// Custom HTTP method + body read error on 200 sets BodyComplete=false and BodyErr.
	readBoom := errors.New("stream truncated")
	var gotMethod string
	c2 := New(deliveryCoverageDoer{fn: func(req *http.Request) (*http.Response, error) {
		gotMethod = req.Method
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       failingReader{err: readBoom},
			Header:     make(http.Header),
		}, nil
	}}, Options{MaxAttempts: 1})

	res2, err2 := c2.Send(context.Background(), Request{
		Method: http.MethodPut,
		URL:    "https://hooks.example.test/receive",
		Body:   []byte(`{"ok":true}`),
	})
	if err2 != nil {
		t.Fatalf("expected nil error on 200 with body read failure, got %v", err2)
	}
	if gotMethod != http.MethodPut {
		t.Fatalf("method = %q, want PUT", gotMethod)
	}
	if res2.BodyComplete || !errors.Is(res2.BodyErr, readBoom) {
		t.Fatalf("expected BodyComplete=false and BodyErr=readBoom, got %+v", res2)
	}
}
