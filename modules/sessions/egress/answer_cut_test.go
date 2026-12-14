// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// An answer the endpoint breaks off mid-stream reaches the session as cut, never as a whole
// one: the session reads the events that came, then an error, not a clean end; and the start
// of a key the endpoint had begun to write goes nowhere. (The proxy's copy used to drop that
// error and end the session's answer as if it were complete.)
func TestAnAnswerTheEndpointBreaksOffReachesTheSessionAsCut(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			cut := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "data: first\n\n")
				_, _ = io.WriteString(w, `data: {"k":"`+key[:len(key)/2])
				w.(http.Flusher).Flush()
				conn, _, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Errorf("the endpoint could not break off its answer: %v", err)
					return
				}
				_ = conn.Close() // mid-stream, without the end of the body
			})
			rig := newKeyRig(t, scheme, cut, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			client := *rig.client
			client.Timeout = testHangBound
			req, _ := http.NewRequest(http.MethodPost, rig.provider.URL+"/v1/messages", strings.NewReader(`{"stream":true}`))
			req.Header.Set("Authorization", "Bearer "+sessionToken)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			reader := bufio.NewReader(resp.Body)
			if line, err := reader.ReadString('\n'); err != nil || line != "data: first\n" {
				t.Fatalf("first event = %q, %v", line, err)
			}
			done := make(chan struct{})
			var rest []byte
			go func() { defer close(done); rest, err = io.ReadAll(reader) }()
			select {
			case <-done:
			case <-time.After(testHangBound):
				t.Fatal("the session's answer neither went on nor ended after the endpoint broke it off")
			}
			if err == nil {
				t.Fatalf("the answer the endpoint broke off reached the session as whole: rest %q", rest)
			}
			if answerHoldsAnyForm(resp, rest) || strings.Contains(string(rest), sessionToken[:len(sessionToken)/2]) {
				t.Fatalf("the cut answer handed on a start of the key or of its stand-in: %q", rest)
			}
		})
	}
}

// breakingOff is an endpoint that starts an event stream and breaks it off mid-event, without
// the end of the body.
func breakingOff(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: first\n\n")
		_, _ = io.WriteString(w, `data: {"part":"`)
		w.(http.Flusher).Flush()
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("the endpoint could not break off its answer: %v", err)
			return
		}
		_ = conn.Close()
	})
}

// readsCut reads an answer to its end and fails the test unless the reading ends in an error:
// an answer broken off upstream must not reach the session as a whole one.
func readsCut(t *testing.T, resp *http.Response, what string) {
	t.Helper()
	defer resp.Body.Close()
	done := make(chan struct{})
	var rest []byte
	var err error
	go func() { defer close(done); rest, err = io.ReadAll(resp.Body) }()
	select {
	case <-done:
	case <-time.After(testHangBound):
		t.Fatalf("%s: the answer neither went on nor ended after the endpoint broke it off", what)
	}
	if err == nil {
		t.Fatalf("%s: the answer the endpoint broke off reached the session as whole: %q", what, rest)
	}
}

// The same holds for an answer from a secret's address, which the secret door hands to goproxy
// on its own path ...
func TestAnAnswerFromASecretsAddressBrokenOffReachesTheSessionAsCut(t *testing.T) {
	service := newFacturas(t, facturasHost)
	service.set(func(f *facturas) { f.breakOff = true })
	uses := &secretUses{value: secretValue}
	policy := Policy{Providers: []string{"https://api.provider.example"}, Secrets: []SecretDoor{facturasDoor(uses)}}
	p := startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
		map[string]string{facturasIP + ":443": listenerAddress(service.Server)}, service.authority)
	req, _ := http.NewRequest(http.MethodGet, "https://"+facturasHost+"/events", nil)
	req.Header.Set("Authorization", "Bearer "+secretStandIn)
	client := proxyClient(t, p)
	client.Timeout = testHangBound
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the secret's address answered %d", resp.StatusCode)
	}
	readsCut(t, resp, "a secret's address")
}

// ... and for one a pass-through run reaches at a destination its policy does not declare, which
// the proxy carries itself (servePassThrough).
func TestAPassThroughAnswerBrokenOffReachesTheRunAsCut(t *testing.T) {
	endpoint := httptest.NewServer(breakingOff(t))
	defer endpoint.Close()
	uses := &secretUses{value: secretValue}
	p := startPassThrough(t, Policy{Secrets: []SecretDoor{facturasDoor(uses)}}, hostResolver{facturasHost: net.ParseIP(facturasIP)}, nil)
	client := passThroughClient(t, p)
	client.Timeout = testHangBound
	resp, err := client.Get(endpoint.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	body := resp.Body
	defer body.Close()
	reader := bufio.NewReader(body)
	if line, err := reader.ReadString('\n'); err != nil || line != "data: first\n" {
		t.Fatalf("first event = %q, %v", line, err)
	}
	resp.Body = io.NopCloser(reader)
	readsCut(t, resp, "a pass-through destination")
}
