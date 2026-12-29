// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// heartbeatInterval keeps an idle SSE connection alive and lets the server
// detect a dead peer (a failed write returns and ends the stream).
const heartbeatInterval = 25 * time.Second

// streamWriteTimeout bounds a single SSE write. The server's hardened
// WriteTimeout cannot apply to a long-lived stream, so instead each frame arms
// its own finite deadline: a stalled client (full receive window, no reset) makes
// the next write fail after this bound, the loop returns, and the deferred
// unsubscribe frees the goroutine and subscriber slot — rather than pinning them
// indefinitely. It is generous so a merely slow link is not severed.
const streamWriteTimeout = 30 * time.Second

// broker is the in-process pub/sub that fans live snapshots out to connected SSE
// clients. It is single-process by design (v1); a multi-instance deployment
// would fan out over the event bus / NATS, which the bus interface already
// allows without touching subscribers.
type broker struct {
	mu     sync.Mutex
	next   int
	subs   map[int]*subscriber
	closed bool
}

// subscriber is one connected client: its authorized tenant, an optional single
// session filter, and a buffered delivery channel with what it could not take yet.
type subscriber struct {
	tenant model.TenantID
	// workspace is the department a confined reader is placed in: it hears only the
	// rows of runs whose lineage is that department. Zero is a tenant-wide reader.
	workspace model.ID
	// ref is the LEGACY single-session filter (bare external id): it matches only
	// legacy rows, so a profile-scoped row that shares the id never leaks into a
	// legacy subscription. "" = no legacy filter.
	ref string
	// liveRef is the B2 exact-row filter (the row's opaque id). "" = none. With
	// both empty the subscriber receives every session in the tenant.
	liveRef string
	// runRef is the managed row of one run, before the console knows its live_ref:
	// a fresh session's row is proven only once the tool reports its id. "" = none.
	runRef string
	ch     chan liveDTO

	// What the channel could not take yet (B1 6.7): the latest frame of each row, in the
	// order the rows first waited, which pump moves into ch as the reader frees room.
	mu      sync.Mutex
	keys    []string
	latest  map[string]heldFrame
	held    int64
	pumping bool
	closed  bool
	done    chan struct{}
}

// heldFrame is the latest frame of one row waiting for room, and which update it is.
type heldFrame struct {
	dto liveDTO
	ver int64
}

func newBroker() *broker { return &broker{subs: make(map[int]*subscriber)} }

// subscribe registers a client for a tenant (and optional session ref) and
// returns its delivery channel plus an idempotent unsubscribe.
func (b *broker) subscribe(tenant model.TenantID, ref string) (<-chan liveDTO, func()) {
	return b.subscribeTo(tenant, ref, "", "")
}

// subscribeTo is subscribe with the B2 exact-row filter and the run filter.
func (b *broker) subscribeTo(tenant model.TenantID, ref, liveRef, runRef string) (<-chan liveDTO, func()) {
	return b.subscribeWithin(tenant, "", ref, liveRef, runRef)
}

// subscribeWithin is subscribeTo for a reader placed in department workspace (zero for a
// tenant-wide reader): the broker offers them only the rows of that department's runs.
func (b *broker) subscribeWithin(tenant model.TenantID, workspace model.ID, ref, liveRef, runRef string) (<-chan liveDTO, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		ch := make(chan liveDTO)
		close(ch)
		return ch, func() {}
	}
	id := b.next
	b.next++
	sub := &subscriber{tenant: tenant, workspace: workspace, ref: ref, liveRef: liveRef, runRef: runRef, ch: make(chan liveDTO, 16),
		latest: map[string]heldFrame{}, done: make(chan struct{})}
	b.subs[id] = sub
	return sub.ch, func() { b.unsubscribe(id) }
}

func (b *broker) unsubscribe(id int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s, ok := b.subs[id]; ok {
		delete(b.subs, id)
		s.end()
	}
}

