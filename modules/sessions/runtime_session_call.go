// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A call belongs to one live launch and turn. Its owner closes done only after
// the same-call approval adapter has withdrawn any abandoned request.
type runtimeSessionCall struct {
	cancel context.CancelFunc
	done   chan struct{}
	turn   string
}

// BeginSessionCall binds a session tool call before it can request approval or
// dispatch. Lifecycle cancellation ends the call even if its HTTP client stays
// connected. Governance still owns the approval and exact-requester withdrawal.
func (m *Module) BeginSessionCall(ctx context.Context, principal auth.Principal) (context.Context, func(), error) {
	companion, err := m.RuntimeCompanion(ctx, principal.SessionScope(), principal)
	if err != nil {
		return nil, nil, err
	}
	lr, ok := m.rt.getLive(principal.SessionScope(), principal.SessionRunRef)
	if !ok {
		return nil, nil, auth.ErrUnauthenticated
	}
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if lr.launchID != companion.LaunchID || lr.finalized || lr.stopRequested || lr.launchFailed || lr.sessionCallsEnded || ctx.Err() != nil || companion.Context.Err() != nil {
		return nil, nil, auth.ErrUnauthenticated
	}
	turn := ""
	if lr.session != nil {
		turn = lr.session.ActiveTurn()
		if turn == "" {
			return nil, nil, auth.ErrUnauthenticated
		}
	}
	if lr.session == nil && lr.claudeTurnDone == nil {
		lr.claudeTurnDone = make(chan struct{})
		lr.claudePendingTurns = 1 // An initial provider turn observed through its call.
	}
	callCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(companion.Context, cancel)
	call := &runtimeSessionCall{cancel: cancel, done: make(chan struct{}), turn: turn}
	lr.sessionCalls = append(lr.sessionCalls, call)
	var once sync.Once
	return callCtx, func() {
		once.Do(func() {
			cancel()
			stop()
			lr.mu.Lock()
			lr.sessionCalls = slices.DeleteFunc(lr.sessionCalls, func(c *runtimeSessionCall) bool { return c == call })
			close(call.done)
			lr.mu.Unlock()
		})
	}, nil
}

// Claude's interrupt acknowledgement can precede its old result. Do not write
// a successor input into that gap: otherwise the late result could cancel the
// successor's calls. This waits on the owned output pump, not a second queue.
func (lr *liveRun) beginSessionTurn(ctx context.Context) error {
	lr.mu.Lock()
	previous, ended := lr.claudeTurnDone, lr.sessionCallsEnded
	lr.mu.Unlock()
	if ended && previous != nil {
		waitCtx, cancel := context.WithTimeout(ctx, claudeInterruptWait)
		defer cancel()
		select {
		case <-previous:
		case <-waitCtx.Done():
			return &runErr{http.StatusGatewayTimeout, "the previous session turn has not finished; input was not sent"}
		}
	}
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if lr.finalized || lr.stopRequested || lr.launchFailed {
		return conflictErr("the session has ended; input was not sent")
	}
	lr.sessionCallsEnded = false
	if lr.session == nil {
		lr.inputAcceptedLocked()
		lr.claudePendingTurns++
		if lr.claudeTurnDone == nil {
			lr.claudeTurnDone = make(chan struct{})
		}
	}
	return nil
}

// With no provider turn id (Claude, interrupt or stop), close admission until
// the next authorized user input. Driver completions cancel only their own id,
// so a concurrently starting successor turn cannot lose its calls.
func (m *Module) endSessionCalls(lr *liveRun, turn string) error {
	return m.endSessionCallsContext(context.Background(), lr, turn)
}

func (m *Module) endSessionCallsContext(ctx context.Context, lr *liveRun, turn string) error {
	return m.cancelSessionCallsContext(ctx, lr, turn, true)
}

func (m *Module) cancelSessionCalls(lr *liveRun, turn string, closeAdmission bool) error {
	return m.cancelSessionCallsContext(context.Background(), lr, turn, closeAdmission)
}

func (m *Module) cancelSessionCallsContext(ctx context.Context, lr *liveRun, turn string, closeAdmission bool) error {
	lr.mu.Lock()
	if closeAdmission {
		lr.sessionCallsEnded = true
	}
	calls := slices.Clone(lr.sessionCalls)
	lr.mu.Unlock()
	err := cancelCallsContext(ctx, calls, turn)
	m.clearRunAgentStatus(ctx, lr)
	return err
}

// cancelCalls cancels the calls of turn ("" for all of them) and waits for their
// owners to close them.
func cancelCalls(calls []*runtimeSessionCall, turn string) error {
	return cancelCallsContext(context.Background(), calls, turn)
}

