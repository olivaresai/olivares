// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hookpep

import (
	"context"
	"errors"
	"testing"
	"time"

	claudeapi "github.com/olivaresai/olivares/connectors/claude-api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// The findings of the hook name the session and the agent the credential proved, so what
// counts an agent's findings (the circuit breaker of Olivares AI Business) counts it. These
// tests hold which refusals do: a policy somebody wrote and the content firewall. A stop, an
// outage or the platform's own limit is nothing the agent did.

// findingBus keeps the findings a decider publishes.
type findingBus struct {
	eventbus.Bus
	got []sdkmodel.FindingReport
}

func (b *findingBus) Publish(_ context.Context, e event.Event) error {
	if f, ok := event.FindingOf(e); ok {
		b.got = append(b.got, f)
	}
	return nil
}

func TestARefusalNamesTheAgentOnlyWhenAPolicyMadeIt(t *testing.T) {
	allow := PolicyDoc{Default: "allow"}
	for name, tc := range map[string]struct {
		policy PolicyDoc
		with   func(*Decider)
		agent  string
	}{
		"a rule of the hook policy": {
			policy: PolicyDoc{Default: "allow", Rules: []PolicyRule{{Tool: "mcp__*", Decision: "deny", Reason: "no MCP here"}}},
			agent:  "agent-a",
		},
		"the default somebody wrote": {policy: PolicyDoc{Default: "deny"}, agent: "agent-a"},
		"the policy in force": {
			policy: allow, agent: "agent-a",
			with: func(d *Decider) { d.Eval = classedEval{class: auth.ClassPolicy} },
		},
		"a scoped forbid": {
			policy: allow, agent: "agent-a",
			with: func(d *Decider) { d.Scoped = classedScopedForbid{class: auth.ClassPolicy} },
		},
		"no policy written": {policy: PolicyDoc{}},
		"a policy that could not be evaluated": {
			policy: allow,
			with:   func(d *Decider) { d.Eval = erroringEval{err: errors.New("the policy engine is down")} },
		},
		"the department's confinement": {
			policy: allow,
			with:   func(d *Decider) { d.Scoped = classedScopedForbid{class: auth.ClassInvariant} },
		},
		"an emergency stop": {
			policy: allow,
			with:   func(d *Decider) { d.Stops = agentStopGuard{stopped: "agent-a"} },
		},
		"a stop nobody could read": {
			policy: allow,
			with:   func(d *Decider) { d.Stops = failingKillSwitchGuard{} },
		},
		// Asked about the agent the credential proves, not about the one the call declares.
		"a suspension by the circuit breaker": {
			policy: allow,
			with: func(d *Decider) {
				d.Suspended = func(_ context.Context, _ model.TenantID, agentRef, sessionRef string) string {
					if agentRef == "agent-a" && sessionRef == "" {
						return "the circuit breaker suspended this agent"
					}
					return ""
				}
			},
		},
		// The firewall's own findings name the agent; its refusal is not counted a second time.
		"the content firewall": {
			policy: allow,
			with:   func(d *Decider) { d.Inspector = &exemptingHookInspector{exempt: exemptHookAgent} },
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newHookLedgerFixture(t, tc.policy)
			bus := &findingBus{}
			f.dec.Authr = hookLedgerAuthenticator{principal: auth.ScopedPrincipal(model.NewID(), "agent token", f.tenant, auth.RoleEditor).WithAgentIdentity("agent-a")}
			f.dec.Bus, f.dec.Clock = bus, time.Now
			if tc.with != nil {
				tc.with(f.dec)
			}
			in := hookLedgerInput(f.tenant, "mcp__files__write", ResourceKindMCP, "files/write", "write")
			in.Identity.Agent = "agent-b" // what the client declares names nobody
			res, err := f.dec.Decide(t.Context(), in, "bearer")
			if err != nil || res.Permission != "deny" {
				t.Fatalf("decided %q (%s), err=%v; want a refusal", res.Permission, res.Reason, err)
			}
			if len(bus.got) != 1 || bus.got[0].Kind != "session.governed_deny" {
				t.Fatalf("published %+v, want the one refusal", bus.got)
			}
			// The payload's session is the caller's word: only a session credential proves one.
			if got := bus.got[0]; got.AgentRef != tc.agent || got.SessionRef != "" {
				t.Fatalf("the refusal names agent %q and session %q; want agent %q and no session (%s)", got.AgentRef, got.SessionRef, tc.agent, res.Reason)
			}
		})
	}
}

// findingInspector answers one finding and lets the call go on.
type findingInspector struct{}

func (findingInspector) Inspect(context.Context, claudeapi.ContentInspectionInput) claudeapi.ContentInspectionDecision {
	return claudeapi.ContentInspectionDecision{Forward: true, Findings: []claudeapi.ContentInspectionFinding{
		{Kind: "hook_dlp", Severity: "high", Detector: "aws_key", Channel: "command", Title: "a key in a command", Detail: "aws_key"},
	}}
}

func TestTheFirewallsFindingNamesTheProvenSessionAndAgent(t *testing.T) {
	in := hookLedgerInput("t_x", "Bash", ResourceKindShell, "curl", "write") // its payload claims a session
	for name, tc := range map[string]struct {
		ctx            context.Context
		agent          hookAgent
		session, named string
	}{
		"an agent's session": {
			ctx:     context.WithValue(t.Context(), sessionHookScopeKey{}, auth.SessionScope{SessionRef: "osn_proven", RunRef: "run-proven"}),
			agent:   hookAgent{proven: "agent-a", hint: "agent-b"},
			session: "osn_proven", named: "agent-a",
		},
		"a person's session": {
			ctx:     context.WithValue(t.Context(), sessionHookScopeKey{}, auth.SessionScope{SessionRef: "osn_proven", RunRef: "run-proven"}),
			agent:   hookAgent{unbindable: true},
			session: "osn_proven",
		},
		"an agent's own token":              {ctx: t.Context(), agent: hookAgent{proven: "agent-a"}, named: "agent-a"},
		"a token that only declares agents": {ctx: t.Context(), agent: hookAgent{unbindable: true, hint: "agent-b"}},
	} {
		t.Run(name, func(t *testing.T) {
			bus := &findingBus{}
			d := &Decider{Inspector: findingInspector{}, Bus: bus, Clock: time.Now}
			d.runHookFirewall(tc.ctx, "t_x", "actor", tc.agent, in)
			if len(bus.got) != 1 || bus.got[0].SessionRef != tc.session || bus.got[0].AgentRef != tc.named {
				t.Fatalf("published %+v; want one finding of session %q and agent %q", bus.got, tc.session, tc.named)
			}
		})
	}
}
