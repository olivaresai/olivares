// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// selfTurnFrames is what Claude Code 2.1.333 writes when a background task that ended
// begins a turn: no replay of an input, which every turn a person starts has first.
var selfTurnFrames = []string{
	`{"type":"system","subtype":"init","session_id":"queue-session"}`,
	`{"type":"system","subtype":"status","status":"requesting","session_id":"queue-session"}`,
	`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"the task ended"}]},"parent_tool_use_id":null,"session_id":"queue-session"}`,
	`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"so I go on"}]},"parent_tool_use_id":null,"session_id":"queue-session"}`,
}

const interruptedResultFrame = `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"queue-session"}`

// selfTurnRun is a live Claude Code session whose first turn ended, with a budget the test
// uses up.
type selfTurnRun struct {
	queueRun
	t      *testing.T
	budget *exhaustibleBudget
}

func newSelfTurnRun(t *testing.T, interruptWait time.Duration, answersInterrupts bool) selfTurnRun {
	t.Helper()
	old := claudeInterruptWait
	claudeInterruptWait = interruptWait
	t.Cleanup(func() { claudeInterruptWait = old })
	s := selfTurnRun{queueRun: newQueueRun(t), t: t, budget: &exhaustibleBudget{}}
	s.h.m.rt.TurnBudget = s.budget.turn
	if answersInterrupts {
		(&denialFixture{t: t, proc: s.proc}).answerInterrupts()
	}
	s.endTurnAndWait(turnResultFrame)
	return s
}

// endTurnAndWait ends the running turn and waits until the session waits for its person.
func (s selfTurnRun) endTurnAndWait(frame string) {
	s.t.Helper()
	s.endTurn(frame)
	waitFor(s.t, "the session waits for its person", func() bool { return s.run().State == stateIdle })
}

// begin writes a turn the tool began by itself, as far as it gets: the session can be stopped
// before its last line.
func (s selfTurnRun) begin() {
	for _, frame := range selfTurnFrames {
		if !s.proc.write([]byte(frame)) {
			return
		}
	}
}

func (s selfTurnRun) run() runDTO {
	s.t.Helper()
	d, err := s.h.m.getRun(context.Background(), s.tenant, s.ref)
	if err != nil {
		s.t.Fatal(err)
	}
	return d
}

func (s selfTurnRun) message(text string) resp {
	return s.h.doJSON("POST", s.path("/input"), s.admin, map[string]any{"text": text}, tenantHdr(s.tenant))
}

func (s selfTurnRun) waitInterrupted(n int) {
	s.t.Helper()
	waitFor(s.t, fmt.Sprintf("interrupt %d, with the limit as its reason", n), func() bool {
		return controlRequestsSent(s.proc) == n && strings.Contains(s.run().Reason, "provider turn interrupted") && strings.Contains(s.run().Reason, usedUp)
	})
	if d := s.run(); d.ProcessState != stateRunning {
		s.t.Fatalf("the session is %s after its turn was refused; want it open", d.ProcessState)
	}
}

func (s selfTurnRun) waitStopped() {
	s.t.Helper()
	waitFor(s.t, "the session to stop", func() bool { return s.run().ProcessState == stateStopped })
	if d := s.run(); !strings.Contains(d.Reason, "went on by itself") || !strings.Contains(d.Reason, usedUp) {
		s.t.Fatalf("the stopped session says %q; want that it went on by itself, and past which limit", d.Reason)
	}
}

// Claude Code begins a turn by itself when a background task ends. Past the session's limit
// that turn is interrupted and the session stays open, as when a message is refused; when
// the next one begins by itself too, the session stops and says why. Before it, only the
// messages were refused: an agent with background work went on spending.
func TestATurnTheSessionBeginsByItselfEndsWhenTheLimitIsUsedUp(t *testing.T) {
	s := newSelfTurnRun(t, 2*time.Second, true)
	s.begin()
	waitFor(t, "the turn was asked about", func() bool { return s.budget.asked.Load() == 1 })
	s.endTurnAndWait(turnResultFrame)
	if n, asked := controlRequestsSent(s.proc), s.budget.asked.Load(); n != 0 || asked != 1 {
		t.Fatalf("a turn within the limit was interrupted %d times and asked about %d; want none and once", n, asked)
	}

	s.budget.usedUp.Store(true)
	s.begin()
	s.waitInterrupted(1)
	s.endTurnAndWait(interruptedResultFrame)
	if r := s.message("go on"); r.code != http.StatusPaymentRequired || !strings.Contains(r.raw, usedUp) {
		t.Fatalf("message past the limit = %d %s; want 402 with the reason", r.code, r.raw)
	}

	s.begin()
	s.waitStopped()
	if n := controlRequestsSent(s.proc); n != 1 {
		t.Fatalf("%d interrupts; want the first turn's alone", n)
	}
}

