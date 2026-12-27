// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// A tool can begin a turn no input started: Claude Code when a background task, a monitor
// or a wake-up ends, Codex while a goal goes on. Its spend is the session's like any
// other's, so it is asked what every instruction is asked (admitInstruction). The engine
// learns of it from its first output, so the model call behind that output is already made
// when the turn is refused. An ACP tool has no such turn: its protocol runs one for a prompt
// only.

// selfTurn is one turn the tool began by itself.
type selfTurn struct {
	id     string // the provider's own id of it; empty for Claude Code, which names none
	ended  uint64 // Claude Code's results before it
	inputs uint64 // the inputs the session had accepted before it
}

// inputAcceptedLocked records an input that is about to start or join a turn: that turn is
// then a person's or the engine's, and was asked its own question.
func (lr *liveRun) inputAcceptedLocked() {
	lr.inputsAccepted++
	lr.selfTurnRefused = false
}

// driverAtRest reports whether a driver's session waits for input, with the turn its next
// frame begins by itself when it names one.
func (lr *liveRun) driverAtRest() (next selfTurn, waiting bool) {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	return selfTurn{inputs: lr.inputsAccepted}, lr.waitingForInputLocked()
}

// selfTurnRuns reports whether turn is still what the session does: it has not ended, no
// input has joined it since, and the session is not ending.
func (lr *liveRun) selfTurnRuns(turn selfTurn) bool {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if lr.finalized || lr.stopRequested || lr.inputsAccepted != turn.inputs {
		return false
	}
	if turn.id != "" {
		return lr.session != nil && lr.session.ActiveTurn() == turn.id
	}
	return lr.claudeTurnsEnded == turn.ended
}

// settleSelfTurn records the answer turn got and reports whether the one before it was
// refused too, with no input accepted in between. stale is an answer that came after an
// input was accepted, which says nothing of what the session does now.
func (lr *liveRun) settleSelfTurn(turn selfTurn, refused bool) (again, stale bool) {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if lr.inputsAccepted != turn.inputs {
		return false, true
	}
	again, lr.selfTurnRefused = lr.selfTurnRefused && refused, refused
	return again, false
}

// admitSelfTurn asks for a turn the tool began by itself and ends it when it is refused
// (turnRefusedErr). The session stays open, as it does when a message is refused; when its
// next turn begins by itself too, or the tool does not confirm the interrupt, the session
// stops, because nothing else ends that spend. It runs off the bridge, whose loop delivers
// the interrupt's answer.
//
// A limit that cannot be read ends nothing: the turn already runs, and the next instruction
// and the next such turn are asked again.
func (m *Module) admitSelfTurn(lr *liveRun, turn selfTurn) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*m.rt.waitDelay+30*time.Second)
	defer cancel()
	rec, err := m.loadRun(ctx, lr.tenant, lr.runRef)
	if err == nil {
		err = m.admitInstruction(ctx, lr.tenant, lr.runRef, rec)
	}
	var refused *turnRefusedErr
	if err != nil && !errors.As(err, &refused) {
		m.warnf("sessions: a turn the session began by itself got no answer from its limits", "run_ref", lr.runRef, "err", redactErr(err))
		return
	}
	again, stale := lr.settleSelfTurn(turn, refused != nil)
	if refused == nil || stale {
		return
	}
	if !again {
		err := m.interruptSelfTurn(ctx, lr, turn, refused.reason)
		if err == nil {
			return
		}
		m.warnf("sessions: a refused turn was not interrupted; stopping the session instead", "run_ref", lr.runRef, "err", redactErr(err))
	}
	m.stopPipelineRun(lr, "the session went on by itself: "+refused.reason)
}

// interruptSelfTurn is the runtime's own interrupt of turn, under the run lock every input
// takes. A turn that ended by itself, or that an input joined, meanwhile is left alone.
func (m *Module) interruptSelfTurn(ctx context.Context, lr *liveRun, turn selfTurn, reason string) error {
	release, err := m.rt.lockRunContext(ctx, liveKey(lr.tenant, lr.runRef))
	if err != nil {
		return err
	}
	defer release()
	if live, ok := m.rt.getLive(lr.tenant, lr.runRef); !ok || live != lr || !lr.selfTurnRuns(turn) {
		return nil
	}
	rec, err := m.loadRun(ctx, lr.tenant, lr.runRef)
	if err != nil {
		return err
	}
	if _, _, err := m.interruptRunLoadedWithReason(ctx, lr.tenant, lr.runRef, model.ActorSystem, model.ActorSystem, reason, rec); err != nil && lr.selfTurnRuns(turn) {
		return err
	}
	return nil
}
