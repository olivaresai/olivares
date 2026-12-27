// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// STARTS ARE ADMITTED, NOT STAMPEDED.
//
// After an update every session the engine stopped asks to resume, and one click approves
// them all. Each approval used to spawn its tool at once: on a small server eight OpenCode
// processes initialized together in one profile home, migrated its database twice at the same
// moment («duplicate column name»), answered from their built-in catalog after 25 seconds,
// and every session stopped. Three things now hold a start, create and resume alike, once its
// spec is final:
//
//   - A place to launch, for every tool: at most startsAtOnce starts put their process, its
//     confinement and its network boundary together at the same time (hostStartWidth, or
//     OLIVARES_SESSION_STARTS_AT_ONCE). That work is the engine's own, it is the processor's,
//     and it has a deadline (egress.ReadinessTimeout): twenty starts at once on two processors
//     made thirteen of them miss it. The place is given back as soon as the launch returns,
//     so a start waits here for others to be launched, never for a tool to initialize.
//   - A gate per tool home: two processes of one tool never initialize in the same home at
//     once (startGateKey). A tool's start in a home may migrate its database, write its
//     configuration or refresh a sign-in, and these tools do not guard that against themselves.
//     The gate remembers nothing: every start of the tool takes it, so another version of the
//     tool, a home restored or emptied, or a first start that failed needs no case of its own.
//   - A host width: at most startsAtOnce tools initialize at the same time on this server, so N
//     approvals become a queue and not N processes. It bounds what one person's starts do
//     together, never a person's first: a person with nothing initializing does not wait for
//     the tools of others.
//
// The gate and the width end when the tool answers its handshake (and its configuration is in
// effect: the driver's own check runs inside the handshake). A start whose handshake fails holds
// them until its process has ended: a tool that refused, or was given up on, may still be writing
// in its home. Every admission is released by startHoldCeiling at the latest, so a tool that
// cannot be ended never holds a home forever.
//
// Claude Code takes only the place to launch: its handshake, which confirms the hooks of its
// tool calls (claude_tool_hooks.go), holds neither a home nor a slot. It needs no gate: it keeps
// no database in its home, and it locks its configuration, its credentials and its sign-in
// refresh against its other processes itself (locksItsOwnHome). Holding its home for a fixed
// time instead made twenty sessions of one person start one every six seconds.
//
// The queue is one list, served in turn between people: each waiter belongs to the person it
// starts for (its tenant and the session's launcher), and a free slot goes to the first
// waiter of the person served longest ago. A person's own starts keep their order in each
// home, except that the resumes the engine makes by itself after a restart wait behind what
// the person asks for (enqueueLocked). A waiter is admitted when it may take a slot and no
// folder of its home is held; a start for another home passes a blocked one, so two homes
// interleave.
//
// A waiter keeps its launch's lease (the claim it took before the row was written) renewed
// while it waits, shows its place on the run (runDTO.StartQueue), is canceled by a stop
// of its run, and gives up after startQueueCeiling with a refusal that says the server was
// busy. Its place counts only the starts of its own person that wait before it, and its
// reason names its own home or the server: no number, time or change in it tells one person
// or tenant how many starts another has. Nothing of the queue is stored: an engine that
// stops gracefully ends every waiting start as its own stop (engineStoppedReason), as a crash
// would leave it, and asks for them again when it starts; it starts nothing a person did not
// approve.
//
// Every other launch of a tool's binary in a profile home (the stored history reader, the
// OpenCode export, the model list and the sign-in status, the Codex sandbox check) takes the
// same per-home gate for as long as it runs (holdHome), without a slot of the width: it never
// runs while an admitted start initializes that home, and a read that would wait longer than
// startReadHomeWait says the home is busy instead. That answer names a session starting in
// the home only to the person whose start holds it; anyone else reads that the server is busy
// (homeBusyErr). A read a start makes for itself before it joins the queue (the fast-mode
// model check, startsOwnRead) is not refused for a busy home: it waits its turn as its start
// would, for as long as a start may.

const (
	// startHoldCeiling releases an admission whatever its holder did: the handshake budget
	// after the longest wait for the network boundary, and the time to tear a refused start down.
	startHoldCeiling = egress.ReadinessTimeout + driverHandshakeBudget + 30*time.Second
	// startQueueCeiling is the longest a start waits for its turn. The launch's runtime
	// credentials live 30 minutes and are renewed in their last ten once the session runs.
	startQueueCeiling = 20 * time.Minute
	// startQueueStage names the queue in a launch refusal.
	startQueueStage = "start queue"
	// startMemoryPerStartMiB is the memory one initializing tool is given in the host width.
	startMemoryPerStartMiB = 1024
	// startReadHomeWait is the longest a read of a tool home (history, export, model list,
	// sign-in status) waits for a start that initializes that home.
	startReadHomeWait = 10 * time.Second
)

// errStartCanceled is a queued start its run's stop canceled.
var errStartCanceled = errors.New("the start was canceled while it waited for its turn")

// errEngineStopping is a queued start the engine's own graceful stop ended.
var errEngineStopping = errors.New("the engine stopped while the start waited for its turn")

// errToolHomeBusy is a read of a tool home that a start kept initializing past
// startReadHomeWait.
var errToolHomeBusy = errors.New("a session of the tool is starting in this tool home")

// homeBusyErr is errToolHomeBusy as holdHome found it: own says that the home is held by the
// reader's own person (withHomeReader), the only reader told that a session starts there.
type homeBusyErr struct{ own bool }

func (e *homeBusyErr) Error() string        { return errToolHomeBusy.Error() }
func (e *homeBusyErr) Is(target error) bool { return target == errToolHomeBusy }

