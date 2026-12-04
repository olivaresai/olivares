// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// liveStreamOut is a response a test reads while the stream handler still writes it.
type liveStreamOut struct {
	mu   sync.Mutex
	head http.Header
	body bytes.Buffer
}

func (s *liveStreamOut) Header() http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.head == nil {
		s.head = http.Header{}
	}
	return s.head
}
func (s *liveStreamOut) WriteHeader(int) {}
func (s *liveStreamOut) Flush()          {}
func (s *liveStreamOut) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.body.Write(p)
}
func (s *liveStreamOut) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.body.String()
}

// frames are the session frames written so far.
func (s *liveStreamOut) frames(t *testing.T) []liveDTO {
	t.Helper()
	var out []liveDTO
	for _, line := range strings.Split(s.text(), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var dto liveDTO
		if err := json.Unmarshal([]byte(data), &dto); err != nil {
			t.Fatalf("a frame is not a session: %q", data)
		}
		out = append(out, dto)
	}
	return out
}

// streamReader is one person reading the live stream of one run through the handler, with
// every admission question counted and answerable no: deny refuses everything from then on,
// and output, when false, refuses only the run's conversation (sessions:output:read).
type streamReader struct {
	out    *liveStreamOut
	done   chan struct{}
	deny   atomic.Bool
	output atomic.Bool
}

func openRunStreamAs(t *testing.T, m *Module, st store.Store, tenant model.TenantID, person auth.Principal, runRef string) *streamReader {
	t.Helper()
	s := &streamReader{out: &liveStreamOut{}, done: make(chan struct{})}
	s.output.Store(true)
	admit := func(_ context.Context, req auth.Request) bool {
		switch {
		case s.deny.Load():
			return false
		case req.Permission == permRunAdmin:
			return false
		case req.Permission == permRunOutput:
			return s.output.Load()
		}
		return true
	}
	mc := api.ModuleContext{Tenant: tenant, Principal: person, Data: api.NewScopedData(st, tenant), Admission: admit}
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	t.Cleanup(cancel)
	req := httptest.NewRequest(http.MethodGet, "/v1/m/sessions/stream?run_ref="+runRef, nil).WithContext(ctx)
	go func() {
		defer close(s.done)
		m.handleStream(s.out, req, mc)
	}()
	waitFor(t, "the stream is open", func() bool { return strings.Contains(s.out.text(), ": connected") })
	return s
}

// ended reports whether the stream's handler returned within bound.
func (s *streamReader) ended(bound time.Duration) bool {
	select {
	case <-s.done:
		return true
	case <-time.After(bound):
		return false
	}
}

// streamRunFixture is a module with one run of Ana's and a frame source for it.
func streamRunFixture(t *testing.T) (*Module, store.Store, model.TenantID, auth.Principal, string) {
	t.Helper()
	m, st, tenant, _ := newRuntimeHarness(t)
	ana := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	const run = "run-ana-stream"
	seedProfileRunRows(t, st, tenant, "", run)
	stampLauncher(t, m, tenant, run, ana.UserID)
	// Every open stream asks again on this schedule (terminalStreamRecheck).
	previous := terminalStreamRecheck
	terminalStreamRecheck = 50 * time.Millisecond
	t.Cleanup(func() { terminalStreamRecheck = previous })
	return m, st, tenant, ana, run
}

// B1 6.2 (row 21): a run's live stream ends when its run ends and when its reader loses the
// right to read it, at the stream's next recheck, instead of relaying until the reader goes
// away. An open stream is not a standing grant.
func TestTheRunStreamEndsWithItsRunAndWithItsReadersRight(t *testing.T) {
	const bound = 5 * time.Second
	t.Run("the run ends", func(t *testing.T) {
		m, st, tenant, ana, run := streamRunFixture(t)
		s := openRunStreamAs(t, m, st, tenant, ana, run)
		if s.ended(300 * time.Millisecond) {
			t.Fatal("the stream of a running session ended by itself")
		}
		accountRetirementSet(t, st, tenant, runKind, colRunRef, run, colState, stateStopped)
		if !s.ended(bound) {
			t.Fatalf("the stream of a run that ended was still open after %s", bound)
		}
	})
	t.Run("the reader loses the right", func(t *testing.T) {
		m, st, tenant, ana, run := streamRunFixture(t)
		s := openRunStreamAs(t, m, st, tenant, ana, run)
		if s.ended(300 * time.Millisecond) {
			t.Fatal("the stream ended while its reader held the right")
		}
		s.deny.Store(true)
		if !s.ended(bound) {
			t.Fatalf("the stream of a reader who lost the right was still open after %s", bound)
		}
	})
}

