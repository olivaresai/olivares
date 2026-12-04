// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The engine's stream hub is what the sessions module is given to tell a live session
// its tool list changed.
var _ sessions.SessionToolsNotifier = (*sessionMCPStreams)(nil)

// streamSessions are two issued credentials of two runs in one tenant, and a fromRun that
// takes the run a request comes from from a test header, as the engine takes it from the
// caller's process.
type streamSessions struct {
	issuer       *auth.SessionCredentials
	tenant       model.TenantID
	bearerA      string
	runA         string
	bearerB      string
	runB         string
	sessionEnded atomic.Bool
}

const streamFromHeader = "X-Test-From-Run"

func mintStreamSessions(t *testing.T) *streamSessions {
	t.Helper()
	a, tenant, _, launcher, _, _ := workSessionEdgePrincipals(t)
	s := &streamSessions{issuer: auth.NewSessionCredentials(a, func(context.Context, auth.SessionScope) error { return nil }), tenant: tenant}
	mint := func() (string, string) {
		run := model.NewID().String()
		bearer, err := s.issuer.Mint(t.Context(), launcher, auth.SessionScope{
			TenantID: tenant, WorkspaceID: model.NewID(), FolderRef: "fixture", SessionRef: "osn_" + model.NewID().String(),
			RunRef: run, Fence: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		return bearer, run
	}
	s.bearerA, s.runA = mint()
	s.bearerB, s.runB = mint()
	return s
}

func (s *streamSessions) fromRun(r *http.Request, tenant model.TenantID, runRef string) error {
	if s.sessionEnded.Load() || tenant != s.tenant || r.Header.Get(streamFromHeader) != runRef {
		return errors.New("not this credential's session")
	}
	return nil
}

func (s *streamSessions) handler(streams *sessionMCPStreams) *sessionMCPHandler {
	return &sessionMCPHandler{authr: s.issuer, issuedSessionOnly: true, fromRun: s.fromRun, streams: streams}
}

func streamGET(t *testing.T, url, bearer, from string) *http.Response {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	req.Header.Set("Accept", "text/event-stream")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.Header.Set(streamFromHeader, from)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// openStream opens a GET stream and returns its lines; the first, the open comment, is
// read before it returns, so the stream is registered.
func openStream(t *testing.T, url, bearer, from string) <-chan string {
	t.Helper()
	resp := streamGET(t, url, bearer, from)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("GET stream = %d %q, want 200 text/event-stream", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	lines := make(chan string, 16)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	select {
	case line := <-lines:
		if !strings.HasPrefix(line, ":") {
			t.Fatalf("first stream line = %q, want a comment", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream sent nothing on open")
	}
	return lines
}

// nextData waits for the next data line of a stream, or "" when none comes in wait.
func nextData(lines <-chan string, wait time.Duration) (string, bool) {
	deadline := time.After(wait)
	for {
		select {
		case line, open := <-lines:
			if !open {
				return "", false
			}
			if strings.HasPrefix(line, "data:") {
				return line, true
			}
		case <-deadline:
			return "", true
		}
	}
}

func doStatus(t *testing.T, req *http.Request) int {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestSessionMCPStreamTellsOnlyItsOwnSessionThatToolsChanged(t *testing.T) {
	s := mintStreamSessions(t)
	streams := newSessionMCPStreams()
	server := httptest.NewServer(s.handler(streams))
	// Registered first, so it runs after every stream's body is closed.
	t.Cleanup(server.Close)

	a := openStream(t, server.URL, s.bearerA, s.runA)
	b := openStream(t, server.URL, s.bearerB, s.runB)

	streams.NotifyToolsChanged(s.tenant, s.runA)
	if line, _ := nextData(a, 5*time.Second); !strings.Contains(line, `"method":"notifications/tools/list_changed"`) {
		t.Fatalf("session A's stream got %q, want notifications/tools/list_changed", line)
	}
	if line, _ := nextData(b, 300*time.Millisecond); line != "" {
		t.Fatalf("session B's stream got %q for a change of session A's tools", line)
	}
	streams.NotifyToolsChanged(model.TenantID(model.NewID()), s.runB)
	if line, _ := nextData(b, 300*time.Millisecond); line != "" {
		t.Fatalf("session B's stream got %q for a run of the same name in another tenant", line)
	}
	streams.NotifyToolsChanged(s.tenant, s.runB)
	if line, _ := nextData(b, 5*time.Second); !strings.Contains(line, "notifications/tools/list_changed") {
		t.Fatalf("session B's stream got %q, want notifications/tools/list_changed", line)
	}
}

func TestSessionMCPStreamRefusesUnauthenticatedAndOtherSessionGET(t *testing.T) {
	s := mintStreamSessions(t)
	server := httptest.NewServer(s.handler(newSessionMCPStreams()))
	t.Cleanup(server.Close)

	for name, tc := range map[string]struct {
		bearer, from string
		want         int
	}{
		"no credential":                       {"", s.runA, http.StatusUnauthorized},
		"an unknown credential":               {"osc_not-a-credential", s.runA, http.StatusUnauthorized},
		"A's credential from session B":       {s.bearerA, s.runB, http.StatusForbidden},
		"A's credential from outside any run": {s.bearerA, "", http.StatusForbidden},
	} {
		if resp := streamGET(t, server.URL, tc.bearer, tc.from); resp.StatusCode != tc.want || strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
			t.Errorf("GET with %s = %d %q, want %d and no stream", name, resp.StatusCode, resp.Header.Get("Content-Type"), tc.want)
		}
	}

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
	req.Header.Set("Authorization", "Bearer "+s.bearerA)
	req.Header.Set(streamFromHeader, s.runA)
	req.Header.Set("Accept", "application/json")
	if status := doStatus(t, req); status != http.StatusNotAcceptable {
		t.Errorf("GET without Accept text/event-stream = %d, want 406", status)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Origin", "https://attacker.example")
	if status := doStatus(t, req); status != http.StatusForbidden {
		t.Errorf("GET from a browser origin = %d, want 403", status)
	}

	// An endpoint that offers no stream answers GET with 405, as MCP allows.
	plain := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/session/mcp", nil)
	r.Header.Set("Accept", "text/event-stream")
	r.Header.Set("Authorization", "Bearer "+s.bearerA)
	s.handler(nil).ServeHTTP(plain, r)
	if plain.Code != http.StatusMethodNotAllowed || plain.Header().Get("Allow") != "POST" {
		t.Errorf("GET without streams = %d Allow %q, want 405 Allow POST", plain.Code, plain.Header().Get("Allow"))
	}
}

func TestSessionMCPStreamClosesWhenItsSessionEnds(t *testing.T) {
	s := mintStreamSessions(t)
	streams := newSessionMCPStreams()
	streams.recheck = 50 * time.Millisecond
	server := httptest.NewServer(s.handler(streams))
	// Registered first, so it runs after every stream's body is closed.
	t.Cleanup(server.Close)

	a := openStream(t, server.URL, s.bearerA, s.runA)
	s.sessionEnded.Store(true)
	if _, open := nextData(a, 5*time.Second); open {
		t.Fatal("the stream stayed open after its session ended")
	}
}

func TestSessionMCPStreamsPerSessionAreBounded(t *testing.T) {
	s := mintStreamSessions(t)
	streams := newSessionMCPStreams()
	server := httptest.NewServer(s.handler(streams))
	// Registered first, so it runs after every stream's body is closed.
	t.Cleanup(server.Close)

	oldest := openStream(t, server.URL, s.bearerA, s.runA)
	for range sessionMCPStreamsPerRun {
		openStream(t, server.URL, s.bearerA, s.runA)
	}
	if _, open := nextData(oldest, 5*time.Second); open {
		t.Fatalf("the oldest stream stayed open beyond %d streams of one session", sessionMCPStreamsPerRun)
	}
}

func TestSessionMCPInitializeAdvertisesToolsListChanged(t *testing.T) {
	s := mintStreamSessions(t)
	initialize := func(h *sessionMCPHandler) string {
		r := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
		r.Header.Set("Authorization", "Bearer "+s.bearerA)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(streamFromHeader, s.runA)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Body.String()
	}
	if body := initialize(s.handler(newSessionMCPStreams())); !strings.Contains(body, `"tools":{"listChanged":true}`) {
		t.Fatalf("initialize = %s, want capabilities.tools.listChanged true", body)
	}
	if body := initialize(s.handler(nil)); !strings.Contains(body, `"tools":{}`) {
		t.Fatalf("initialize without streams = %s, want no listChanged", body)
	}
}

// The engine's composition gives the sessions module the same stream hub its session
// MCP mounts serve, so a change it tells reaches the streams that are open.
func TestSessionToolsNotifierIsTheEnginesSessionStreams(t *testing.T) {
	t.Setenv(envCommunicationActivation, "off")
	eng := bootForComposition(t, t.TempDir())
	t.Cleanup(func() { _ = eng.Close() })
	if eng.sessionStreams == nil {
		t.Fatal("the engine has no session MCP streams")
	}
	if got, ok := eng.sessionsMod.SessionToolsChanged.(*sessionMCPStreams); !ok || got != eng.sessionStreams {
		t.Fatalf("sessions SessionToolsChanged = %T %p, want the engine's streams %p", eng.sessionsMod.SessionToolsChanged, got, eng.sessionStreams)
	}
}
