// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The most that an open output stream may keep relaying after its person lost the folder's
// rights: the stream asks again on this schedule, not once per chunk.
const terminalStreamRightsBound = 5 * time.Second

// lockedStream is a response a test can read while the handler still writes it.
type lockedStream struct {
	mu   sync.Mutex
	head http.Header
	body bytes.Buffer
}

func (s *lockedStream) Header() http.Header {
	if s.head == nil {
		s.head = http.Header{}
	}
	return s.head
}
func (s *lockedStream) WriteHeader(int) {}
func (s *lockedStream) Flush()          {}
func (s *lockedStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.body.Write(p)
}
func (s *lockedStream) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.body.String()
}

// output is what the stream relayed of the terminal: its out events' data, decoded. The
// stream sends each chunk base64-encoded (terminal_api.go, event: out), so the terminal's
// text never appears in the body as it is.
func (s *lockedStream) output() string {
	var b strings.Builder
	for _, line := range strings.Split(s.text(), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var frame struct {
			D string `json:"d"`
		}
		if json.Unmarshal([]byte(data), &frame) != nil || frame.D == "" {
			continue
		}
		if raw, err := base64.StdEncoding.DecodeString(frame.D); err == nil {
			b.Write(raw)
		}
	}
	return b.String()
}

// openTerminalStream starts a terminal for a person whose every rights question is counted and
// can be answered no, opens its output stream, and returns once the stream is open.
func openTerminalStream(t *testing.T) (term *terminal, out *lockedStream, asked *atomic.Int64, deny *atomic.Bool, ended <-chan struct{}) {
	t.Helper()
	m, tenant, _, folder := terminalHarness(t)
	person := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), AAL: 3}
	asked, deny = new(atomic.Int64), new(atomic.Bool)
	admit := func(context.Context, auth.Request) bool {
		asked.Add(1)
		return !deny.Load()
	}
	mc := api.ModuleContext{Tenant: tenant, Principal: person, Resource: auth.ResourceAttrs{Kind: "resource", ID: folder.ResourceID.String()}, Admission: admit}
	term, err := m.startTerminal(context.Background(), tenant, folder.WorkspaceRef, terminalWhoOf(mc), 24, 80)
	if err != nil {
		t.Fatalf("startTerminal: %v", err)
	}
	t.Cleanup(func() { term.close("test") })
	rc := chi.NewRouteContext()
	rc.URLParams.Add("ref", folder.WorkspaceRef)
	rc.URLParams.Add("tid", term.id)
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	t.Cleanup(cancel)
	req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
	out = &lockedStream{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.handleTerminalStream(out, req, mc)
	}()
	waitFor(t, "the stream is open", func() bool { return strings.Contains(out.text(), ": connected") })
	return term, out, asked, deny, done
}

// A stream asks the person's folder rights when it opens and on its schedule, never once per
// chunk of output: every chunk of a build or an editor's redraw used to cost the whole
// question again.
func TestTerminalStreamAsksTheRightsOnceNotPerChunk(t *testing.T) {
	term, out, asked, _, _ := openTerminalStream(t)
	atOpen := asked.Load()
	if atOpen == 0 {
		t.Fatal("opening the stream asked nothing")
	}
	start := time.Now()
	for i := 0; i < 100; i++ {
		line := fmt.Sprintf("chunk-%03d", i)
		term.append([]byte(line + "\n"))
		waitFor(t, line+" reaches the stream", func() bool { return strings.Contains(out.output(), line) })
	}
	// One more question per schedule that passed while the chunks were relayed.
	allowed := atOpen * (2 + int64(time.Since(start)/terminalStreamRightsBound))
	if got := asked.Load(); got > allowed {
		t.Errorf("relaying 100 chunks cost %d decisions after the %d of opening the stream, want at most %d", got-atOpen, atOpen, allowed-atOpen)
	}
}

// A person who loses the folder's rights while the stream is open ends it within the bound,
// and the end is the stream's own: an exit event with the reason, never a JSON error body
// written into the event stream.
func TestTerminalStreamRefusalIsAnExitEvent(t *testing.T) {
	term, out, _, deny, ended := openTerminalStream(t)
	deny.Store(true)
	select {
	case <-ended:
	case <-time.After(2 * terminalStreamRightsBound):
		t.Fatalf("the stream still runs %s after the person lost the rights", 2*terminalStreamRightsBound)
	}
	body := out.text()
	for _, line := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		if line != "" && !strings.HasPrefix(line, ":") && !strings.HasPrefix(line, "event:") && !strings.HasPrefix(line, "data:") {
			t.Fatalf("a line that is not an event-stream line was written into the stream: %q", line)
		}
	}
	idx := strings.LastIndex(body, "event: exit\ndata: ")
	if idx < 0 {
		t.Fatalf("the stream ended without an exit event:\n%s", body)
	}
	var exit struct {
		Reason string `json:"reason"`
	}
	data := strings.SplitN(body[idx+len("event: exit\ndata: "):], "\n", 2)[0]
	if err := json.Unmarshal([]byte(data), &exit); err != nil || exit.Reason != "access_revoked" {
		t.Errorf("exit data = %q (%v), want the reason access_revoked", data, err)
	}
	if got := term.closeReason(); got != "access_revoked" {
		t.Errorf("close reason = %q, want access_revoked", got)
	}
}
