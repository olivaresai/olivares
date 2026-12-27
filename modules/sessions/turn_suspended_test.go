// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A session the circuit breaker suspended takes no instruction: it answers 403 with the
// breaker's own reason, and the refusal is one that also ends a turn the tool began by
// itself. Without a breaker, or while it holds nobody, the instruction goes on.
func TestASuspendedSessionTakesNoInstruction(t *testing.T) {
	const why = "the circuit breaker suspended this agent until 2026-12-23T10:00:00Z (rule r1); an administrator can reset it sooner"
	rec := model.Record{colRunAgentRef: "billing-bot", colRunClaimSID: "osn_1"}
	var asked [2]string
	answer := why
	withBreaker := &Dependencies{Suspended: func(_ context.Context, _ model.TenantID, agentRef, sessionRef string) string {
		asked = [2]string{agentRef, sessionRef}
		return answer
	}}
	m := &Module{Dependencies: withBreaker, rt: &runtimeState{Dependencies: withBreaker}}

	err := m.refuseSuspended(t.Context(), "t1", rec)
	if asked != [2]string{"billing-bot", "osn_1"} {
		t.Fatalf("asked about %v, want the run's agent and its canonical session", asked)
	}
	var refusal *runErr
	if !errors.As(err, &refusal) || refusal.status != http.StatusForbidden || refusal.msg != "message not sent: "+why {
		t.Fatalf("a suspended session answered %v, want 403 with the breaker's reason", err)
	}
	var end *turnRefusedErr
	if !errors.As(err, &end) || end.reason != why {
		t.Fatalf("the refusal %v does not end a turn the tool began by itself", err)
	}

	answer = ""
	if err := m.refuseSuspended(t.Context(), "t1", rec); err != nil {
		t.Fatalf("a session nobody suspended was refused: %v", err)
	}
	none := &Dependencies{}
	m = &Module{Dependencies: none, rt: &runtimeState{Dependencies: none}}
	if err := m.refuseSuspended(t.Context(), "t1", rec); err != nil {
		t.Fatalf("a server without a breaker refused an instruction: %v", err)
	}
}

// A running session that is suspended takes no message, whichever way it comes: a text and a raw
// line answer 403 with the breaker's reason, and a queued one waits in its place and says why.
// Nothing reaches the tool and no money is asked for. The session stays open and goes on once the
// suspension ends. Before it, only the start and the resume asked: a session that already ran kept
// taking messages.
func TestARunningSessionTakesNoMessageWhileItIsSuspended(t *testing.T) {
	const why = "the circuit breaker suspended this session (rule r1); an administrator can reset it"
	q := newQueueRun(t)
	sid := sidOfRun(t, q.h.m, q.tenant, q.ref)
	var suspended atomic.Bool
	var budgetAsked atomic.Int32
	q.h.m.rt.Suspended = func(_ context.Context, _ model.TenantID, agentRef, sessionRef string) string {
		if suspended.Load() && agentRef == "" && sessionRef == sid {
			return why
		}
		return ""
	}
	q.h.m.rt.TurnBudget = func(context.Context, model.TenantID, TurnIntent) (LaunchDecision, error) {
		budgetAsked.Add(1)
		return LaunchDecision{Allowed: true}, nil
	}
	input := func(body map[string]any) resp {
		return q.h.doJSON("POST", q.path("/input"), q.admin, body, tenantHdr(q.tenant))
	}

	suspended.Store(true)
	for name, body := range map[string]map[string]any{
		"text":     {"text": "second"},
		"raw line": {"line": `{"type":"user","message":{"role":"user","content":"second"}}`},
	} {
		if r := input(body); r.code != http.StatusForbidden || !strings.Contains(r.raw, "message not sent: "+why) {
			t.Errorf("%s to a suspended session = %d %s; want 403 with the breaker's reason", name, r.code, r.raw)
		}
	}
	q.add(t, "queued")
	q.endTurn(turnResultFrame)
	waitFor(t, "the queue says the session is suspended", func() bool {
		texts, _, body := q.list(t, q.admin)
		said, _ := body["error"].(string)
		return equalTexts(texts, []string{"queued"}) && strings.Contains(said, why)
	})
	if sent, asked := q.proc.sentCount(), budgetAsked.Load(); sent != 1 || asked != 0 {
		t.Fatalf("the child was given %d messages and the budgets were asked %d times; want the first message alone and none", sent, asked)
	}

	suspended.Store(false)
	if r := input(map[string]any{"text": "after the reset"}); r.code != http.StatusAccepted {
		t.Fatalf("message once the suspension ended = %d %s", r.code, r.raw)
	}
	waitFor(t, "the message after the reset reached the child", func() bool { return q.proc.sentCount() >= 2 })
	if got := q.sentTexts(t); got[1] != "after the reset" {
		t.Fatalf("the child was given %v", got)
	}
}

// resumer is who runs or resumes a session: a person, or an agent with its own credential.
type resumer struct{ actor, kind, agent string }

var (
	aPerson    = resumer{"user:u1", model.ActorUser, ""}
	theAgent   = resumer{"agent:billing-bot", model.ActorAgent, "billing-bot"}
	otherAgent = resumer{"agent:payroll-bot", model.ActorAgent, "payroll-bot"}
)

