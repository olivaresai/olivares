// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubDoer struct {
	called atomic.Int32
	fn     func(*http.Request) (*http.Response, error)
}

func (s *stubDoer) Do(req *http.Request) (*http.Response, error) {
	s.called.Add(1)
	if s.fn != nil {
		return s.fn(req)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
}

type countingZeroReader struct {
	remaining int64
	readBytes int64
	closed    bool
}

func (r *countingZeroReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.remaining {
		n = r.remaining
	}
	clear(p[:n])
	r.remaining -= n
	r.readBytes += n
	return int(n), nil
}

func (r *countingZeroReader) Close() error {
	r.closed = true
	return nil
}

func TestSigV4Doer_SignsRequestAndStripsAPIKey(t *testing.T) {
	fixed := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	var gotAuth, gotDate, gotToken, gotAPIKey string
	var gotBody []byte
	var gotCL int64

	inner := &stubDoer{fn: func(req *http.Request) (*http.Response, error) {
		gotAuth = req.Header.Get("Authorization")
		gotDate = req.Header.Get("X-Amz-Date")
		gotToken = req.Header.Get("X-Amz-Security-Token")
		gotAPIKey = req.Header.Get("x-api-key")
		gotCL = req.ContentLength
		var err error
		gotBody, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		rc, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		defer func() { _ = rc.Close() }()
		replay, err := io.ReadAll(rc)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(replay, gotBody) {
			t.Errorf("GetBody mismatch: got %q, want %q", replay, gotBody)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	}}

	doer := NewSigV4Doer(inner, "AKIAEXAMPLE", "secret-key", "sts-token", "aws-external-anthropic", "us-east-1", func() time.Time { return fixed })
	payload := `{"model":"claude-sonnet-4-6","max_tokens":16}`
	req, err := http.NewRequest(http.MethodPost, "https://bedrock-runtime.us-east-1.amazonaws.com/v1/messages", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-api-key", "sk-ant-should-be-stripped")

	resp, err := doer.Do(req)
	if err != nil {
		t.Fatalf("Do returned unexpected error: %v", err)
	}
	_ = resp.Body.Close()

	if !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 Credential=AKIAEXAMPLE/20261214/us-east-1/aws-external-anthropic/aws4_request,") {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}
	if gotDate != "20261214T150000Z" {
		t.Fatalf("unexpected X-Amz-Date: %q", gotDate)
	}
	if gotToken != "sts-token" {
		t.Fatalf("unexpected X-Amz-Security-Token: %q", gotToken)
	}
	if gotAPIKey != "" {
		t.Fatalf("x-api-key was not stripped: %q", gotAPIKey)
	}
	if string(gotBody) != payload || gotCL != int64(len(payload)) {
		t.Fatalf("body/content-length mismatch: len=%d cl=%d", len(gotBody), gotCL)
	}
}

func TestSigV4Doer_BodyLimitBoundary(t *testing.T) {
	fixed := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)

	t.Run("exact_limit_allowed", func(t *testing.T) {
		inner := &stubDoer{}
		doer := NewSigV4Doer(inner, "AKIAEXAMPLE", "secret", "", "aws-external-anthropic", "us-east-1", func() time.Time { return fixed })
		src := &countingZeroReader{remaining: maxSigV4BodyBytes}
		req, err := http.NewRequest(http.MethodPost, "https://example.amazonaws.com/v1/messages", src)
		if err != nil {
			t.Fatal(err)
		}
		req.ContentLength = -1

		resp, err := doer.Do(req)
		if err != nil {
			t.Fatalf("exact-limit body failed: %v", err)
		}
		_ = resp.Body.Close()
		if inner.called.Load() != 1 {
			t.Fatalf("inner called %d times, want 1", inner.called.Load())
		}
		if !src.closed || src.readBytes != maxSigV4BodyBytes {
			t.Fatalf("reader state: closed=%v readBytes=%d want=%d", src.closed, src.readBytes, maxSigV4BodyBytes)
		}
	})

	t.Run("oversized_chunked_body_rejected_and_bounded", func(t *testing.T) {
		inner := &stubDoer{}
		doer := NewSigV4Doer(inner, "AKIAEXAMPLE", "secret", "", "aws-external-anthropic", "us-east-1", func() time.Time { return fixed })
		// Simulate a 1 GiB streaming body with unknown ContentLength (-1).
		src := &countingZeroReader{remaining: 1 << 30}
		req, err := http.NewRequest(http.MethodPost, "https://example.amazonaws.com/v1/messages", src)
		if err != nil {
			t.Fatal(err)
		}
		req.ContentLength = -1

		resp, err := doer.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, ErrSigV4BodyTooLarge) {
			t.Fatalf("got error %v, want ErrSigV4BodyTooLarge", err)
		}
		if inner.called.Load() != 0 {
			t.Fatalf("inner doer should not be called on oversized body, called %d times", inner.called.Load())
		}
		if !src.closed {
			t.Fatal("request body was not closed on rejection")
		}
		if src.readBytes != maxSigV4BodyBytes+1 {
			t.Fatalf("read %d bytes from unbounded stream, want exactly %d", src.readBytes, maxSigV4BodyBytes+1)
		}
	})

	t.Run("oversized_declared_content_length_rejected_without_reading", func(t *testing.T) {
		inner := &stubDoer{}
		doer := NewSigV4Doer(inner, "AKIAEXAMPLE", "secret", "", "aws-external-anthropic", "us-east-1", func() time.Time { return fixed })
		src := &countingZeroReader{remaining: maxSigV4BodyBytes + 1024}
		req, err := http.NewRequest(http.MethodPost, "https://example.amazonaws.com/v1/messages", src)
		if err != nil {
			t.Fatal(err)
		}
		req.ContentLength = maxSigV4BodyBytes + 1

		resp, err := doer.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, ErrSigV4BodyTooLarge) {
			t.Fatalf("got error %v, want ErrSigV4BodyTooLarge", err)
		}
		if inner.called.Load() != 0 {
			t.Fatalf("inner doer should not be called, called %d times", inner.called.Load())
		}
		if !src.closed || src.readBytes != 0 {
			t.Fatalf("expected immediate rejection without read: closed=%v readBytes=%d", src.closed, src.readBytes)
		}
	})
}

