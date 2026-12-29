// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// partialInterval is the pace of the live preview of a reply, about 33 a second. Each one
// carries the block so far, so a long block goes at a slower pace: a millisecond for every
// partialBytesPerMilli bytes, which bounds the stream at about 1 MB/s.
const (
	partialInterval      = 30 * time.Millisecond
	partialBytesPerMilli = 1 << 10
)

// activityWriteInterval throttles last_activity_at writes: a busy session
// produces many frames, but the stored activity timestamp (which drives the
// derived idle state) is only persisted at most this often. The derived idle
// window is far larger, so throttled writes keep idle accurate without a DB write
// per frame.
const activityWriteInterval = 10 * time.Second

// abreVentanaDeReserva marks that the row's effects must WAIT. It is called BEFORE the
// bridge starts, never after: called after, frames arriving in between would be
// applied directly and the window would serve no purpose.
func (lr *liveRun) abreVentanaDeReserva() {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	lr.reservaAbierta = true
}

// difiereSiLaReservaSigueAbierta queues fn and returns true while the window is open.
// false means "apply it yourself", not "it was lost".
func (lr *liveRun) difiereSiLaReservaSigueAbierta(fn func()) bool {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if !lr.reservaAbierta {
		return false
	}
	lr.diferidos = append(lr.diferidos, fn)
	return true
}

// cierraVentanaYVuelca closes the window and applies what was deferred, IN ORDER.
//
// It is ALWAYS called after the reservation transition, committed or failed: left
// unflushed, the effects would stay queued for ever and `last_activity_at` would freeze
// at launch, so a live run would look idle.
func (lr *liveRun) cierraVentanaYVuelca() {
	lr.aplicaMu.Lock()
	defer lr.aplicaMu.Unlock()
	lr.mu.Lock()
	lr.reservaAbierta = false
	pendientes := lr.diferidos
	lr.diferidos = nil
	lr.mu.Unlock()
	for _, fn := range pendientes {
		fn()
	}
}