func cancelCallsContext(parent context.Context, calls []*runtimeSessionCall, turn string) error {
	waiting := calls[:0]
	for _, call := range calls {
		if turn == "" || call.turn == turn {
			call.cancel()
			waiting = append(waiting, call)
		}
	}
	if len(waiting) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	for _, call := range waiting {
		select {
		case <-call.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// finishSessionCalls ends a turn's session tool calls. On raw Claude Code, the result ended
// inputs (endClaudeTurns) of the inputs that started turns, and a queued input still pending
// owns the next turn.
func (m *Module) finishSessionCalls(lr *liveRun, turn string, inputs int) {
	// Close raw-Claude admission before the snapshot. A result cannot leave a
	// window for an unowned call; already authorized queued inputs reopen it below.
	if err := m.cancelSessionCalls(lr, turn, lr.session == nil); err != nil {
		m.warnf("session tool call cancellation incomplete", "run_ref", lr.runRef)
	}
	if lr.session == nil {
		lr.mu.Lock()
		if lr.claudeTurnDone != nil {
			close(lr.claudeTurnDone)
			lr.claudeTurnDone = nil
		}
		lr.claudePendingTurns = max(0, lr.claudePendingTurns-inputs)
		if lr.claudePendingTurns > 0 && !lr.stopRequested && !lr.finalized && !lr.launchFailed {
			lr.claudeTurnDone = make(chan struct{})
			lr.sessionCallsEnded = false
			// A previously accepted queued input owns the successor; this is not
			// late output reviving the interrupted turn.
			lr.turnInterrupted = false
		}
		lr.mu.Unlock()
	}
}

// waitingForInput reports a session whose turn ended or was confirmed interrupted:
// the person's move. Late output after an interrupt cannot reopen work; the next
// input that crosses the provider boundary does. The turn accounting is the one admission already keeps
// (a raw Claude run counts its result frames and the inputs it accepted; a driver run
// asks its conversation for the active turn), so the state is read from the run's turns
// and not from whether its process is alive. A session that never finished a turn is
// not waiting yet: it is starting, and only the idle window (deriveRunState) idles it.
// The engine's own resume (resumedAtRest) is not starting either: no person asked for
// it, its turns ended before the old process did, and it waits for its person until an
// input starts the next. A cut turn's continuation, the kept queue or a usage-reset
// message is such an input (after a restart the session read Working with
// nothing at work). That holds with no stored conversation too: a session that never
// got a reply starts again with no input, and nothing is at work on it until one.
//
// Every doubt falls on the side of working, the old behavior: a turn the plane did not
// see start (a Claude turn that began by itself shows as output after the last result)
// or whose provider has not named it yet (a driver between its input and its turn id)
// is not waiting.
func (lr *liveRun) waitingForInput() bool {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	return lr.waitingForInputLocked()
}

func (lr *liveRun) waitingForInputLocked() bool {
	if lr.turnInterrupted {
		return true
	}
	if lr.session != nil {
		return (lr.driverTurnEnded || lr.resumedAtRest && !lr.driverInputStarted) && lr.session.ActiveTurn() == ""
	}
	return (lr.claudeTurnsEnded > 0 || lr.resumedAtRest) && lr.claudePendingTurns == 0 && !lr.claudeOutputOpen
}

func (lr *liveRun) setTurnInterrupted(interrupted bool) (previous bool) {
	lr.mu.Lock()
	previous = lr.turnInterrupted
	lr.turnInterrupted = interrupted
	lr.mu.Unlock()
	return previous
}

// setDriverTurnEnded records that a driver's turn ended (true) or that an input is
// starting the next one (false), and returns the earlier value. The provider names a
// new turn only when it answers the input, so the person's input, not the provider's
// turn id, is what ends the wait.
func (lr *liveRun) setDriverTurnEnded(ended bool) (previous bool) {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	previous, lr.driverTurnEnded = lr.driverTurnEnded, ended
	return previous
}

// noteClaudeOutput records turn output from Claude: it speaks only inside a turn, so a
// turn that no input started (a background task finishing) is still a turn. The next
// result frame closes it (endCredentialRefusal). byItself reports the first output of such
// a turn, with which turn it is.
//
// Output after a confirmed interrupt is the last of the turn it ended, until that turn's
// result. An interrupt that ended no turn, such as one while only a background agent
// worked, brings no result: output later than any interrupt takes is then a turn again.
func (lr *liveRun) noteClaudeOutput() (turn selfTurn, byItself bool) {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if lr.claudeResultOwed && time.Since(lr.claudeOwedSince) < claudeInterruptWait {
		return selfTurn{}, false
	}
	byItself = !lr.claudeOutputOpen && lr.claudePendingTurns == 0 && (lr.claudeTurnsEnded > 0 || lr.resumedAtRest)
	lr.claudeOutputOpen = true
	return selfTurn{ended: lr.claudeTurnsEnded, inputs: lr.inputsAccepted}, byItself
}

// noteClaudeInputRead records Claude's replay of an input it read: the next result ends
// it, with the turn it started or joined. The tool reads its next input only once the
// turn an interrupt ended is over, so no result is owed for that turn any more.
func (lr *liveRun) noteClaudeInputRead() {
	lr.mu.Lock()
	lr.claudeTurnReplays++
	lr.claudeResultOwed, lr.claudeOwedTurnKey = false, ""
	lr.mu.Unlock()
}

// endClaudeTurns is what a Claude Code result ends: every input the tool read since its
// last result (a steered input joins the running turn and has no result of its own), or
// one when it read none (a turn no input started, such as a background task finishing).
// It answers how many inputs end and takes their turn rows, oldest first, so the rows
// (finishRunTurn) and the pending count (finishSessionCalls) settle in step: a row left
// open would report the idle session's last turn as running, take the next turn's
// outcome, and be cut at a clean stop. The result of a turn a confirmed interrupt already
// ended (interruptClaudeTurns) ends nothing: it answers no inputs and no rows, and the
// key of the turn it closes.
func (lr *liveRun) endClaudeTurns() (inputs int, ended []model.ID, key string) {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if lr.claudeResultOwed {
		key = lr.claudeOwedTurnKey
		lr.claudeResultOwed, lr.claudeOwedTurnKey = false, ""
		return 0, nil, key
	}
	inputs, ended = lr.takeClaudeTurnsLocked()
	if n := len(ended); n > 0 {
		key = string(ended[n-1])
	}
	return inputs, ended, key
}

// takeClaudeTurnsLocked takes what the running Claude turn ends: the inputs it read since
// the last result, at least one, and their turn rows, oldest first.
func (lr *liveRun) takeClaudeTurnsLocked() (int, []model.ID) {
	inputs := max(1, lr.claudeTurnReplays)
	lr.claudeTurnReplays = 0
	n := min(inputs, len(lr.durableTurns))
	ended := slices.Clone(lr.durableTurns[:n])
	lr.durableTurns = lr.durableTurns[n:]
	return inputs, ended
}

// interruptClaudeTurns is the tool's confirmation of an interrupt sent while turn results
// had ended: when no result has ended that turn since, the interrupt ends it now, as its
// result would (every input it read and their rows, which the caller settles interrupted),
// and the tool's own result for it, still to come, ends nothing more. A result that came
// before the confirmation already ended the turn. Either way the session is then the
// person's move, unless an accepted input the tool has not read yet is pending: that one
// owns the next turn, and its row stays open with the session at work.
func (lr *liveRun) interruptClaudeTurns(turn uint64) []model.ID {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	var ended []model.ID
	if lr.claudeTurnsEnded == turn {
		var inputs int
		inputs, ended = lr.takeClaudeTurnsLocked()
		lr.claudePendingTurns = max(0, lr.claudePendingTurns-inputs)
		lr.claudeResultOwed, lr.claudeOwedTurnKey, lr.claudeOwedSince = true, "", time.Now()
		lr.claudeOutputOpen = false
		if n := len(ended); n > 0 {
			lr.claudeOwedTurnKey = string(ended[n-1])
		}
	}
	if lr.claudePendingTurns == 0 {
		lr.turnInterrupted = true
	}
	return ended
}

// runWaitsForInput is waitingForInput for the live handle of this very launch: a
// handle left from an earlier launch of the same run says nothing about this row.
func (m *Module) runWaitsForInput(rec model.Record) bool {
	lr, ok := m.rt.getLive(model.TenantID(rec.String(model.ColTenantID)), rec.String(colRunRef))
	if !ok || lr.launchID.String() != rec.String(colRuntimeLaunchID) {
		return false
	}
	return lr.waitingForInput()
}

// A reserved input is not a confirmed successor if authority was lost or the
// write failed. An ambiguous write never grants MCP admission to a phantom turn.
func (m *Module) withdrawSessionInput(lr *liveRun, attempted bool) {
	lr.mu.Lock()
	if lr.claudePendingTurns > 0 {
		lr.claudePendingTurns--
	}
	lr.mu.Unlock()
	if err := m.endSessionCalls(lr, ""); err != nil {
		m.warnf("session tool call cancellation incomplete", "run_ref", lr.runRef)
	}
	if !attempted {
		lr.mu.Lock()
		if lr.claudePendingTurns == 0 && lr.claudeTurnDone != nil {
			close(lr.claudeTurnDone)
			lr.claudeTurnDone = nil
		}
		lr.mu.Unlock()
	}
}