// A message the person sends once the limit is raised starts over: the next turn past the
// limit is interrupted, and the session is not stopped for the one before the message.
func TestAnAcceptedMessageForgetsTheRefusedTurnBeforeIt(t *testing.T) {
	s := newSelfTurnRun(t, 2*time.Second, true)
	s.budget.usedUp.Store(true)
	s.begin()
	s.waitInterrupted(1)
	s.endTurnAndWait(interruptedResultFrame)

	s.budget.usedUp.Store(false)
	if r := s.message("after the raise"); r.code != http.StatusAccepted {
		t.Fatalf("message once the limit is raised = %d %s", r.code, r.raw)
	}
	s.endTurnAndWait(turnResultFrame)

	s.budget.usedUp.Store(true)
	s.begin()
	s.waitInterrupted(2)
}

// Nothing else ends the spend of a turn whose interrupt the tool does not confirm.
func TestASessionThatDoesNotConfirmTheInterruptStops(t *testing.T) {
	s := newSelfTurnRun(t, 100*time.Millisecond, false)
	s.budget.usedUp.Store(true)
	s.begin()
	s.waitStopped()
}

// A background agent works on after the turn that started it, and an interrupt can leave it
// at work: Claude Code confirms it and no result follows. Its later output is the session
// going on by itself again.
func TestABackgroundAgentAtWorkAfterTheInterruptStopsTheSession(t *testing.T) {
	const wait = 2 * time.Second
	s := newSelfTurnRun(t, wait, true)
	s.budget.usedUp.Store(true)
	const agent = `{"type":"assistant","message":{"role":"assistant","content":[]},"parent_tool_use_id":"toolu_1","session_id":"queue-session"}`
	s.endTurn(agent)
	s.waitInterrupted(1)
	s.endTurn(agent) // written before the interrupt reached it
	time.Sleep(wait)
	if d := s.run(); d.ProcessState != stateRunning {
		t.Fatalf("the session is %s for output the interrupt crossed; want it open", d.ProcessState)
	}
	s.endTurn(agent)
	s.waitStopped()
}

// The account of the session's person can end while the tool goes on by itself. Its turn is
// refused like one past a limit: interrupted first, and at the next one the session stops.
func TestATurnTheSessionBeginsEndsWhenItsPersonsAccountEnded(t *testing.T) {
	const ended = "the person who started or resumed this session no longer has an active account"
	s := newSelfTurnRun(t, 2*time.Second, true)
	s.h.m.rt.TurnBudget = func(context.Context, model.TenantID, TurnIntent) (LaunchDecision, error) {
		return LaunchDecision{Reason: ended}, nil
	}
	s.begin()
	waitFor(t, "the turn is interrupted, with the reason", func() bool {
		return controlRequestsSent(s.proc) == 1 && strings.Contains(s.run().Reason, ended)
	})
	s.endTurnAndWait(interruptedResultFrame)
	if r := s.message("go on"); r.code != http.StatusForbidden || !strings.Contains(r.raw, ended) {
		t.Fatalf("message = %d %s; want 403 with the reason", r.code, r.raw)
	}
	s.begin()
	waitFor(t, "the session to stop", func() bool { return s.run().ProcessState == stateStopped })
	if d := s.run(); !strings.Contains(d.Reason, "went on by itself") || !strings.Contains(d.Reason, ended) {
		t.Fatalf("the stopped session says %q; want that it went on by itself, and why it may not", d.Reason)
	}
}

// The circuit breaker can suspend a session while its tool goes on by itself. The turn is
// interrupted, and at the next one the session stops, each time with the breaker's reason.
func TestATurnTheSessionBeginsEndsWhenTheCircuitBreakerSuspendedIt(t *testing.T) {
	const why = "the circuit breaker suspended this session (rule r1); an administrator can reset it"
	s := newSelfTurnRun(t, 2*time.Second, true)
	s.h.m.rt.Suspended = func(context.Context, model.TenantID, string, string) string { return why }
	s.begin()
	waitFor(t, "the turn is interrupted, with the reason", func() bool {
		return controlRequestsSent(s.proc) == 1 && strings.Contains(s.run().Reason, why)
	})
	if d := s.run(); d.ProcessState != stateRunning {
		t.Fatalf("the session is %s after its first refused turn; want it open", d.ProcessState)
	}
	s.endTurnAndWait(interruptedResultFrame)
	s.begin()
	waitFor(t, "the session to stop", func() bool { return s.run().ProcessState == stateStopped })
	if d := s.run(); !strings.Contains(d.Reason, "went on by itself") || !strings.Contains(d.Reason, why) {
		t.Fatalf("the stopped session says %q; want that it went on by itself, and that it is suspended", d.Reason)
	}
	if n := s.budget.asked.Load(); n != 0 {
		t.Fatalf("the budgets were asked %d times about a suspended session; want none", n)
	}
}