// bridge is the per-run I/O pump: it drains the process's output channel into the
// sequenced ring (the attach source of truth), offers each frame to the governed
// recorder (default no-op), and parses the minimal stream-json envelope to drive
// stored state (session id, activity). When the output channel closes (the
// process exited), it finalizes the run.
func (m *Module) bridge(lr *liveRun) {
	ctx := context.Background() // a fresh ctx: the per-run ctx governs the PROCESS, not these DB writes
	sequenceExhausted := false
	replayWithheld := false
	// Partial text is a replaceable snapshot, bounded like ordinary output.
	// Keep it local to this pump: no timer goroutine can publish after a final frame.
	// A delta goes out at once when none went out within the interval, and a burst of them
	// at most once an interval; a session that writes nothing wakes nothing.
	partial := newPartialText(lr.redact)
	var envelope claudePartial
	dirty := false
	pace := time.NewTimer(time.Hour)
	pace.Stop()
	defer pace.Stop()
	var paced <-chan time.Time
	publishPartial := func() {
		dirty = false
		m.publishClaudePartial(lr, envelope, partial.text())
		pace.Reset(max(partialInterval, time.Duration(partial.size()/partialBytesPerMilli)*time.Millisecond))
		paced = pace.C
	}
	output := lr.proc.Output()
	for {
		var frame OutputFrame
		select {
		case <-paced:
			paced = nil
			if dirty {
				publishPartial()
			}
			continue
		case f, ok := <-output:
			if !ok {
				goto drained
			}
			frame = f
		}
		at := m.now()
		lr.noteIdleActivity(at)
		if codex, ok := lr.session.(*codexSession); ok && frame.Stream == streamStdout {
			// An answer to the engine's own skills/list, well formed or not, goes
			// to its waiter only: its paths are for whoever may read /commands.
			if codex.takeCatalogResponse(lr.redact.apply(frame.Data)) {
				continue
			}
			frame.Data = codex.projectProfileModelResponse(frame.Data)
		}
		// Claude Code's question about a tool call is answered, never published
		// (claude_tool_hooks.go).
		if frame.Stream == streamStdout && m.takeClaudeHookFrame(lr, frame.Data) {
			continue
		}
		if frame.Stream == streamStdout {
			// The person's accepted ACP prompt, ahead of the child's next frame and
			// redacted like it; it is not the child's, so it skips onStdout.
			for _, prompt := range lr.acpEcho.before(frame.Data) {
				m.publishRuntimeOutput(lr, streamStdout, lr.redact.apply(prompt), at)
			}
		}
		// A tool's echo of a message with images is replaced by a compact frame
		// before anything else sees it (image_echo.go).
		if frame.Stream == streamStdout {
			if compact, handled := lr.imageEcho.replace(frame.Data); handled {
				if compact == nil {
					continue
				}
				frame.Data = compact
			}
		}
		// Claude Code's replay of a message says which input it is (streamjson.go).
		if frame.Stream == streamStdout && lr.session == nil {
			frame.Data = stampReplayInput(frame.Data)
		}
		// A stream event is read before the redactor: a value split across deltas is found
		// only over the whole block (partialText), never in one frame. It is not published.
		if frame.Stream == streamStdout && lr.transport == TransportStreamJSON &&
			(lr.driver == nil || lr.driver.Key() == providerDriverClaude) {
			var event claudePartial
			if json.Unmarshal(frame.Data, &event) == nil && event.Type == "stream_event" {
				// A thought is previewed like a reply: one snapshot of its block so far.
				delta := event.Event.Delta
				if event.Event.Type == "content_block_delta" && (delta.Type == "text_delta" || delta.Type == "thinking_delta") {
					if envelope.Parent != event.Parent || envelope.Event.Index != event.Event.Index || envelope.Event.Delta.Type != delta.Type {
						partial.reset()
						dirty = false
					}
					envelope = event
					if partial.write(delta.Text + delta.Thinking) {
						if dirty = true; paced == nil {
							publishPartial()
						}
					}
				} else if event.Event.Type == "content_block_start" || event.Event.Type == "message_start" {
					partial.reset()
					dirty = false
				}
				continue
			}
			partial.reset()
			dirty = false
		}
		// A session's vault secret values never leave it through its output: they
		// are withheld before the ring (the attach stream), the recorder and the
		// frame parser see the line (session_secret_values.go).
		frame.Data = lr.redact.apply(frame.Data)
		// Cursor CLI's one-time login link is withheld the same way.
		if lr.driver != nil && lr.driver.Key() == providerDriverCursor {
			frame.Data = withholdCursorLoginLink(frame.Data)
		}
		if frame.Stream == streamStdout && lr.session != nil {
			frame.Data = truncateOversizedBase64InACPUpdate(frame.Data)
		}
		// The tool's answer to the engine's own request for its commands is handed to
		// the waiter and goes no further (tool_commands.go).
		if frame.Stream == streamStdout && lr.takeCommandsResponse(frame.Data) {
			continue
		}
		// The stored conversation an ACP tool replays when it is resumed is not
		// published when this launch's redactor cannot withhold what it holds. The
		// driver still sees the frame: it classifies it as history.
		if frame.Stream == streamStdout && lr.withholdsReplay(frame.Data) {
			if !replayWithheld && m.publishRuntimeOutput(lr, streamStdout, replayWithheldNotice, at) != 0 {
				replayWithheld = true // not set when nothing was published: the next line says it
			}
			m.onStdout(ctx, lr, frame.Data, at)
			continue
		}
		// A driver takes its tool's own log lines from stderr (OpenCode's errors,):
		// what they say reaches the session as the driver's notice, not as raw output.
		if t, ok := lr.session.(stderrTaker); ok && frame.Stream == streamStderr && t.takeStderr(frame.Data) {
			continue
		}
		if frame.Stream == streamStdout {
			if enricher, ok := lr.session.(stdoutUsageEnricher); ok {
				frame.Data = enricher.enrichStdoutUsage(frame.Data)
			}
		}
		seq := m.publishRuntimeOutput(lr, frame.Stream, frame.Data, at)
		if seq == 0 {
			if !sequenceExhausted {
				sequenceExhausted = true
				lr.mu.Lock()
				lr.launchFailed = true
				lr.mu.Unlock()
				lr.stopDeadline()
				m.stopRuntimeCredentialHeartbeat(lr)
				// The existing asynchronous stop keeps this bridge draining and
				// withdraws both credentials even when Stop cannot confirm exit.
				m.terminateForRuntimeCredentialFailure(lr, "session output sequence range exhausted")
			}
			continue
		}
		if frame.Stream == streamStdout {
			m.onStdout(ctx, lr, frame.Data, at)
		}
	}
drained:
	lr.toolHooks.close()
	// The owned child is gone: fail every in-flight protocol waiter now, so a
	// handshake or a turn returns an error instead of hanging on a dead process.
	if err := m.endSessionCalls(lr, ""); err != nil {
		m.warnf("session tool call cancellation incomplete", "run_ref", lr.runRef)
	}
	m.closeDriverSession(lr)
	lr.signalTurnSettled()
	lr.outputMu.Lock()
	lr.outputClosed = true
	lr.ring.close()
	// Flush + seal this run's I/O evidence chain once its I/O has ended
	// (only when the run was flagged for recording). A failed seal makes the
	// terminal run failed even when the child exited cleanly or was stopped.
	if lr.recordIO {
		if err := m.rt.Recorder.Finalize(ctx, lr.tenant, lr.runRef); err != nil {
			m.failIOEvidence(lr, "session I/O evidence sealing failed")
		}
	}
	lr.outputMu.Unlock()
	// P1: the Wait error is RETAINED, not discarded. It is used only to classify the
	// observation; its text never reaches a stored field or the audit metadata.
	exit, waitErr := lr.proc.Wait()
	m.finalize(lr, exit, waitErr)
}

// replayingSession is a driver session whose tool replays its stored conversation
// as notifications before it answers the resume that asked for it (ACP's
// session/load and session/resume: acpSession).
type replayingSession interface{ replaying() bool }