// startQueueDTO is a queued start as its run shows it: additive on GET /runs and
// GET /runs/{ref}, absent for a run that is not waiting to start.
type startQueueDTO struct {
	// Position is the start's place among the waiting starts of its own person (the
	// session's launcher in its tenant), 1 for that person's next one. Other people's starts
	// are never counted.
	Position int `json:"position"`
	// WaitingFor says what it waits for: "tool_home" (another start of the same person and
	// tool is initializing in, or waits before it for, the same home) or "server" (anything
	// else: the server is busy).
	WaitingFor string `json:"waiting_for"`
	// Since is when it joined the queue (RFC 3339).
	Since string `json:"since"`
}

// startAdmission is the engine's start queue (see above). The zero value is not usable;
// newStartAdmission builds it.
type startAdmission struct {
	mu    sync.Mutex
	width int
	// launching counts the starts whose launch has not returned, active those whose tool has
	// not initialized; width bounds each.
	launching, active int
	// held maps each folder token of a home with an admitted start or read (gateTokens) to
	// the person it is admitted for.
	held map[string]string
	// starting counts, per person, the starts that hold a slot of the width.
	starting map[string]int
	queue    []*startWaiter
	byRun    map[string]*startWaiter
	// reserved holds a resume's waiter from the moment it holds its run's lock until it joins
	// the queue (reserve): a stop that comes in between cancels it there.
	reserved map[string]*startWaiter
	// ending holds a start a stop canceled until its launch has ended its run (ended): the
	// stop reads the run only then, so it never races the start's own end.
	ending map[string]*startWaiter
	// served is when each waiting person last had a start admitted (seq orders them); the
	// person served longest ago goes next.
	served  map[string]uint64
	seq     uint64
	closing bool // the engine is stopping: no start waits any more
	now     func() time.Time
	after   func(time.Duration, func()) runTimer
	// holdCeiling and readWait are startHoldCeiling and startReadHomeWait; tests shorten them.
	holdCeiling, readWait time.Duration
}

type startWaiter struct {
	key      string
	tokens   []string // gateTokens(key)
	run      string
	person   string // the tenant and launcher it starts for (startPerson)
	start    bool   // a start, which takes a place to launch; a read takes none
	slot     bool   // a start that also takes a slot of the width; one without a gate does not
	engine   bool   // the engine's own resume, which waits behind what its person asks for
	since    time.Time
	ready    chan struct{} // closed when admitted
	canceled chan struct{} // closed by cancel or shutdown
	done     chan struct{} // closed once the start is admitted, or has ended its run (ended)
	// why is the error a canceled wait ends with (errStartCanceled, errEngineStopping); set
	// before canceled closes.
	why      error
	admitted bool
	gone     bool
	stopOnce sync.Once
	doneOnce sync.Once

	// startRead is a read a start makes of its own home before it joins the queue
	// (startsOwnRead): the engine's stop ends it as it ends a waiting start.
	startRead bool
}

// startTicket is one admission. release is idempotent and safe on a nil ticket.
type startTicket struct {
	a      *startAdmission
	tokens []string
	person string
	launch bool // it holds a place to launch (guarded by a.mu)
	slot   bool // it holds a slot of the width
	once   sync.Once
	// mu guards timer: the ceiling's callback may release the ticket as the timer is set.
	mu    sync.Mutex
	timer runTimer
}

func newStartAdmission(width int) *startAdmission {
	if width < 1 {
		width = 1
	}
	return &startAdmission{
		width: width, held: map[string]string{}, byRun: map[string]*startWaiter{}, ending: map[string]*startWaiter{},
		reserved: map[string]*startWaiter{}, served: map[string]uint64{}, starting: map[string]int{},
		now: time.Now, after: realAfterFunc, holdCeiling: startHoldCeiling, readWait: startReadHomeWait,
	}
}

// setWidth changes how many starts may launch, and how many may initialize, at once; a wider queue admits at once.
func (a *startAdmission) setWidth(width int) {
	if width < 1 {
		width = 1
	}
	a.mu.Lock()
	a.width = width
	a.dispatchLocked()
	a.mu.Unlock()
}

// wait is waitAs for a start of no named person (tests, and a launch that names none).
func (a *startAdmission) wait(ctx context.Context, run, key string, interval time.Duration, keepAlive func(context.Context) error, onHang func()) (*startTicket, error) {
	return a.waitAs(ctx, run, "", key, interval, keepAlive, onHang)
}

