// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package delivery

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
)

type doerFuncP56 func(req *http.Request) (*http.Response, error)

func (f doerFuncP56) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

type errBodyP56 struct {
	data []byte
	err  error
	sent bool
}

func (b *errBodyP56) Read(p []byte) (int, error) {
	if !b.sent && len(b.data) > 0 {
		b.sent = true
		n := copy(p, b.data)
		return n, nil
	}
	return 0, b.err
}

func (b *errBodyP56) Close() error { return nil }

func TestNewNilDoerAndDefaultOptionsP56(t *testing.T) {
	c := New(nil, Options{})
	hc, ok := c.doer.(*http.Client)
	if !ok || hc == http.DefaultClient || hc.Timeout != 0 || hc.Transport == nil || hc.CheckRedirect == nil {
		t.Fatalf("New(nil, Options{}).doer = %#v, want hardened *http.Client", c.doer)
	}

	neg := Options{MaxAttempts: -2, BaseDelay: -time.Second, MaxDelay: 0}
	if got := neg.maxAttempts(); got != defaultMaxAttempts {
		t.Fatalf("maxAttempts() = %d, want %d", got, defaultMaxAttempts)
	}
	if got := neg.baseDelay(); got != defaultBaseDelay {
		t.Fatalf("baseDelay() = %v, want %v", got, defaultBaseDelay)
	}
	if got := neg.maxDelay(); got != defaultMaxDelay {
		t.Fatalf("maxDelay() = %v, want %v", got, defaultMaxDelay)
	}

	custom := Options{MaxAttempts: 2, BaseDelay: 25 * time.Millisecond, MaxDelay: 2 * time.Second}
	if got := custom.maxAttempts(); got != 2 {
		t.Fatalf("maxAttempts() = %d, want 2", got)
	}
	if got := custom.baseDelay(); got != 25*time.Millisecond {
		t.Fatalf("baseDelay() = %v, want 25ms", got)
	}
	if got := custom.maxDelay(); got != 2*time.Second {
		t.Fatalf("maxDelay() = %v, want 2s", got)
	}
}

func TestSendCustomRetryableOverrideP56(t *testing.T) {
	t.Run("narrowed override stops on 500", func(t *testing.T) {
		var calls int
		doer := doerFuncP56(func(req *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Body:       io.NopCloser(strings.NewReader("internal failure")),
				Header:     make(http.Header),
			}, nil
		})
		c := New(doer, Options{
			MaxAttempts: 4,
			Sleep:       func(context.Context, time.Duration) error { return nil },
			Retryable:   func(status int) bool { return status == http.StatusServiceUnavailable },
		})

		res, err := c.Send(context.Background(), Request{URL: "https://hooks.example.com/ingest"})
		if err == nil {
			t.Fatal("Send succeeded, want error")
		}
		if calls != 1 || res.Attempts != 1 || res.StatusCode != http.StatusInternalServerError {
			t.Fatalf("calls=%d res=%+v, want 1 attempt with 500", calls, res)
		}
	})

	t.Run("custom override retries 418 then succeeds", func(t *testing.T) {
		var calls int
		var methods []string
		doer := doerFuncP56(func(req *http.Request) (*http.Response, error) {
			calls++
			methods = append(methods, req.Method)
			if calls == 1 {
				return &http.Response{
					StatusCode: http.StatusTeapot,
					Body:       io.NopCloser(strings.NewReader("try again")),
					Header:     make(http.Header),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusAccepted,
				Body:       io.NopCloser(strings.NewReader("ok")),
				Header:     make(http.Header),
			}, nil
		})
		c := New(doer, Options{
			MaxAttempts: 3,
			Sleep:       func(context.Context, time.Duration) error { return nil },
			Retryable:   func(status int) bool { return status == http.StatusTeapot },
		})

		res, err := c.Send(context.Background(), Request{
			Method: http.MethodPut,
			URL:    "https://hooks.example.com/ingest",
			Header: map[string]string{"X-Test": "1"},
			Body:   []byte(`{"ok":true}`),
		})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		if calls != 2 || res.Attempts != 2 || res.StatusCode != http.StatusAccepted {
			t.Fatalf("calls=%d res=%+v, want 2 attempts with 202", calls, res)
		}
		if len(methods) != 2 || methods[0] != http.MethodPut || methods[1] != http.MethodPut {
			t.Fatalf("methods = %v, want [PUT PUT]", methods)
		}
	})
}

