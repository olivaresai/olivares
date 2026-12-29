// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	// MaxAgentStatusRunes bounds an agent's self-reported one-line status.
	MaxAgentStatusRunes = 80
	// MaxAgentPhaseChars bounds the optional single-word phase label.
	MaxAgentPhaseChars = 24
	// AgentStatusMinInterval bounds status updates per session so a runaway loop
	// cannot flood the store or audit ledger.
	AgentStatusMinInterval = 2 * time.Second

	eventAgentStatus = "agent_status"

	colRunAgentStatusLine = "agent_status_line"
	colRunAgentPhase      = "agent_phase"
	colRunAgentStatusAt   = "agent_status_updated_at"
)

// RunAgentStatus is the additive status line and phase an active session reports
// about its own current work. It never alters the engine's derived session state.
type RunAgentStatus struct {
	RunRef     string `json:"run_ref"`
	StatusLine string `json:"status_line,omitempty"`
	Phase      string `json:"phase,omitempty"`
	UpdatedAt  string `json:"status_updated_at,omitempty"`
	EventSeq   int64  `json:"event_seq,omitempty"`
}

// NormalizeAgentStatus strips control and format characters from statusLine, collapses
// whitespace to single spaces, and validates the 80-rune status bound and 24-character
// single-word phase rule.
func NormalizeAgentStatus(statusLine, phase string) (string, string, error) {
	var b strings.Builder
	b.Grow(len(statusLine))
	for _, r := range statusLine {
		switch {
		case r == '\r' || r == '\n' || r == '\t' || unicode.IsSpace(r):
			b.WriteByte(' ')
		case unicode.IsControl(r) || unicode.In(r, unicode.Cf):
			continue
		default:
			b.WriteRune(r)
		}
	}
	cleanLine := strings.Join(strings.Fields(b.String()), " ")
	if cleanLine == "" {
		return "", "", &runErr{status: http.StatusBadRequest, msg: "status_line is required"}
	}
	if utf8.RuneCountInString(cleanLine) > MaxAgentStatusRunes {
		return "", "", &runErr{status: http.StatusBadRequest, msg: "status_line must be at most 80 characters"}
	}

	cleanPhase := strings.TrimSpace(phase)
	if cleanPhase != "" {
		if len(cleanPhase) > MaxAgentPhaseChars || !validAgentPhaseWord(cleanPhase) {
			return "", "", &runErr{status: http.StatusBadRequest, msg: "phase must be one word of at most 24 letters, digits, '-' or '_'"}
		}
	}
	return cleanLine, cleanPhase, nil
}

func validAgentPhaseWord(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '-' || c == '_'
		if !ok {
			return false
		}
	}
	return len(s) > 0
}

func errAgentStatusRateLimited() error {
	return &runErr{status: http.StatusTooManyRequests, msg: "status updates are limited to one every 2 seconds"}
}

type agentStatusSlot struct {
	lastAt time.Time
	dirty  bool
	gen    uint64
}

type agentStatusLimiter struct {
	mu    sync.Mutex
	slots map[*liveRun]agentStatusSlot
}

var globalAgentStatusGate = &agentStatusLimiter{
	slots: make(map[*liveRun]agentStatusSlot),
}

func (l *agentStatusLimiter) tryReserve(lr *liveRun, now time.Time) (agentStatusSlot, bool, uint64, bool) {
	if lr == nil {
		return agentStatusSlot{}, false, 0, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	prev, hadPrev := l.slots[lr]
	if !prev.lastAt.IsZero() {
		elapsed := now.Sub(prev.lastAt)
		if elapsed >= 0 && elapsed < AgentStatusMinInterval {
			return agentStatusSlot{}, false, 0, false
		}
	}
	next := agentStatusSlot{
		lastAt: now,
		dirty:  true,
		gen:    prev.gen + 1,
	}
	l.slots[lr] = next
	return prev, hadPrev, next.gen, true
}

func (l *agentStatusLimiter) rollback(lr *liveRun, prev agentStatusSlot, hadPrev bool, reservedGen uint64) {
	if lr == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, ok := l.slots[lr]
	if !ok || cur.gen != reservedGen {
		return
	}
	if !hadPrev {
		delete(l.slots, lr)
		return
	}
	l.slots[lr] = prev
}

func (l *agentStatusLimiter) peekDirty(lr *liveRun) (uint64, bool) {
	if lr == nil {
		return 0, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	slot, ok := l.slots[lr]
	if !ok || !slot.dirty {
		return 0, false
	}
	return slot.gen, true
}

func (l *agentStatusLimiter) markCleared(lr *liveRun, clearedGen uint64) {
	if lr == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, ok := l.slots[lr]
	if !ok || cur.gen != clearedGen {
		return
	}
	delete(l.slots, lr)
}

func (l *agentStatusLimiter) drop(lr *liveRun) {
	if lr == nil {
		return
	}
	l.mu.Lock()
	delete(l.slots, lr)
	l.mu.Unlock()
}

func (l *agentStatusLimiter) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.slots)
}