// publish delivers a snapshot to every subscriber authorized for its tenant (and
// matching the session filter). Delivery never blocks the ingestion goroutine: a
// reader whose buffer is full gets the frame later, merged with the row's later frames
// into the newest one (offer), never dropped. A snapshot carries the row's whole state,
// so a live view loses no change by missing an intermediate frame of the same row.
func (b *broker) publish(s liveSnapshot) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, sub := range b.subs {
		if sub.tenant != s.tenant {
			continue // tenant isolation: never deliver another tenant's operation
		}
		// Department confinement, per frame: a confined reader hears a row only when it
		// names a run whose lineage is their department. A row with no run or no lineage
		// (an observed session, a legacy fold, a run with an unresolved lineage) proves no
		// department and is never offered to them.
		if !sub.workspace.IsZero() && (s.dto.RunRef == "" || s.workspace != sub.workspace) {
			continue
		}
		if sub.liveRef != "" && sub.liveRef != s.dto.LiveRef {
			continue
		}
		if sub.runRef != "" && sub.runRef != s.dto.RunRef {
			continue
		}
		if sub.ref != "" && (sub.ref != s.dto.SessionRef || s.dto.Attribution != attributionLegacy) {
			continue
		}
		sub.offer(s.dto)
	}
}

// frameKey is the row a frame is of: its live row, or its run before the row is proven.
func frameKey(dto liveDTO) string {
	if dto.LiveRef != "" {
		return "live:" + dto.LiveRef
	}
	return "run:" + dto.RunRef + "|session:" + dto.SessionRef
}

// offer hands dto to the reader at once when nothing waits before it and the channel has
// room; otherwise it waits as its row's latest frame, and pump delivers it in turn.
func (s *subscriber) offer(dto liveDTO) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if len(s.keys) == 0 {
		select {
		case s.ch <- dto:
			return
		default:
		}
	}
	key := frameKey(dto)
	if _, waiting := s.latest[key]; !waiting {
		s.keys = append(s.keys, key)
	}
	s.held++
	s.latest[key] = heldFrame{dto: dto, ver: s.held}
	if !s.pumping {
		s.pumping = true
		go s.pump()
	}
}

// afterHandOver, when a test sets it, runs right after pump handed a frame to the reader
// and before pump looks at what arrived meanwhile: the moment a newer frame of the same
// row can replace the one just handed over.
var afterHandOver atomic.Pointer[func(liveDTO)]

// pump moves the waiting frames into the channel as the reader takes them, oldest row
// first, and ends when none waits. A frame that a newer one of its row replaced while it
// was being handed over stays waiting, behind the other rows, so the newest is delivered
// too and no row is starved by a hot one. The channel is
// closed here when the subscriber ends while the pump runs, and by end otherwise.
func (s *subscriber) pump() {
	for {
		s.mu.Lock()
		if s.closed {
			s.pumping = false
			close(s.ch)
			s.mu.Unlock()
			return
		}
		if len(s.keys) == 0 {
			s.pumping = false
			s.mu.Unlock()
			return
		}
		key := s.keys[0]
		frame := s.latest[key]
		s.mu.Unlock()
		select {
		case s.ch <- frame.dto:
			if hook := afterHandOver.Load(); hook != nil {
				(*hook)(frame.dto)
			}
			s.mu.Lock()
			if cur, ok := s.latest[key]; ok && cur.ver == frame.ver {
				delete(s.latest, key)
				s.keys = s.keys[1:]
				if len(s.keys) == 0 {
					s.keys = nil
				}
			} else if ok && len(s.keys) > 1 && s.keys[0] == key {
				// A newer frame of this row arrived while this one was handed over: it waits
				// behind the other rows, so a row refreshed faster than the reader takes
				// frames never keeps the rows behind it from their turn.
				s.keys = append(s.keys[1:], key)
			}
			s.mu.Unlock()
		case <-s.done:
		}
	}
}

// end stops delivery and closes the channel once nothing can send on it any more.
func (s *subscriber) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	close(s.done)
	if !s.pumping {
		close(s.ch)
	}
}

// close ends every stream and rejects new subscriptions.
func (b *broker) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for id, s := range b.subs {
		delete(b.subs, id)
		s.end()
	}
}