func TestBackoffClampingAndJitterBoundsP56(t *testing.T) {
	c := New(nil, Options{
		BaseDelay: 100 * time.Millisecond,
		MaxDelay:  300 * time.Millisecond,
	})

	if got := c.backoff(1, 2*time.Second); got != 300*time.Millisecond {
		t.Fatalf("backoff with oversized retryAfter = %v, want 300ms", got)
	}
	if got := c.backoff(1, 150*time.Millisecond); got != 150*time.Millisecond {
		t.Fatalf("backoff with in-range retryAfter = %v, want 150ms", got)
	}
	if got := c.backoff(1, 0); got != 100*time.Millisecond {
		t.Fatalf("backoff(1, 0) = %v, want 100ms", got)
	}
	if got := c.backoff(2, 0); got != 200*time.Millisecond {
		t.Fatalf("backoff(2, 0) = %v, want 200ms", got)
	}
	if got := c.backoff(5, 0); got != 300*time.Millisecond {
		t.Fatalf("backoff(5, 0) = %v, want cap 300ms", got)
	}

	cNeg := New(nil, Options{
		BaseDelay: 100 * time.Millisecond,
		MaxDelay:  time.Second,
		Jitter:    func() float64 { return -5.0 },
	})
	if got := cNeg.backoff(1, 0); got != 100*time.Millisecond {
		t.Fatalf("negative jitter should clamp to 0: got %v, want 100ms", got)
	}

	cHigh := New(nil, Options{
		BaseDelay: 1000 * time.Millisecond,
		MaxDelay:  2 * time.Second,
		Jitter:    func() float64 { return 2.5 },
	})
	maxJitter := 0.999
	wantHigh := time.Duration(float64(time.Second) * (1 - maxJitter*0.5))
	if got := cHigh.backoff(1, 0); got != wantHigh {
		t.Fatalf("high jitter = %v, want %v", got, wantHigh)
	}

	cMid := New(nil, Options{
		BaseDelay: 200 * time.Millisecond,
		MaxDelay:  time.Second,
		Jitter:    func() float64 { return 0.5 },
	})
	if got := cMid.backoff(1, 0); got != 150*time.Millisecond {
		t.Fatalf("mid jitter = %v, want 150ms", got)
	}
}

func TestParseRetryAfterHTTPDateAndEdgeCasesP56(t *testing.T) {
	if got := parseRetryAfter(""); got != 0 {
		t.Fatalf("parseRetryAfter(empty) = %v, want 0", got)
	}
	if got := parseRetryAfter("   "); got != 0 {
		t.Fatalf("parseRetryAfter(spaces) = %v, want 0", got)
	}
	if got := parseRetryAfter("-10"); got != 0 {
		t.Fatalf("parseRetryAfter(-10) = %v, want 0", got)
	}
	if got := parseRetryAfter("not-a-date"); got != 0 {
		t.Fatalf("parseRetryAfter(invalid) = %v, want 0", got)
	}

	past := time.Now().Add(-5 * time.Minute).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(past); got != 0 {
		t.Fatalf("parseRetryAfter(past HTTP-date) = %v, want 0", got)
	}

	future := time.Now().Add(2 * time.Minute).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(future); got <= 0 || got > 3*time.Minute {
		t.Fatalf("parseRetryAfter(future HTTP-date) = %v, want (0, 3m]", got)
	}

	const maxDuration time.Duration = 1<<63 - 1
	if got := parseRetryAfter("999999999999999999"); got != maxDuration {
		t.Fatalf("parseRetryAfter(overflow) = %v, want maxDuration", got)
	}
}

func TestAttemptExactBudgetBoundaryAndReadErrorP56(t *testing.T) {
	t.Run("exact budget is complete", func(t *testing.T) {
		exact := bytes.Repeat([]byte("a"), maxBodyExcerpt)
		c := New(doerFuncP56(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(exact)),
				Header:     make(http.Header),
			}, nil
		}), Options{MaxAttempts: 1})

		res, err := c.Send(context.Background(), Request{URL: "https://hooks.example.com/ok"})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		if !res.BodyComplete || res.BodyErr != nil || len(res.RawBody) != maxBodyExcerpt {
			t.Fatalf("exact budget res: complete=%v err=%v len=%d", res.BodyComplete, res.BodyErr, len(res.RawBody))
		}
	})

	t.Run("one byte over budget marks incomplete", func(t *testing.T) {
		over := bytes.Repeat([]byte("b"), maxBodyExcerpt+1)
		c := New(doerFuncP56(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(over)),
				Header:     make(http.Header),
			}, nil
		}), Options{MaxAttempts: 1})

		res, err := c.Send(context.Background(), Request{URL: "https://hooks.example.com/over"})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		if res.BodyComplete || res.BodyErr != nil || len(res.RawBody) != maxBodyExcerpt {
			t.Fatalf("over budget res: complete=%v err=%v len=%d", res.BodyComplete, res.BodyErr, len(res.RawBody))
		}
	})

	t.Run("body read error omits diagnostic and marks incomplete", func(t *testing.T) {
		readFail := errors.New("stream reset")
		c := New(doerFuncP56(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       &errBodyP56{data: []byte("partial"), err: readFail},
				Header:     make(http.Header),
			}, nil
		}), Options{MaxAttempts: 1})

		res, err := c.Send(context.Background(), Request{URL: "https://hooks.example.com/fail"})
		if err == nil {
			t.Fatal("Send succeeded on 502, want error")
		}
		if res.BodyComplete || !errors.Is(res.BodyErr, readFail) || res.Body != redact.OmittedHTTPError {
			t.Fatalf("read error res: complete=%v err=%v body=%q", res.BodyComplete, res.BodyErr, res.Body)
		}
	})

	t.Run("malformed URL fails immediately without retry", func(t *testing.T) {
		var calls int
		c := New(doerFuncP56(func(req *http.Request) (*http.Response, error) {
			calls++
			return nil, errors.New("unexpected")
		}), Options{
			MaxAttempts: 3,
			Sleep:       func(context.Context, time.Duration) error { return nil },
		})

		res, err := c.Send(context.Background(), Request{URL: "://bad-url"})
		if err == nil || !strings.Contains(err.Error(), "build request") {
			t.Fatalf("err = %v, want build request error", err)
		}
		if calls != 0 || res.Attempts != 1 {
			t.Fatalf("calls=%d attempts=%d, want 0 calls and 1 attempt", calls, res.Attempts)
		}
	})
}