// withholdsReplay reports whether a stdout line may be part of a replayed
// conversation that this launch must not publish. The launch's redactor holds the
// secrets' current values and the tokens of this launch only, so after a resume
// that follows a launch of a run given vault secrets, a repository credential, a managed
// credential or a registry token it cannot withhold what the replay quotes (a secret rotated or
// removed since, the earlier launch's read token): the same condition under which
// a stored conversation is not read (earlierLaunchValuesMayBeUnheld).
//
// From the request that asks for the replay until its answer has been read, the
// only line published is a well-formed response: a notification of any method may
// carry the history, and so may a line that is not JSON, so what cannot be shown
// to be a response is held back. The output after the answer is published as for
// any session. Not covered: what the tool writes to stderr, a response that
// itself holds history, and history sent after the answer.
func (lr *liveRun) withholdsReplay(data []byte) bool {
	if lr.redactsEveryEarlierValue {
		return false
	}
	session, ok := lr.session.(replayingSession)
	if !ok || !session.replaying() {
		return false
	}
	var f struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	// A response names a request (an id) and says how it ended (a result, which may
	// be null, or an error); a line that is only shaped like one is held.
	isResponse := json.Unmarshal(data, &f) == nil && f.Method == "" &&
		len(f.ID) > 0 && string(f.ID) != "null" && (len(f.Result) > 0 || len(f.Error) > 0)
	return !isResponse
}

// replayWithheldNotice is the one line a launch says in its stream when it holds
// a tool's replay back, so that an empty history is not mistaken for a lost one.
// It says what was held (what the tool sent while restoring), not that it was history.
var replayWithheldNotice = []byte(`{"type":"olivares_notice","code":"history_withheld",` +
	`"message":"Olivares held back what this tool sent while it restored the conversation, ` +
	`because an earlier launch of this session used a secret that agents use, a repository credential, a managed credential or a package registry token ` +
	`that this launch may not be able to withhold."}`)

// stderrTaker is a driver session that reads its tool's own log lines on stderr.
type stderrTaker interface {
	takeStderr(line []byte) bool
}

// onStdout drives stored state from a stream-json output line: it captures the
// resumable session id from the init message and tracks activity (throttled).
func (m *Module) onStdout(ctx context.Context, lr *liveRun, data []byte, at time.Time) {
	// turnEnded: this frame ended the tool's turn, so the first queued message may go
	// (run_queue.go) once the frame has been applied.
	turnEnded := false
	endedTurnKey := ""
	if lr.session != nil {
		// Correlation happens first and is never deferred. An owned RPC child is
		// blocked waiting for the answer to a request this process sent, and the
		// handshake that sent it runs BEFORE the reservation transition — so
		// queueing this behind the window would deadlock the launch against the very
		// window that exists to keep its writes out of the way. It is safe to run
		// here precisely because it touches NO row: it resolves an in-memory waiter
		// and dispatches a protocol reply, and every durable consequence still goes
		// through the deferral below. Only a frame that ended a turn then settles that
		// turn's row, after the correlation and with a bounded write (finishRunTurn):
		// no handshake or transaction waits on this reader.
		turn := lr.session.ActiveTurn()
		self, waiting := lr.driverAtRest()
		durableTurn := lr.durableTurn(false)
		lr.session.Deliver(OutputFrame{Stream: streamStdout, Data: data})
		if self.id = lr.session.ActiveTurn(); waiting && turn == "" && self.id != "" {
			// Off the bridge: an interrupt's answer arrives through this very loop.
			go m.admitSelfTurn(lr, self)
		}
		if turn != "" && lr.session.ActiveTurn() != turn {
			lr.setDriverTurnEnded(true)
			lr.forgetDurableTurn(durableTurn)
			m.finishRunTurn(lr, driverTurnOutcome(data), durableTurn, false)
			m.finishSessionCalls(lr, turn, 1)
			lr.signalTurnSettled()
			turnEnded = true
			endedTurnKey = string(durableTurn)
			if endedTurnKey == "" {
				endedTurnKey = turn
			}
		}
	} else if frame, ok := parseStreamJSON(data); ok && frame.isResult() {
		// The read result ends the turn for a refusal before its calls are canceled,
		// which can wait on their owners: no refusal may act on it meanwhile.
		lr.endCredentialRefusal()
		state := "completed"
		if frame.Subtype != "success" || bool(frame.IsError) {
			state = "failed"
		}
		lr.mu.Lock()
		if lr.turnInterrupted {
			state = "interrupted"
		}
		lr.mu.Unlock()
		// One result ends every input the tool read since the last one, each with this
		// outcome: their rows and the pending count settle together.
		inputs, durableTurns, key := lr.endClaudeTurns()
		for _, durableTurn := range durableTurns {
			m.finishRunTurn(lr, state, durableTurn, false)
		}
		m.finishSessionCalls(lr, "", inputs)
		turnEnded = true
		endedTurnKey = key
	} else if ok && frame.refusedCredential() {
		if turn, first := lr.beginCredentialRefusal(); first {
			// Off the bridge: the interrupt's answer arrives through this very loop.
			go m.stopTurnOnRefusedCredential(lr, frame.ErrorStatus, turn)
		}
	} else if ok && frame.Type == "assistant" {
		if turn, byItself := lr.noteClaudeOutput(); byItself {
			go m.admitSelfTurn(lr, turn) // off the bridge, as above
		}
		if lr.toolHooksUnproven(data) {
			m.terminateForRuntimeCredentialFailure(lr, claudeToolHooksUnproven())
		}
	} else if ok && frame.inputReplay() {
		lr.noteClaudeInputRead()
	}
	// Claude Code says when its commands, skills or agents changed: the catalog the
	// engine holds is then out of date (tool_commands.go).
	if lr.session == nil && bytes.Contains(data, []byte(`"commands_changed"`)) {
		if frame, ok := parseStreamJSON(data); ok && frame.isCommandsChanged() {
			lr.commands.dirty.Store(true)
		}
	}
	aplicar := func() {
		if lr.session != nil {
			// A driver run's conversation is nominated by the CORRELATED ROOT RESPONSE
			// and by nothing else, so no frame captures an id here. What a later frame
			// is good for is the idempotent RETRY of a capture whose store write did
			// not confirm: without it a run whose alias transaction lost a race would
			// keep an id the plane knows and the database does not.
			if m.retryDriverCapture(ctx, lr, at) {
				return
			}
			m.touchActivity(ctx, lr, at)
			return
		}
		// A turn the account's limit refused, or the success that lifts the fact
		// (runtime_limit.go). Read on its own, so it cannot cost the frame its other uses.
		m.observeStreamLimit(ctx, lr, data)
		if sj, ok := parseStreamJSON(data); ok {
			// The tool's own mode, from the init frame and from the status frame it
			// sends when the mode changes (runtime_tool_mode.go).
			m.recordToolMode(ctx, lr, sj.toolMode())
			if sj.isInit() {
				m.captureSessionID(ctx, lr, sj.SessionID, at)
				return
			}
			// What the turn COST, credited from the frame that reports it
			// (runtime_usage.go). It advances last_activity_at in its own row write, so
			// a credited frame does not also need touchActivity — and a frame that
			// carries no metering falls through to the ordinary activity path.
			if sj.Type == "assistant" {
				lr.noteInflightUsage(data)
			}
			if sj.isResult() {
				credited := m.recordTurnUsage(ctx, lr, data, at)
				lr.endInflightUsage()
				if credited {
					return
				}
			}
		}
		m.touchActivity(ctx, lr, at)
	}
	if turnEnded {
		// After the frame's own writes, so a limit it recorded holds the queue.
		applied := aplicar
		aplicar = func() {
			applied()
			m.queueTurnEnded(lr)
			m.agentTurnEnded(lr, endedTurnKey)
		}
	}
	// Only this is deferred. The ring and the recorder have already run above, in the
	// same turn of the loop: the deferral takes out of the way EXACTLY the writes that
	// collide with the reservation's CAS and nothing else. The bridge-side mutations
	// are all reached by this dispatch, so deferring here covers all of them.
	if lr.difiereSiLaReservaSigueAbierta(aplicar) {
		return
	}
	// The window is closed: apply directly, under the SAME mutex as the flush, so a
	// frame arriving just as it closes cannot overtake what was queued.
	lr.aplicaMu.Lock()
	defer lr.aplicaMu.Unlock()
	aplicar()
}

