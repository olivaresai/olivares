// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Sent is false only for an activation that never left this server: then no renewal follows it.
// Any answer, a cut answer or a timeout after the connection may have reached the service.
func TestSentTellsWhetherTheServiceMayHaveSeenTheRequest(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	refusedURL := closed.URL
	closed.Close()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer page.Close()
	invalid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"invalid_key","message":"no"}`))
	}))
	defer invalid.Close()
	done := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	defer slow.Close()
	defer close(done) // before Close, which waits for the handler

	cases := []struct {
		name string
		base string
		wait time.Duration
		sent bool
	}{
		{"no connection: refused", refusedURL, 0, false},
		{"no connection: the name does not resolve", "http://license-service.invalid", 0, false},
		{"a page in front of the service", page.URL, 0, true},
		{"a refusal of the service", invalid.URL, 0, true},
		{"no answer before the timeout, once connected", slow.URL, 300 * time.Millisecond, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := NewClient(c.base, "test")
			if c.wait > 0 {
				client.HTTP.Timeout = c.wait
			}
			_, err := client.Activate(context.Background(), ActivateRequest{Key: "OAI-TEST1-TEST2-TEST3", Fingerprint: "fp", Version: "test"})
			if err == nil {
				t.Fatal("the activation succeeded")
			}
			if got := Sent(err); got != c.sent {
				t.Fatalf("Sent(%v) = %v, want %v", err, got, c.sent)
			}
		})
	}
	if Sent(errors.New("the request could not be built")) {
		t.Fatal("an error before sending counts as sent")
	}
}