// handleStream serves the live operation as server-sent events. It clears the
// server's hardened write timeout for the duration of the stream (via the
// ResponseController unwrap the engine exposes), flushes each frame, and
// heartbeats. The subscription is pinned to the request's single authorized
// tenant, so a client only ever sees its own tenant's sessions.
func (m *Module) handleStream(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	// A reader placed in a department works there: the resolved membership,
	// a superadmin acting as tenant owner included, decides before any selector, SSE
	// header or subscription which department the broker keeps them to. The broker
	// then offers them only the rows of that department's runs (subscribeWithin), and
	// the per-connection rule below keeps them to the runs they may read.
	workspace, _ := mc.Principal.ConfinedWorkspaceIn(mc.Tenant)

	rc := http.NewResponseController(w)
	ref := r.URL.Query().Get("ref")
	// B2: an exact-row subscription. The row must exist in THIS tenant before the
	// stream opens, so a live_ref is never a way to listen on another tenant's row.
	liveRef := ""
	if raw := r.URL.Query().Get("live_ref"); raw != "" {
		id, ok := parseLiveRef(raw)
		if !ok {
			writeJSON(w, http.StatusNotFound, errorBody("not found"))
			return
		}
		own, ownOnly := m.sessionsListed(r.Context(), mc) // before the read: it asks the store
		if err := mc.Data.View(r.Context(), func(sc store.Scope) error {
			live, err := findLiveByID(r.Context(), sc, id)
			if err != nil {
				return err
			}
			// Another person's row is concealed as absent, as on GET /live/by-id.
			return concealOthersLive(r.Context(), sc, own, ownOnly, live)
		}); err != nil {
			writeStoreError(w, r, err)
			return
		}
		liveRef = id.String()
	}
	// One run's managed row, asked by the rule GET /runs/{ref} asks: sessions:run:read
	// on the run's stored id and workspace. A caller who may not read the run is
	// answered as an absent run and subscribes nothing.
	runRef := r.URL.Query().Get("run_ref")
	if runRef != "" {
		var rec model.Record
		err := mc.Data.View(r.Context(), func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			rec, err = findRunRec(r.Context(), repo, runRef)
			return err
		})
		if err == nil && !runReadable(r.Context(), mc, rec) {
			err = notFoundErr()
		}
		// Another person's run is concealed as absent, as on GET /runs/{ref}.
		if err == nil && !readsRun(ownRunsOf(mc.Principal), rec) {
			if own, ownOnly := m.sessionsListed(r.Context(), mc); ownOnly && !readsRun(own, rec) {
				err = notFoundErr()
			}
		}
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // ask intermediaries not to buffer
	m.auditStreamOpen(r, mc, ref, liveRef, runRef)

	ch, cancel := m.broker.subscribeWithin(mc.Tenant, workspace, ref, liveRef, runRef)
	defer cancel()

	if writeFrame(rc, w, ": connected\n\n") != nil {
		return
	}

	moneyFilter := moneyFilterOf(w)
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	// An open stream is not a standing grant (B1 6.2): on this schedule it asks the
	// reader's right again and, for one run's stream, whether the run has ended, and ends
	// on either. The answers it remembered per run are asked again from then on.
	recheck := time.NewTicker(terminalStreamRecheck)
	defer recheck.Stop()
	ctx := r.Context()
	// A caller kept to the runs they may read (readableRuns) hears only their own runs' rows.
	// The broker fans out tenant-wide; this per-connection loop decides, once per run.
	probeCtx := auth.WithAuthorizationRecording(ctx, nil)
	own, ownOnly := m.sessionsListed(probeCtx, mc)
	mine := map[string]bool{}
	// What a frame's tool is touching (current_resource: a file path, a command line), its
	// summary and its goal are part of the session's conversation: they go only to a reader who
	// may read that (conversationReader: sessions:output:read over the run, and never another
	// person's session reached under oversight), as the tile's last message does.
	readsConversation := m.conversationReader(ctx, mc)
	hears := func(dto liveDTO) bool {
		if !ownOnly {
			return true
		}
		if v, seen := mine[dto.RunRef]; seen {
			return v
		}
		v := false
		err := mc.Data.View(ctx, func(sc store.Scope) error {
			var err error
			v, err = ownsRunRef(ctx, sc, own, dto.RunRef)
			return err
		})
		if err == nil { // an unread answer is not remembered; the frame is withheld
			mine[dto.RunRef] = v
		}
		return v
	}
	type streamRecheckOutcome struct {
		mc      api.ModuleContext
		open    bool
		ended   bool
		own     model.Filter
		ownOnly bool
	}
	recheckCtx, cancelRecheck := context.WithCancel(ctx)
	var recheckWG sync.WaitGroup
	defer func() {
		cancelRecheck()
		recheckWG.Wait()
	}()
	recheckRes := make(chan streamRecheckOutcome, 1)
	rechecking := false
	applyRecheck := func(res streamRecheckOutcome) bool {
		rechecking = false
		if res.ended {
			// The run is over: the page is told, so it does not reconnect to it.
			_ = writeFrame(rc, w, "event: ended\ndata: {\"reason\":\"run_ended\"}\n\n")
			return true
		}
		if !res.open {
			return true
		}
		mc = res.mc
		own, ownOnly = res.own, res.ownOnly
		clear(mine)
		readsConversation = m.conversationReader(ctx, mc)
		return false
	}
	for {
		// Apply a completed authorization or run-lifecycle recheck before writing another frame.
		select {
		case res := <-recheckRes:
			if applyRecheck(res) {
				return
			}
			continue
		default:
		}
		select {
		case <-ctx.Done():
			return
		case res := <-recheckRes:
			if applyRecheck(res) {
				return
			}
		case dto, ok := <-ch:
			if !ok {
				return // broker closed (module stopping)
			}
			if !hears(dto) {
				continue
			}
			if (dto.CurrentResource != "" || dto.Summary != "" || dto.Goal != "") && !readsConversation(dto.RunRef) {
				withoutConversation(&dto)
			}
			payload, err := json.Marshal(dto)
			if err == nil && moneyFilter != nil {
				payload, err = withoutMoneyJSON(payload, moneyFilter)
			}
			if err != nil {
				continue
			}
			if writeFrame(rc, w, fmt.Sprintf("event: session\ndata: %s\n\n", payload)) != nil {
				return
			}
		case <-ticker.C:
			if writeFrame(rc, w, ": ping\n\n") != nil {
				return
			}
		case <-recheck.C:
			// Run the periodic store recheck off the SSE delivery loop so streamStillOpen
			// and sessionsListed do not block live frames while waiting on the store; mc's
			// updated reader takes effect before the next frame once the check completes.
			if rechecking {
				continue
			}
			rechecking = true
			mcCopy := mc
			recheckWG.Add(1)
			go func() {
				defer recheckWG.Done()
				// Outside the request's own recovery (core/api recoverer): a panic here
				// must not crash the engine; fail closed by ending the stream.
				defer func() {
					if p := recover(); p != nil {
						if m.log != nil {
							m.log.Error("sessions: live stream recheck panicked", "run_ref", runRef, "panic", fmt.Sprintf("%T", p), "stack", string(debug.Stack()))
						}
						select {
						case recheckRes <- streamRecheckOutcome{open: false}:
						case <-recheckCtx.Done():
						}
					}
				}()
				open, ended := m.streamStillOpen(recheckCtx, &mcCopy, workspace, runRef)
				res := streamRecheckOutcome{mc: mcCopy, open: open, ended: ended}
				if open && !ended {
					res.own, res.ownOnly = m.sessionsListed(auth.WithAuthorizationRecording(recheckCtx, nil), mcCopy)
				}
				select {
				case recheckRes <- res:
				case <-recheckCtx.Done():
				}
			}()
		}
	}
}