// captureSessionID records the Claude session id (once) so the session can be
// resumed, and advances activity. Best-effort with one conflict retry.
func (m *Module) captureSessionID(ctx context.Context, lr *liveRun, sessionID string, at time.Time) {
	if lr.profile != nil {
		// A PROFILED run binds its provider id under the profile scope, inside one
		// transaction with the run row, and is marked captured only after that commit.
		m.captureProfiledSessionID(ctx, lr, sessionID, at)
		return
	}
	lr.mu.Lock()
	if lr.sessionIDCaptured {
		lr.mu.Unlock()
		m.touchActivity(ctx, lr, at)
		return
	}
	lr.sessionIDCaptured = true
	lr.lastActivityWrite = at
	lr.mu.Unlock()
	m.mutateRunBest(ctx, lr, func(rec model.Record) {
		if rec.String(colClaudeSessionID) == "" {
			rec[colClaudeSessionID] = sessionID
		}
		rec[colLastActivityAt] = model.NewTimestamp(at).String()
	})
	m.bindProviderSession(ctx, lr, sessionID)
	m.renewLaunchClaim(ctx, lr)
}

// bindProviderSession attaches the PROVIDER's session id to the same canonical
// identity the launch already minted for its own run reference (an operated run
// promotes to canonical identity, and its claude_session_id resolves to that same
// sid). Without this the plane would hold two identities for one
// session — one keyed on the reference Olivares issued, one on the id Claude
// issued — and telemetry arriving under the provider's id would resolve to a
// different session than the one admission governs.
//
// An id already bound to ANOTHER sid is recorded and not forced: that is an
// identity discrepancy worth denouncing, not a reason to kill a running session.
func (m *Module) bindProviderSession(ctx context.Context, lr *liveRun, sessionID string) {
	if sessionID == "" || lr.claim.SID == "" {
		return
	}
	// A bridge from a fenced-out process must not attach aliases after a
	// successor incarnation has taken over this durable run.
	if err := m.assertRuntimeIncarnation(ctx, lr.tenant, lr.runRef, lr.launchID); err != nil {
		return
	}
	err := m.BindAlias(ctx, lr.tenant, lr.claim.SID, SessionBinding{
		Provider: "claude", ExternalID: sessionID, At: m.now(),
	})
	if err != nil && !errors.Is(err, ErrAliasBound) {
		m.warnf("sessions: could not bind the provider session id to the canonical session",
			"run_ref", lr.runRef, "err", redactErr(err))
		return
	}
	if errors.Is(err, ErrAliasBound) {
		m.warnf("sessions: the provider session id already resolves to a DIFFERENT canonical session",
			"run_ref", lr.runRef, "err", redactErr(err))
	}
}