// SetRunAgentStatus records the calling session's own one-line status and optional
// phase, enforcing own-session credential binding, 1-per-2s rate limiting, and
// run-event audit persistence without touching the engine's session state.
func (m *Module) SetRunAgentStatus(ctx context.Context, tenant model.TenantID, session auth.Principal, statusLine, phase string) (RunAgentStatus, error) {
	if m == nil || m.Data == nil {
		return RunAgentStatus{}, &runErr{http.StatusServiceUnavailable, "session runtime unavailable"}
	}
	if tenant.IsZero() || session.SessionRunRef == "" || session.SessionIdentity == "" || session.SessionScope() != tenant {
		return RunAgentStatus{}, &runErr{status: http.StatusForbidden, msg: "only a running session's own credential may report its status"}
	}
	callCtx, endCall, err := m.BeginSessionCall(ctx, session)
	if err != nil {
		return RunAgentStatus{}, err
	}
	defer endCall()

	cleanLine, cleanPhase, err := NormalizeAgentStatus(statusLine, phase)
	if err != nil {
		return RunAgentStatus{}, err
	}

	runRef := session.SessionRunRef
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		return RunAgentStatus{}, auth.ErrUnauthenticated
	}

	now := m.now().UTC()
	prevSlot, hadPrev, reservedGen, allowed := globalAgentStatusGate.tryReserve(lr, now)
	if !allowed {
		return RunAgentStatus{}, errAgentStatusRateLimited()
	}

	updatedAt := model.NewTimestamp(now).String()
	detail := cleanLine
	if cleanPhase != "" {
		detail = cleanPhase + ": " + cleanLine
	}
	authCtx := api.EngineAuthority(callCtx)
	var seq int64
	err = m.Data.Mutate(authCtx, tenant, func(sc store.Scope) error {
		repo, rerr := sc.Ext(runKind)
		if rerr != nil {
			return rerr
		}
		rec, rerr := findRunRec(authCtx, repo, runRef)
		if rerr != nil {
			return rerr
		}
		if runEnded(rec) {
			return auth.ErrUnauthenticated
		}
		if rec.String(colRunClaimSID) != session.SessionIdentity || rec.Int(colClaimFence) != session.SessionFence {
			return &runErr{status: http.StatusForbidden, msg: "only a running session's own credential may report its status"}
		}
		if prevRaw := rec.String(colRunAgentStatusAt); prevRaw != "" {
			if prevTS, perr := parseAgentStatusTimestamp(prevRaw); perr == nil {
				if elapsed := now.Sub(prevTS); elapsed >= 0 && elapsed < AgentStatusMinInterval {
					return errAgentStatusRateLimited()
				}
			}
		}
		curState := rec.String(colState)
		var eerr error
		seq, eerr = appendRunEvent(authCtx, sc, runEventInput{
			runID:     model.ID(rec.String(model.ColID)),
			runRef:    runRef,
			event:     eventAgentStatus,
			fromState: curState,
			toState:   curState,
			detail:    detail,
			actor:     "session:" + session.SessionIdentity,
			actorKind: model.ActorAgent,
			at:        now,
		})
		if eerr != nil {
			return eerr
		}
		rec[colRunAgentStatusLine] = cleanLine
		if cleanPhase == "" {
			rec[colRunAgentPhase] = nil
		} else {
			rec[colRunAgentPhase] = cleanPhase
		}
		rec[colRunAgentStatusAt] = updatedAt
		rec[colLastEventSeq] = seq
		_, uerr := repo.Update(authCtx, rec)
		return uerr
	})
	if err != nil {
		globalAgentStatusGate.rollback(lr, prevSlot, hadPrev, reservedGen)
		return RunAgentStatus{}, err
	}
	return RunAgentStatus{
		RunRef:     runRef,
		StatusLine: cleanLine,
		Phase:      cleanPhase,
		UpdatedAt:  updatedAt,
		EventSeq:   seq,
	}, nil
}

func parseAgentStatusTimestamp(raw string) (time.Time, error) {
	if ts, err := model.ParseTimestamp(raw); err == nil {
		return ts.Time(), nil
	}
	return time.Parse(time.RFC3339Nano, raw)
}

// RunAgentStatusFromRecord extracts the active agent status from a run row. Ended
// runs report no live agent status even if a process exited abruptly.
func RunAgentStatusFromRecord(rec model.Record) RunAgentStatus {
	out := RunAgentStatus{RunRef: rec.String(colRunRef)}
	if runEnded(rec) {
		return out
	}
	line := rec.String(colRunAgentStatusLine)
	if line == "" {
		return out
	}
	out.StatusLine = line
	out.Phase = rec.String(colRunAgentPhase)
	out.UpdatedAt = rec.String(colRunAgentStatusAt)
	out.EventSeq = rec.Int(colLastEventSeq)
	return out
}

// clearRunAgentStatus clears any self-reported status line and phase when a turn
// finishes, interrupts, or stops, without altering the run's engine state. The
// in-memory dirty marker is cleared only after the database write succeeds so a
// transient store failure retries on the next turn end or stop.
func (m *Module) clearRunAgentStatus(ctx context.Context, lr *liveRun) {
	if m == nil || m.Data == nil || lr == nil {
		return
	}
	gen, dirty := globalAgentStatusGate.peekDirty(lr)
	if !dirty && !lr.hasStoredConversation {
		return
	}
	authCtx := api.EngineAuthority(ctx)
	rec, err := m.loadRun(authCtx, lr.tenant, lr.runRef)
	if err != nil {
		return
	}
	if rec.String(colRunAgentStatusLine) == "" && rec.String(colRunAgentPhase) == "" && rec.String(colRunAgentStatusAt) == "" {
		if dirty {
			globalAgentStatusGate.markCleared(lr, gen)
		}
		return
	}
	if err := m.mutateRun(authCtx, lr, func(rec model.Record) {
		rec[colRunAgentStatusLine] = nil
		rec[colRunAgentPhase] = nil
		rec[colRunAgentStatusAt] = nil
	}); err != nil {
		m.warnf("sessions: could not clear agent status at turn end", "run_ref", lr.runRef, "err", redactErr(err))
		return
	}
	if dirty {
		globalAgentStatusGate.markCleared(lr, gen)
	}
}

// dropRunAgentStatus unconditionally releases any per-process status limiter slot
// when a supervised process exits.
func (m *Module) dropRunAgentStatus(lr *liveRun) {
	globalAgentStatusGate.drop(lr)
}