// suspendableRun is a stopped session and the circuit breaker that a test suspends it with.
type suspendableRun struct {
	m      *Module
	tenant model.TenantID
	ref    string
	sid    string
	gate   *spyGate
	runner *fakeRunner
	held   map[string]bool // the suspended subjects, as the server names them
}

func newSuspendableRun(t *testing.T, first resumer) *suspendableRun {
	t.Helper()
	r := &suspendableRun{gate: &spyGate{inner: LaunchDecision{Allowed: true}}, runner: &fakeRunner{}, held: map[string]bool{}}
	r.m, _, r.tenant, _ = newRuntimeHarness(t, WithRunner(r.runner), WithCredentialSource(staticCred()), WithLaunchGate(r.gate))
	r.m.rt.Suspended = func(_ context.Context, _ model.TenantID, agentRef, sessionRef string) string {
		if subject := auth.SuspensionSubject(agentRef, sessionRef); r.held[subject] {
			return subject + " is suspended"
		}
		return ""
	}
	dto, err := createProfiledTestRun(t, r.m, t.Context(), r.tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: first.actor, ActorKind: first.kind, AgentRef: first.agent,
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	r.ref, r.sid = dto.RunRef, sidOfRun(t, r.m, r.tenant, dto.RunRef)
	if _, err := r.m.stopRun(t.Context(), r.tenant, r.ref, first.actor, first.kind); err != nil {
		t.Fatalf("stopRun: %v", err)
	}
	return r
}

func (r *suspendableRun) resume(t *testing.T, by resumer) error {
	_, err := r.m.resumeRun(t.Context(), r.tenant, r.ref, by.actor, by.kind, by.agent)
	return err
}

// agent is the agent the run is of, empty for a person's.
func (r *suspendableRun) agent(t *testing.T) string {
	t.Helper()
	rec, err := r.m.loadRun(t.Context(), r.tenant, r.ref)
	if err != nil {
		t.Fatalf("loadRun: %v", err)
	}
	return rec.String(colRunAgentRef)
}

func (r *suspendableRun) starts() int {
	r.runner.mu.Lock()
	defer r.runner.mu.Unlock()
	return len(r.runner.specs)
}

// A suspension holds the session of a suspended agent, and the suspended session of a person,
// whoever resumes it: no other credential takes it out, at the first try or the second.
func TestASuspendedSessionResumesForNobody(t *testing.T) {
	for name, tc := range map[string]struct {
		first, by resumer
		session   bool // the session itself is suspended, not the agent that ran it
	}{
		"a person resumes a suspended agent's session":       {first: theAgent, by: aPerson},
		"another agent resumes a suspended agent's session":  {first: theAgent, by: otherAgent},
		"an agent resumes the suspended session of a person": {first: aPerson, by: theAgent, session: true},
		"an agent resumes a suspended session of its own":    {first: theAgent, by: theAgent, session: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSuspendableRun(t, tc.first)
			subject := tc.first.agent
			if tc.session {
				subject = auth.SuspendedSession + r.sid
			}
			r.held[subject] = true
			asked, started := len(r.gate.seen), r.starts()
			for try := 1; try <= 2; try++ {
				err := r.resume(t, tc.by)
				if !errIsStatus(err, http.StatusForbidden) || err.Error() != "launch denied: "+subject+" is suspended" {
					t.Fatalf("try %d = %v, want 403 for the suspension of %q", try, err, subject)
				}
				if got := r.agent(t); got != tc.first.agent {
					t.Fatalf("try %d left the run to agent %q, want %q", try, got, tc.first.agent)
				}
			}
			if len(r.gate.seen) != asked || r.starts() != started {
				t.Fatalf("the refused resumes asked the launch gate %d times and started %d processes, want none", len(r.gate.seen)-asked, r.starts()-started)
			}

			delete(r.held, subject)
			if err := r.resume(t, tc.by); err != nil {
				t.Fatalf("resume once the suspension ended: %v", err)
			}
			if got := r.agent(t); got != tc.by.agent {
				t.Fatalf("the resumed run is of agent %q, want %q", got, tc.by.agent)
			}
		})
	}
}

// A resume that the launch gate refuses leaves the run to whom ran it last. Otherwise the
// refused try of a person frees the session of an agent that is suspended later, and the refused
// try of a suspended agent holds the session of a person.
func TestARefusedResumeLeavesTheRunToItsLastAgent(t *testing.T) {
	for name, tc := range map[string]struct{ first, by resumer }{
		"a person's try on an agent's session":      {theAgent, aPerson},
		"an agent's try on a person's session":      {aPerson, theAgent},
		"an agent's try on another agent's session": {theAgent, otherAgent},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSuspendableRun(t, tc.first)
			started := r.starts()
			r.gate.inner = LaunchDecision{Reason: "over budget"}
			if err := r.resume(t, tc.by); !errIsStatus(err, http.StatusForbidden) || err.Error() != "launch denied: over budget" {
				t.Fatalf("resume = %v, want the launch gate's refusal", err)
			}
			if got := r.agent(t); got != tc.first.agent || r.starts() != started {
				t.Fatalf("the refused resume left the run to agent %q, want %q (processes started: %d)", got, tc.first.agent, r.starts()-started)
			}
		})
	}
}