func TestSigV4Doer_HardenedFallbackClient(t *testing.T) {
	doer := NewSigV4Doer(nil, "AKIAEXAMPLE", "secret", "sts-token", "aws-external-anthropic", "us-east-1", nil)
	s, ok := doer.(*sigV4Doer)
	if !ok {
		t.Fatalf("unexpected concrete type %T", doer)
	}
	if inner, ok := s.inner.(*http.Client); !ok || inner == http.DefaultClient {
		t.Fatalf("fallback client = %T, want a dedicated *http.Client", s.inner)
	}
	client := newDefaultSigV4Client()
	if client.Timeout != 0 {
		t.Fatalf("fallback client limits a whole answer to %v: it may only end a stalled one", client.Timeout)
	}
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("fallback transport = %T, want *http.Transport", client.Transport)
	}
	if tr == http.DefaultTransport {
		t.Fatal("fallback transport must be a private clone, not http.DefaultTransport")
	}
	if tr.TLSHandshakeTimeout != defaultSigV4TLSHandshakeTimeout {
		t.Fatalf("TLSHandshakeTimeout = %v, want %v", tr.TLSHandshakeTimeout, defaultSigV4TLSHandshakeTimeout)
	}
	if tr.DialContext == nil {
		t.Fatal("DialContext must be configured with a bounded dialer")
	}

	t.Run("refuses_redirects_fail_closed", func(t *testing.T) {
		var targetHits atomic.Int32
		redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer redirectTarget.Close()

		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" {
				t.Error("expected SigV4 Authorization header on origin request")
			}
			http.Redirect(w, r, redirectTarget.URL+"/steal", http.StatusFound)
		}))
		defer origin.Close()

		req, err := http.NewRequest(http.MethodPost, origin.URL+"/v1/messages", strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := doer.Do(req)
		if err != nil {
			t.Fatalf("Do returned unexpected error on 302: %v", err)
		}
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusFound {
			t.Fatalf("status = %d, want %d (redirect must not be followed)", resp.StatusCode, http.StatusFound)
		}
		if targetHits.Load() != 0 {
			t.Fatalf("redirect target received %d request(s), want 0 (credentials must never follow redirects)", targetHits.Load())
		}
	})

	t.Run("enforces_client_timeout", func(t *testing.T) {
		block := make(chan struct{})
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-block:
			case <-r.Context().Done():
			}
		}))
		defer func() {
			close(block)
			slow.Close()
		}()

		// Clone the hardened client with a short timeout to exercise the timeout path deterministically.
		shortClient := newDefaultSigV4Client()
		shortClient.Timeout = 50 * time.Millisecond
		shortDoer := &sigV4Doer{
			inner:   shortClient,
			creds:   s.creds,
			service: s.service,
			region:  s.region,
			now:     time.Now,
		}
		req, err := http.NewRequest(http.MethodPost, slow.URL+"/v1/messages", strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := shortDoer.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if err == nil {
			t.Fatal("expected timeout error from slow upstream, got nil")
		}
		if !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "Client.Timeout") {
			t.Fatalf("expected timeout error, got: %v", err)
		}
	})

	t.Run("concurrent_requests_race_free", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" || r.Header.Get("x-api-key") != "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/messages", strings.NewReader(`{"ping":true}`))
				if err != nil {
					t.Errorf("new request: %v", err)
					return
				}
				req.Header.Set("x-api-key", "strip-me")
				resp, err := doer.Do(req)
				if err != nil {
					t.Errorf("Do: %v", err)
					return
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Errorf("status = %d, want 200", resp.StatusCode)
				}
			}()
		}
		wg.Wait()
	})
}