// waitAs joins the queue for key on behalf of run (its live key) and person (startPerson),
// and returns once admitted. keepAlive runs every interval while the start waits (the launch
// renews its lease there); an error from it ends the wait with that error. ctx ends the wait
// too. onHang runs when the admission is released by holdCeiling rather than by its holder.
// A start without a key (startGateKey: its tool needs no gate) waits only for its place to
// launch, and holds nothing once its launch has returned (launched).
func (a *startAdmission) waitAs(ctx context.Context, run, person, key string, interval time.Duration, keepAlive func(context.Context) error, onHang func()) (*startTicket, error) {
	a.mu.Lock()
	w := a.reserved[run]
	if run == "" || w == nil {
		w = &startWaiter{canceled: make(chan struct{}), done: make(chan struct{})}
	}
	delete(a.reserved, run)
	w.key, w.tokens, w.run, w.person, w.start, w.slot, w.since = key, gateTokens(key), run, person, true, key != "", a.now()
	_, w.engine = engineResumeFrom(ctx)
	w.ready = make(chan struct{})
	if a.closing {
		w.cancelWith(errEngineStopping)
	}
	precanceled := false
	select {
	case <-w.canceled:
		// A stop before the start joined, or an engine that stops: it never takes a turn.
		precanceled = true
	default:
		a.enqueueLocked(w)
		if run != "" {
			a.byRun[run] = w
		}
		a.dispatchLocked()
	}
	a.mu.Unlock()

	leave := func(err error) (*startTicket, error) {
		a.mu.Lock()
		admitted := w.admitted
		a.removeLocked(w)
		a.mu.Unlock()
		if admitted {
			// Admitted in the same instant the wait ended: give the slot back.
			w.ticket(a).release()
		}
		if run == "" {
			w.doneOnce.Do(func() { close(w.done) })
			return nil, err
		}
		// The launch ends its run on this error and then calls ended; a stop waits for that.
		// A launch that never does is let go after a minute.
		a.mu.Lock()
		a.ending[run] = w
		a.mu.Unlock()
		a.after(time.Minute, func() { a.ended(run) })
		return nil, err
	}
	var tick <-chan time.Time
	if keepAlive != nil && interval > 0 {
		t := time.NewTicker(interval)
		defer t.Stop()
		tick = t.C
	}
	if precanceled {
		return leave(w.why)
	}
	ceiling := time.NewTimer(startQueueCeiling)
	defer ceiling.Stop()
	for {
		select {
		case <-w.ready:
			a.mu.Lock()
			a.removeLocked(w)
			a.mu.Unlock()
			w.doneOnce.Do(func() { close(w.done) })
			t := w.ticket(a)
			t.mu.Lock()
			t.timer = a.after(a.holdCeiling, func() {
				if onHang != nil {
					onHang()
				}
				t.release()
			})
			t.mu.Unlock()
			return t, nil
		case <-w.canceled:
			return leave(w.why)
		case <-ctx.Done():
			if a.isClosing() {
				// The engine's stop ended the caller's wait: the start ends as that stop.
				return leave(errEngineStopping)
			}
			return leave(ctx.Err())
		case <-ceiling.C:
			return leave(errStartQueueFull)
		case <-tick:
			if err := keepAlive(ctx); err != nil {
				return leave(err)
			}
		}
	}
}

// ticket is w's admission.
func (w *startWaiter) ticket(a *startAdmission) *startTicket {
	return &startTicket{a: a, tokens: w.tokens, person: w.person, launch: w.start, slot: w.slot}
}

// enqueueLocked puts w in the queue: last, or, for a start its person asked for, before the
// resumes of that person the engine makes by itself. After a restart the engine resumes every
// session it stopped, and a session a person starts meanwhile does not wait behind them.
func (a *startAdmission) enqueueLocked(w *startWaiter) {
	at := len(a.queue)
	if !w.engine {
		if i := slices.IndexFunc(a.queue, func(x *startWaiter) bool { return x.engine && !x.admitted && x.person == w.person }); i >= 0 {
			at = i
		}
	}
	a.queue = slices.Insert(a.queue, at, w)
}

// cancelWith ends w's wait with why; the first reason wins. The caller holds a.mu.
func (w *startWaiter) cancelWith(why error) {
	w.stopOnce.Do(func() {
		w.why = why
		close(w.canceled)
	})
}

func (a *startAdmission) isClosing() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closing
}

// errStartQueueFull is a start that waited startQueueCeiling without its turn.
var errStartQueueFull = errors.New("the server was busy starting other sessions for 20 minutes")

// dispatchLocked admits every waiter that may start now. Each round takes, of each person,
// the first waiter that may start (none of its home's folders held, a free place to launch for
// a start, a slot of the width, free or that person's first, no earlier waiter of the same
// person for the same home), and admits
// the one whose person was served longest ago; queue order breaks a tie.
func (a *startAdmission) dispatchLocked() {
	for {
		var best *startWaiter
		seen := map[string]map[string]bool{} // per person: the folders its earlier waiters wait for
		took := map[string]bool{}
		for _, w := range a.queue {
			if w.admitted || w.gone {
				continue
			}
			mine := seen[w.person]
			if mine == nil {
				mine = map[string]bool{}
				seen[w.person] = mine
			}
			after := slices.ContainsFunc(w.tokens, func(t string) bool { return mine[t] })
			for _, t := range w.tokens {
				mine[t] = true
			}
			if after || took[w.person] || (w.start && a.launching >= a.width) || (w.slot && a.active >= a.width && a.starting[w.person] > 0) || a.heldLocked(w.tokens) {
				continue
			}
			took[w.person] = true
			if best == nil || a.served[w.person] < a.served[best.person] {
				best = w
			}
		}
		if best == nil {
			break
		}
		best.admitted = true
		for _, t := range best.tokens {
			a.held[t] = best.person
		}
		if best.start {
			a.launching++
		}
		if best.slot {
			a.active++
			a.starting[best.person]++
		}
		a.seq++
		a.served[best.person] = a.seq
		close(best.ready)
	}
	// Forget the turn of a person with nothing waiting and nothing admitted: a person whose
	// start initializes keeps the turn it took, so their next start goes after the others'.
	holding := map[string]bool{}
	for _, person := range a.held {
		holding[person] = true
	}
	for person := range a.served {
		if !holding[person] && !slices.ContainsFunc(a.queue, func(w *startWaiter) bool { return w.person == person && !w.admitted && !w.gone }) {
			delete(a.served, person)
		}
	}
}

func (a *startAdmission) heldLocked(tokens []string) bool {
	for _, t := range tokens {
		if _, ok := a.held[t]; ok {
			return true
		}
	}
	return false
}