// renewLaunchClaim keeps the launch's lease alive while the process is alive.
//
// Without it the admission plane would lapse after five minutes: the TTL
// (claim.go defaultLeaseTTL) would lapse mid-session with the child still running,
// the fence stamped on the run row would stop matching, and the session would drift
// into being freely takeable while it was still being driven. Liveness is asserted
// by renewal, never assumed. All claimed launches run an independent timer so a
// silent process cannot outlive its Claim. Output also renews on the same throttle
// as activity writes.
//
// Best-effort and quiet on the ordinary loss: a lease this fails to renew lapses,
// and the next governed write refuses. That refusal is the control working, not an
// error to escalate here.
//
// The output-driven call remains useful as a prompt legacy heartbeat. With the
// communication credentials it converges on renewDualRuntimeCredentials, whose in-flight guard coalesces it with
// the timer rather than issuing a heartbeat per frame.
func (m *Module) renewLaunchClaim(ctx context.Context, lr *liveRun) {
	if lr.claim.SID == "" || lr.claim.Holder == "" {
		return
	}
	// A finalized run's process is gone and finalize gave its claim back: nothing is left
	// to keep alive. A refused start flushes its queued effects (the conversation it
	// captured) after that release, and renewing then only logged «lease lost» for a
	// lease the engine itself had just released.
	lr.mu.Lock()
	gone := lr.finalized
	lr.mu.Unlock()
	if gone {
		return
	}
	if m.rt.CommunicationCredentialsEnabled {
		m.renewDualRuntimeCredentials(ctx, lr)
		return
	}
	lease, err := m.Heartbeat(ctx, lr.tenant, lr.claim.SID, lr.claim.Holder, lr.claim.Fence, 0)
	if err != nil {
		m.warnf("sessions: could not renew the launch claim", "run_ref", lr.runRef, "err", redactErr(err))
		// The lease lapses unless a renewal lands first: the timer tries again soon, and
		// the authority check ends the session once it has lapsed.
		lr.mu.Lock()
		lr.renewSoon = true
		lr.mu.Unlock()
		return
	}
	m.leaseRenewed(lr, lease)
	// Extend the SAME exact-SID bearer only after Claim liveness committed. A
	// failed Claim heartbeat must never keep API authority alive independently.
	if m.rt.WorkSessionCreds == nil {
		return
	}
	lr.mu.Lock()
	id, notAfter := lr.workCredentialID, lr.workCredentialNotAfter
	if id.IsZero() || lr.runtimeCredentialsRenewing || notAfter.Sub(m.now()) > workSessionCredentialRenewWindow {
		lr.mu.Unlock()
		return
	}
	lr.runtimeCredentialsRenewing = true
	lr.mu.Unlock()

	renewedUntil, err := m.rt.WorkSessionCreds.Renew(context.WithoutCancel(ctx), id, WorkSessionCredentialRequest{
		Tenant: lr.tenant, SessionRef: lr.claim.SID, RunRef: lr.runRef,
		AgentRef: lr.agentRef, ClaimFence: lr.claim.Fence,
	})
	lr.mu.Lock()
	lr.runtimeCredentialsRenewing = false
	if err == nil && renewedUntil.After(m.now()) && renewedUntil.After(lr.workCredentialNotAfter) {
		lr.workCredentialNotAfter = renewedUntil
	}
	lr.mu.Unlock()
	if err != nil {
		m.warnf("sessions: could not renew work-session credential", "run_ref", lr.runRef)
	} else if !renewedUntil.After(m.now()) {
		m.warnf("sessions: work-session credential source returned an expired renewal", "run_ref", lr.runRef)
	}
}

// Renew only near expiry. The core issuer's fixed lifetime is 30 minutes; a
// ten-minute window gives two thirds of the lifetime without auth writes while
// preserving ample retry time if the store has a transient fault.
const workSessionCredentialRenewWindow = 10 * time.Minute

// touchActivity advances last_activity_at, throttled to activityWriteInterval so
// a busy session does not write per frame. The derived idle state reads this.
func (m *Module) touchActivity(ctx context.Context, lr *liveRun, at time.Time) {
	lr.mu.Lock()
	if !lr.lastActivityWrite.IsZero() && at.Sub(lr.lastActivityWrite) < activityWriteInterval {
		lr.mu.Unlock()
		return
	}
	lr.lastActivityWrite = at
	captured := lr.sessionIDCaptured
	lr.mu.Unlock()
	if lr.profile != nil {
		// The run and its managed row share the same current authority transaction.
		if captured {
			m.touchManagedLive(ctx, lr, at)
		}
	} else {
		m.mutateRunBest(ctx, lr, func(rec model.Record) {
			rec[colLastActivityAt] = model.NewTimestamp(at).String()
		})
	}
	// The session is demonstrably alive, so its lease is renewed on the same
	// throttle. The fence does NOT move on a renewal (claim.go Claim/Heartbeat), so a
	// long session keeps one identity and one token from start to finish.
	m.renewLaunchClaim(ctx, lr)
}

// stoppedBy is the reason of a stop a person asked for: by whom, as far as the run
// records its launcher.
func (m *Module) stoppedBy(ctx context.Context, lr *liveRun, actor string) string {
	rec, err := m.loadRun(ctx, lr.tenant, lr.runRef)
	launcher := ""
	if err == nil {
		launcher = rec.String(colRunLauncherUserID)
	}
	return stopReasonOf(launcher, actor)
}

