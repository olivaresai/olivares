// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
package mcpgateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// RoundTrip is the way to the server without a network, so that in a synctest bubble the hours pass at once.
func (s *officialServer) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w.Result(), nil
}

// TestAnOperationAfterASilenceFindsItsSession: servers end a session that nobody uses, and an operation is
// sent once, so it must not be the request that finds out.
func TestAnOperationAfterASilenceFindsItsSession(t *testing.T) {
	t.Run("the configuration file", func(t *testing.T) { afterASilence(t, func(*UpstreamForwarder) {}) })
	t.Run("a managed server", func(t *testing.T) { afterASilence(t, EnableManagedForwarding) })
}

func afterASilence(t *testing.T, enable func(*UpstreamForwarder)) {
	synctest.Test(t, func(t *testing.T) {
		s := &officialServer{t: t, options: &mcpsdk.StreamableHTTPOptions{SessionTimeout: 30 * time.Minute}}
		s.restart()
		s.UpstreamForwarder = &UpstreamForwarder{URL: "http://server.example/mcp", Client: &http.Client{Transport: s}}
		enable(s.UpstreamForwarder)
		defer time.Sleep(time.Hour) // the server ends every session
		s.open(t, "agent:A", "desk", `{}`)
		operation := whoami("agent:A")
		operation.OperationID = "op-1"
		for _, tc := range []struct {
			silence  time.Duration
			ping     func(http.ResponseWriter, *http.Request) // the server's own answer to the question, if any
			requests int64                                    // the operation and what the gateway asks before it
			took     time.Duration
		}{
			{silence: 10 * time.Second, requests: 1},
			{silence: 10 * time.Minute, requests: 2}, // the server still keeps the session
			{silence: 10 * time.Minute, requests: 2, ping: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "what?") }},
			{silence: 10 * time.Minute, requests: 2, ping: func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, took: 5 * time.Second},
			{silence: time.Hour, requests: 4}, // the question, the two messages that open a session, the operation
		} {
			s.instead = func(w http.ResponseWriter, r *http.Request) bool {
				if tc.ping == nil || r.Header.Get("Mcp-Method") != "ping" {
					return false
				}
				tc.ping(w, r)
				return true
			}
			time.Sleep(tc.silence)
			before, start := s.requests.Load(), time.Now()
			got, err := s.answer(t.Context(), operation)
			if requests, took := s.requests.Load()-before, time.Since(start); err != nil || got != "desk" || requests != tc.requests || took != tc.took {
				t.Fatalf("after %s the operation reached the server as %q with %d requests in %s, want %d in %s: %v", tc.silence, got, requests, took, tc.requests, tc.took, err)
			}
		}
	})
}