func (a *startAdmission) removeLocked(w *startWaiter) {
	w.gone = true
	a.queue = slices.DeleteFunc(a.queue, func(x *startWaiter) bool { return x == w })
	if a.byRun[w.run] == w {
		delete(a.byRun, w.run)
	}
	a.dispatchLocked()
}

// launched gives the place to launch back: the start's launch has returned. Its home and its
// slot stay until release.
func (t *startTicket) launched() {
	if t == nil || t.a == nil {
		return
	}
	t.a.mu.Lock()
	defer t.a.mu.Unlock()
	if t.launch {
		t.launch = false
		t.a.launching--
		t.a.dispatchLocked()
	}
}

// release gives the admission back: the home is free and, for a start, the host has one
// more slot.
func (t *startTicket) release() {
	if t == nil || t.a == nil {
		return
	}
	t.once.Do(func() {
		t.mu.Lock()
		timer := t.timer
		t.mu.Unlock()
		if timer != nil {
			timer.Stop()
		}
		a := t.a
		a.mu.Lock()
		for _, tok := range t.tokens {
			delete(a.held, tok)
		}
		if t.launch {
			t.launch = false
			a.launching--
		}
		if t.slot {
			a.active--
			if a.starting[t.person]--; a.starting[t.person] <= 0 {
				delete(a.starting, t.person)
			}
		}
		a.dispatchLocked()
		a.mu.Unlock()
	})
}

// reserve registers run's start before it joins the queue: a resume calls it once it holds
// its run's lock, so a stop that comes before the resume reaches the queue cancels it rather
// than waiting for the lock behind it. The returned func ends the reservation; the resume
// defers it.
func (a *startAdmission) reserve(run string) func() {
	w := &startWaiter{run: run, canceled: make(chan struct{}), done: make(chan struct{})}
	a.mu.Lock()
	a.reserved[run] = w
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		if a.reserved[run] == w {
			delete(a.reserved, run)
		}
		a.mu.Unlock()
		w.doneOnce.Do(func() { close(w.done) })
	}
}

// cancel ends the wait of run's queued (or reserved) start and reports whether one was
// waiting; done is closed once that start's launch has ended its run.
func (a *startAdmission) cancel(run string) (done <-chan struct{}, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if w := a.ending[run]; w != nil {
		return w.done, true
	}
	w := a.byRun[run]
	if w == nil {
		w = a.reserved[run]
	}
	if w == nil || w.admitted {
		return nil, false
	}
	w.cancelWith(errStartCanceled)
	return w.done, true
}

// shutdown ends every waiting start as the engine's own stop: each launch ends its run
// stopped with engineStoppedReason, and a start that comes later does not wait.
func (a *startAdmission) shutdown() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closing = true
	for _, w := range a.queue {
		if !w.admitted && (w.start || w.startRead) {
			w.cancelWith(errEngineStopping)
		}
	}
	for _, w := range a.reserved {
		w.cancelWith(errEngineStopping)
	}
}

// reopen clears the stopping state so starts can wait again after a Stop/Start cycle.
func (a *startAdmission) reopen() {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.closing = false
	a.mu.Unlock()
}

// ended says that run's launch, which left the queue without its turn, has ended its run.
// It is a no-op for a run with no such start.
func (a *startAdmission) ended(run string) {
	a.mu.Lock()
	w := a.ending[run]
	delete(a.ending, run)
	a.mu.Unlock()
	if w != nil {
		w.doneOnce.Do(func() { close(w.done) })
	}
}

// position is run's place in the queue, nil when it is not waiting. It counts only the
// waiting starts of run's own person, and says "tool_home" only for a home that person's
// own start holds or waits for first: nothing in it counts another person's starts.
func (a *startAdmission) position(run string) *startQueueDTO {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.byRun[run]
	if w == nil || w.admitted || w.gone {
		return nil
	}
	pos, ownHomeAhead := 0, false
	for _, x := range a.queue {
		if x.admitted || x.gone || (!x.start && x != w) || x.person != w.person {
			continue
		}
		pos++
		if x == w {
			break
		}
		if slices.ContainsFunc(x.tokens, func(t string) bool { return slices.Contains(w.tokens, t) }) {
			ownHomeAhead = true
		}
	}
	waiting := "server"
	if ownHomeAhead || slices.ContainsFunc(w.tokens, func(t string) bool {
		holder, ok := a.held[t]
		return ok && holder == w.person
	}) {
		waiting = "tool_home"
	}
	return &startQueueDTO{Position: pos, WaitingFor: waiting, Since: w.since.UTC().Format(time.RFC3339)}
}