// B1 6.2 (row 21): a frame's current resource is what the session's tool is touching, a
// file path or a command line, so it is part of the session's conversation. A reader who
// may follow the run but not read its conversation (sessions:output:read) gets the frame
// without it, as the tile's last message is withheld; a reader who may read it gets it.
func TestAFramesResourceGoesOnlyToAReaderOfTheConversation(t *testing.T) {
	m, st, tenant, ana, run := streamRunFixture(t)
	const resource = "/srv/folders/contabilidad/nominas-2026.xlsx"
	reads := openRunStreamAs(t, m, st, tenant, ana, run)
	follows := openRunStreamAs(t, m, st, tenant, ana, run)
	follows.output.Store(false)
	m.broker.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: model.NewID().String(), RunRef: run, CurrentAction: "Read", CurrentResource: resource}})
	for name, s := range map[string]*streamReader{"the reader of the conversation": reads, "the follower": follows} {
		waitFor(t, name+"'s frame", func() bool { return len(s.out.frames(t)) == 1 })
	}
	if got := reads.out.frames(t)[0]; got.CurrentResource != resource || got.CurrentAction != "Read" {
		t.Errorf("the reader of the conversation got %+v, want the resource and the tool", got)
	}
	if got := follows.out.frames(t)[0]; got.CurrentResource != "" || got.CurrentAction != "Read" || strings.Contains(follows.out.text(), "nominas") {
		t.Errorf("a reader who may not read the conversation got %+v, want the tool without the resource", got)
	}
}

// B1 6.7 (row 26): the broker no longer drops a frame when a reader's buffer is full. A slow
// reader gets every row's latest frame: one row's older frames may merge into its newest,
// which carries the whole state, but no row's change is lost.
func TestBrokerKeepsTheLatestFrameOfEveryRowForASlowReader(t *testing.T) {
	b := newBroker()
	tenant := model.TenantID(model.NewID().String())
	ch, cancel := b.subscribe(tenant, "")
	defer cancel()
	const rows = 40
	for round := range 3 {
		for i := range rows {
			b.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: fmt.Sprintf("row-%02d", i), EventCount: int64(round)}})
		}
	}
	latest := map[string]int64{}
	deadline := time.After(5 * time.Second)
	for len(latest) < rows || anyBelow(latest, 2) {
		select {
		case dto := <-ch:
			latest[dto.LiveRef] = dto.EventCount
		case <-deadline:
			t.Fatalf("a slow reader got the latest frame of %d rows of %d: %v", countAt(latest, 2), rows, latest)
		}
	}
}

func anyBelow(m map[string]int64, v int64) bool {
	for _, got := range m {
		if got < v {
			return true
		}
	}
	return false
}

func countAt(m map[string]int64, v int64) int {
	n := 0
	for _, got := range m {
		if got == v {
			n++
		}
	}
	return n
}

// A row refreshed faster than the reader takes frames (a busy tool's live row) must not
// keep the rows waiting behind it from their turn: the approval frame behind it reaches
// the page. The hand-over hook refreshes the hot row at the exact moment its frame is
// handed over, every time, as a row refreshed faster than the reader does. Before, that
// row stayed first and was sent again, ahead of every other row, for as long as it was
// refreshed.
func TestBrokerDoesNotStarveWaitingRowsBehindHotRow(t *testing.T) {
	b := newBroker()
	tenant := model.TenantID(model.NewID().String())
	ch, cancel := b.subscribe(tenant, "")
	defer cancel()
	var refreshes atomic.Int64
	hook := func(dto liveDTO) {
		if dto.LiveRef == "hot-00" && refreshes.Add(1) <= 200 {
			b.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: "hot-00", EventCount: refreshes.Load() + 1}})
		}
	}
	afterHandOver.Store(&hook)
	t.Cleanup(func() { afterHandOver.Store(nil) })
	// Fill the reader's channel, then queue the hot row and, behind it, the approval.
	for i := range 20 {
		b.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: fmt.Sprintf("fill-%02d", i), EventCount: 1}})
	}
	b.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: "hot-00", EventCount: 1}})
	b.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: "approval-02", EventCount: 1}})
	for range 64 {
		select {
		case dto := <-ch:
			if dto.LiveRef == "approval-02" {
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the reader got no frame for 5 s")
		}
	}
	t.Fatal("the hot row starved the approval behind it: 64 reads, no approval frame")
}