// stopReasonOf is stoppedBy's reason for a run whose launcher's account is launcher.
func stopReasonOf(launcher, actor string) string {
	switch {
	case launcher == "" || actor == "":
		return "stopped on request"
	case actor == "user:"+launcher:
		return "stopped by the person who started it"
	}
	return "stopped by another person"
}

// endUnrecordedDetail is the reason of a session whose end the database did not take when it ended
// (finalize), unless the engine ended it by itself (ownStop). It is not the engine's own reason
// (endedByTheEngine): what ended the session may have been a stop, so a person resumes it.
const endUnrecordedDetail = "the session ended while the server could not write to its database; resume the session to continue"

// ended reports whether this handle is of launch and everything after its process's end is done.
func (lr *liveRun) ended(launch model.ID) bool {
	if launch.IsZero() || lr.launchID != launch {
		return false
	}
	select {
	case <-lr.finalizedCh:
		return true
	default:
		return false
	}
}

// finalize records the terminal transition exactly once when the process exits.
// A process killed by an operator stop (SIGTERM → non-zero exit) is recorded as
// STOPPED (intentional), not FAILED — the stopRequested flag distinguishes them.
func (m *Module) finalize(lr *liveRun, exit int, waitErr error) {
	defer m.dropRunAgentStatus(lr)
	if m.endAbandoned(lr, waitErr) {
		return
	}
	endedAt := m.now()
	byTheEngine := m.engineEnded(lr, exit)
	if byTheEngine {
		m.cutDroppedApprovals(context.Background(), lr, endedAt)
	}
	lr.mu.Lock()
	if lr.finalized {
		lr.mu.Unlock()
		return
	}
	if byTheEngine {
		lr.markEngineStop()
	}
	lr.finalized = true
	lr.processReaped = childWasReaped(waitErr)
	processReaped := lr.processReaped
	requested := lr.stopRequested
	stopActor := lr.stopActor
	requestedReason := lr.stopReason
	ioEvidenceFailure := lr.ioEvidenceFailure
	accessStopCause := lr.accessStopCause
	revoked := lr.revoked
	launchFailed := lr.launchFailed
	launchErr, failureDetail := lr.launchErr, lr.failureDetail
	// The engine started it again after a restart and nothing was sent to it since.
	restartUnused := lr.restartResume && !lr.driverInputStarted && lr.claudePendingTurns == 0 && lr.claudeTurnsEnded == 0
	lr.mu.Unlock()
	// The process is gone, so the template's duration ceiling has nothing left to
	// end. Released here rather than at the timer's own expiry so a session that exits
	// early leaves no armed timer holding its handle.
	lr.stopDeadline()
	m.stopRuntimeCredentialHeartbeat(lr)
	// The tool has stopped writing its own files: what this launch handed the session in
	// hand is masked out of them before anything else can read or resume them.
	m.maskLaunchToolFiles(lr)
	// A session that keeps no turns: its window closes with the folder as it left it.
	m.closeShipWindow(lr)
	// Masked, the home is the other sessions' again.
	lr.homeHold.release()

	state, event := stateStopped, "stopped"
	if ioEvidenceFailure != "" || launchFailed || (!requested && exit != 0) {
		state, event = stateFailed, "failed"
	}
	if ioEvidenceFailure != "" {
		requestedReason = ioEvidenceFailure
	}
	ctx := context.Background()
	// Give the claim back BEFORE publishing the terminal state, not after.
	//
	// Publishing `stopped` first would make the run resumable IMMEDIATELY, and a
	// resume by the same actor RENEWS the claim without moving the fence (a renewal is
	// not a new identity). The late release would then still match holder and fence —
	// because those name the actor, not this process — and revoke the successor's
	// authority. There
	// is no lock to close that window with: stopRun holds the per-run lock while it
	// waits on this very finalize, so taking it here would deadlock.
	//
	// Releasing first has no such window: while the row is still non-terminal nobody
	// can resume it, so nobody can be holding a claim for this session that this
	// release could take away.
	unrecorded := m.assertRuntimeIncarnation(
		ctx, lr.tenant, lr.runRef, lr.launchID,
	)
	currentIncarnation := unrecorded == nil
	if currentIncarnation {
		// Turns still open here got no result: a process that ends on its own leaves
		// them failed; a requested stop leaves them interrupted, an engine stop cut.
		turnState := "failed"
		if requested {
			turnState = "interrupted"
		}
		if stoppedByTheEngine(requestedReason) {
			turnState = "cut"
		}
		m.finishRunTurn(lr, turnState, "", true)
		m.releaseLaunchClaim(ctx, lr.tenant, lr.claim)
	}
	// The bearer is useful only while this exact supervised process is live.
	// Revoke before publishing the terminal run state; expiry remains the durable
	// backstop if auth storage is temporarily unavailable.
	if err := m.revokeLiveRuntimeCredentials(ctx, lr); err != nil {
		m.warnf("sessions: process-exit runtime credential revocation incomplete",
			"run_ref", lr.runRef)
	}
	// Wait has observed this exact supervised process die. Revoke only work
	// authority still tied to its canonical SID/run generation before making the
	// runtime row terminal and therefore resumable. The callback is synchronous
	// but best-effort: its WorkLease TTL/reaper is the durable recovery path when
	// the store is unavailable. Do not take the per-run operation lock here;
	// stopRun holds it while waiting on finalizedCh.
	deathReason := "runtime_exit"
	if requested {
		deathReason = "runtime_stop"
		if requestedReason != "" {
			deathReason = requestedReason
		}
	} else if exit != 0 {
		deathReason = "runtime_failure"
	}
	if currentIncarnation && lr.claim.SID != "" {
		if err := m.OwnerDied(ctx, lr.tenant, lr.claim.SID, lr.runRef, deathReason); err != nil {
			m.warnf("sessions: could not settle work owner death",
				"run_ref", lr.runRef, "err", redactErr(err))
		}
	}
	if currentIncarnation {
		// The settle's error is handled like every other m.transition caller's: a guard
		// refusal or a real failure would otherwise leave the row unsettled unnoticed.
		// Wait may report incomplete output after collecting the child. Retain
		// that failure without turning confirmed reaping into an unknown process.
		// An unconfirmed collection remains the stronger classification.
		observation := obsProcessExitObserved
		if !processReaped {
			observation = obsProcessWaitUnverified
		}
		detail := "exit " + strconv.Itoa(exit)
		if requestedReason != "" {
			detail = requestedReason
		} else if requested {
			// A stop a person asked for ends the tool with a signal's exit code; the
			// reason is the stop, never that code, which reads as a crash.
			detail = m.stoppedBy(ctx, lr, stopActor)
		}
		if failureDetail != "" {
			// A start that ended before the tool ran says why, as the synchronous start's refusal does.
			detail = failureDetail
		}
		if errors.Is(waitErr, ErrRemoteNodeUnavailable) {
			if rec, err := m.loadRun(ctx, lr.tenant, lr.runRef); err == nil && rec.String(colRunOn) != "" {
				detail = "node " + rec.String(colRunOn) + " unavailable"
			} else {
				detail = "remote node unavailable"
			}
		}
		if !requested && exit != 0 {
			if cause := exitCause(lr.ring); cause != "" {
				driver := providerDriverClaude // the historical frame-driven path
				if lr.driver != nil {
					driver = lr.driver.Key()
				}
				detail += ": " + productCause(driver, cause)
			}
		}
		if outputWasIncomplete(lr.proc, waitErr) {
			detail += "; output incomplete"
		}
		if restartUnused && state == stateFailed && ioEvidenceFailure == "" {
			detail = joinDetail(detail, engineResumeFailedDetail)
		}
		if !requested && exit != 0 {
			m.warnf("sessions: the session's tool exited on its own",
				"run_ref", lr.runRef, "exit", exit, "reason", detail)
		}
		settled, err := m.transition(ctx, lr.tenant, lr.runRef, transitionInput{
			event: event, toState: state,
			detail: detail, guard: guardRuntimeLaunch(lr.launchID),
			terminalObservation: observation,
			accessStopCause:     accessStopCause,
			mutate: func(rec model.Record) {
				exitCode := int64(exit)
				if launchFailed && requestedReason == "launch_error" {
					// The launch failed before the tool program ran (for example a confinement
					// helper exiting 126 during waitReady); record -1 rather than the helper's
					// exit status, matching the proc==nil failure path.
					exitCode = -1
				}
				rec[colExitCode] = exitCode
				rec[colStoppedAt] = model.NewTimestamp(m.now()).String()
				rec[colPID] = nil
				rec[colRuntimeLaunchID] = nil
				if launchFailed {
					rec[colRunResumeApprovalRef] = nil
					rec[colRunPendingSwitch] = nil
				}
				rec[colRunAgentStatusLine] = nil
				rec[colRunAgentPhase] = nil
				rec[colRunAgentStatusAt] = nil
				if lr.setupProcess && worktreeSetupCleanupUnconfirmed(lr.proc, exit) {
					rec[colRunSetupCleanupFailed] = true
				}
				markWorktreeSetupCleanupFailure(rec, launchErr)
			},
		})
		if runtimeSettleWarrantsWarning(err) {
			m.warnf("sessions: could not settle the runtime row after the process died",
				"run_ref", lr.runRef, "err", redactErr(err))
		}
		unrecorded = err
		if launchFailed {
			m.forgetPendingResumeIntent(lr.tenant, lr.runRef)
		}
		if err == nil {
			m.agentRunSettled(lr.tenant, settled, requested, requestedReason, revoked)
			m.notifyScheduledRunSettled(ctx, lr.tenant, settled)
		}
		// Only the launcher's own stop needs no message. Policies and other
		// operators can end a session while its launcher is away.
		// The engine's own stop is no news: the session continues at the next start.
		if err == nil && !stoppedByTheEngine(requestedReason) && stopActor != "user:"+settled.String(colRunLauncherUserID) {
			kind := pushFinished
			if state == stateFailed {
				kind = pushFailed
			}
			m.pushAttention(lr.tenant, settled, kind)
		}
		// Told whether or not the row settled: the process and its credentials are gone.
		m.tellRevoked(lr, revoked)
	}
	// The run's GenAI invoke_agent span covers the process lifetime; it ends
	// here, with the run, and its bearer link goes with it so no later model
	// call parents on an ended span (runtime_trace.go). Nil-safe for the
	// launch-error liveRun, which never started one.
	lr.agentSpan.End()
	m.unlinkTrace(lr)
	if m.rt != nil && m.rt.OnRunEnded != nil {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		m.rt.OnRunEnded(cleanupCtx, lr.tenant, lr.runRef)
		cancelCleanup()
	}
	if m.Data != nil && runtimeSettleWarrantsWarning(unrecorded) {
		// The database did not take the end, for example because it was away. Its row would go on
		// saying that the session runs, and nobody could resume it. Before finalizedCh closes:
		// whoever waits for the end (a failed start, a stop, Module.Stop) then finds the deferred
		// settlement in place and nothing of finalize still reading the store.
		m.deferSettlement(deferredSettlement{tenant: lr.tenant, runRef: lr.runRef, ended: lr})
	}
	lr.cancel()
	close(lr.finalizedCh)
	// The handle stays in the registry with its CLOSED ring so a late attach can
	// replay the buffered tail. reapClosed expires that tail only after confirmed
	// collection; an unverified wait retains custody for stop/shutdown to report.
	go m.reapClosed(lr)
}