// streamStillOpen asks again what the stream asked when it opened (B1 6.2): the reader is
// read again from the credential they signed in with where this node can (a sign-out, a
// removal or a changed role ends their stream or narrows it), and mc's reader becomes the
// reader as they are now, so every question the stream asks after this one is asked about
// them; a reader whose confinement changed (placed in a department, moved to another or
// made tenant-wide) leaves the stream, whose broker filter was chosen at its open; they
// still hold the live read; and, for one run's stream, they may still read the run (open)
// and it has not ended (ended). Any refusal ends the stream, a removal from the tenant
// among them though the reader still belongs to another organization (accessLost); a
// reconnect is then answered as a new request, with its refusal or its frames. A question
// that could not be answered keeps the stream open until the next one, and the engine ends
// the stream when the reader's standing stays unproven (core/api standing_watch.go). The
// whole question has a finite deadline, as the terminal's watch has (terminalWatchDeadline): the reader cannot be read again without one,
// and the stream's own request has none.
func (m *Module) streamStillOpen(ctx context.Context, mc *api.ModuleContext, workspace model.ID, runRef string) (open, ended bool) {
	ctx, cancel := context.WithTimeout(ctx, terminalWatchDeadline)
	defer cancel()
	if ref, ok := mc.Principal.Ref(); ok && m.CommunicationAuthority.bound() {
		current, err := m.CommunicationAuthority.resolver.ResolvePrincipalScope(ctx, ref, mc.Tenant)
		if err != nil {
			return !accessLost(err), false
		}
		mc.Principal = current
		if now, _ := current.ConfinedWorkspaceIn(mc.Tenant); now != workspace {
			return false, false
		}
	}
	if !mc.Admits(ctx, permLiveRead, mc.Resource) {
		return false, false
	}
	if runRef == "" {
		return true, false
	}
	rec, err := m.loadRun(ctx, mc.Tenant, runRef)
	if err != nil {
		return !accessLost(err), false
	}
	if !runReadable(ctx, *mc, rec) {
		return false, false
	}
	if own, ownOnly := m.sessionsListed(ctx, *mc); ownOnly && !readsRun(own, rec) {
		return false, false
	}
	return true, runEnded(rec)
}

