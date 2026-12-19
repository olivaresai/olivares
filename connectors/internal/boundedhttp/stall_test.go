// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package boundedhttp_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/boundedhttp"
	"github.com/olivaresai/olivares/connectors/internal/boundedhttp/boundedhttptest"
)

// slowRequest is a request body whose parts come gap apart.
type slowRequest struct {
	parts int
	gap   time.Duration
}

func (r *slowRequest) Read(p []byte) (int, error) {
	if r.parts == 0 {
		return 0, io.EOF
	}
	time.Sleep(r.gap)
	r.parts--
	return copy(p, "x"), nil
}

// A call is ended when nothing has moved for the limit, before the answer or between its
// parts, and never for how long it takes in all.
func TestStallTransport(t *testing.T) {
	const limit = boundedhttp.StallLimit
	for _, tc := range []struct {
		name    string
		answer  http.HandlerFunc
		request io.Reader
		pause   time.Duration // the caller's own, between its reads
		want    time.Duration
		stalled bool
	}{
		{name: "answer just in time", answer: boundedhttptest.Slowly(limit-time.Second, 1, 0, "x"), want: limit - time.Second},
		{name: "no answer", answer: boundedhttptest.Slowly(2*limit, 1, 0, "x"), want: limit, stalled: true},
		{name: "an answer of hours that keeps arriving", answer: boundedhttptest.Slowly(0, 25, limit-time.Minute, "x"), want: 24 * (limit - time.Minute)},
		{name: "an answer that stops", answer: boundedhttptest.Slowly(time.Minute, 2, 2*limit, "x"), want: time.Minute + limit, stalled: true},
		{name: "a request of an hour that keeps being sent", answer: boundedhttptest.Slowly(limit-time.Second, 1, 0, "x"), request: &slowRequest{parts: 12, gap: 5 * time.Minute}, want: time.Hour + limit - time.Second},
		{name: "a caller that reads slowly", answer: boundedhttptest.Slowly(0, 3, 0, "x"), pause: 2 * limit, want: 2 * limit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				boundedhttptest.Serve(t, tc.answer)
				client := &http.Client{Transport: boundedhttp.StallTransport(nil)}
				start := time.Now()
				resp, err := client.Post("http://model.example", "text/plain", tc.request)
				if err == nil {
					time.Sleep(tc.pause)
					_, err = io.ReadAll(resp.Body)
					_ = resp.Body.Close()
				}
				if took := time.Since(start); took != tc.want {
					t.Errorf("ended after %s, want %s (err %v)", took, tc.want, err)
				}
				if !tc.stalled {
					if err != nil {
						t.Errorf("err = %v, want the whole answer", err)
					}
					return
				}
				var timeout net.Error
				if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &timeout) || !timeout.Timeout() || !strings.Contains(err.Error(), "no data received for 10m0s") {
					t.Errorf("err = %v, want a timeout that says what happened", err)
				}
			})
		})
	}
}

// net/http sends a request again by itself when a kept connection turns out to be dead. The
// second upload is one as the first: it lasts as long as it moves.
func TestStallTransportOnAReplayedUpload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls int
		boundedhttptest.Serve(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			part := make([]byte, 32<<10)
			for calls == 3 {
				time.Sleep(4 * time.Minute)
				if _, err := io.ReadFull(r.Body, part); err != nil {
					break
				}
			}
			_, _ = io.Copy(io.Discard, r.Body)
			if calls == 2 {
				conn, _, _ := http.NewResponseController(w).Hijack()
				_ = conn.Close()
			}
		})
		client := &http.Client{Transport: boundedhttp.StallTransport(nil)}
		var start time.Time
		for _, size := range []int{1, 256 << 10} {
			synctest.Wait() // the first call's connection is kept
			req, _ := http.NewRequest(http.MethodPut, "http://bucket.example", bytes.NewReader(make([]byte, size)))
			req.Header.Set("Idempotency-Key", "segment")
			start = time.Now()
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("after %s and %d requests: %v", time.Since(start), calls, err)
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		if calls != 3 || time.Since(start) < 30*time.Minute {
			t.Errorf("%d requests, the last for %s: want a replay of more than 30 minutes", calls, time.Since(start))
		}
	})
}

// An answer read to its end holds nothing, closed or not.
func TestStallTransportLetsGoAtTheEndOfTheAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		boundedhttptest.Serve(t, boundedhttptest.Slowly(0, 1, 0, "x"))
		var sent context.Context
		resp, err := (&http.Client{Transport: boundedhttp.StallTransport(seen{&sent})}).Get("http://model.example")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if _, err := io.ReadAll(resp.Body); err != nil || sent.Err() == nil {
			t.Errorf("read: %v; the request's context is still open", err)
		}
	})
}

// seen keeps the context of the request it sends.
type seen struct{ ctx *context.Context }

func (s seen) RoundTrip(req *http.Request) (*http.Response, error) {
	*s.ctx = req.Context()
	return http.DefaultTransport.RoundTrip(req)
}

// wholeAnswer returns an answer once it has read all of it, as the tracing transport does.
type wholeAnswer struct{ next http.RoundTripper }

func (w wholeAnswer) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := w.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(strings.NewReader(string(body)))
	return resp, err
}

// Of two of them, the one nearest the network counts.
func TestStallTransportAroundATransportThatReadsTheAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		answer http.HandlerFunc
		want   time.Duration
		ok     bool
	}{
		"an answer that keeps arriving": {boundedhttptest.Slowly(9*time.Minute, 3, 9*time.Minute, "x"), 27 * time.Minute, true},
		"an answer that stops":          {boundedhttptest.Slowly(time.Minute, 2, time.Hour, "x"), 11 * time.Minute, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				boundedhttptest.Serve(t, tc.answer)
				client := &http.Client{Transport: boundedhttp.StallTransport(wholeAnswer{boundedhttp.StallTransport(nil)})}
				start := time.Now()
				resp, err := client.Get("http://model.example")
				if err == nil {
					_, err = io.ReadAll(resp.Body)
					_ = resp.Body.Close()
				}
				if took := time.Since(start); (err == nil) != tc.ok || took != tc.want {
					t.Errorf("after %s: %v; want ok = %v after %s", took, err, tc.ok, tc.want)
				}
			})
		})
	}
}

// The caller's own timeout and its cancellation end the call sooner, as themselves.
func TestStallTransportKeepsTheCallersLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		boundedhttptest.Serve(t, boundedhttptest.Slowly(0, 100, time.Second, "x"))
		client := &http.Client{Transport: boundedhttp.StallTransport(nil), Timeout: 5 * time.Second}
		start := time.Now()
		resp, err := client.Get("http://model.example")
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err == nil || strings.Contains(err.Error(), "no data received") || time.Since(start) != 5*time.Second {
			t.Errorf("own timeout: %v after %s", err, time.Since(start))
		}

		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(3*time.Second, cancel)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://model.example", nil)
		start = time.Now()
		resp, err = (&http.Client{Transport: boundedhttp.StallTransport(nil)}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if !errors.Is(err, context.Canceled) || time.Since(start) != 3*time.Second {
			t.Errorf("canceled: %v after %s", err, time.Since(start))
		}
	})
}
