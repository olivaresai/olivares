// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

const (
	// sessionMCPStreamsPerRun bounds the open GET streams of one session; a newer
	// stream closes the oldest, so a client that reconnects never locks itself out.
	sessionMCPStreamsPerRun = 4
	// sessionMCPStreamRecheck is how often an open stream checks its credential again
	// (and sends a keep-alive comment): a credential that expires or a session that ends
	// closes its streams within this interval.
	sessionMCPStreamRecheck = 15 * time.Second
)

// sessionToolsListChanged is the MCP notification a stream carries when its session's
// tool list changed; the client calls tools/list again.
const sessionToolsListChanged = "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n"

// sessionMCPStreams holds the open GET event streams of the session MCP endpoint, by
// session run, for every mount of the engine. It is the sessions module's
// SessionToolsNotifier: NotifyToolsChanged tells the streams of one run that its tool
// list changed. A nil *sessionMCPStreams offers no stream and notifies nothing.
type sessionMCPStreams struct {
	recheck time.Duration
	mu      sync.Mutex
	runs    map[string][]*sessionMCPStream
}

type sessionMCPStream struct {
	// changed holds at most one pending notification: several changes before the
	// client reads one are a single list_changed, since tools/list reads them all.
	changed chan struct{}
	closed  chan struct{}
	once    sync.Once
}

func (s *sessionMCPStream) close() { s.once.Do(func() { close(s.closed) }) }

func newSessionMCPStreams() *sessionMCPStreams {
	return &sessionMCPStreams{recheck: sessionMCPStreamRecheck, runs: map[string][]*sessionMCPStream{}}
}

func sessionMCPStreamKey(tenant model.TenantID, runRef string) string {
	return tenant.String() + "\x00" + runRef
}

// open registers a stream of run runRef, closing the run's oldest one beyond the
// bound; release removes it.
func (s *sessionMCPStreams) open(tenant model.TenantID, runRef string) (*sessionMCPStream, func()) {
	key := sessionMCPStreamKey(tenant, runRef)
	stream := &sessionMCPStream{changed: make(chan struct{}, 1), closed: make(chan struct{})}
	s.mu.Lock()
	list := s.runs[key]
	for len(list) >= sessionMCPStreamsPerRun {
		list[0].close()
		list = list[1:]
	}
	s.runs[key] = append(list, stream)
	s.mu.Unlock()
	return stream, func() {
		stream.close()
		s.mu.Lock()
		defer s.mu.Unlock()
		list := s.runs[key]
		for i, other := range list {
			if other == stream {
				list = append(list[:i:i], list[i+1:]...)
				break
			}
		}
		if len(list) == 0 {
			delete(s.runs, key)
		} else {
			s.runs[key] = list
		}
	}
}

// NotifyToolsChanged sends notifications/tools/list_changed to the open streams of run
// runRef in tenant. It never blocks; a run with no open stream is told nothing, and lists
// its tools when its client connects.
func (s *sessionMCPStreams) NotifyToolsChanged(tenant model.TenantID, runRef string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, stream := range s.runs[sessionMCPStreamKey(tenant, runRef)] {
		select {
		case stream.changed <- struct{}{}:
		default:
		}
	}
}

// acceptsEventStream reports whether a GET names text/event-stream in Accept, as MCP
// streamable HTTP requires of a client that opens the stream.
func acceptsEventStream(r *http.Request) bool {
	for _, value := range r.Header.Values("Accept") {
		for _, part := range strings.Split(value, ",") {
			if media, _, err := mime.ParseMediaType(strings.TrimSpace(part)); err == nil && media == "text/event-stream" {
				return true
			}
		}
	}
	return false
}

// serveStream answers an admitted GET with the server-to-client event stream of the
// credential's session (MCP streamable HTTP). It carries only notifications, never a
// request or a response, and ends when the client goes, the run opens a newer stream
// beyond the bound, or the credential is no longer admitted.
func (h *sessionMCPHandler) serveStream(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID, bearer string) {
	if p.SessionRunRef == "" || r.URL.Query().Has("server") {
		// Only a session's own credential has a stream to be told on.
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !acceptsEventStream(r) {
		http.Error(w, "the session event stream is text/event-stream", http.StatusNotAcceptable)
		return
	}
	stream, release := h.streams.open(tenant, p.SessionRunRef)
	defer release()
	rc := http.NewResponseController(w)
	write := func(frame string) bool {
		// The stream lives longer than a server's write timeout: each frame has its own.
		_ = rc.SetWriteDeadline(time.Now().Add(h.streams.recheck + 10*time.Second))
		if _, err := io.WriteString(w, frame); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if !write(": open\n\n") {
		return
	}
	recheck := time.NewTicker(h.streams.recheck)
	defer recheck.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-stream.closed:
			return
		case <-stream.changed:
			if !write(sessionToolsListChanged) {
				return
			}
		case <-recheck.C:
			again, againTenant, status, _ := h.admit(r, bearer)
			if status != 0 || againTenant != tenant || again.SessionRunRef != p.SessionRunRef || !write(": keep-alive\n\n") {
				return
			}
		}
	}
}
