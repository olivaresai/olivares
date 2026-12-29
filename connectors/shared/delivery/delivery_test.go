// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package delivery

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type stubDoer struct {
	fn func(*http.Request) (*http.Response, error)
}

func (s stubDoer) Do(req *http.Request) (*http.Response, error) {
	return s.fn(req)
}

func makeResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestNewSuccessDefaultsToPOST(t *testing.T) {
	var gotMethod, gotAuth, gotBody string
	c := New(stubDoer{fn: func(req *http.Request) (*http.Response, error) {
		gotMethod = req.Method
		gotAuth = req.Header.Get("Authorization")
		b, _ := io.ReadAll(req.Body)
		gotBody = string(b)
		return makeResp(http.StatusAccepted, `{"ok":true}`), nil
	}}, Options{})

	res, err := c.Send(context.Background(), Request{
		URL:    "https://sink.example.invalid/events",
		Header: map[string]string{"Authorization": "Bearer fixture-token-123456"},
		Body:   []byte(`{"id":"1"}`),
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("method = %q, want POST", gotMethod)
	}
	if gotAuth != "Bearer fixture-token-123456" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotBody != `{"id":"1"}` {
		t.Fatalf("body = %q", gotBody)
	}
	if res.StatusCode != http.StatusAccepted || res.Attempts != 1 || !res.BodyComplete {
		t.Fatalf("unexpected result: %+v", res)
	}
	if string(res.RawBody) != `{"ok":true}` {
		t.Fatalf("RawBody = %q", string(res.RawBody))
	}
}

func TestNewRetriesTransientThenSucceeds(t *testing.T) {
	attempts := 0
	var sleeps []time.Duration
	c := New(stubDoer{fn: func(_ *http.Request) (*http.Response, error) {
		attempts++
		if attempts == 1 {
			return makeResp(http.StatusServiceUnavailable, "temporary outage"), nil
		}
		return makeResp(http.StatusOK, "ok"), nil
	}}, Options{
		MaxAttempts: 3,
		BaseDelay:   10 * time.Millisecond,
		MaxDelay:    50 * time.Millisecond,
		Sleep: func(_ context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			return nil
		},
	})

	res, err := c.Send(context.Background(), Request{
		URL:  "https://sink.example.invalid/events",
		Body: []byte("payload"),
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Attempts != 2 || len(sleeps) != 1 || sleeps[0] != 10*time.Millisecond {
		t.Fatalf("attempts=%d sleeps=%v, want 2 attempts and 1 sleep of 10ms", res.Attempts, sleeps)
	}
}

func TestNewTerminal4xxFailsWithoutRetryAndRedactsCredentials(t *testing.T) {
	attempts := 0
	routingKey := "rkey-" + "secret-value-987654321"
	c := New(stubDoer{fn: func(_ *http.Request) (*http.Response, error) {
		attempts++
		return makeResp(http.StatusBadRequest, "rejected key "+routingKey), nil
	}}, Options{
		MaxAttempts: 3,
		Sleep: func(_ context.Context, _ time.Duration) error {
			t.Fatal("must not sleep on terminal 400")
			return nil
		},
	})

	res, err := c.Send(context.Background(), Request{
		URL:         "https://sink.example.invalid/events",
		Credentials: []string{routingKey},
		Body:        []byte("payload"),
	})
	if err == nil {
		t.Fatal("expected error for HTTP 400")
	}
	if attempts != 1 || res.Attempts != 1 || res.StatusCode != http.StatusBadRequest {
		t.Fatalf("attempts=%d res=%+v, want 1 attempt with 400", attempts, res)
	}
	if strings.Contains(err.Error(), routingKey) || strings.Contains(res.Body, routingKey) {
		t.Fatalf("credential leaked in error/body: err=%q body=%q", err.Error(), res.Body)
	}
}

func TestNewCustomRetryableOverride(t *testing.T) {
	attempts := 0
	c := New(stubDoer{fn: func(_ *http.Request) (*http.Response, error) {
		attempts++
		return makeResp(http.StatusInternalServerError, "server error"), nil
	}}, Options{
		MaxAttempts: 3,
		Retryable:   func(status int) bool { return status == http.StatusServiceUnavailable },
		Sleep:       func(_ context.Context, _ time.Duration) error { return nil },
	})

	res, err := c.Send(context.Background(), Request{URL: "https://sink.example.invalid/otlp"})
	if err == nil {
		t.Fatal("expected error on HTTP 500")
	}
	if attempts != 1 || res.Attempts != 1 {
		t.Fatalf("custom Retryable should stop retries on 500, got attempts=%d", attempts)
	}
}

func TestNewCanceledContextAbortsBeforeDoer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := New(stubDoer{fn: func(_ *http.Request) (*http.Response, error) {
		t.Fatal("doer must not be called when context is already canceled")
		return nil, nil
	}}, Options{})

	if _, err := c.Send(ctx, Request{URL: "https://sink.example.invalid/events"}); err == nil {
		t.Fatal("expected cancellation error")
	}
}

func TestRefusePrivateKeyLooksAtTheHeaders(t *testing.T) {
	for credential, want := range map[string]error{
		"Bearer fixture-token-123456":        nil,
		"Bearer the end of a PRIVATE KEY---": ErrPrivateKey,
	} {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://upstream.example.invalid/mcp", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", credential)
		if err := RefusePrivateKey(req); !errors.Is(err, want) {
			t.Errorf("RefusePrivateKey(%q) = %v, want %v", credential, err, want)
		}
	}
}