// holdHome takes key's home for a read that launches the tool there: it waits, at most
// maxWait, until no start or other read holds a folder of that home, and holds it until the
// ticket is released. It takes no slot of the host width. A home still held after maxWait
// answers homeBusyErr (errToolHomeBusy).
//
// A read a start makes for itself (startsOwnRead) takes that start's turn instead and waits
// as long as the start may (startQueueCeiling, then errStartQueueFull). It ends as the start
// would: errStartCanceled when a stop cancels the run's reserved start, errEngineStopping when
// the engine stops. It holds nothing of the start while it waits (no slot, no home), so the
// hold it waits for is never its own.
func (a *startAdmission) holdHome(ctx context.Context, key string, maxWait time.Duration) (*startTicket, error) {
	sr, forStart := ctx.Value(startReadKey{}).(startRead)
	reader, _ := ctx.Value(homeReaderKey{}).(string)
	w := &startWaiter{
		key: key, tokens: gateTokens(key), person: "\x00read", since: a.now(),
		ready: make(chan struct{}), canceled: make(chan struct{}), done: make(chan struct{}),
	}
	var reservation *startWaiter
	var reservationCanceled <-chan struct{}
	ownRun := false // w stands for its run's start in the queue: a stop finds it (cancel)
	a.mu.Lock()
	if forStart {
		if a.closing {
			a.mu.Unlock()
			return nil, errEngineStopping
		}
		w.person, w.startRead, maxWait = sr.person, true, startQueueCeiling
		if r := a.reserved[sr.run]; sr.run != "" && r != nil {
			if r.why != nil {
				a.mu.Unlock()
				return nil, r.why
			}
			reservation, reservationCanceled = r, r.canceled
		} else if sr.run != "" && a.byRun[sr.run] == nil {
			w.run, ownRun = sr.run, true
			a.byRun[sr.run] = w
		}
	}
	_, w.engine = engineResumeFrom(ctx)
	a.enqueueLocked(w)
	a.dispatchLocked()
	a.mu.Unlock()
	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	var tick <-chan time.Time
	if forStart && sr.keepAlive != nil && sr.interval > 0 {
		t := time.NewTicker(sr.interval)
		defer t.Stop()
		tick = t.C
	}
	var err error
wait:
	for {
		select {
		case <-w.ready:
			a.mu.Lock()
			a.removeLocked(w)
			a.mu.Unlock()
			w.doneOnce.Do(func() { close(w.done) })
			return w.ticket(a), nil
		case <-ctx.Done():
			err = ctx.Err()
			if forStart && a.isClosing() {
				err = errEngineStopping
			}
			break wait
		case <-w.canceled:
			err = w.why
			break wait
		case <-reservationCanceled:
			err = reservation.why
			break wait
		case <-tick:
			if kerr := sr.keepAlive(ctx); kerr != nil {
				err = kerr
				break wait
			}
		case <-timer.C:
			if forStart {
				err = errStartQueueFull
				break wait
			}
			a.mu.Lock()
			own := reader != "" && slices.ContainsFunc(w.tokens, func(t string) bool { return a.held[t] == reader })
			a.mu.Unlock()
			err = &homeBusyErr{own: own}
			break wait
		}
	}
	a.mu.Lock()
	admitted := w.admitted
	a.removeLocked(w)
	if ownRun {
		// The launch ends its run on this error and then calls ended; a stop waits for that
		// (as for a start that left the queue, waitAs).
		a.ending[w.run] = w
	}
	a.mu.Unlock()
	if admitted {
		w.ticket(a).release()
	}
	if ownRun {
		run := w.run
		a.after(time.Minute, func() { a.ended(run) })
	} else {
		w.doneOnce.Do(func() { close(w.done) })
	}
	return nil, err
}

// holdToolHome takes, for a read that launches driver's binary with spec's environment, the
// home a session start of that tool would initialize (holdHome). A home a start keeps busy
// past maxWait is refused 503 (toolHomeBusyErr): to the person whose own start holds it, with
// a sentence that says a session is starting in this account home; to anyone else, with the
// sentence the queue uses for a busy server. Both carry the same status, header and code
// (writeRunErr), so the answer tells no one of another person's start. A start's own read
// that ends without its turn answers as its start would (startQueueRefusal).
func (m *Module) holdToolHome(ctx context.Context, driver string, spec LaunchSpec, maxWait time.Duration) (*startTicket, error) {
	held, err := m.rt.starts.holdHome(ctx, startGateKey(driver, spec), maxWait)
	if err == nil {
		return held, nil
	}
	if sr, forStart := ctx.Value(startReadKey{}).(startRead); forStart {
		return nil, &startReadEndedErr{startQueueRefusal(driver, sr.resuming, err)}
	}
	var busy *homeBusyErr
	if errors.As(err, &busy) {
		sentence := "the server is busy starting sessions; try again in a moment"
		if busy.own {
			sentence = toolDisplayName(driver) + " is starting a session in this account home; try again in a moment"
		}
		return nil, &toolHomeBusyErr{&runErr{http.StatusServiceUnavailable, sentence}}
	}
	return nil, err
}

// startReadKey carries, in a context, the start a read of its tool home is made for
// (startsOwnRead).
type startReadKey struct{}

// startRead is a start's own read of its tool home: the person the start is for
// (startPerson), the live key of the run whose reserved start a stop cancels ("" for a
// create, which has no row yet), and whether it resumes.
type startRead struct {
	person, run string
	resuming    bool
	// keepAlive renews the launch's lease every interval while a check made after the lease
	// waits (startsOwnCheck); nil for a read made before it.
	keepAlive func(context.Context) error
	interval  time.Duration
}

// reservedStartKey carries the live key of the run whose start a resume reserved
// (resumeRunLocked).
type reservedStartKey struct{}

// startsOwnRead marks ctx for a read that p's start makes of its own tool home before it
// joins the queue: a create or a resume of Claude Code in fast mode reads the model catalog
// first (validateLaunchSpeed). A start that was asked for is never refused because the server
// is busy, so that read waits as the start would (holdHome): not at all for Claude Code, whose
// home has no gate, and it ends with a stop of the run or of the engine as its start does. It
// waits before the start's admission, not inside it: inside, it would wait on the home its own
// start holds.
func startsOwnRead(ctx context.Context, tenant model.TenantID, p CreateRunParams) context.Context {
	run, _ := ctx.Value(reservedStartKey{}).(string)
	return context.WithValue(ctx, startReadKey{}, startRead{person: startPerson(tenant, p), run: run, resuming: p.resuming})
}