// writeFrame arms a finite per-write deadline (so a stalled client cannot pin the
// goroutine), writes the frame and flushes it, then clears the deadline while
// waiting for the next frame. SetWriteDeadline is best-effort:
// if the wrapped writer does not support it (e.g. a test recorder), the write
// still proceeds under whatever deadline applies.
func writeFrame(rc *http.ResponseController, w io.Writer, frame string) error {
	_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
	if _, err := io.WriteString(w, frame); err != nil {
		return err
	}
	return rc.Flush()
}

// auditStreamOpen records that a principal opened a live stream — a privileged
// read of live operation (docs/SECURITY-HARDENING.md). It is best-effort: a failed audit logs
// but does not deny the stream (the per-request RBAC check already gated access).
func (m *Module) auditStreamOpen(r *http.Request, mc api.ModuleContext, ref, liveRef, runRef string) {
	target := model.ID("")
	err := mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		_, e := sc.Audit().Append(r.Context(), model.AuditDraft{
			Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(),
			Action: "sessions.stream.open", TargetKind: liveKind, TargetID: target,
			Meta: streamMeta(ref, liveRef, runRef),
		})
		return e
	})
	if err != nil {
		m.debugf("sessions: stream-open audit failed", "err", err)
	}
}

// streamMeta builds the non-sensitive audit meta for a stream open.
func streamMeta(ref, liveRef, runRef string) map[string]any {
	if ref == "" && liveRef == "" && runRef == "" {
		return map[string]any{"scope": "all"}
	}
	meta := map[string]any{}
	if ref != "" {
		meta["session_ref"] = ref
	}
	if liveRef != "" {
		meta["live_ref"] = liveRef
	}
	if runRef != "" {
		meta["run_ref"] = runRef
	}
	return meta
}

// debugf logs at debug level if a logger is set.
func (m *Module) debugf(msg string, args ...any) {
	if m.log != nil {
		m.log.Debug(msg, args...)
	}
}