// A limit nobody can read ends no running turn: what comes next is asked again.
func TestATurnTheSessionBeganGoesOnWhenItsLimitCannotBeRead(t *testing.T) {
	s := newSelfTurnRun(t, 2*time.Second, true)
	asked := make(chan struct{}, 8)
	s.h.m.rt.TurnBudget = func(context.Context, model.TenantID, TurnIntent) (LaunchDecision, error) {
		defer func() { asked <- struct{}{} }()
		return LaunchDecision{Reason: "session budget unavailable", DeniedStatus: http.StatusServiceUnavailable}, store.ErrStoreUnavailable
	}
	s.begin()
	<-asked
	s.endTurnAndWait(turnResultFrame)
	s.begin()
	<-asked
	time.Sleep(100 * time.Millisecond)
	if n, d := controlRequestsSent(s.proc), s.run(); n != 0 || d.State != stateRunning {
		t.Fatalf("with no answer from its limits: %d interrupts, state %s; want the turn at work", n, d.State)
	}
}

// A person who writes while the limits are being asked owns the turn from then on: their
// message was admitted after the question, and its turn is not interrupted for it.
func TestAMessageThatJoinsTheTurnIsNotInterrupted(t *testing.T) {
	s := newSelfTurnRun(t, 2*time.Second, true)
	asked, answer := make(chan struct{}), make(chan struct{})
	first := true
	s.h.m.rt.TurnBudget = func(ctx context.Context, tenant model.TenantID, turn TurnIntent) (LaunchDecision, error) {
		if first {
			first = false
			close(asked)
			<-answer
			return LaunchDecision{Reason: usedUp, DeniedStatus: http.StatusPaymentRequired}, nil
		}
		return LaunchDecision{Allowed: true}, nil
	}
	s.begin()
	<-asked
	if r := s.message("and this too"); r.code != http.StatusAccepted {
		t.Fatalf("message = %d %s", r.code, r.raw)
	}
	close(answer)
	time.Sleep(200 * time.Millisecond)
	if n, d := controlRequestsSent(s.proc), s.run(); n != 0 || d.State != stateRunning {
		t.Fatalf("%d interrupts, state %s; want the person's turn at work", n, d.State)
	}
}

// Codex begins turns by itself while a thread's goal goes on. Such a turn is the session's
// work, which Interrupt can end, and it is held to the same limit.
func TestACodexGoalTurnIsHeldToTheLimit(t *testing.T) {
	self := filepath.Join(t.TempDir(), "goal")
	begin := func(n int) {
		t.Helper()
		if err := os.WriteFile(fmt.Sprintf("%s-%d", self, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m, _, tenant, prof := codexHarness(t, AuthSourceAccountHome)
	record := setCodexFixture(t, prof, codexFixture{ThreadID: "thread-goal", Account: "apikey", CompleteTurn: true, SelfTurnPath: self})
	budget := &exhaustibleBudget{}
	m.rt.TurnBudget = budget.turn
	ctx := context.Background()
	dto, err := codexLaunch(t, m, tenant, prof)
	if err != nil {
		t.Fatal(err)
	}
	run := func() runDTO {
		d, err := m.getRun(ctx, tenant, dto.RunRef)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	interrupts := func() int {
		n := 0
		for _, method := range readFixtureRecord(t, record).Methods {
			if method == codexMethodTurnInterrupt {
				n++
			}
		}
		return n
	}
	if err := m.sendTextInput(ctx, tenant, dto.RunRef, "set a goal"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the session waits for its person", func() bool { return run().State == stateIdle })

	begin(1)
	waitFor(t, "the goal's turn reads as work", func() bool { return run().State == stateRunning })
	waitFor(t, "the goal's turn was asked about", func() bool { return budget.asked.Load() == 2 })
	if _, err := m.interruptRun(ctx, tenant, dto.RunRef, actorU, actorKindU); err != nil || interrupts() != 1 {
		t.Fatalf("a person's interrupt of the goal's turn: %v, %d sent", err, interrupts())
	}

	budget.usedUp.Store(true)
	begin(2)
	waitFor(t, "the goal's turn past the limit is interrupted, with the reason", func() bool {
		return interrupts() == 2 && strings.Contains(run().Reason, "provider turn interrupted") && strings.Contains(run().Reason, usedUp)
	})
	if d := run(); d.ProcessState != stateRunning {
		t.Fatalf("the session is %s after its turn was refused; want it open", d.ProcessState)
	}
	begin(3)
	waitFor(t, "the session to stop", func() bool { return run().ProcessState == stateStopped })
	if d := run(); !strings.Contains(d.Reason, "went on by itself") || !strings.Contains(d.Reason, usedUp) {
		t.Fatalf("the stopped session says %q", d.Reason)
	}
}