// startsOwnCheck marks ctx for a check that p's start makes of its own tool home after its
// launch took its lease and wrote its run, before it joins the queue (the Codex sandbox
// check, prepareChild). Like startsOwnRead it waits its turn as the start would, and more:
// it stands for the run's start in the queue, so a stop of the run cancels it and the run
// shows its place (position), and it keeps the launch's lease renewed while it waits.
func (m *Module) startsOwnCheck(ctx context.Context, tenant model.TenantID, runRef string, p *CreateRunParams) context.Context {
	return context.WithValue(ctx, startReadKey{}, startRead{
		person: startPerson(tenant, *p), run: liveKey(tenant, runRef), resuming: p.resuming,
		keepAlive: m.startKeepAlive(tenant, runRef, p), interval: m.rt.credentialHeartbeatInterval,
	})
}

// waitHomeAsItsStart runs check in driver's tool home of spec once the home is free, waiting
// for it as the start ctx is marked for would (startsOwnCheck): never refused because the
// server is busy, ended by a stop, the engine's stop, the request's end or the queue's
// ceiling, with the start's own answer (startQueueRefusal). The home is held while check
// runs. A ctx marked for no start waits as a start's admission may hold a home
// (holdCeiling).
func (m *Module) waitHomeAsItsStart(ctx context.Context, driver string, spec LaunchSpec, check func() error) error {
	held, err := m.holdToolHome(ctx, driver, spec, m.rt.starts.holdCeiling)
	if err != nil {
		return err
	}
	defer held.release()
	return check()
}

// notAStartsOwnRead is ctx for a read made apart from any start (a refresh behind a cached
// answer): it waits as any read does.
func notAStartsOwnRead(ctx context.Context) context.Context {
	if _, forStart := ctx.Value(startReadKey{}).(startRead); !forStart {
		return ctx
	}
	return context.WithValue(ctx, startReadKey{}, nil)
}

// startReadEndedErr is a start's own read that ended without its turn: its error is the
// start's answer (startQueueRefusal), which every caller passes on as it is.
type startReadEndedErr struct{ error }

func (e *startReadEndedErr) Unwrap() error { return e.error }

// homeReaderKey carries the person a read of a tool home is made for (withHomeReader).
type homeReaderKey struct{}

// withHomeReader says that the reads of tool homes under ctx are made for actor of tenant:
// a busy home is said to be starting a session only to the person whose start holds it.
func withHomeReader(ctx context.Context, tenant model.TenantID, actor string) context.Context {
	return context.WithValue(ctx, homeReaderKey{}, queuePersonOf(tenant, actor))
}

// IsToolHomeBusy reports whether err is a read of a tool home refused because a session's
// start kept that home busy (errToolHomeBusy): a transient refusal, answered 503 with
// RetryAfter, never a failure of the read.
func IsToolHomeBusy(err error) bool { return errors.Is(err, errToolHomeBusy) }

// RetryAfter is when a refusal that passes by itself may be asked again, in whole seconds, and
// whether err is one: a tool home that a start keeps busy, or a server that is taking over
// (takingOverErr). What was refused has already waited that long. Every surface that answers such a
// refusal takes its Retry-After from here.
func RetryAfter(err error) (int, bool) {
	var taking *takingOverErr
	switch {
	case IsToolHomeBusy(err):
		return int(startReadHomeWait / time.Second), true
	case errors.As(err, &taking):
		return int(leaderGateWait / time.Second), true
	}
	return 0, false
}

// toolHomeBusyErr is a read of a tool home refused because a session's start kept it busy;
// it is errToolHomeBusy.
type toolHomeBusyErr struct{ *runErr }

func (e *toolHomeBusyErr) Unwrap() error        { return e.runErr }
func (e *toolHomeBusyErr) Is(target error) bool { return target == errToolHomeBusy }

// gateTokens are the folders of key's home (startGateKey), each with its tool: two homes
// that share any folder of the same tool hold each other. A key that names no folder is
// one token; no key (startGateKey) is none.
func gateTokens(key string) []string {
	if key == "" {
		return nil
	}
	parts := strings.Split(key, "\x00")
	if len(parts) < 2 {
		return []string{key}
	}
	var out []string
	for _, home := range parts[1:] {
		if home != "" {
			out = append(out, parts[0]+"\x00"+home)
		}
	}
	if len(out) == 0 {
		return []string{key}
	}
	return out
}

// locksItsOwnHome says that several processes of driver may initialize in one home at once.
// Claude Code keeps no database there, and takes a lock of its own to write its configuration
// (.claude.json), its credentials and to refresh its sign-in; it reads the file again under the
// lock. TestRealClaudeCodeFirstStartsShareAHome starts twenty of it at once in a new home. A
// tool added here must be shown to do the same.
func locksItsOwnHome(driver string) bool { return driver == providerDriverClaude }

// startGateKey names the tool home a start initializes in: the tool and every folder its
// state lives in as the launch's environment names them (toolFilesOf), else its HOME. Two
// starts with the same key share a home; a launch that names none shares the tool's. Only the
// environment counts, not the folders the launch works in, so a session's start and a read
// of the same home (holdHome) name it alike. It is empty for a tool whose starts and reads
// need no gate (locksItsOwnHome).
func startGateKey(driver string, spec LaunchSpec) string {
	if locksItsOwnHome(driver) {
		return ""
	}
	tf := toolFilesOf(driver, LaunchSpec{Env: spec.Env}, time.Time{})
	homes := append(slices.Clone(tf.roots), tf.files...)
	if len(homes) == 0 {
		homes = append(homes, tf.homes...)
	}
	if len(homes) == 0 {
		for _, e := range spec.Env {
			if e.Name == envUserHome && filepath.IsAbs(e.Value) {
				homes = append(homes, filepath.Clean(e.Value))
			}
		}
	}
	for i, h := range homes {
		homes[i] = resolvedPath(h)
	}
	slices.Sort(homes)
	homes = slices.Compact(homes)
	return driver + "\x00" + strings.Join(homes, "\x00")
}