// mutateRunBest applies a best-effort field update to a run row (used by the
// bridge for activity/session-id capture), retrying once on a concurrency
// conflict and otherwise ignoring the error (the next frame retries).
func (m *Module) mutateRunBest(ctx context.Context, lr *liveRun, fn func(rec model.Record)) {
	_ = m.mutateRun(ctx, lr, fn)
}

// mutateRun is mutateRunBest for a caller whose next step depends on the write
// having committed.
func (m *Module) mutateRun(ctx context.Context, lr *liveRun, fn func(rec model.Record)) error {
	if lr == nil {
		return nil
	}
	attempt := func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err := findRunRec(ctx, repo, lr.runRef)
		if err != nil {
			return err
		}
		if err := guardRuntimeLaunch(lr.launchID)(rec); err != nil {
			return err
		}
		antes := rec.String(colLastActivityAt)
		fn(rec)
		conservaElSelloMasNuevo(rec, antes)
		_, err = repo.Update(ctx, rec)
		return err
	}
	err := m.Data.Mutate(ctx, lr.tenant, attempt)
	if errors.Is(err, store.ErrConflict) {
		err = m.Data.Mutate(ctx, lr.tenant, attempt)
	}
	return err
}

// conservaElSelloMasNuevo applies max(old, new) to last_activity_at.
//
// A frame's stamp is taken when it is RECEIVED, not when it is written. Once an
// effect is DEFERRED during the reservation window, another write fits between the
// two instants: the reservation transition sets a newer stamp and the deferred flush
// would overwrite it with the older one, so last_activity_at would go BACKWARDS and
// the run would look idle too early.
//
// max and not an ordered flush: ordering would need the bridge and the reservation
// goroutines to coordinate, while max is local and correct under ANY flush order.
//
// When either stamp is unreadable nothing is guessed: what the caller wrote stays.
// Inventing an order between two stamps that cannot be compared would be worse.
func conservaElSelloMasNuevo(rec model.Record, antes string) {
	if antes == "" {
		return
	}
	nuevo := rec.String(colLastActivityAt)
	if nuevo == "" {
		rec[colLastActivityAt] = antes
		return
	}
	tAntes, errA := model.ParseTimestamp(antes)
	tNuevo, errN := model.ParseTimestamp(nuevo)
	if errA != nil || errN != nil {
		return
	}
	if tNuevo.Before(tAntes) {
		rec[colLastActivityAt] = antes
	}
}

