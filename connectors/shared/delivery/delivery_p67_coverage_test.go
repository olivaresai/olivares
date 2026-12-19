// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package delivery

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type p67DoerFunc func(*http.Request) (*http.Response, error)

func (f p67DoerFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func p67HTTPResp(status int, body string, headers map[string]string) *http.Response {
	h := make(http.Header)
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestNewDefaultMethodHeadersAndSuccessP67(t *testing.T) {
	var gotMethod string
	var gotAuth string
	var gotBody []byte

	client := New(p67DoerFunc(func(req *http.Request) (*http.Response, error) {
		gotMethod = req.Method
		gotAuth = req.Header.Get("Authorization")
		b, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		gotBody = b
		return p67HTTPResp(http.StatusAccepted, `{"accepted":true}`, nil), nil
	}), Options{})

	res, err := client.Send(context.Background(), Request{
		URL:    "https://collector.example.invalid/v1/events",
		Header: map[string]string{"Authorization": "Bearer fixture-token-p67"},
		Body:   []byte(`{"event":"ok"}`),
	})
	if err != nil {
		t.Fatalf("Send returned unexpected error: %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("default HTTP method = %q, want %q", gotMethod, http.MethodPost)
	}
	if gotAuth != "Bearer fixture-token-p67" {
		t.Errorf("Authorization header = %q, want %q", gotAuth, "Bearer fixture-token-p67")
	}
	if !bytes.Equal(gotBody, []byte(`{"event":"ok"}`)) {
		t.Errorf("request body = %q, want %q", gotBody, `{"event":"ok"}`)
	}
	if res.StatusCode != http.StatusAccepted || res.Attempts != 1 {
		t.Errorf("result = %+v, want status 202 and 1 attempt", res)
	}
	if !res.BodyComplete || string(res.RawBody) != `{"accepted":true}` {
		t.Errorf("response body = (%q, complete=%v), want exact complete body", string(res.RawBody), res.BodyComplete)
	}
}

func TestSendRetriesTransientStatusWithRetryAfterAndJitterP67(t *testing.T) {
	var attempts int
	var sleeps []time.Duration

	client := New(p67DoerFunc(func(req *http.Request) (*http.Response, error) {
		attempts++
		switch attempts {
		case 1:
			return p67HTTPResp(http.StatusTooManyRequests, "slow down", map[string]string{"Retry-After": "2"}), nil
		case 2:
			return p67HTTPResp(http.StatusServiceUnavailable, "unavailable", nil), nil
		default:
			return p67HTTPResp(http.StatusOK, "delivered", nil), nil
		}
	}), Options{
		MaxAttempts: 4,
		BaseDelay:   100 * time.Millisecond,
		MaxDelay:    5 * time.Second,
		Jitter:      func() float64 { return 0.5 },
		Sleep: func(_ context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			return nil
		},
	})

	res, err := client.Send(context.Background(), Request{
		Method: http.MethodPut,
		URL:    "https://collector.example.invalid/v1/ingest",
		Body:   []byte("payload"),
	})
	if err != nil {
		t.Fatalf("Send failed after transient errors: %v", err)
	}
	if res.StatusCode != http.StatusOK || res.Attempts != 3 {
		t.Fatalf("result = %+v, want status 200 and 3 attempts", res)
	}
	if len(sleeps) != 2 {
		t.Fatalf("recorded sleeps = %v, want 2 delays", sleeps)
	}
	if sleeps[0] != 2*time.Second {
		t.Errorf("first sleep = %v, want 2s from Retry-After", sleeps[0])
	}
	if sleeps[1] != 150*time.Millisecond {
		t.Errorf("second sleep = %v, want 150ms (200ms * 0.75 jitter)", sleeps[1])
	}
}

func TestSendStopsImmediatelyOnTerminal4xxAndCustomRetryableP67(t *testing.T) {
	var defaultCalls int
	defaultClient := New(p67DoerFunc(func(req *http.Request) (*http.Response, error) {
		defaultCalls++
		return p67HTTPResp(http.StatusBadRequest, "bad request", nil), nil
	}), Options{
		MaxAttempts: 4,
		Sleep: func(context.Context, time.Duration) error {
			t.Fatal("sleep must not be called for terminal 4xx")
			return nil
		},
	})

	res, err := defaultClient.Send(context.Background(), Request{
		URL:  "https://collector.example.invalid/v1/events",
		Body: []byte("{}"),
	})
	if err == nil {
		t.Fatal("expected error for HTTP 400")
	}
	if defaultCalls != 1 || res.Attempts != 1 || res.StatusCode != http.StatusBadRequest {
		t.Fatalf("default 400 outcome = calls:%d res:%+v, want 1 attempt with status 400", defaultCalls, res)
	}

	var customCalls int
	customClient := New(p67DoerFunc(func(req *http.Request) (*http.Response, error) {
		customCalls++
		return p67HTTPResp(http.StatusInternalServerError, "server error", nil), nil
	}), Options{
		MaxAttempts: 4,
		Retryable: func(status int) bool {
			return status == http.StatusServiceUnavailable
		},
		Sleep: func(context.Context, time.Duration) error {
			t.Fatal("sleep must not be called when custom Retryable returns false")
			return nil
		},
	})

	res, err = customClient.Send(context.Background(), Request{
		URL:  "https://collector.example.invalid/v1/events",
		Body: []byte("{}"),
	})
	if err == nil {
		t.Fatal("expected error for non-retryable HTTP 500 under custom policy")
	}
	if customCalls != 1 || res.Attempts != 1 || res.StatusCode != http.StatusInternalServerError {
		t.Fatalf("custom 500 outcome = calls:%d res:%+v, want 1 attempt with status 500", customCalls, res)
	}
}

func TestSendAbortsOnCanceledContextAndRedactsSecretPathP67(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	var called bool
	client := New(p67DoerFunc(func(req *http.Request) (*http.Response, error) {
		called = true
		return p67HTTPResp(http.StatusOK, "ok", nil), nil
	}), Options{MaxAttempts: 3})

	res, err := client.Send(canceledCtx, Request{
		URL: "https://hooks.example.invalid/secret-webhook-token-p67",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if called || res.Attempts != 0 {
		t.Fatalf("canceled context should not issue HTTP call: called=%v attempts=%d", called, res.Attempts)
	}
	if strings.Contains(err.Error(), "secret-webhook-token-p67") {
		t.Errorf("error leaked secret webhook path: %v", err)
	}

	// Transport *url.Error must unwrap its cause while redacting the path/query.
	cause := errors.New("connection refused")
	errClient := New(p67DoerFunc(func(req *http.Request) (*http.Response, error) {
		return nil, &url.Error{Op: "Post", URL: req.URL.String(), Err: cause}
	}), Options{MaxAttempts: 1})

	_, err = errClient.Send(context.Background(), Request{
		URL: "https://hooks.example.invalid/services/T00/B00/top-secret-path-p67?key=hidden",
	})
	if !errors.Is(err, cause) {
		t.Fatalf("expected wrapped transport cause, got %v", err)
	}
	if strings.Contains(err.Error(), "top-secret-path-p67") || strings.Contains(err.Error(), "hidden") {
		t.Errorf("transport error leaked secret URL path or query: %v", err)
	}
}

func TestSendConcurrentSafetyAndBodyTruncationFlagP67(t *testing.T) {
	largeBody := strings.Repeat("x", 3000)
	var hits atomic.Int64

	client := New(p67DoerFunc(func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		if req.URL.Path == "/large" {
			return p67HTTPResp(http.StatusOK, largeBody, nil), nil
		}
		return p67HTTPResp(http.StatusOK, "short", nil), nil
	}), Options{MaxAttempts: 2})

	res, err := client.Send(context.Background(), Request{
		URL: "https://collector.example.invalid/large",
	})
	if err != nil {
		t.Fatalf("large body Send failed: %v", err)
	}
	if res.BodyComplete {
		t.Error("expected BodyComplete=false for response exceeding 2 KiB excerpt cap")
	}
	if len(res.RawBody) != 2048 {
		t.Errorf("truncated RawBody length = %d, want 2048", len(res.RawBody))
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				r, sendErr := client.Send(context.Background(), Request{
					URL:  "https://collector.example.invalid/short",
					Body: []byte("ping"),
				})
				if sendErr != nil || r.StatusCode != http.StatusOK || !r.BodyComplete {
					t.Errorf("concurrent Send failed: res=%+v err=%v", r, sendErr)
					return
				}
			}
		}()
	}
	wg.Wait()

	if got := hits.Load(); got != 1+8*20 {
		t.Errorf("total Doer calls = %d, want %d", got, 1+8*20)
	}
}
