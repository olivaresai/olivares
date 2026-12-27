// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// What a session raises counts for the agent that runs it, so the server has to answer which
// agent that is, and to tell a person's own session from one it never started.
func TestSessionAgentNamesTheAgentThatRunsASession(t *testing.T) {
	env := newLegalHoldEnv(t, false)
	_, agents, _, _, _ := env.seedManagedSession(t, "billing-bot")
	_, persons, _, _, _ := env.seedManagedSession(t, "")
	other := env.h.createOrg("", "elsewhere")

	for name, tc := range map[string]struct {
		tenant model.TenantID
		sid    string
		agent  string
		known  bool
	}{
		"an agent's session":                {env.tenant, agents, "billing-bot", true},
		"a person's own session":            {env.tenant, persons, "", true},
		"a session this server never had":   {env.tenant, sidPrefix + model.NewID().String(), "", false},
		"a name that is no session":         {env.tenant, "claimed-by-a-caller", "", false},
		"a session of another organization": {other, agents, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			agent, known, err := env.m.SessionAgent(t.Context(), tc.tenant, tc.sid)
			if err != nil || agent != tc.agent || known != tc.known {
				t.Fatalf("SessionAgent = %q, %v, %v; want %q, %v", agent, known, err, tc.agent, tc.known)
			}
		})
	}
}

// A session's finding is published with the names its credential proves, or with none, and
// never with another session's or another agent's.
func TestASessionsFindingNamesOnlyItself(t *testing.T) {
	env := newLegalHoldEnv(t, false)
	runRef, sid, _, _, principal := env.seedManagedSession(t, "billing-bot")
	finding := func(sessionRef, agentRef string) sdkmodel.FindingReport {
		return sdkmodel.FindingReport{
			Kind: "session.governed_deny", Severity: sdkmodel.SeverityMedium,
			SubjectKind: "session", SubjectRef: runRef, Title: "denied", OccurredAt: env.clk.get(),
			SessionRef: sessionRef, AgentRef: agentRef,
		}
	}
	for _, want := range []sdkmodel.FindingReport{finding(sid, "billing-bot"), finding("", "")} {
		env.bus = nil
		if err := env.m.RecordSessionObservation(t.Context(), principal, want); err != nil {
			t.Fatalf("record: %v", err)
		}
		if len(env.bus) != 1 {
			t.Fatalf("published %d events, want the finding", len(env.bus))
		}
		if got, ok := event.FindingOf(env.bus[0]); !ok || got.SessionRef != want.SessionRef || got.AgentRef != want.AgentRef || got.SubjectRef != sid {
			t.Fatalf("published %+v, want session %q and agent %q on %s", got, want.SessionRef, want.AgentRef, sid)
		}
	}
	for name, foreign := range map[string]sdkmodel.FindingReport{
		"another session": finding(sidPrefix+model.NewID().String(), "billing-bot"),
		"another agent":   finding(sid, "payroll-bot"),
	} {
		env.bus = nil
		if err := env.m.RecordSessionObservation(t.Context(), principal, foreign); !errors.Is(err, auth.ErrUnauthenticated) || len(env.bus) != 0 {
			t.Fatalf("%s: err=%v, published %d; want it refused and nothing published", name, err, len(env.bus))
		}
	}
}