// runtimeSettleWarrantsWarning decides whether a failed settle of the runtime row after
// process death is worth a line in the log.
//
// Staying quiet is the hard half. guardRuntimeLaunch refuses with conflictErr when a
// newer incarnation already won the row, and that is legitimate and ordinary:
// assertRuntimeIncarnation filters the common case outside the transaction, and the
// guard closes the window between that check and the commit. A bare warning would
// turn that supersession into noise, and a warning that always fires ends up
// silenced, real failures included.
//
// errors.Is(err, store.ErrConflict) alone is not enough: conflictErr returns a
// *runErr that neither wraps the store sentinel nor implements Is. Both forms are
// checked, because both mean "another writer was first" and the module produces both.
func runtimeSettleWarrantsWarning(err error) bool {
	if err == nil {
		return false
	}
	return !isRunConflict(err) && !errors.Is(err, store.ErrConflict)
}

func outputWasIncomplete(proc Process, waitErr error) bool {
	if errors.Is(waitErr, ErrOutputAbandoned) {
		return true
	}
	if reporter, ok := proc.(outputCompletionReporter); ok {
		return reporter.OutputIncomplete()
	}
	return false
}

// publishClaudePartial publishes the live preview of the block envelope names. The line is
// redacted once more as every other output line is; one that breaks is not sent.
func (m *Module) publishClaudePartial(lr *liveRun, envelope claudePartial, text string) {
	if text == "" {
		return
	}
	if envelope.Event.Delta.Type == "thinking_delta" {
		envelope.Event.Delta.Thinking, envelope.Event.Delta.Text = text, ""
	} else {
		envelope.Event.Delta.Text, envelope.Event.Delta.Thinking = text, ""
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return
	}
	if data = lr.redact.apply(data); json.Valid(data) {
		lr.ring.publishDelta(data, m.now())
	}
}

// claudePartial retains the routing of a text block, including subagent replies.
type claudePartial struct {
	Type   string `json:"type"`
	Parent string `json:"parent_tool_use_id,omitempty"`
	Event  struct {
		Type  string `json:"type"`
		Index int    `json:"index"`
		Delta struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking,omitempty"`
		} `json:"delta"`
	} `json:"event"`
}