// hostStartWidth is how many tools this host initializes at once by default: one per
// processor, no more than its memory gives startMemoryPerStartMiB each, and at least one.
func hostStartWidth() int {
	width := runtime.NumCPU()
	if mib := hostMemoryMiB(); mib > 0 {
		width = min(width, int(mib/startMemoryPerStartMiB))
	}
	return max(width, 1)
}

// hostMemoryMiB is the host's memory, the lower of /proc/meminfo's MemTotal and the memory
// limit of the engine's own cgroup and its parents (a systemd unit's MemoryMax=); 0 when
// none can be read.
func hostMemoryMiB() int64 {
	return hostMemoryMiBFrom("/proc/meminfo", "/proc/self/cgroup", "/sys/fs/cgroup")
}

// hostMemoryMiBFrom is hostMemoryMiB over the given meminfo, the process's cgroup list and
// the cgroup file system root. A cgroup v2 path is read for memory.max, a v1 memory path for
// memory.limit_in_bytes, from the process's own cgroup up to the root.
func hostMemoryMiBFrom(meminfo, selfCgroup, root string) int64 {
	var total int64
	lower := func(bytes int64) {
		if bytes <= 0 {
			return
		}
		if mib := bytes / (1024 * 1024); mib > 0 && (total == 0 || mib < total) {
			total = mib
		}
	}
	if f, err := os.Open(meminfo); err == nil {
		s := bufio.NewScanner(f)
		for s.Scan() {
			fields := strings.Fields(s.Text())
			if len(fields) >= 2 && fields[0] == "MemTotal:" {
				if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
					total = kb / 1024
				}
				break
			}
		}
		_ = f.Close()
	}
	limitsUp := func(dir, file string) {
		base := filepath.Clean(dir)
		for at := base; ; at = filepath.Dir(at) {
			if raw, err := os.ReadFile(filepath.Join(at, file)); err == nil {
				// "max" (v2) is no limit; v1 writes a huge number instead.
				if b, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil {
					lower(b)
				}
			}
			if at == filepath.Clean(root) || !strings.HasPrefix(at, filepath.Clean(root)) {
				return
			}
		}
	}
	raw, err := os.ReadFile(selfCgroup)
	if err != nil {
		limitsUp(root, "memory.max")
		return total
	}
	for _, line := range strings.Split(string(raw), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 || !strings.HasPrefix(parts[2], "/") {
			continue
		}
		switch {
		case parts[0] == "0" && parts[1] == "":
			limitsUp(filepath.Join(root, parts[2]), "memory.max")
		case slices.Contains(strings.Split(parts[1], ","), "memory"):
			limitsUp(filepath.Join(root, "memory", parts[2]), "memory.limit_in_bytes")
		}
	}
	return total
}

// WithStartsAtOnce sets how many session tools may be launched, and how many may initialize, at once on this server
// (OLIVARES_SESSION_STARTS_AT_ONCE). 0 keeps the width the host gives (hostStartWidth).
func WithStartsAtOnce(n int) Option {
	return func(m *Module) {
		if n > 0 {
			m.rt.starts.setWidth(n)
		}
	}
}

// admitStart waits for p's start to be admitted (see above) and keeps the launch's lease
// alive meanwhile. A start that cannot wait (its request left, its run was stopped, the
// queue ceiling passed) is refused with a sentence a person can act on.
func (m *Module) admitStart(ctx context.Context, tenant model.TenantID, runRef string, p *CreateRunParams, spec LaunchSpec) error {
	driver := launchDriverKey(*p)
	resuming := p.resuming
	key := startGateKey(driver, spec)
	keepAlive := m.startKeepAlive(tenant, runRef, p)
	if m.rt.starts.peekBusy(startPerson(tenant, *p), key) {
		m.debugf("sessions: a session start waits for its turn", "run_ref", runRef, "tool", driver)
	}
	onHang := func() {
		m.warnf("sessions: a session start held its turn past the start timeout; the starts that wait for it go ahead",
			"run_ref", runRef, "tool", driver)
	}
	ticket, err := m.rt.starts.waitAs(ctx, liveKey(tenant, runRef), startPerson(tenant, *p), key, m.rt.credentialHeartbeatInterval, keepAlive, onHang)
	if err != nil {
		return startQueueRefusal(driver, resuming, err)
	}
	p.startTicket = ticket
	return nil
}

// wallRefusal is what the wall between people's homes (persons_cover.go) would refuse of a
// confined child of spec started now, decided as the runner decides it at the launch
// (procRunner.command) but without counting the child: a grant above one home or above a root
// of homes (409), a root that children still running do not have covered (409), a home in a
// root this host cannot cover (502), every uncovered root under required confinement. A start
// asks it before it waits for its turn, so the wall refuses it at once; the runner decides
// again at the launch, with the child counted. Nil when the host confines nothing (the runner
// says so at the launch) or the launch has no confinement policy.
func (m *Module) wallRefusal(ctx context.Context, spec LaunchSpec) error {
	if spec.Confinement == nil || confine.Probe().Mode != confine.ModeLandlock {
		return nil
	}
	spec.PersonsRoots = m.persons
	policy := *spec.Confinement
	var roots []personsRootEntry
	for _, r := range personsRootsOf(spec) {
		roots = append(roots, r.snapshot()...)
	}
	_, uncovered, err := personsCover(spec, policy, roots)
	if err != nil {
		return err
	}
	if err := admitPersonsGrants(ctx, spec, policy); err != nil {
		return err
	}
	if above := grantsAboveRoots(spec, policy, roots); len(above) > 0 && !onePersonServer(ctx) {
		err := errGrantAboveRoots(above)
		logPersonsRefusal(spec, "sessions: a confined program was not started: its writable folder holds a root of people's homes",
			"program", childLabel(spec), "refusal", err.Error())
		return err
	}
	if len(uncovered) > 0 {
		strict, _ := sessionConfinementMode()
		if strict {
			return errUncoveredPersons(uncovered)
		}
		if u, inIt := homeInUncoveredRoot(spec, policy, uncovered); inIt && !onePersonServer(ctx) {
			logPersonsRefusal(spec, "sessions: a home was not used: this host cannot hide the people's homes in its root from other programs",
				"root", u.root, "cause", u.cause, "program", childLabel(spec))
			return errUncoverableRoot(u.root, u.cause)
		}
	}
	return nil
}

// startKeepAlive renews p's launch lease, as a start that waits for its turn does: a store
// that answers late keeps the wait (the next tick tries again); a lost claim ends it.
func (m *Module) startKeepAlive(tenant model.TenantID, runRef string, p *CreateRunParams) func(context.Context) error {
	lease := p.launchLease
	return func(ctx context.Context) error {
		if lease.SID == "" || lease.Holder == "" {
			return nil
		}
		renewed, err := m.Heartbeat(ctx, tenant, lease.SID, lease.Holder, lease.Fence, 0)
		if err != nil {
			if runtimeAuthorityLost(err) {
				return err
			}
			m.warnf("sessions: a queued start could not renew its lease; it is tried again", "run_ref", runRef, "err", redactErr(err))
			return nil
		}
		p.launchLease.ExpiresAt = renewed.ExpiresAt
		return nil
	}
}

// peekBusy reports whether a start of person for key would wait now.
func (a *startAdmission) peekBusy(person, key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.launching >= a.width || key != "" && a.active >= a.width && a.starting[person] > 0 || a.heldLocked(gateTokens(key)) ||
		slices.ContainsFunc(a.queue, func(w *startWaiter) bool { return w.person == person && !w.admitted && !w.gone })
}

// startPerson is whom a start is for in the queue's turns and places: its tenant and the
// session's launcher (startOwner, set by a resume from the run's row), else the person the
// launch was queued for, else the actor that asked.
func startPerson(tenant model.TenantID, p CreateRunParams) string {
	person := p.startOwner
	if person == "" && !p.queuedCredential.UserID.IsZero() {
		person = p.queuedCredential.UserID.String()
	}
	if person == "" {
		return queuePersonOf(tenant, p.Actor)
	}
	return tenant.String() + "\x00" + person
}

// queuePersonOf is the person of actor in tenant as the queue names one: the account of a person's
// actor, else the actor itself.
func queuePersonOf(tenant model.TenantID, actor string) string {
	person := actor
	if ref := auth.PersonRefFromActor(actor); ref.User != "" {
		person = ref.User
	}
	return tenant.String() + "\x00" + person
}

// startQueueRefusal is the answer of a start that left the queue without its turn; resuming
// says whether it was a resume.
func startQueueRefusal(driver string, resuming bool, err error) error {
	tool := toolDisplayName(driver)
	what := "start"
	if resuming {
		what = "resume"
	}
	switch {
	case errors.Is(err, errStartCanceled):
		return &startCanceledErr{&runErr{http.StatusConflict, "the session was stopped while its " + what + " waited for its turn; " + tool + " was not started"}}
	case errors.Is(err, errEngineStopping):
		return &engineStopErr{&runErr{http.StatusServiceUnavailable, "the server stopped while the session's " + what +
			" waited for its turn, so " + tool + " was not started; the server resumes the session when it starts again, as it resumes every session its stop ended"}}
	case errors.Is(err, errStartQueueFull):
		return &runErr{http.StatusServiceUnavailable, "the server was busy starting other sessions for 20 minutes, so " + tool + " was not started; start the session again"}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		if resuming {
			return worktreeRefusal("the resume request was canceled before the session could start: %v", err)
		}
		return createCancelled(err)
	case runtimeAuthorityLost(err):
		return &runErr{http.StatusConflict, "the session's " + what + " lost its claim while it waited for its turn; " + tool + " was not started; start the session again"}
	}
	return &runErr{http.StatusServiceUnavailable, "the session's " + what + " could not wait for its turn; " + tool + " was not started; start the session again"}
}

// engineStopErr is a queued start the engine's own graceful stop ended: the run ends
// stopped with engineStoppedReason, so the engine resumes it when it starts again, as it
// resumes a run its crash left behind.
type engineStopErr struct{ *runErr }

func (e *engineStopErr) Unwrap() error { return e.runErr }

// startCanceledErr is a queued start its run's stop canceled: the run ends stopped.
type startCanceledErr struct{ *runErr }

func (e *startCanceledErr) Unwrap() error { return e.runErr }

// launchEndOf is how a launch that did not start ends its run, and the reason the run keeps:
// stopped when a person's stop canceled it while it waited for its turn, stopped with
// engineStoppedReason when the engine's own stop ended that wait, failed otherwise.
func launchEndOf(stage string, lerr error) (event, state, detail string) {
	var canceled *startCanceledErr
	if errors.As(lerr, &canceled) {
		return "stopped", stateStopped, launchFailedErr(stage, lerr).msg
	}
	var engine *engineStopErr
	if errors.As(lerr, &engine) {
		return "stopped", stateStopped, engineStoppedReason
	}
	return "failed", stateFailed, launchFailedErr(stage, lerr).msg
}
